# gotchas

## 铁律（别再踩）

- 不要用目录扫描推断集数：vcb-s 合集种子含正片/SP/CD/Scans/NCOP，必须以资源角色分流 + 索引为准。
- 归档路径必须在创建下载任务时就确定，而不是下载完成后再搬。
- 文件不改名：下载器直接落盘保留原始文件名，标准 `SxxExx` 名只写入 manifest。
- 项目早期把下载器说成 Alist——已纠正为 aria2（JSON-RPC）。

## 环境（2026-12-17 实测）

- **api.bgm.tv 从这台机器连不上**（DNS 正常、TCP 失败；github / AniList 正常）→ 切片一的元数据用 AniList 抓的真实当季番组做种子，
  章节表与字幕组候选按规则合成；bgm 客户端只做了契约实现，未联调。
- **proxy.golang.org 不可达** → 用 `GOPROXY=https://goproxy.cn,direct`。
- 本机没有 docker / ffmpeg；用户 12-17 指示本轮不做转码与部署。
- 本机没有 qBittorrent / aria2 → 用假下载器（真实落盘）驱动主流程。
- Playwright MCP 的浏览器实例被占用时，改用 `web/scripts/shots.mjs`（playwright-core + 本机 Chrome）。

## 实现里容易忽略的点

- 作品页必须轮询：任务完成后卡片不会自己从「下载中」变「已下载」，`refetchInterval` 在有活动任务时才开。
- 没有横幅的作品，16:9 位要用封面模糊铺底（`wideArt`），否则竖版封面裁出来只剩一条黑边。
- NCOP/NCED 这类没写编号的附加内容，入库时按 1 号算，否则会出现 `OP00`。
- 字幕文件（.ass/.srt）当前被归为「忽略」，不入库；E5 外挂字幕落地时需要加 `sub` 角色。
- 进度表按 (用户, 作品, 集) 一行存，`file_id` 记录最后观看的版本——比 §8.2 的四元组简化了一档。
- 今日放送只算 `status=RELEASING` 的作品，否则已完结的老番会因星期对得上而混进来。
