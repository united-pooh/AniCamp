# agents

## 项目

- 名称：AniCamp
- 定位：自用番剧媒体中枢（当季热播 → 作品详情 → 选集下发给 qBittorrent / Alist → 归档入库 → 应用内播放 → 上次看到）
- 阶段：需求对齐（v0.1 讨论稿），尚未实现

## 技术栈（已定）

- 后端：Go
- 前端：React + TypeScript
- 形态：自托管 Web，Docker 单机部署，桌面为主、手机自适应

## 外部数据源与依赖

- 元数据：bgm.tv（v0 私有 API + `/calendar`，`type` 0 本篇 / 1 特别篇 / 2 OP / 3 ED / 4 PV）；AniList GraphQL 补放送时间表；TMDB 兜底
- 下载源：多源适配，蜜柑计划为首源（页面解析 + RSS 兜底），参考 ani-rss 的多源/排除思路
- 下载器：统一下载器适配层；首期 qBittorrent WebUI + Alist 离线下载；预留 Transmission / aria2

## 本地工具链

- go 1.26.0
- node v26.7.0 / npm 11.19.0
- docker 28.3.2
- ffmpeg 9.0.1
- python 3.12.12
