# AniCamp

自用的番剧媒体中枢：打开就知道哪集能看 → 选集选字幕组 → 交给 qBittorrent 或 aria2 下载 → 归档入库 → 应用内播放 → 记住上次看到哪。

## 现状

- 阶段：需求稿 v0.3 的功能已全部实现（2026-12-18）：中文命名与 bgm 真实数据、「在追 + 放送表」首页、蜜柑 / 自定义 RSS 下载源、
  更新检测与自动下载、收藏状态与最爱、网络代理、剧集封面、跳过片头片尾、转码播放与字幕音轨、bgm 账号同步、Docker 部署。
- 技术栈：Go 后端 + React/TypeScript 前端，自托管 Web，Docker 单机部署。
- 本机实测记录与待验证项放在本地 `memory/verify.md`（该目录只留本地，不入库）。

## 快速开始

### Docker（推荐）

```bash
# 先改 compose.yaml 里的 /path/to/anime（宿主机番剧目录），下载器也要挂同一路径
docker compose up -d --build
# 打开 http://localhost:8080，首次设置时归档根填 /data/archive
```

镜像自带编译好的 ffmpeg（转码 / 截帧 / 字幕）与 fpcalc（片头片尾指纹检测）。国内构建可把 `GOPROXY` 构建参数改成 `https://goproxy.cn,direct`，`NPM_REGISTRY` 填 `https://registry.npmmirror.com`。

### 本机开发

```bash
# 服务端：数据放仓库根的 data/（已 gitignore），8080 被占用时换端口
cd server && ANICAMP_DATA=../data ANICAMP_LISTEN=:8099 ANICAMP_WEB=../web/dist go run ./cmd/anicamp

# 前端：构建产物由服务端托管；开发期也可以 npm run dev（5173，/api 代理到 8099）
cd web && npm install && npm run build
```

首次打开分三步：创建管理员并设置归档根目录 → 网络代理 → 下载器。后两步都能当场测试，也能跳过，之后在设置里改；中途关掉页面，下次打开接着做。
代理这一步做完就自动从 bgm 同步当季放送表（约一分钟）。
在放送表里右键 / 长按海报，或在作品页点「在看」，这部番就会出现在首页「在追」并开始检测字幕组更新。
每部番旁边有一串小格子，一集一格：黄色的现在就能看，暗绿的看过了，空心的还没下载。看到黄色，点下去就能播。
任何页面按 ⌘K（Windows 上是 Ctrl+K）或 `/` 打开搜索；选中一部番时按 ⌘ / Ctrl + 回车直接播放。
库里没有的番也搜得到：列在「bgm 上的番」里，点开先看简介，再点「加入媒体库」。

下载来自蜜柑。刚开播的番，蜜柑可能还没建番剧页，这时按番名找发布，标题里写的名字对得上才收；蜜柑建好番剧页后自动换过去。
没有 qBittorrent / aria2 时，设置页的下载器选「fake」（演示下载器，会真实落盘一段演示视频）。

需要代理时在设置页「网络与代理」里填：所有数据源（蜜柑、RSS、bgm、TMDB、AniList、AniSkip、bangumi-data、图片）走代理，下载器永远直连。

转码直接调用现成编译好的 `ffmpeg` / `ffprobe`（4.2 及以上，需带 libx264；目标格式选 HEVC 还需 libx265）。
查找顺序：`ANICAMP_FFMPEG_DIR` 指定的目录 → AniCamp 程序所在目录 → 系统 PATH。
画质档位、目标格式、各种来源格式的转换规则、硬件加速、编码速度、缓存上限都在「设置 → FFmpeg」里调。
播放器的「画质」：自动（能直接放原画就放，浏览器放不了才由服务器处理，不测速）、原画，以及 100 / 50 / 25 / 10 Mbps（保持分辨率）和 5 Mbps · 1080p 到 600 kbps · 360p。
每一档的意思是「不超过这个码率」，原片本来就没超时直接放原画。

由服务器处理时，只要浏览器解得了原片的画面、又不用降画质，就只换封装：画面原样发过去由浏览器解码，服务器只转音频，几乎不占 CPU。放不出来时自动改为重新编码。在设置里选了「总是转」的格式照旧重新编码。

进度条可以拖动，松手才跳过去；鼠标悬浮或拖动时显示那一段的预览图。预览图由 ffmpeg 现截，约每 10 秒一张，截过的缓存在数据目录。

字幕：内封和外挂的文字字幕，以及内封的 PGS 图形字幕（蓝光原盘常见），都能在播放器里选，不用为字幕转码。VobSub 和外挂的 `.sup` 还不支持。

硬件转码：Linux 上用 VAAPI 让显卡解码、缩放和编码，镜像自带 Intel 核显驱动（N100 / N150 等）。在 `compose.yaml` 里把 `/dev/dri` 映射进容器就会自动用上，不用改设置。
启动时会真的编几帧来判断能不能用；没有显卡、或某个文件显卡转不了时用 CPU 转。10bit H.264 显卡解不了，由 CPU 解码、显卡编码。Windows / macOS 上只用 CPU。

环境变量：`ANICAMP_DATA`、`ANICAMP_LISTEN`、`ANICAMP_WEB`、`ANICAMP_SESSION_HOURS`、`ANICAMP_FFMPEG_DIR`、`ANICAMP_LOG_LEVEL`（`debug` / `info` / `warn` / `error`，默认 `info`）、`ANICAMP_LOG_COLOR`（设成 `always` 让 `docker logs` 也带颜色）。

