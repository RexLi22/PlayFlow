"""在专用 Compose 项目上执行本地压测，启动前检查端口归属与数据集。"""

import argparse
import datetime as dt
import io
import json
import os
import secrets
import socket
import subprocess
import tempfile
import time
import zipfile
from pathlib import Path

import psutil
import pymysql
import redis
import requests

ROOT = Path(__file__).resolve().parents[2]
BIN = ROOT / "backend/.run"
API = "http://127.0.0.1:18765"
PROJECT = "pf-bench-18765"
session = requests.Session()
session.trust_env = False


def check_stack():
    # 避免误用已在运行的服务，或读取改指其他实例的本机配置。
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 18765))
    config = (ROOT / "backend/configs/config.yaml").read_text(encoding="utf8")
    expected = [
        "server:\n  port: 8080",
        "database:\n  host: 127.0.0.1\n  port: 3307",
        "redis:\n  enabled: true\n  host: 127.0.0.1\n  port: 6380",
        "rabbitmq:\n  host: 127.0.0.1\n  port: 5673",
    ]
    if not all(section in config for section in expected):
        raise RuntimeError("压测要求使用仓库默认的本机配置")
    for name, inner, outer in [
        ("mysql", 3306, 3307),
        ("redis", 6379, 6380),
        ("rabbitmq", 5672, 5673),
        ("game-assets", 80, 8081),
        ("minio", 9000, 19000),
    ]:
        endpoint = subprocess.check_output(
            ["docker", "compose", "-p", PROJECT, "port", name, str(inner)],
            cwd=ROOT,
            text=True,
        ).strip()
        if endpoint != f"127.0.0.1:{outer}":
            raise RuntimeError("压测端口归属不符")


def start(tmp, exe, cache, *, pool_group=None):
    cfg = tmp / (exe + ".yaml")
    text = (ROOT / "backend/configs/config.yaml").read_text(encoding="utf8")
    text = text.replace("port: 8080", "port: 18765").replace(
        "pprof:\n    enabled: true", "pprof:\n    enabled: false"
    )
    if not cache:
        text = text.replace("redis:\n  enabled: true", "redis:\n  enabled: false")
    cfg.write_text(text, encoding="utf8")
    env = dict(
        os.environ,
        CONFIG_PATH=str(cfg),
        JWT_SECRET=secrets.token_hex(32),
        GIN_MODE="release",
        MINIO_ROOT_USER="playflow-local",
        MINIO_ROOT_PASSWORD="playflow-local-dev",
        MINIO_INTERNAL_ORIGIN="http://127.0.0.1:19000",
        GAME_ASSET_ORIGIN="http://127.0.0.1:8081",
    )
    if pool_group is not None:
        env["PLAYFLOW_POOL_GROUP"] = pool_group
    with (BIN / (exe + ".log")).open("ab") as logs:
        p = subprocess.Popen(
            [str(BIN / (exe + ".exe"))], env=env, cwd=tmp, stdout=logs, stderr=logs
        )
    return p


def ready(p):
    for _ in range(80):
        if p.poll() is not None:
            break
        try:
            if session.get(API + "/readyz", timeout=1).ok:
                return
        except requests.ConnectionError:
            pass
        time.sleep(0.25)
    raise RuntimeError("API 启动失败，检查 .run/cmd.log")


def post(path, data=None, files=None):
    r = session.post(API + path, json=data, files=files, timeout=8)
    r.raise_for_status()
    return r.json()


