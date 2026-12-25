"""对照实验只改测试 API 的连接池，输出逐档指标与 DB.Stats 样本。"""

import argparse
import datetime as dt
import json
import subprocess
import tempfile
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import pymysql
import redis
from run import ROOT, BIN, check_stack, ready, seed, session, start

TARGET = "127.0.0.1:3307"
CASES = {"hot16": ("hot", 16), "hot64": ("hot", 64), "detail16": ("detail", 16)}
# 先测低建连频率的组。无论执行顺序如何，每个独立窗口开始前都等待端口回落。
PLAN = [
    "B-hot16",
    "C-hot16",
    "C-detail16",
    "B-detail16",
    "C-hot64",
    "B-hot64",
    "A-hot64",
    "A-hot16",
    "A-detail16",
]


def build(tmp):
    # 用临时文件在数据库初始化后接入探针，不覆盖仓库中的业务源码和生产二进制。
    backend = ROOT / "backend"
    origin = backend / "cmd/main.go"
    text = origin.read_text(encoding="utf8")
    marker = "db.ConfigureAPIPool(database)"
    if text.count(marker) != 1:
        raise RuntimeError("请先检查 API 连接池的配置位置")
    copy = tmp / "main.go"
    copy.write_text(text.replace(marker, "db.ObservePool(database)"), encoding="utf8")
    overlay = tmp / "overlay.json"
    overlay.write_text(
        json.dumps(
            {
                "Replace": {
                    str(origin): str(copy),
                    str(backend / "internal/db/pool_probe.go"): str(
                        ROOT / "tests/load/pool/probe.go"
                    ),
                }
            }
        ),
        encoding="utf8",
    )
    subprocess.run(
        [
            "go",
            "build",
            f"-overlay={overlay}",
            "-o",
            str(BIN / "pool_api.exe"),
            "./cmd",
        ],
        cwd=backend,
        check=True,
    )
    subprocess.run(
        ["go", "build", "-o", str(BIN / "load.exe"), "tests/load/bench.go"],
        cwd=ROOT,
        check=True,
    )


def time_wait():
    raw = subprocess.check_output(["netstat", "-ano", "-p", "tcp"])
    return sum(
        1
        for line in raw.splitlines()
        if line.split()[2:4] == [TARGET.encode(), b"TIME_WAIT"]
    )


def cooldown():
    end = time.monotonic() + 300
    while True:
        n = time_wait()
        if n < 300:
            return n
        if time.monotonic() > end:
            raise RuntimeError(f"TIME_WAIT 未回落，仍有 {n} 条")
        print("等待端口回落", n, flush=True)
        time.sleep(6)


def mysql_stats(sql):
    sql.execute(
        "SHOW GLOBAL STATUS WHERE Variable_name IN ('Connections','Com_select','Connection_errors_max_connections','Threads_connected')"
    )
    return {k: int(v) for k, v in sql.fetchall()}


def snapshot(group):
    response = session.get("http://127.0.0.1:18766/", timeout=3)
    response.raise_for_status()
    info = response.json()
    if info["Group"] != group or info["Stats"]["MaxOpenConnections"] != (
        32 if group == "C" else 0
    ):
        raise RuntimeError("连接池配置不符")
    return info["Stats"]


def load(case, c, as_of, seconds):
    req = dict(case=case, clients=c, asOf=as_of, seconds=seconds)
    return json.loads(
        subprocess.check_output(
            [str(BIN / "load.exe")],
            input=json.dumps(req),
            text=True,
            timeout=seconds + 20,
        )
    )


def measure(sql, tmp, scenario, as_of):
    group, route = scenario.split("-")
    case, c = CASES[route]
    initial = cooldown()
    api = start(tmp, "pool_api", case == "hot", pool_group=group)
    try:
        ready(api)
        snapshot(group)
        print(scenario, "预热前 TIME_WAIT", initial, flush=True)
        warm = load(case, c, as_of, 2)
        if not warm["success"]:
            raise RuntimeError(str(warm))
        tw = time_wait()
        before = mysql_stats(sql)
        start_stats = snapshot(group)
        started = dt.datetime.now().astimezone().isoformat(timespec="seconds")
        samples = []
        with ThreadPoolExecutor(max_workers=1) as executor:
            t = time.monotonic()
            job = executor.submit(load, case, c, as_of, 10)
            while not job.done():
                info = snapshot(group)
                samples.append(
                    [
                        round(time.monotonic() - t, 3),
                        info["OpenConnections"],
                        info["InUse"],
                        info["Idle"],
                    ]
                )
                time.sleep(0.1)
            row = job.result()
        end_stats = snapshot(group)
        after = mysql_stats(sql)
        final = time_wait()
        delta = {
            k: end_stats[k] - start_stats[k]
            for k in [
                "WaitCount",
                "WaitDuration",
                "MaxIdleClosed",
                "MaxIdleTimeClosed",
                "MaxLifetimeClosed",
            ]
        }
        row.update(
            scenario=scenario,
            started=started,
            as_of=as_of if case == "hot" else 0,
            time_wait=[initial, tw, final],
            mysql_before=before,
            mysql_after=after,
            mysql_connections=after["Connections"] - before["Connections"],
            selects=after["Com_select"] - before["Com_select"],
            stats_before=start_stats,
            stats_after=end_stats,
            delta=delta,
            warm=warm,
            peak_open=max(x[1] for x in samples),
            peak_in_use=max(x[2] for x in samples),
            samples=samples,
        )
        print(
            scenario,
            round(row["rps"], 1),
            row["failed"],
            round(row["p99"], 2),
            row["time_wait"],
            row["mysql_connections"],
            row["peak_open"],
            delta,
            flush=True,
        )
        with (BIN / "pool.jsonl").open("a", encoding="utf8") as out:
            out.write(json.dumps(row, separators=(",", ":")) + "\n")
    finally:
        api.terminate()
        api.wait()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("cases", nargs="*", help="按给定顺序运行，如 A-hot64 B-hot64")
    args = parser.parse_args()
    plan = args.cases or PLAN
    if set(plan) - set(PLAN):
        parser.error("实验组或场景不存在")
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
        build(tmp)
        setup = start(tmp, "pool_api", True, pool_group="A")
        worker = None
        try:
            try:
                ready(setup)
                worker = start(tmp, "worker", True)
                time.sleep(1)
                seed(sql, rc)
                sql.execute("SELECT @@max_connections")
                print("MySQL max_connections", sql.fetchone()[0], flush=True)
                # 固定分钟，即使快照过期，预热也会根据同一批时间桶重建。
                as_of = int(time.time()) // 60 * 60
            finally:
                setup.terminate()
                setup.wait()
            for scenario in plan:
                measure(sql, tmp, scenario, as_of)
                if worker.poll() is not None:
                    raise RuntimeError("Worker 已退出")
        finally:
            if worker is not None:
                worker.terminate()
                worker.wait()


if __name__ == "__main__":
    main()
