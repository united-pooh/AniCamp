# AniCamp 切片一 · 垂直切片设计（前端优先）

- 日期：2026-12-17
- 状态：**未经用户确认的设计稿**（用户授权「前端设计自由发挥」，切片顺序因超时未确认，按推荐方案推进，可随时改）
- 上游：[功能手册树与设计需求 v0.2](../../功能手册树与设计需求-v0.2.md)

## 1. 意图与为什么

手册树有 7 个域、约 60 个叶子功能，一次做完不现实，且前端视觉/动效是用户明确关注的部分。
切片一的目标不是「做完功能树」，而是**把 §5.1 追番主流程整条点通**，让视觉与动效尽早可评审：

```
首页 → 作品详情 → 点未下载集 → 选字幕组 → 下发 → 任务进度 → 完成入库
     → 变已下载 → 应用内播放 → 进度回写 → 首页「继续观看」
```

之后各切片按域加宽（元数据真源、订阅、角色分流的完整规则、运维）。

## 2. 目标 / 非目标 / 反目标

**目标**

- 主流程端到端可点通，真实落盘、真实索引、真实播放、真实进度。
- 详情页达到 §7 的 Apple TV 风格与 §7.2 的五种卡片状态、§7.3 的字幕组弹层。
- 系列统一入口（§8.1）与进度展示点（§8.2 的 1–4）全部有界面。
- 前端设计语言、动效、无障碍、响应式成体系，不是拼凑页面。

**非目标（本切片不做）**

- **G1 Docker 部署、compose**（用户 12-17 指示本轮不做）。
- **E1 的 ffmpeg 转码兜底**（同上）；播放只做直放，播放器预留清晰度/转码入口。
- D5 自动追番订阅轮询（留接口与表结构）。
- A5 bgm 账号绑定与双向同步。
- E4 跳过片头片尾、E5 字幕轨的实际解析（播放器预留轨道 UI）。
- G 域运维（Docker 写好但本机无法验证；备份/日志只做最小）。

**反目标（做了就是失败）**

- 用目录扫描推断集数（违反 D10「索引即库」）。
- 下载完成后再搬文件或改名（违反 D8/D9）。
- 为了好看造一个假进度条而不落盘——任务必须真的产生文件并写索引。

## 3. 约束（实测，2026-12-17）

| 事实 | 影响 |
|---|---|
| go 1.26.1 / node v25.9 / npm 11.12 可用 | 正常开发 |
| **docker、ffmpeg 未安装** | 用户 12-17 指示：本轮**不做** Docker 部署与 ffmpeg 转码，只做前后端；E1 只实现直放 |
| **api.bgm.tv 不可达**（DNS 解析正常，连接失败；github / AniList 正常） | bgm provider 按真实契约写但无法联调；元数据用 AniList 抓取的真实当季番组做种子，模型保持 bgm 形状 |
| **无 qBittorrent / aria2 实例** | 适配层写好但无法联调；切片一用假下载器（真实落盘）驱动主流程 |
| proxy.golang.org 不可达 | `GOPROXY=https://goproxy.cn,direct` |
| 用户未授权 commit/push | 只写文件，不提交 |

## 4. 方案取舍

| 方案 | 取舍 | 结论 |
|---|---|---|
| **前端优先垂直切片** | 最快看到完整界面与动效；后端只做主流程所需深度 | **采用** |
| 按手册 A→G 全栈 | 每步都真，但很久没有可看的完整界面 | 备选（用户可改） |
| 后端优先 | 数据层扎实，设计反馈最晚 | 备选 |

技术选择（我的决定，非用户确认）：

- **DB**：SQLite（`modernc.org/sqlite`，纯 Go 无 cgo），单文件，备份即迁移（对齐 G3）。
- **前端**：React 19 + TypeScript + Vite + react-router；动效用 `framer-motion`；数据请求用 `@tanstack/react-query`；样式用原生 CSS + token 变量（不引入组件库，避免与 §7.4 的视觉规范打架）。
- **形态**：Go 单二进制同时提供 `/api/v1` 与前端静态资源；开发期 Vite 代理。

## 5. 数据模型（SQLite）

```
users(id, username, password_hash, is_admin, created_at)
sessions(token, user_id, expires_at, created_at)
settings(key, value_json)

series(id, name, created_at)
works(id, series_id, sort_order, bgm_subject_id, anilist_id,
      title_cn, title_orig, title_romaji, cover_url, banner_url, accent_color,
      year, season, weekday, air_time, episodes_count, summary, tags_json,
      rating, popularity, subgroup_pref, created_at, updated_at)
work_relations(work_id, related_work_id, relation_type)   -- sequel / prequel

episodes(id, work_id, type, sort, title, summary, duration_sec, air_date)
          -- type: 0 本篇 / 1 特别篇 / 2 OP / 3 ED / 4 PV（沿用 bgm 语义）

releases(id, episode_id, subgroup, lang, resolution, codec, source,
         size_bytes, magnet, torrent_url, published_at, is_default)
files(id, work_id, episode_id, release_id, role, rel_path, logical_name,
      size_bytes, hash, task_id, added_at)
          -- role: main / sp / extra / ignored
tasks(id, work_id, episode_id, release_id, downloader, external_id,
      save_path, status, progress, speed_bps, error, files_json,
      created_at, updated_at)
progress(user_id, work_id, episode_id, file_id, position_sec, duration_sec,
         finished, updated_at)
subscriptions(id, work_id, subgroup_pref, exclude_json, enabled, created_at)  -- 预留
```

