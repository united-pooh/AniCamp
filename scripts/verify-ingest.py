"""真实下载 → 入库端到端，由 verify-ingest.sh 调用。全部经 AniCamp 自己的 HTTP 接口操作。"""
import http.cookiejar
import json
import os
import subprocess
import sys
import time
import urllib.parse
import urllib.request

B = "http://127.0.0.1:8080/api/v1"
QB = "http://127.0.0.1:8081/api/v2"
WWW = "http://127.0.0.1:8000"
jar = http.cookiejar.CookieJar()
opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))


def api(method, path, body=None, headers=None, raw=False):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(B + path, data=data, method=method, headers=headers or {})
    if data:
        req.add_header("Content-Type", "application/json")
    with opener.open(req, timeout=180) as resp:
        payload = resp.read()
        return (resp.status, payload) if raw else json.loads(payload or b"null")


def ok(msg):
    print("✓ " + msg, flush=True)


def fail(msg):
    print("✗ " + msg, flush=True)
    sys.exit(1)


def dump():
    """超时时把各方状态打出来，方便定位卡在哪一步。"""
    try:
        for t in api("GET", "/tasks")["tasks"]:
            print(f"  任务 {t['id']} {t['downloader']} {t['status']} {t['progress']:.2f} {t['error']}", flush=True)
        info = json.loads(urllib.request.urlopen(QB + "/torrents/info", timeout=10).read())
        for t in info:
            print(f"  qB {t['hash'][:12]} {t['state']} {t['progress']:.2f} seeds={t['num_seeds']} save={t['save_path']}", flush=True)
            peers = json.loads(urllib.request.urlopen(QB + f"/sync/torrentPeers?hash={t['hash']}", timeout=10).read())
            print(f"  qB peers {list(peers.get('peers', {}).keys())}", flush=True)
        body = json.dumps({"jsonrpc": "2.0", "id": "d", "method": "aria2.tellActive", "params": ["token:verify"]}).encode()
        print("  aria2 active", urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:6800/jsonrpc", data=body), timeout=10).read()[:300], flush=True)
        body = json.dumps({"jsonrpc": "2.0", "id": "d", "method": "aria2.tellStopped", "params": ["token:verify", 0, 10]}).encode()
        print("  aria2 stopped", urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:6800/jsonrpc", data=body), timeout=10).read()[:600], flush=True)
        print("  seeder log", open("/tmp/aria2-seed.log").read()[-600:], flush=True)
    except Exception as e:  # 诊断本身失败不影响结论
        print("  诊断失败：", e, flush=True)


def wait(what, fn, timeout):
    deadline = time.time() + timeout
    while time.time() < deadline:
        got = fn()
        if got:
            return got
        time.sleep(2)
    dump()
    fail("超时：" + what)


api("POST", "/auth/setup", {"username": "ingest", "password": "ingest123", "archiveRoot": "/data/archive"})
for step in ("proxy", "downloader"):  # 代理这一步做完才开始同步放送表
    api("POST", "/setup/next", {"step": step, "skipped": True})
ok("首次设置完成")

# 等 bgm 同步，挑一部至少有两集正片的真实作品
def pick():
    home = api("GET", "/home")
    for day in home["week"]:
        for w in day["works"]:
            d = api("GET", f"/works/{w['id']}")
            mains = [e for e in d["episodes"] if e["type"] == 0 and e["epNo"] >= 1]
            if len(mains) >= 2:
                return d["work"], mains[:2]
    return None
work, (ep1, ep2) = wait("bgm 同步出带章节的作品", pick, 240)
ok(f"作品：{work['titleCn']}（bgm #{work['bgmSubjectId']}），第 {ep1['epNo']:g} / {ep2['epNo']:g} 话")

# 两集测试视频：第 1 集做成真种子由本地 aria2 做种，第 2 集走直链
def make(path, freq):
    subprocess.run(["ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=24:duration=6",
                    "-f", "lavfi", "-i", f"sine=frequency={freq}:duration=6", "-c:v", "libx264", "-preset", "ultrafast",
                    "-c:a", "aac", "-shortest", path], check=True)
n1, n2 = int(ep1["epNo"]), int(ep2["epNo"])
name1 = f"[AniCampTest] 测试番 - {n1:02d} [1080p].mp4"
name2 = f"[AniCampTest] 测试番 - {n2:02d} [1080p].mp4"
make(f"/srv/seed/{name1}", 440)
make(f"/srv/www/{name2}", 660)
# 本机连不上公网 BT：种子里带一个 HTTP Web Seed（BEP 19），qBittorrent 仍按种子分块下载，数据从本地 HTTP 拿
os.makedirs("/srv/www/seed", exist_ok=True)
os.link(f"/srv/seed/{name1}", f"/srv/www/seed/{name1}")
subprocess.run(["mktorrent", "-a", "http://127.0.0.1:1/announce", "-w", f"{WWW}/seed/",
                "-o", "/srv/www/ep1.torrent", f"/srv/seed/{name1}"], check=True, stdout=subprocess.DEVNULL)
seeder = subprocess.Popen(["aria2c", "--dir=/srv/seed", "--check-integrity=true", "--seed-ratio=0.0",
                           "--enable-dht=false", "--bt-enable-lpd=false", "--listen-port=51413",
                           "--log=/tmp/aria2-seed.log", "/srv/www/ep1.torrent"],
                          stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
with open("/srv/www/feed.xml", "w") as f:
    f.write(f"""<?xml version="1.0" encoding="utf-8"?><rss version="2.0"><channel><title>AniCamp 测试源</title>
<item><title>[AniCampTest] 测试番 - {n1:02d} [1080p][简体]</title><pubDate>Thu, 18 Dec 2026 10:00:00 +0800</pubDate>
<enclosure type="application/x-bittorrent" length="1" url="{WWW}/ep1.torrent"/></item>
<item><title>[AniCampTest] 测试番 - {n2:02d} [1080p][简体]</title><pubDate>Thu, 18 Dec 2026 11:00:00 +0800</pubDate>
<enclosure type="video/mp4" length="1" url="{WWW}/{urllib.parse.quote(name2)}"/></item>
</channel></rss>""")
ok("测试视频、种子、做种端、自定义 RSS 就绪")

# 下载器：qBittorrent + aria2，各自测连接
s = api("GET", "/settings")
s["downloaders"]["qbittorrent"] = {"url": "http://127.0.0.1:8081", "username": "admin", "password": "unused"}
s["downloaders"]["aria2"] = {"url": "http://127.0.0.1:6800/jsonrpc", "secret": "verify"}
s["downloaders"]["active"] = "qbittorrent"
api("PUT", "/settings", s)
for name in ("qbittorrent", "aria2"):
    r = api("POST", "/downloaders/test", {"name": name})
    if not r["ok"]:
        fail(f"{name} 测试连接失败：{r.get('error')}")
ok("设置页里两个下载器测试连接正常")

# 挂 RSS → 拉取 → 两集都匹配上
api("POST", f"/works/{work['id']}/sources/rss", {"url": f"{WWW}/feed.xml", "isBackup": False})
res = api("POST", f"/works/{work['id']}/refresh")
d = api("GET", f"/works/{work['id']}")
rels = {e["id"]: [r for r in e["releases"] if r["origin"].startswith("rss:")] for e in d["episodes"]}
r1, r2 = rels.get(ep1["id"]), rels.get(ep2["id"])
if not r1 or not r2:
    fail(f"RSS 发布没匹配到两集：{res}")
ok(f"自定义 RSS 拉取：{res['items']} 条，匹配 {res['matched']} 条，字幕组「{r1[0]['subgroup']}」")

# 下发：第 1 集交给 qBittorrent（BT），第 2 集交给 aria2（直链）
t1 = api("POST", "/tasks", {"workId": work["id"], "episodeId": ep1["id"], "releaseId": r1[0]["id"], "downloader": "qbittorrent"})
t2 = api("POST", "/tasks", {"workId": work["id"], "episodeId": ep2["id"], "releaseId": r2[0]["id"], "downloader": "aria2"})
ok(f"已下发：qBittorrent 任务 {t1['externalId'][:12]}…，aria2 任务 {t2['externalId']}；归档目录 {t1['savePath']}")
if t1["savePath"] != t2["savePath"]:
    fail("同一部番的两个任务落到了不同目录")

# 本机没有 tracker / DHT：直接把做种端告诉 qBittorrent
peer_err = []


def add_peer():
    body = urllib.parse.urlencode({"hashes": t1["externalId"], "peers": "127.0.0.1:51413"}).encode()
    try:
        urllib.request.urlopen(urllib.request.Request(QB + "/torrents/addPeers", data=body, method="POST"), timeout=10)
    except Exception as e:
        if not peer_err:
            peer_err.append(str(e))
            print(f"  （qB addPeers 不可用：{e}；靠 Web Seed 下载）", flush=True)

def done():
    add_peer()
    tasks = {t["id"]: t for t in api("GET", "/tasks")["tasks"]}
    a, b = tasks[t1["id"]], tasks[t2["id"]]
    if "failed" in (a["status"], b["status"]):
        fail(f"任务失败：{a['status']} {a['error']} / {b['status']} {b['error']}")
    return a["status"] == "completed" and b["status"] == "completed"
wait("两个任务下载完成并入库", done, 240)
ok("qBittorrent 按种子下完第 1 集（本地做种端 / Web Seed），aria2 下完第 2 集，状态都是已完成")

# 入库：索引里的文件名保持原样、磁盘上确实有、manifest 写了、能 Range 播放
def indexed():
    d = api("GET", f"/works/{work['id']}")
    f1 = next((e["files"] for e in d["episodes"] if e["id"] == ep1["id"]), [])
    f2 = next((e["files"] for e in d["episodes"] if e["id"] == ep2["id"]), [])
    return (f1, f2) if f1 and f2 else None
f1, f2 = wait("两集入库", indexed, 60)
if os.path.basename(f1[0]["relPath"]) != name1 or os.path.basename(f2[0]["relPath"]) != name2:
    fail(f"文件被改名了：{f1[0]['relPath']} / {f2[0]['relPath']}")
for f in (f1[0], f2[0]):
    path = os.path.join(t1["savePath"], f["relPath"])
    if not os.path.isfile(path) or os.path.getsize(path) == 0:
        for root, _, names in os.walk("/data/archive"):
            for n in names:
                print("  磁盘上：", os.path.join(root, n), flush=True)
        info = json.loads(urllib.request.urlopen(QB + "/torrents/info", timeout=10).read())
        for t in info:
            print(f"  qB save_path={t['save_path']} content_path={t.get('content_path')} state={t['state']}", flush=True)
        fail(f"磁盘上没有 {path}")
ok(f"索引：{f1[0]['logicalName']} → {f1[0]['relPath']}；{f2[0]['logicalName']} → {f2[0]['relPath']}（文件未改名）")
manifest = json.load(open(os.path.join(t1["savePath"], "manifest.json")))
if len(manifest["entries"]) != 2:
    fail(f"manifest 条目数 = {len(manifest['entries'])}")
ok("作品目录里的 manifest.json 记录了 2 条")
status, _ = api("GET", f"/files/{f1[0]['id']}/stream", headers={"Range": "bytes=0-1023"}, raw=True)
if status != 206:
    fail(f"Range 播放返回 {status}")
ok("视频流支持 Range（206），可以拖动播放")
home = api("GET", "/home")
if not any(c["workId"] == work["id"] and c["count"] == 2 for c in home["board"]["ready"]):
    fail("首页「待看」里没有这部番的 2 集")
ok("首页「我的追番 · 待看」出现这部番，角标 2 集")
seeder.terminate()
