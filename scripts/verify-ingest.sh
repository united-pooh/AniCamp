#!/usr/bin/env bash
# 真实下载 → 入库端到端（D1/D2/C3/D29）：起 qbittorrent-nox、aria2、本地 HTTP 服务和 AniCamp，
# 由 verify-ingest.py 走完「挂 RSS → 拉取匹配 → 下发 → 真实下载 → 入库 → 播放」。
set -euo pipefail
# 本地各服务之间直连：BuildKit 会注入 Docker Desktop 的代理环境变量，aria2 等会把本地请求也绕过去
echo "注入的代理：${HTTP_PROXY:-${http_proxy:-无}}"
unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy NO_PROXY no_proxy
mkdir -p /data/archive /srv/www /srv/seed /root/.config/qBittorrent
cat > /root/.config/qBittorrent/qBittorrent.conf <<'CONF'
[LegalNotice]
Accepted=true

[Preferences]
WebUI\Port=8081
WebUI\LocalHostAuth=false
WebUI\CSRFProtection=false
WebUI\HostHeaderValidation=false
Connection\PortRangeMin=51500
CONF
# 没有 UTF-8 locale 时 qBittorrent 会把中文目录 / 文件名写成「.」，必须显式设上
LANG=C.UTF-8 LC_ALL=C.UTF-8 qbittorrent-nox --webui-port=8081 >/tmp/qb.log 2>&1 &
aria2c --enable-rpc --rpc-listen-port=6800 --rpc-secret=verify --dir=/data/archive --daemon=true --log=/tmp/aria2-rpc.log
python3 -m http.server 8000 --directory /srv/www >/tmp/http.log 2>&1 &
ANICAMP_DATA=/tmp/anicamp ANICAMP_LISTEN=:8080 anicamp >/tmp/anicamp.log 2>&1 &
for i in $(seq 1 60); do curl -sf http://127.0.0.1:8081/api/v2/app/version >/dev/null && curl -sf http://127.0.0.1:8080/api/v1/health >/dev/null && break; sleep 1; done
echo "qBittorrent $(curl -s http://127.0.0.1:8081/api/v2/app/version) · $(aria2c --version | head -1)"
python3 /verify-ingest.py || { echo "--- anicamp.log"; tail -30 /tmp/anicamp.log; echo "--- qb.log"; tail -10 /tmp/qb.log; exit 1; }
