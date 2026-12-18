# progress

## 当前状态（2026-12-17）

切片一「前端优先垂直切片」已跑通：主流程 §5.1 端到端可点通，真实落盘、真实索引、真实播放、真实进度。

- [x] 需求对齐四轮问答
- [x] 功能手册树与设计需求 v0.2 → v0.3（2026-12-17 补 D21 单集元数据 / D22 剧集封面 / D23 跳过片头片尾）
- [x] 建仓库 AniCamp（本地 git init + GitHub 私仓）
- [x] O1–O8 全部关闭（O7 / O8 于 v0.3 关闭）
- [x] 切片一设计稿 `docs/superpowers/specs/2026-12-17-slice1-vertical-design.md`（未经用户确认，按推荐方案推进）
- [x] 第一阶段：骨架（Go 服务端 + React 前端）
- [x] 元数据接入（bgm 客户端按 v0 契约写好但本机连不上；种子数据来自 AniList）
- [x] 下载器适配层（qBittorrent / aria2 写好未联调；假下载器真实落盘）
- [x] 归档 + 索引（manifest + DB，vcb-s 合集角色分流已验证）
- [x] 播放（直放）+ 进度 + 继续观看
- [ ] 第二批：bgm 真源联调、A5 账号绑定、D5 订阅轮询、E4/E5 字幕与跳过、D3 其它站点、Transmission
- [ ] v0.3 新增：bgm 单集标题/简介/播出日期/时长接入详情页（D21）；TMDB 剧照 + 截帧封面（D22，需 TMDB key、bgm→TMDB 映射）；跳过区间三层来源（D23，需 bgm→MAL 映射、chromaprint）；中文命名 + 演示数据换成 bgm/bangumi-data（D24、D5 改）；作品→蜜柑对应与待确认（D25）；收藏五状态 + 最爱（D26）；首页重做为「我的追番」+「放送日历」（§8.3–8.4）；更新轮询（D27）；设置页网络与代理（D28）；蜜柑 + 自定义 RSS 源（D29）
- [ ] ffmpeg 转码、Docker 部署（用户 12-17 指示本轮不做）

## 已落地的功能树条目

A1 首次设置 · A2 会话 · A3 用户表 · A4 设置 · B1 元数据统一层（bgm 客户端 + AniList 种子）· B2 作品档案 ·
B3 系列自动聚类 + 系列页 · B4 章节表 · B5 当季与放送日历 · B6 搜索 · C1 归档路径 · C2 逻辑命名 ·
C3 索引（DB + manifest）· C4 角色分流 · C5 多版本 · C6 忽略项 · C8 删除 · C10 标签筛选 ·
D1 下载器适配层 · D2 任务生命周期 · D4 字幕组选择与作品级偏好 · D6 任务中心 ·
E1 直放 · E2 播放器（版本切换 / 下一集）· E3 进度与上次看到 · F1–F8 界面 · G5 验收

## 待处理（2026-12-17）

- 切片一与设计系统已推送到 `origin/main`（5a45a59、375dddd）。
- 本地未提交的两处修复（路径含空格时本地实跑发现）：
  - `web/scripts/check-design.mjs`：`URL.pathname` 不解码 `%20`，项目路径含空格时 `npm run build` 直接 ENOENT → 改用 `fileURLToPath`。
  - `web/src/App.tsx`：`/setup` 套了 `GuestOnly`，`setupRequired` 时又重定向回 `/setup`，首次设置页空白 → 新增 `SetupOnly` 守卫。
- `chore/gitignore` 分支（4d30b6d）基于旧 main，待 rebase；还需补 `/server/data/`（`cd server` 跑时默认 `ANICAMP_DATA=./data`）和 `!server/internal/assets/sample.mp4`。
- e2e / shots 脚本都假设已完成首次设置，首次设置流程没有自动化覆盖。

## v0.3 实现进度（2026-12-18，未提交）

已实现并验证（go test / tsc / 设计检查 / 浏览器 e2e 通过）：
- 代理（D28）：netx 数据源客户端 + 下载器直连；设置页网络与代理、测试代理
- 元数据（D3/D21/D24）：bgm 放送表 + 条目 + 章节 + 关联，bangumi-data 中文名与外部 ID，AniList 精确放送时刻；旧 AniList 演示数据已清空
- 下载源（D25/D29）：蜜柑页面 / RSS / 搜索解析，作品级自定义 RSS，待确认页；种子预解析
- 收藏（D26）、我的追番 + 放送日历（§8.3/8.4）、更新检测与自动下载（D27）、「新」标记
- 封面（D22，TMDB 未带 key 实测）、跳过（D23，AniSkip + 手动已测；指纹算法单测，本机无 fpcalc）
- 播放：HLS 转码（hls.js）、内封 / 外挂字幕、音轨；bgm 账号同步（A5，未带 token 实测）
- 系列编辑（B3）、bgm 搜索导入（B6）、版本删除 / 改绑（B2/C8）、一致性校验（C7）、备份（G3）、诊断（G4）
- 制作人员与声优（§7.1）；Dockerfile + compose.yaml（G1/G2，docker 守护进程没开，未实际构建）

还没做：
- [ ] B2 作品关联合并（把一部作品的下载 / 进度并到另一部）
- [ ] §8.1 系列页批量下发（逐部选字幕组）
- [ ] D5 订阅规则里的集数区间
- [ ] 跑一遍 web/scripts/shots.mjs 看手机布局（build 与设计检查已过，截图未复跑）
- [x] .gitignore 加 /deploy/（compose 的运行数据目录）；chore/gitignore 分支待 rebase 后合入
- [x] 更新 memory/verify.md 的运行说明；提交规范与 commit-msg 守卫落地（docs/commit-convention.md）
