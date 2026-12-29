# syntax=docker/dockerfile:1
# AniCamp 单机镜像（G1）：前端构建产物 + Go 服务端 + ffmpeg（转码 / 截帧 / 字幕）+ fpcalc（片头片尾指纹检测）+ 思源字体（字幕缺字体时代替）。

FROM node:24-alpine AS web
WORKDIR /src/web
ARG NPM_REGISTRY=""
COPY web/package.json web/package-lock.json ./
RUN if [ -n "$NPM_REGISTRY" ]; then npm config set registry "$NPM_REGISTRY"; fi \
 && npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS server
ARG GOPROXY=https://proxy.golang.org,direct
ENV CGO_ENABLED=0 GOPROXY=${GOPROXY}
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN go build -trimpath -ldflags="-s -w" -o /out/anicamp ./cmd/anicamp

# 用 trixie 而不是 bookworm：Intel 核显驱动 24.1 起才认得 N150
FROM debian:trixie-slim
# 国内构建可传 --build-arg APT_MIRROR=mirrors.ustc.edu.cn（deb.debian.org 不通时）
ARG APT_MIRROR=""
# 核显驱动（硬件转码用）只有 amd64 有；自由版不带 AV1 硬解，所以装 non-free 版
RUN if [ -n "$APT_MIRROR" ]; then \
      sed -i "s|deb.debian.org|$APT_MIRROR|g" /etc/apt/sources.list.d/debian.sources; \
    fi \
 && gpu="" \
 && if [ "$(dpkg --print-architecture)" = amd64 ]; then \
      sed -i "s|^Components: main$|Components: main non-free|" /etc/apt/sources.list.d/debian.sources; \
      gpu=intel-media-va-driver-non-free; \
    fi \
 && apt-get update \
 && apt-get install -y --no-install-recommends ffmpeg libchromaprint-tools fonts-noto-cjk ca-certificates tzdata $gpu \
 && rm -rf /var/lib/apt/lists/*
COPY --from=server /out/anicamp /usr/local/bin/anicamp
COPY --from=web /src/web/dist /app/web
ENV ANICAMP_DATA=/config \
    ANICAMP_LISTEN=:8080 \
    ANICAMP_WEB=/app/web \
    TZ=Asia/Shanghai
VOLUME ["/config"]
EXPOSE 8080
ENTRYPOINT ["anicamp"]
