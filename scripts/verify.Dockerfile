# syntax=docker/dockerfile:1
# 用 BuildKit 在隔离环境里做「需要真实工具 / 真实实例」的验证（G5），不用在开发机上装任何东西：
#   fingerprint  ffmpeg + 真实 fpcalc：指纹检测端到端、探测 / 字幕 / HLS 转码
#   downloaders  真实 qbittorrent-nox 与 aria2 实例：下载器适配器集成测试
#   smoke        对构建好的 AniCamp 镜像做冒烟：启动、前端托管、首次设置、诊断、bgm 同步
#   ingest       用这个镜像跑真实下载 → 入库：qBittorrent 走 BT（本地做种）、aria2 走直链，经 AniCamp 接口全流程
#
# 用法（在仓库根目录；国内网络加上两个 --build-arg）：
#   docker build -f scripts/verify.Dockerfile --target fingerprint --progress=plain \
#     --build-arg GOPROXY=https://goproxy.cn,direct --build-arg APT_MIRROR=mirrors.ustc.edu.cn .
#   …--target downloaders / --target smoke（smoke 需要先 docker build -t anicamp:test .）
ARG IMAGE=anicamp:test

FROM golang:1.26 AS base
ARG APT_MIRROR=""
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY} CGO_ENABLED=0
# golang 镜像自带 ca-certificates，镜像站走 https；网络不稳时让 apt 自己重试
RUN if [ -n "$APT_MIRROR" ]; then sed -i "s|http://deb.debian.org|https://$APT_MIRROR|g" /etc/apt/sources.list.d/debian.sources; fi \
 && printf 'Acquire::Retries "10";\nAcquire::http::Timeout "30";\n' > /etc/apt/apt.conf.d/80-retries
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./

FROM base AS fingerprint
RUN apt-get update && apt-get install -y --no-install-recommends ffmpeg libchromaprint-tools && rm -rf /var/lib/apt/lists/*
RUN fpcalc -version && go test ./internal/media/ -run 'Fingerprint|ProbeSubtitle|Transcode|Remux|Hevc|InitSegment|SwitchQuality|Scale' -count=1 -v

FROM base AS downloaders
RUN apt-get update && apt-get install -y --no-install-recommends qbittorrent-nox aria2 && rm -rf /var/lib/apt/lists/*
COPY scripts/verify-downloaders.sh /verify-downloaders.sh
RUN bash /verify-downloaders.sh

FROM ${IMAGE} AS smoke
ARG APT_MIRROR=""
RUN if [ -n "$APT_MIRROR" ]; then sed -i "s|deb.debian.org|$APT_MIRROR|g" /etc/apt/sources.list.d/debian.sources; fi \
 && printf 'Acquire::Retries "10";\nAcquire::http::Timeout "30";\n' > /etc/apt/apt.conf.d/80-retries \
 && apt-get update && apt-get install -y --no-install-recommends curl && rm -rf /var/lib/apt/lists/*
COPY scripts/verify-smoke.sh /verify-smoke.sh
RUN bash /verify-smoke.sh

FROM ${IMAGE} AS ingest
ARG APT_MIRROR=""
RUN if [ -n "$APT_MIRROR" ]; then sed -i "s|deb.debian.org|$APT_MIRROR|g" /etc/apt/sources.list.d/debian.sources; fi \
 && printf 'Acquire::Retries "10";\nAcquire::http::Timeout "30";\n' > /etc/apt/apt.conf.d/80-retries \
 && apt-get update \
 && apt-get install -y --no-install-recommends curl python3 qbittorrent-nox aria2 mktorrent \
 && rm -rf /var/lib/apt/lists/*
COPY scripts/verify-ingest.sh /verify-ingest.sh
COPY scripts/verify-ingest.py /verify-ingest.py
RUN bash /verify-ingest.sh
