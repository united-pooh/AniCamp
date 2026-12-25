#!/usr/bin/env bash
# 镜像冒烟（G1）：启动服务端 → 前端托管 → 首次设置 → 诊断里 ffmpeg / ffprobe / fpcalc 都在 → bgm 同步出放送日历。
set -euo pipefail
export ANICAMP_DATA=/tmp/anicamp ANICAMP_LISTEN=:8080
mkdir -p /data/archive
anicamp >/tmp/anicamp.log 2>&1 &
B=http://127.0.0.1:8080
J=/tmp/cookies
fail() { echo "✗ $*"; tail -20 /tmp/anicamp.log; exit 1; }
for i in $(seq 1 30); do curl -sf $B/api/v1/health >/dev/null && break; sleep 1; done
curl -sf $B/api/v1/health | grep -q '"ok":true' || fail "health"
echo "✓ 服务端已启动"
curl -sf $B/ | grep -q 'id="root"' || fail "前端没托管"
echo "✓ 前端构建产物由服务端托管"
curl -sf $B/api/v1/auth/me | grep -q '"setupRequired":true' || fail "首次启动应要求设置"
curl -sf -c $J -H 'Content-Type: application/json' \
  -d '{"username":"smoke","password":"smoke123","archiveRoot":"/data/archive"}' $B/api/v1/auth/setup | grep -q '"username":"smoke"' || fail "首次设置"
for step in proxy downloader; do
  curl -sf -b $J -H 'Content-Type: application/json' -d "{\"step\":\"$step\",\"skipped\":true}" $B/api/v1/setup/next >/dev/null || fail "首次设置：跳过 $step"
done
curl -sf -b $J $B/api/v1/auth/me | grep -q '"setupStep":""' || fail "首次设置没走完"
echo "✓ 首次设置完成"
D=$(curl -sf -b $J $B/api/v1/diagnostics)
for tool in ffmpeg ffprobe fpcalc; do echo "$D" | grep -q "\"$tool\":true" || fail "镜像里缺 $tool"; done
echo "✓ 镜像里 ffmpeg / ffprobe / fpcalc 都可用"
for i in $(seq 1 120); do
  # 同步还没出数据时 grep 找不到会返回 1；不能让 pipefail 把脚本悄悄带走
  N=$(curl -sf -b $J $B/api/v1/home | { grep -o '"bgmSubjectId":[0-9]*' || true; } | wc -l)
  [ "$N" -gt 0 ] && break
  sleep 2
done
[ "${N:-0}" -gt 0 ] || fail "bgm 同步没出数据（网络？）"
echo "✓ bgm 同步完成：放送日历里有 $N 部作品"
