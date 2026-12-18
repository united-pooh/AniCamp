#!/usr/bin/env bash
# 起真实的 qbittorrent-nox 与 aria2，跑下载器适配器集成测试（server/internal/downloader/live_test.go）。
set -euo pipefail
mkdir -p /data/archive /root/.config/qBittorrent
cat > /root/.config/qBittorrent/qBittorrent.conf <<'CONF'
[LegalNotice]
Accepted=true

[Preferences]
WebUI\Port=8081
WebUI\LocalHostAuth=false
WebUI\CSRFProtection=false
WebUI\HostHeaderValidation=false
CONF
qbittorrent-nox --webui-port=8081 >/tmp/qb.log 2>&1 &
aria2c --enable-rpc --rpc-listen-port=6800 --rpc-secret=verify --dir=/data/archive --daemon=true --log=/tmp/aria2.log
for i in $(seq 1 60); do curl -s -o /dev/null http://127.0.0.1:8081/api/v2/app/version && break; sleep 1; done
echo "qBittorrent $(curl -s http://127.0.0.1:8081/api/v2/app/version) / $(aria2c --version | head -1)"
cd /src/server
ANICAMP_LIVE_QB=http://127.0.0.1:8081 ANICAMP_LIVE_QB_USER=admin ANICAMP_LIVE_QB_PASS=unused \
ANICAMP_LIVE_ARIA2=http://127.0.0.1:6800/jsonrpc ANICAMP_LIVE_ARIA2_SECRET=verify \
ANICAMP_LIVE_SAVE=/data/archive/live-test \
  go test ./internal/downloader/ -run Live -count=1 -v