def seed(sql, rc):
    sql.execute("SELECT COUNT(*) FROM games")
    n = sql.fetchone()[0]
    if not n:
        creds = dict(username="bench_creator", password=secrets.token_hex(12))
        post("/account/register", creds)
        token = post("/account/login", creds)["token"]
        session.headers["Authorization"] = "Bearer " + token
        buf = io.BytesIO()
        with zipfile.ZipFile(buf, "w") as z:
            z.writestr("index.html", "<html><body>PlayFlow</body></html>")
            z.writestr("assets/demo.bin", b"0123456789abcdef" * 4096)
        pid = post("/game/uploadGame", files={"file": ("load.zip", buf.getvalue())})[
            "package_id"
        ]
        for _ in range(60):
            if post("/game/packageStatus", {"package_id": pid})["status"] == "READY":
                break
            time.sleep(0.2)
        game = post(
            "/game/publish",
            dict(
                title="Load fixture",
                cover_url="/static/covers/load.png",
                package_id=pid,
            ),
        )
        if game["id"] != 1:
            raise RuntimeError("需要全新压测库")
        session.headers.pop("Authorization")
        sql.execute("SET SESSION cte_max_recursion_depth=10000")
        # 以已发布游戏为时间基准，避免宿主机与 MySQL 容器时钟偏差改变首页顺序。
        sql.execute("SELECT create_time FROM games WHERE id=1")
        base_time = sql.fetchone()[0] + dt.timedelta(seconds=1)
        sql.execute(
            """INSERT INTO games(id,author_id,username,title,description,cover_url,create_time,status,likes_count,popularity,play_count)
    WITH RECURSIVE seq(i) AS (SELECT 2 UNION ALL SELECT i+1 FROM seq WHERE i<10000)
    SELECT i,1,'bench_creator',CONCAT('Sample game ',i),REPEAT('PlayFlow ',8),'/static/covers/load.png',
       DATE_ADD(%s,INTERVAL i MICROSECOND),'PUBLISHED',i,i,0 FROM seq""",
            (base_time,),
        )
        time.sleep(2)
    sql.execute(
        "SELECT count(*),sum(title='Load fixture' AND id=1),sum(title LIKE 'Sample game %') FROM games"
    )
    if tuple(sql.fetchone()) != (10000, 1, 9999):
        raise RuntimeError("数据集不符合预期")
    # 使用应用中时间线的毫秒时间戳及补零 ID，热榜预置 10 个分钟桶。
    sql.execute(
        "SELECT id,UNIX_TIMESTAMP(create_time)*1000 FROM games ORDER BY id DESC LIMIT 1000"
    )
    rc.zadd("v1:feed:global_timeline", {f"{i:020}": int(t) for i, t in sql.fetchall()})
    rc.zremrangebyrank("v1:feed:global_timeline", 0, -1001)
    for j in range(10):
        suffix = (dt.datetime.now(dt.timezone.utc) - dt.timedelta(minutes=j)).strftime(
            "%Y%m%d%H%M"
        )
        rc.zadd(
            "v1:hot:game:1m:" + suffix,
            {str(i): i for i in range(1 + j * 1000, 1001 + j * 1000)},
        )
    sql.execute(
        "SELECT resource_prefix FROM game_versions WHERE game_id=1 AND version=1"
    )
    return "http://127.0.0.1:8081/games/" + sql.fetchone()[0] + "assets/demo.bin"


def runload(case, clients, asset, seconds=0, count=0):
    plan = dict(case=case, clients=clients, asset=asset, seconds=seconds, count=count)
    return json.loads(
        subprocess.check_output(
            [str(BIN / "load.exe")], input=json.dumps(plan), text=True, timeout=75
        )
    )


def launches(sql):
    sql.execute(
        "SELECT play_count, (SELECT count(*) FROM outbox_msgs WHERE event_type='game_launched'), (SELECT count(*) FROM outbox_msgs WHERE event_type='game_launched' AND applied_at IS NOT NULL) FROM games WHERE id=1"
    )
    return list(sql.fetchone())


def measure(sql, rc, p, cache, asset, case, c, seconds=10, count=0):
    if not count:
        warm = runload(case, c, asset, seconds=2)
        if not warm["success"]:
            raise RuntimeError(str(warm))
    else:
        before = launches(sql)

    def stats():
        sql.execute("SHOW GLOBAL STATUS LIKE 'Connections'")
        connections = int(sql.fetchone()[1])
        sql.execute("SHOW GLOBAL STATUS LIKE 'Com_select'")
        cpu = psutil.Process(p.pid).cpu_times()
        return (
            int(sql.fetchone()[1]),
            rc.info("stats")["total_commands_processed"],
            cpu.user + cpu.system,
            connections,
        )

    a = stats()
    started = dt.datetime.now().astimezone().isoformat(timespec="seconds")
    result = runload(case, c, asset, seconds, count)
    finished = time.perf_counter()
    b = stats()
    result.update(
        started=started,
        redis=cache,
        selects=b[0] - a[0],
        redis_ops=b[1] - a[1],
        api_cpu_seconds=round(b[2] - a[2], 4),
        mysql_connections=b[3] - a[3],
    )
    if count:

        def delta():
            return [i - j for i, j in zip(launches(sql), before)]

        result["immediate"] = delta()
        while True:
            end = delta()
            if end == [result["success"]] * 3 or time.perf_counter() - finished > 75:
                break
            time.sleep(0.1)
        result.update(final=end, drain=round(time.perf_counter() - finished, 3))
    print(
        case,
        c,
        round(result["rps"], 1),
        round(result["p99"], 2),
        result["failed"],
        result.get("final", ""),
        flush=True,
    )
    with (BIN / "results.jsonl").open("a", encoding="utf8") as out:
        out.write(json.dumps(result) + "\n")
    if not result["success"] or count and result["final"] != [result["success"]] * 3:
        raise RuntimeError(str(result))