日志：终端彩色输出；同时写进数据目录的 `logs/anicamp.log`（单个文件 10MB 滚动，保留 5 个、30 天）；「日志」页可实时查看并导出日志文件。写入前会去掉密码、token 和密钥。
在页面上做的每个改动（收藏状态、下载、设置、播放……）都会记一条 `mod=action`，成功失败都记；日志页点「只看操作」筛出来。AI 通过 MCP 做的改动也在里面，带 `via=<令牌名>`（自带的助手是 `via=助手`）；它的查询记在 `mod=mcp`。

查慢在哪里：启动时设 `ANICAMP_TRACE=<文件>`，每个请求、查询、外网访问、ffmpeg 步骤的起止时间会写进这个文件（只记路由，不记查询参数和密钥；平时不要开）。然后在 `server/` 下：

```bash
go run ./cmd/tracereport trace.jsonl                                # 按操作汇总关键路径：时间花在哪几步
go run ./cmd/tracereport -swimlane lanes.html -flow 首页 trace.jsonl  # 画成泳道图：哪些步骤可以同时跑
```

人物数据：在搜索里可以搜番、系列、声优和制作人员。想查到库外的声优、导演、脚本，先到「设置 → 数据源 → 人物数据」点一次导入（从 bgm 官方数据包取约 400 MB，之后自动增量更新）。没导入时作品页照常显示制作人员与声优，只是每部番第一次打开要现查。

备份：每天自动一份（留最近 7 份），数据库升级前再备一份（留最近 3 份），存在数据目录的 `backups/`；「设置 → 诊断与维护」里可以随时手动备份和下载，手动的不会自动删。一份 zip 里有数据库 `anicamp.db` 和自己上传的图片 `custom/`。备份里有下载器密码和各种密钥，不要外传。
恢复：停掉 AniCamp，删掉数据目录里的 `anicamp.db-wal` 和 `anicamp.db-shm`，把 zip 解开到数据目录覆盖原来的文件，再启动。
人物数据在 `people.db`，不进备份，丢了重新导入即可。
国内网络拉 Go 依赖请用 `GOPROXY=https://goproxy.cn,direct`。

### 让 AI 维护媒体库（MCP）

AniCamp 自带 MCP 服务器，地址是 `http://<主机>:<端口>/mcp`。在「设置 → MCP」新建访问令牌：「只读」只能查，「可修改」还能改标题、简介、蜜柑对应、所属系列，以及补齐元数据、检查丢失的文件、备份数据库。没有删除类的工具。

paw 在 `~/.paw/mcp.toml` 里加一段，令牌放环境变量，不要写进文件：

```toml
[mcp_servers.anicamp]
url = "http://<主机>:<端口>/mcp"
headers = { Authorization = "Bearer ${ANICAMP_MCP_TOKEN}" }
```

别的客户端同理：Streamable HTTP，请求头带 `Authorization: Bearer <令牌>`。AniCamp 没开时，paw 里这个服务器会显示连不上。

#### 自带的助手

点右下角的小帐篷，或按 ⌘J / Ctrl+J，助手就从右边滑出来；只有管理员看得到。收起来以后它照样回答，帐篷旁边会冒出「有新消息」或「待确认」。第一次用会带你去「设置 → AI 模型」填接口类型（OpenAI 兼容 / Anthropic）、地址、模型名和 API Key，模型要支持工具调用。把地址和模型名清空再保存就是停用，存着的 API Key 一起删掉。

- 它知道你开着哪一页：在作品、剧集、系列页上直接说「这部」「这一集」就行。不想带上，点掉输入框里的名字。
- 不知道问什么，就点它列的几件事：首页有「今晚看什么」，看到一半的番有「前情回顾」，简介还是日文的有「翻译成中文」。
- 回答里的番名可以点，直接打开那一页。

- 只改一项会直接生效；一次改多项会先列出「旧 → 新」，点「应用」才写入。
- 对话跟着浏览器：刷新还在，关掉浏览器就清空，12 小时没动静或服务重启也会清空。浏览器开了「恢复上次打开的标签页」时，对话可能会跟着恢复。
- 你说的话和查到的作品资料会发给你填的模型服务；API Key 存在本机数据库里，页面和日志里都看不到。

#### 改动和安全

- 改过的标题和简介单独存，以后从 bgm 同步不会冲掉。
- 每次修改都写进日志（「只看操作」里能看到），并留在「日志 → 修改记录」，可以撤销一项或整次；后来又改过的不会硬撤，会告诉你。
- 密码、token、API key、RSS 地址、种子链接和文件路径都不会出现在工具结果里。
- 令牌走的是 http 明文，只在自己的局域网里用；要放到外网，先在前面加 https。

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
├─ server/    Go 服务端：存储、元数据、归档索引、下载器适配、HTTP API
├─ web/       React + TypeScript 前端
└─ data/      运行数据（已 gitignore）：SQLite + 归档目录
```

## 字体

- [得意黑 Smiley Sans](https://github.com/atelier-anchor/smiley-sans)，SIL Open Font License 1.1，用于番名大字。
- [Barlow Condensed](https://github.com/jpt/barlow)，SIL Open Font License 1.1，用于集数和时刻。
