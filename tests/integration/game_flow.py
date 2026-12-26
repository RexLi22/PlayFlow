"""只在独立测试库中运行。需要先启动 API、Worker 及相关依赖。"""

import base64
import hashlib
import io
import os
import time
import zipfile
from concurrent.futures import ThreadPoolExecutor

import requests

conn = requests.Session()
conn.trust_env = False
url = os.environ["PLAYFLOW_TEST_URL"].rstrip("/")


def api(path, data=None, user=None, files=None, code=200, method="POST"):
    kw = {"files": files, "data": data} if files else {"json": data or {}}
    if user:
        kw["headers"] = {"Authorization": "Bearer " + user["token"]}
    r = conn.request(method, url + path, timeout=6, **kw)
    assert r.status_code == code, (path, r.status_code, r.text[:240])
    return r.json()


def eventually(f, check):
    for _ in range(35):
        v = f()
        if check(v):
            return v
        time.sleep(0.3)
    raise AssertionError(str(v)[:380])


def login(name):
    creds = dict(username=name, password=os.environ["PLAYFLOW_TEST_PASSWORD"])
    r = conn.post(url + "/account/login", json=creds, timeout=5)
    if r.status_code == 200:
        return r.json()
    if r.status_code == 429:
        raise RuntimeError("登录限流，请稍后再试")
    api("/account/register", creds)
    return api("/account/login", creds)


def md(data):
    return hashlib.md5(data).hexdigest()