# 混合场景让列表、详情、热榜、资源下载和完整启动请求在同一时间窗口内运行。
def mixed(sql, rc, asset, api):
    from concurrent.futures import ThreadPoolExecutor
    import math
    from threading import local
    from urllib.parse import urljoin

    clients = {"latest": 12, "detail": 6, "hot": 4, "asset": 4}
    for scene, c in clients.items():
        if not runload(scene, c, asset, seconds=2)["success"]:
            raise RuntimeError(scene)
    local_session = local()

    def play():
        if not hasattr(local_session, "http"):
            local_session.http = requests.Session()
            local_session.http.trust_env = False
        http = local_session.http
        begin = time.perf_counter()
        r = http.post(API + "/game/play", json={"game_id": 1}, timeout=5)
        r.raise_for_status()
        item = r.json()
        entry = item["entry_url"]
        if (
            item["game_id"] != 1
            or item["version"] != 1
            or not entry.startswith("http://127.0.0.1:8081/games/releases/")
        ):
            raise ValueError("入口异常")
        html = http.get(entry, allow_redirects=False, timeout=5)
        if (
            html.status_code != 200
            or html.content != b"<html><body>PlayFlow</body></html>"
        ):
            raise ValueError("入口读取失败")
        f = http.get(
            urljoin(entry, "assets/demo.bin"), timeout=5, allow_redirects=False
        )
        if f.status_code != 200 or f.content != b"0123456789abcdef" * 4096:
            raise ValueError("静态文件不匹配")
        return (time.perf_counter() - begin) * 1000

    before = launches(sql)

    def current():
        return [i - j for i, j in zip(launches(sql), before)]

    proc = psutil.Process(api.pid)
    proc.cpu_percent()
    samples = []
    jobs = []
    with ThreadPoolExecutor(max_workers=12) as pool:
        start = dt.datetime.now().astimezone().isoformat(timespec="seconds")
        begin = time.perf_counter()
        reads = [pool.submit(runload, k, v, asset, 60) for k, v in clients.items()]
        for i in range(600):
            time.sleep(max(0, begin + i / 10 - time.perf_counter()))
            jobs.append(pool.submit(play))
            if (i + 1) % 50 == 0:
                count, recorded, applied = current()
                samples.append(
                    dict(
                        t=round(time.perf_counter() - begin, 2),
                        count=count,
                        recorded=recorded,
                        applied=applied,
                        api_cpu=proc.cpu_percent(),
                        rss_mib=round(proc.memory_info().rss / 1048576, 2),
                    )
                )
        rows = [task.result() for task in reads]
        lat = sorted(task.result() for task in jobs if task.exception() is None)
    finished = time.perf_counter()
    pending = current()
    while current() != [600] * 3 and time.perf_counter() - finished < 45:
        time.sleep(0.1)
    result = dict(
        started=start,
        read=rows,
        samples=samples,
        visits=len(lat),
        errors=600 - len(lat),
        immediate=pending,
        final=current(),
        drain=round(time.perf_counter() - finished, 3),
        elapsed=finished - begin,
    )
    for pct in [50, 95, 99, 100]:
        result["p" + str(pct)] = (
            lat[math.ceil(len(lat) * pct / 100) - 1] if lat else None
        )
    (BIN / "mixed.json").write_text(
        json.dumps(result, indent=2) + "\n", encoding="utf8"
    )
    print(json.dumps(result))
    if result["final"] != [600] * 3 or result["errors"]:
        raise RuntimeError("混合启动存在失败或未完成的计数")


def main():
    parser = argparse.ArgumentParser()
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--mixed", action="store_true", help="只运行一分钟混合流量")
    mode.add_argument(
        "--recheck", action="store_true", help="复测静态资源、启动和缓存对照"
    )
    mode.add_argument("--hot", action="store_true", help="单独复测热榜和 MySQL 建连量")
    args = parser.parse_args()
    check_stack()
    db = pymysql.connect(
        host="127.0.0.1",
        port=3307,
        user="feed_app",
        password="feed_dev_password",
        database="playflow",
        autocommit=True,
    )
    rc = redis.Redis(host="127.0.0.1", port=6380, password="feed_redis_password")
    with tempfile.TemporaryDirectory() as name, db, db.cursor() as sql:
        tmp = Path(name)
        processes = []
        try:
            api = start(tmp, "cmd", True)
            processes.append(api)
            ready(api)
            worker = start(tmp, "worker", True)
            processes.append(worker)
            time.sleep(1.5)
            asset = seed(sql, rc)
            print("seed ready", flush=True)
            if args.mixed:
                mixed(sql, rc, asset, api)
                return
            if args.hot:
                for c in (16, 64):
                    measure(sql, rc, api, True, asset, "hot", c)
                return
            for scene in (
                ["asset"] if args.recheck else ["latest", "detail", "hot", "asset"]
            ):
                for c in (16, 64) if args.recheck else (1, 16, 64):
                    measure(sql, rc, api, True, asset, scene, c)
            for c, n in [(1, 200), (16, 800), (64, 1200)]:
                measure(sql, rc, api, True, asset, "launch", c, seconds=0, count=n)
            for scene in ["latest", "detail"]:
                measure(sql, rc, api, True, asset, scene, 16)
            api.terminate()
            api.wait()
            api = start(tmp, "cmd", False)
            processes.append(api)
            ready(api)
            for _ in range(2):
                for scene in ["latest", "detail"]:
                    measure(sql, rc, api, False, asset, scene, 16)
            if worker.poll() is not None:
                raise RuntimeError("Worker 异常退出")
        finally:
            for p in processes:
                if p.poll() is None:
                    p.terminate()
                p.wait()


if __name__ == "__main__":
    main()
