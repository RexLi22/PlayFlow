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
    assert conn.get(unknown, timeout=6).status_code == 403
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


if __name__ == "__main__":
    run()
