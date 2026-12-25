# 人物库与首页搜索 · 实现计划

**Goal:** 演职员存本地，能从任意一个名字走到 TA 参与过的全部动画。

**Architecture:** 新包 `server/internal/people` 管自己的 `people.db`：导入、增量、查询都在里面，API 层只负责和媒体库对上号。前端多一个首页搜索、一个人物页，横排和头像卡复用现有组件。

**Tech Stack:** Go 1.26 + modernc SQLite + 标准库 `archive/zip`；React 19 + TanStack Query。不加依赖。

**Spec:** [2026-12-25-people-search-design.md](../specs/2026-12-25-people-search-design.md)

**执行方式:** 用户 12-25 说「开始实现」，在当前会话里逐项做；不自动提交。

## Global Constraints

- 不下载官方数据包；测试用手写样本 + 本地假服务。
- 所有外网请求走 `netx.Hub`（代理）；会改数据的接口用 `s.op` 注册并 `note`。
- 界面取值只来自 `tokens.css`，动效参数只来自 `lib/motion.ts`；默认不写说明文字。
- 验证用独立数据目录，不碰 `data/`。

## Review Focus

- 下载中途断线：从断点继续，结果和一次下完相同。
- 导入失败或取消：旧数据照常能查，`people.next.db` 不残留。
- 导入时有人在查：不报错、不等待。
- 从接口更新后，原来标成中配的声优不能变成原版。
- 一个人在同一部番里既配音又做制作，或配两个角色：两边都要列出来。

## Task 1：人物库 `people/db.go`、`people/names.go`

**Produces:**
- `Open(path) (*DB, error)`、`Close`
- `Jobs []Job{Code int; Name string}`（作品页顺序）、`JobCode(name) int`、`RoleName(code)`、`RoleCode(name)`、`KindName(kind) string`（原版为空）
- `parseInfobox(raw) (nameCN string, aliases []string)`
- `(*DB) SaveSubjectCredits(SubjectCredits, at)`、`SavePerson(PersonCredits, at)`：整组替换，保留已知配音类型
- `(*DB) Credits(subjectID) (*Credits, error)`、`Person(id) (*Person, error)`、`Search(query, limit) ([]PersonRow, error)`

**Tests:** 名字解析；译制类型保留与推断；同一人多角色；按中文名、日文名、罗马字搜；按收藏数排序；公司也搜得到。

## Task 2：导入 `people/remotezip.go`、`people/dump.go`

**Consumes:** Task 1 的表。**Produces:** `openRemoteZip(ctx, hub, url, size)`（`io.ReaderAt`，断线续传）、`importDump(ctx, zr, dst, old, progress) (Counts, error)`；`netx.Hub.DoLong`（没有总时限）。

**Tests:** 假服务每发一段就断开，结果与一次下完一致；不支持 Range 时报错；非动画、NSFW、非主要职位不收；失败和取消后旧库不变；图片带到新库。

## Task 3：服务 `people/service.go`

**Produces:** `New(path, bgm, hub)`、`State()`、`StartImport()`、`CancelImport()`、`Credits(ctx, bgmID, airing)`、`Person(ctx, id) (*Person, refreshing bool, error)`、`PersonImage(ctx, id) (string, error)`、`FillLibrary(ctx, works)`、`OnImported`（由 `main.go` 的 `keepLibraryFilled` 定时调用）；`bgm.Client` 加 `Person`、`PersonCharacters`、`PersonSubjects`、`Character`。

**Tests:** 第二次读不再访问 bgm；7 天内不重取、过期先给旧的再后台更新；没导入时不自动预取；失败的作品当天不重试。

## Task 4：接口 `api/handlers_people.go`

`GET /people?q=`、`GET /people/{id}`、`GET /people/{id}/image`、`GET|POST|DELETE /people/import`、`GET /subjects/{id}`、`POST /subjects/{id}/import`；`GET /works/{id}/credits` 改用服务；`media.PrefetchCards`。

**Tests:** 库里的作品排前面并带 `workId`；作品页只剩原版声优；库外简介不写媒体库；写接口都有操作日志；海报预取只下没缓存的、图床不通就停。

## Task 5：前端

`components/PersonCard.tsx`、`SeriesCard.tsx`、`LoadMore.tsx`、`SubjectSheet.tsx`、`SearchResults.tsx`、`pages/PersonPage.tsx`、`pages/settings/PeopleCard.tsx`；改 `HomePage`、`AppShell`、`App`、`Credits`、`pageQueries`、`zoom`。`SeriesListPage` 删除。

**Verify:** `npm run build`、`npm test`、浏览器流程（搜索、人物、库外弹层、返回还原、手机宽度）、`motion.mjs`。

## Task 6：文档

功能手册 B1 / B6 / F 区、设计系统组件表、README、`memory/`。
