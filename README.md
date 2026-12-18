# AniCamp

自用的番剧媒体中枢：当季/当日热播 → Apple TV 风格作品详情 → 选集选字幕组 → 下发到 qBittorrent 或 aria2 → 下载完成归档入库 → 应用内播放 → 记住上次看到哪。

## 现状

- 阶段：切片一（前端优先垂直切片）已跑通，主流程端到端可点通；其余功能树待后续切片。
- 技术栈：Go 后端 + React/TypeScript 前端，自托管 Web。
- 本轮不做：ffmpeg 转码、Docker 部署（用户 12-17 指示）。

## 快速开始

```bash
# 服务端（默认监听 :8080，数据在 ./data）
cd server && go run ./cmd/anicamp

# 前端构建产物由服务端托管；开发期可单独跑 Vite（5173，/api 代理到 8099）
cd web && npm install && npm run build
```

首次打开会引导创建管理员并设置归档根目录；随后自动预置几集演示下载（假下载器真实落盘），
用于展示卡片状态，可在设置页一键清理。

环境变量：`ANICAMP_DATA`、`ANICAMP_LISTEN`、`ANICAMP_WEB`、`ANICAMP_SESSION_HOURS`。
国内网络请用 `GOPROXY=https://goproxy.cn,direct`。

## 文档

- [功能手册树与设计需求 v0.3](docs/功能手册树与设计需求-v0.3.md)：功能树、关键流程、归档规范、详情页与系列页设计需求、决策关闭记录。

## 核心原则

- **索引即库**：manifest + 数据库是真相来源，不依赖目录扫描。
- **文件不改名**：下载器直接落盘到归档目录、保留原始文件名；标准 `SxxExx` 名只写入索引。
- **归档前置**：归档路径在创建下载任务时就决定。
- **角色分流**：合集种子里的正片 / SP / OP-ED / NCOP（含 NCED）按资源角色归类，不污染正片集；CDs / Scans 不处理。

## 目录结构

```text
AniCamp/
├─ docs/      设计与功能文档
├─ memory/    项目状态：agents / plan / progress / verify / gotchas
├─ server/    Go 服务端：存储、元数据、归档索引、下载器适配、HTTP API
├─ web/       React + TypeScript 前端
└─ data/      运行数据（已 gitignore）：SQLite + 归档目录
```