def run():
    a, b = login("pfcreator"), login("pfplayer")
    print("PASS login")
    if not api("/social/getAllCreators", {}, b)["creator_count"]:
        api("/social/follow", dict(creator_id=a["account_id"]), b)
    eventually(
        lambda: api("/social/getAllCreators", {}, b),
        lambda d: d["creators"] and d["creators"][0]["id"] == a["account_id"],
    )
    print("PASS creator follow")
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as z:
        z.writestr("index.html", '<html><script src="assets/main.js"></script></html>')
        z.writestr("assets/main.js", 'document.title="Ready"')
        z.writestr("assets/data.json", '{"value":2}')
        z.writestr("assets/level2.json", '{"version":1}')
    payload = buf.getvalue()

    def package(d):
        assert d["status"] == "UPLOADED" and "game_url" not in d, d
        ref = dict(package_id=d["package_id"])
        api("/game/packageStatus", ref, b, code=404)
        eventually(
            lambda: api("/game/packageStatus", ref, a),
            lambda info: info["status"] == "READY",
        )
        return ref

    first = package(
        api("/game/uploadGame", {}, a, {"file": ("demo.ZIP", payload)}, 202)
    )
    bad = api("/game/uploadGame", {}, a, {"file": ("bad.zip", b"not an archive")}, 202)
    eventually(
        lambda: api("/game/packageStatus", bad, a),
        lambda d: d["status"] == "FAILED" and d["error_message"],
    )
    api("/game/uploadGame", {}, a, {"file": ("demo.mp4", payload)}, 400)
    cover = api(
        "/game/uploadCover",
        {},
        a,
        {
            "file": (
                "cover.png",
                base64.b64decode(
                    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
                ),
            )
        },
    )["cover_url"]
    print("PASS ordinary ZIP + cover, rejected mp4")
    n = (len(payload) + 1) // 2
    init = dict(
        filename="demo.zip",
        file_size=len(payload),
        chunk_size=n,
        total_chunks=2,
        file_hash=md(payload),
    )
    api("/game/chunk/init", dict(init, filename="demo.txt"), a, code=400)
    upload = dict(upload_id=api("/game/chunk/init", init, a)["upload_id"])
    for i, part in enumerate([payload[:n], payload[n:]]):
        api(
            "/game/chunk/upload",
            dict(upload, chunk_index=i, chunk_hash=md(part)),
            a,
            {"file": ("part", part)},
        )
        if not i:
            assert api("/game/chunk/init", init, a)["uploaded_chunks"] == [0]
            assert api("/game/chunk/status", upload, a)["uploaded_chunks"] == [0]
    second = package(api("/game/chunk/complete", upload, a, code=202))
    print("PASS chunk init + resume + merge + package READY")
    assert first != second
    pub = dict(title="Demo #puzzle", cover_url=cover, **second)
    api(
        "/game/publish",
        dict(title="old", cover_url=cover, game_url="https://example.org/"),
        a,
        code=400,
    )
    api("/game/publish", dict(pub, package_id=bad["package_id"]), a, code=409)
    api("/game/publish", dict(pub, cover_url="x" * 256), a, code=400)
    api("/game/publish", pub, b, code=404)

    def submit(_):
        return conn.post(
            url + "/game/publish",
            json=pub,
            headers={"Authorization": "Bearer " + a["token"]},
            timeout=8,
        )

    with ThreadPoolExecutor(2) as pool:
        results = list(pool.map(submit, range(2)))
    assert sorted(r.status_code for r in results) == [200, 409], [
        (r.status_code, r.text[:220]) for r in results
    ]
    game = next(r.json() for r in results if r.status_code == 200)
    assert game["cover_url"] == cover
    assert (
        game["current_version_id"] == second["package_id"]
        and game["status"] == "PUBLISHED"
    ), game
    assert api("/game/packageStatus", second, a)["status"] == "PUBLISHED"
    gid = game["id"]
    api("/game/play", {"game_id": 999999999}, code=404)
    launch = api("/game/play", {"game_id": gid})
    entry = launch["entry_url"]
    base = entry.split("index.html?")[0]
    assert launch["expires_in"] == 300 and launch["version"] == 1
    assert conn.get(base + "index.html", timeout=6).status_code == 403
    page = conn.get(entry, timeout=6)
    assert (
        page.status_code == 200
        and "sandbox allow-scripts" in page.headers["Content-Security-Policy"]
    )
    script = conn.get(base + "assets/main.js", timeout=6)
    assert script.status_code == 200 and "document.title" in script.text, (
        script.status_code,
        script.text[:150],
    )
    assert conn.get(base + "assets/data.json?v=1", timeout=6).json() == {"value": 2}
    assert conn.get(base + "assets/other.html", timeout=6).status_code == 403
    unknown = base.split("releases/")[0] + "releases/" + "0" * 32 + "/main.js"
    assert conn.get(unknown, timeout=6).status_code in (403, 404)
    print("PASS signed launch, public JS and JSON")

    # 游客签发一次入口，只计启动次数。两个登录玩家各自有独立的滚动冷却期。
    def counters():
        rows = api("/game/listByAuthorID", {"author_id": a["account_id"]})
        row = next(g for g in rows if g["id"] == gid)
        return row["play_count"], row["popularity"]

    eventually(counters, lambda pair: pair == (1, 0))
    with ThreadPoolExecutor(6) as pool:
        starts = list(
            pool.map(lambda _: api("/game/play", {"game_id": gid}, b), range(6))
        )
    assert all(item["game_id"] == gid for item in starts)
    eventually(counters, lambda pair: pair == (7, 1))
    api("/game/play", {"game_id": gid}, a)
    eventually(counters, lambda pair: pair == (8, 2))
    print("PASS guest, concurrent launches, per-account cooldown")
    assert "game_url" not in api("/game/getDetail", dict(id=gid))
    assert any(
        g["id"] == gid
        for g in api("/game/listByAuthorID", dict(author_id=a["account_id"]))
    )
    assert (
        api("/account/getProfile", dict(account_id=a["account_id"]))["game_count"] >= 1
    )
    print("PASS game publish/detail/author profile", gid)
    time.sleep(2)
    for route in [
        "listLatest",
        "listByFollowing",
        "listByTag",
        "listLikesCount",
    ]:
        eventually(
            lambda: api("/feed/" + route, dict(tag_name="puzzle", limit=20), b),
            lambda d: any(
                g["id"] == gid and "game_url" not in g for g in d["game_list"]
            ),
        )
        print("PASS", route)
    ref = dict(game_id=gid)
    assert api("/like/like", ref, b)["queued"]
    eventually(
        lambda: api("/like/listMyLikedGames", {}, b),
        lambda d: any(g["id"] == gid for g in d),
    )
    assert api("/like/isLiked", ref, b, method="GET")["is_liked"]
    api("/comment/publish", dict(ref, content="Nice!"), b)
    comments = eventually(
        lambda: api("/comment/listAll", ref), lambda d: d and d[0]["game_id"] == gid
    )
    # 已有榜单快照可能不包含刚发布的游戏，检查榜单数据结构。
    hot = api("/feed/listByPopularity", {"limit": 20}, b)["game_list"]
    assert hot and all("game_url" not in g for g in hot)
    print("PASS queued game like + comment + popularity")
    eventually(counters, lambda pair: pair == (8, 10))
    eventually(
        lambda: api("/notification/list", {}, a)["notifications"],
        lambda d: {"like", "comment"}
        <= {r["type"] for r in d if r["target_id"] == gid and "游戏" in r["content"]},
    )
    print("PASS creator notifications")
    api("/comment/delete", dict(comment_id=comments[0]["id"]), b)
    api("/like/unlike", ref, b)
    eventually(lambda: api("/comment/listAll", ref), lambda d: not d)
    eventually(
        lambda: api("/like/isLiked", ref, b, method="GET"), lambda d: not d["is_liked"]
    )
    print("PASS unlike + delete comment")
    eventually(counters, lambda pair: pair == (8, 7))

    # 已有作品是 V1。用不同的入口内容验证切换后真正加载的游戏版本。
    def new_package(label, number=2):
        archive = io.BytesIO()
        with zipfile.ZipFile(archive, "w") as z:
            z.writestr("index.html", f"<html>{label}</html>")
            z.writestr("assets/main.js", f'document.title="{label}"')
            z.writestr("assets/level2.json", '{"version":%d}' % number)
        return package(
            api(
                "/game/uploadGame",
                {},
                a,
                {"file": ("update.zip", archive.getvalue())},
                202,
            )
        )

    def check_versions(current, ordered):
        result = api("/game/listVersions", ref, a)
        assert result["current_version_id"] == current
        rows = result["versions"]
        assert [(r["version"], r["version_id"]) for r in rows] == ordered
        assert [r["version_id"] for r in rows if r["is_current"]] == [current]
        assert api("/game/getDetail", {"id": gid})["current_version_id"] == current

    v1 = second["package_id"]
    v2 = new_package("version two")["package_id"]
    v3 = first["package_id"]
    update = dict(ref, package_id=v2)
    rollback = dict(ref, target_version_id=v1)
    check_versions(v1, [(1, v1)])
    api("/game/listVersions", ref, code=401)
    api("/game/listVersions", ref, b, code=404)
    api("/game/updateVersion", update, b, code=404)
    api("/game/updateVersion", dict(ref, package_id=bad["package_id"]), a, code=409)
    api("/game/rollbackVersion", dict(ref, target_version_id=v2), a, code=404)

    def update_once(_):
        return conn.post(
            url + "/game/updateVersion",
            json=update,
            headers={"Authorization": "Bearer " + a["token"]},
            timeout=8,
        )

    with ThreadPoolExecutor(2) as pool:
        changes = list(pool.map(update_once, range(2)))
    assert sorted(r.status_code for r in changes) == [200, 409], [
        r.text for r in changes
    ]
    check_versions(v2, [(2, v2), (1, v1)])
    assert counters() == (8, 7)
    current = api("/game/play", ref)
    assert current["version"] == 2
    assert conn.get(current["entry_url"], timeout=6).text == "<html>version two</html>"
    v2_base = current["entry_url"].split("index.html?")[0]
    assert v2_base != base

    # 模拟旧页面在版本切换后才第一次请求第二关资源，确保读取的是原版本。
    def check_history(prefix, version, title):
        level = conn.get(prefix + "assets/level2.json", timeout=6)
        assert level.status_code == 200, (version, level.status_code)
        assert level.json() == {"version": version}
        assert (
            conn.get(prefix + "assets/main.js", timeout=6).text
            == f'document.title="{title}"'
        )
        assert conn.get(prefix + "index.html", timeout=6).status_code == 403

    check_history(base, 1, "Ready")

    # 省略封面时，发布和详情都应返回可直接访问的默认图片。
    other = api("/game/publish", dict(title="Other", **new_package("other game")), a)
    default_cover = other["cover_url"]
    assert default_cover == "/static/default-cover.jpg"
    assert api("/game/getDetail", dict(id=other["id"]))["cover_url"] == default_cover
    image = conn.get(url + default_cover, timeout=6)
    assert image.status_code == 200 and image.headers["Content-Type"] == "image/jpeg"
    assert image.content.startswith(b"\xff\xd8\xff")
    print("PASS custom cover and default cover")

    # 同一作者的另一款游戏也不能作为本游戏的回滚目标。
    api(
        "/game/rollbackVersion",
        dict(ref, target_version_id=other["current_version_id"]),
        a,
        code=404,
    )
    api("/game/rollbackVersion", rollback, b, code=404)
    assert api("/game/rollbackVersion", rollback, a)["version"] == 1
    api("/game/rollbackVersion", rollback, a, code=409)
    check_versions(v1, [(2, v2), (1, v1)])
    restored = api("/game/play", ref)
    assert restored["version"] == 1 and restored["entry_url"].startswith(base)
    assert conn.get(restored["entry_url"], timeout=6).content == page.content
    check_history(v2_base, 2, "version two")

    assert api("/game/updateVersion", dict(ref, package_id=v3), a)["version"] == 3
    check_versions(v3, [(3, v3), (2, v2), (1, v1)])
    assert api("/game/play", ref)["version"] == 3
    check_history(base, 1, "Ready")
    check_history(v2_base, 2, "version two")
    print("PASS historical assets after update and rollback, unsigned HTML denied")
    eventually(counters, lambda pair: pair == (11, 7))
    print("PASS V1 -> V2 -> V1 -> V3, ownership, duplicate update and rollback")

    # 包的上传顺序和版本号不同，淘汰必须按版本号排序。
    versions = {1: v1, 2: v2, 3: v3}

    def release(number):
        pid = new_package(f"version {number}", number)["package_id"]
        versions[number] = pid
        result = api("/game/updateVersion", dict(ref, package_id=pid), a)
        assert result["version"] == number
        check_versions(
            pid, [(i, versions[i]) for i in range(number, max(0, number - 5), -1)]
        )

    for number in range(4, 9):
        release(number)
    api("/game/rollbackVersion", dict(ref, target_version_id=v3), a, code=404)
    v8_entry = api("/game/play", ref)["entry_url"]
    api("/game/rollbackVersion", dict(ref, target_version_id=versions[5]), a)
    check_versions(versions[5], [(i, versions[i]) for i in range(8, 3, -1)])
    assert api("/game/play", ref)["version"] == 5
    check_history(v8_entry.split("index.html?")[0], 8, "version 8")
    release(9)
    api("/game/rollbackVersion", dict(ref, target_version_id=versions[4]), a, code=404)
    api("/game/rollbackVersion", dict(ref, target_version_id=versions[5]), a)
    check_versions(versions[5], [(i, versions[i]) for i in range(9, 4, -1)])
    assert conn.get(v8_entry, timeout=6).text == "<html>version 8</html>"

    # 等待异步任务删完记录，并检查旧签名指向的入口和配套文件都已消失。
    def package_status(pid):
        return conn.post(
            url + "/game/packageStatus",
            json={"package_id": pid},
            headers={"Authorization": "Bearer " + a["token"]},
            timeout=6,
        ).status_code

    eventually(lambda: package_status(versions[4]), lambda status: status == 404)
    assert all(package_status(versions[i]) == 404 for i in range(1, 5))
    assert conn.get(entry, timeout=6).status_code in (403, 404)
    assert conn.get(base + "assets/main.js", timeout=6).status_code in (403, 404)
    print("PASS latest five versions, V8 -> V5 -> V9, retired versions removed")


if __name__ == "__main__":
    run()