`manifest.json`（每作品目录一份）是 `files` 表的镜像，随写随更新（C3）；两者不一致时以 DB 为准并可重建。

## 6. 归档与角色分流

- 路径：`<归档根>/<系列名>/<作品名>/`，创建任务时算死（savepath + 分类标签）。
- 逻辑名：`《作品名》 - S01E01`；SP → `S01SP01`；OP/ED → `OP01`/`ED01`。**只写索引，不改文件名**。
- 角色分流（C4）输入是种子文件清单（假下载器提供清单；真实源由 D3-4 预解析 .torrent）：
  1. 目录/文件名命中 `CD|Scans|扫图|特典图` 或扩展名为音频/图片/文本 → `ignored`（不入库不展示，文件留原地）。
  2. 命中 `NCOP|NCED|OP|ED|PV|CM|Preview|Menu` → `extra`。
  3. 命中 `SP|OVA|OAD|特別編|特别篇|Recap` → `sp`。
  4. 其余视频文件 → `main`，按集号正则提取集数（`SxxExx` / `EP\d+` / `第N话` / 尾随 `- 01`）。
- 合集种子（vcb-s 形态）在 §10 验收里用一份清单 fixture 覆盖。

## 7. API 面（/api/v1）

```
POST /auth/setup            首次创建管理员 + 归档根
POST /auth/login  /auth/logout  GET /auth/me
GET  /settings  PUT /settings
GET  /home                  hero + 继续观看 + rails（一次取齐）
GET  /works?season=&tag=&q= 列表
GET  /works/{id}            档案 + 章节 + releases + 文件 + 进度
GET  /series/{id}           时间线 + 系列级进度
POST /works/{id}/follow
GET  /tasks  POST /tasks  POST /tasks/{id}/pause|resume|retry  DELETE /tasks/{id}
GET  /files/{id}            播放页上下文（文件 / 作品 / 章节 / 同集多版本 / 下一集 / 进度）
GET  /files/{id}/stream     Range 直放（本轮唯一播放通道；转码留待后续）
POST /progress  GET /continue
```

## 8. 前端设计语言（我的决定）

**概念：夜晚营地。** 深色底是夜色，强调色是篝火的暖橙——只用在主操作与进度上，与 §7.4「强调色只用在主操作与进度」一致。

| token | 值 |
|---|---|
| `--bg` | `#0D0E12` |
| `--surface` | `#12141A` |
| `--surface-2` | `#1A1D25` |
| `--text` | `#F4F1EC` |
| `--text-dim` | `#9DA4B4` |
| `--accent` | `#FF7A45`（篝火橙） |
| `--accent-2` | `#FFB547`（进度渐变尾） |
| 圆角 | 卡片 12px / 弹层 16px / 胶囊 999px |
| 阴影 | `0 18px 40px -18px rgba(0,0,0,.7)` |

- 字体：系统 CJK 栈（PingFang SC / Noto Sans SC），时间码用等宽。
- 卡片无描边，hover/focus 放大 1.06、200ms `cubic-bezier(.2,.8,.2,1)`。
- 页面进入 Hero 淡入 400ms；切季 rail 横向淡出淡入；弹层 spring 上滑。
- `prefers-reduced-motion`：位移降为瞬时，仅保留淡入。
- 焦点环可见；rail 内方向键移动；Esc 关闭弹层；下载状态 `aria-live` 播报。
- 响应式：≥1280 Hero 60vh / rail 6–7 张；768–1279 rail 4–5 张；<768 Hero 40vh + 2 列网格 + 底部栏。
- 海报：优先真实封面（AniList CDN）；加载失败或缺失时用**程序化海报**（按作品 id 派生渐变 + 标题排版），保证无网也成片。

## 9. 验证方式

- 后端：`go vet ./...`、`go test ./...`；用 curl 走通 setup → 下发 → 完成 → 流播放 → 进度。
- 前端：`npm run build`、`npm run lint`；Playwright 截图首页/详情/系列/播放/任务/媒体库/设置，桌面与手机两种视口。
- 行为：见 §10。

## 10. 切片一验收点

1. 首页加载，hero 为当日放送；点入详情。
2. 点未下载集 → 字幕组弹层，上次偏好置顶高亮 → 确认 → Toast「已下发」→ 卡片进入下载中 → 完成后变已下载。
3. 已下载集点击可播放；退出重进从上次位置续播；首页出现「继续观看」。
4. 详情页主按钮显示「继续 S01E05 · 剩 mm:ss」；卡片五种状态视觉可辨。
5. 系列页显示前传/正片/续集时间线与系列级进度，可跳任一作品。
6. vcb-s 形态清单 fixture：正片进 01..N、SP 进特别篇、NCOP/NCED 进附加、CDs/Scans 被忽略、文件未改名。
7. 任务中心可见进度/速度，可暂停/恢复/删除。

## 11. 留给后续切片

- bgm 真源联调（需用户网络/token）、A5 绑定、D5 订阅轮询、E4/E5 字幕与跳过、D3 其它站点、Transmission、G 域备份与诊断、compose 实机验证。
