# 任务页批量管理、搜索、筛选、排序 · 实现计划

**Goal:** 任务页能搜、能筛、能排，勾选后一次处理一批；已完成的任务离开默认列表，可以「从列表移除」而视频照常播放。

**Architecture:** 服务端给任务加「已移除」标记和一个批量接口；搜索、筛选、排序是两个不依赖 React 的纯函数文件，任务页只负责拼界面。

**Tech Stack:** Go 1.26 + SQLite；React 19 + TanStack Query；测试用 `go test` 和 Node 自带的 `node --test`，不加依赖。

**Spec:** [2026-12-25-task-bulk-manage-design.md](../specs/2026-12-25-task-bulk-manage-design.md)

**执行方式:** 用户 12-25 说「开始做」，在当前会话里逐项实现；不自动提交。

## Global Constraints

- 界面取值只来自 `tokens.css`；图标一律 `<Icon>`；开关打开时用中性底色；默认不写说明文字。
- 迁移只追加，不改已发布的条目。
- 验证用独立的数据目录和归档目录，不碰 `data/`。

## Review Focus

- 移除过的任务，同一版本失败后再次下发会复用原来那条：必须重新出现在列表里。
- 删除作品会对它的任务调用「删任务不删文件」：必须照旧把种子从下载器里删掉，不能变成只做标记。
- 批量删除途中关掉页面：下载器的删除不能被取消，否则种子残留。
- 正则 `a)(b` 单独看是错的，包一层全字匹配后却能编译：要先单独检查用户写的那一段。
- 正则能匹配空串（如 `x*`）：高亮不能死循环，也不能出现空的高亮块。

## Task 1：从列表移除

**Files:** `store/store.go`（迁移）、`store/models.go`、`store/tasks.go`、`tasks/service.go`、`api/handlers_tasks.go`；测试 `tasks/dismiss_test.go`、`api/tasks_test.go`

**Produces:**
- `tasks.dismissed INTEGER NOT NULL DEFAULT 0`；`store.Task.Dismissed bool`（`json:"-"`）
- `(*Store) ListVisibleTasks(status string) ([]Task, error)`，`(*Store) DismissTask(id int64) error`；`ListTasks` 仍返回全部；`RequeueTask` 把标记清掉
- `(*tasks.Service) Dismiss(ctx, id) error`：没有入库文件 → 等同 `Remove(ctx, id, false)`；有 → 还在等待 / 下载 / 暂停的先从下载器删掉并记成失败，再做标记
- `GET /tasks` 用 `ListVisibleTasks`；`DELETE /tasks/{id}?deleteFiles=false` 用 `Dismiss`；`Remove` 语义不变（删除作品仍用它）

**Tests:** 有文件的任务移除后路径还在、可见列表没有它、下载器没收到删除；没有文件的真的删掉；移除后失败重下会重新出现；清空媒体库能删到已移除的；删除作品仍通知下载器。

## Task 2：批量接口

**Files:** `tasks/bulk.go`、`api/handlers_tasks.go`、`api/server.go`；测试 `api/tasks_test.go`

**Produces:**
- `(*tasks.Service) Bulk(ctx, op string, ids []int64) (BulkResult, error)`，`BulkResult{Done, Skipped, Failed int; Error string}`
- `POST /api/v1/tasks/ops`，请求 `{ids, op}`，`op` 为 `pause|resume|retry|dismiss|delete`；空列表或未知操作 400
- 适用状态：暂停 = 等待 / 下载中，继续 = 已暂停，重试 = 失败，移除和删除 = 任意；对不上或已不存在算跳过
- 请求取消不影响执行（`context.WithoutCancel`）；一次操作一条日志，带任务名和数量

## Task 3：搜索与列表逻辑

**Files:** `web/src/lib/textSearch.ts`、`web/src/lib/taskList.ts`；测试 `web/scripts/textSearch.test.mjs`、`web/scripts/taskList.test.mjs`；`package.json` 加 `test`

**Produces:**
- `SearchOptions = { matchCase; wholeWord; regex }`，`NO_OPTIONS`
- `Search = { patterns: RegExp[]; invalid: boolean }`，`compileSearch(input, options): Search`
- `matchesFields(search, fields): boolean`；`splitHits(text, search): { text; hit }[]`
- `StatusFilter = 'open' | 'active' | 'failed' | 'done'`，`Since = 'any' | 'today' | 'week' | 'month'`，`Sort = 'newest' | 'oldest' | 'progress-desc' | 'progress-asc'`
- `inStatus(task, filter)`、`addedSince(task, since, now)`、`sortTasks(tasks, sort)`、`BULK_FITS: Record<BulkOp, (t) => boolean>`

## Task 4：任务页

**Files:** `web/src/components/SearchBox.tsx`、`Highlight.tsx`、`Icon.tsx`（三个图标）、`web/src/pages/TasksPage.tsx`、`web/src/api/client.ts`、`types.ts`、`styles/pages.css`、`docs/design-system.md`

界面以设计稿第 4 节为准。单个删除也走批量接口，弹层只有一套。

## Task 5：验证

`go vet ./... && go test ./...`；`npm test && npm run build`；独立实例里走：搜索（三个开关）→ 全选 → 暂停 → 继续 → 下完离开默认列表 → 移除 → 播放那个视频 → 连同文件删除；桌面和手机截图存 `.agent/visual/`。
