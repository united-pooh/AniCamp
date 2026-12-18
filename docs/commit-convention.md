# 提交规范：约定式提交 + gitmoji

本仓库的所有提交遵守 **Conventional Commits（约定式提交）**，并在 type 前面加 **gitmoji**。
标题与正文一律用中文写。

## 格式

```text
<emoji> <type>(<scope>): <中文标题>

<正文：做了什么、为什么（中文，可省）>

<脚注：BREAKING CHANGE / Co-Authored-By 等>
```

- `emoji` 与 `type` 一一对应（见下表），emoji 放在最前面。
- `scope` 可选，小写 ASCII（字母、数字、连字符），写受影响的区域。
- `:` 后一个空格，然后中文标题。
- 提交信息是**中文**：标题必须含中文字符，正文也用中文（代码符号、专有名词可保留原文）。

## type ↔ gitmoji

| emoji | type | 用在 |
|---|---|---|
| ✨ | `feat` | 新功能 |
| 🐛 | `fix` | 修 bug |
| 📝 | `docs` | 只改文档（含需求稿、README） |
| 💄 | `style` | 只改界面样式 / 排版，不动逻辑 |
| ♻️ | `refactor` | 重构，行为不变 |
| ⚡ | `perf` | 性能 |
| ✅ | `test` | 只加/改测试 |
| 📦 | `build` | 构建、打包、部署（Dockerfile / compose / 依赖） |
| 👷 | `ci` | CI 配置 |
| 🔧 | `chore` | 杂务（gitignore、钩子、工具链配置） |
| ⏪ | `revert` | 回滚 |

一个提交只做一件事：同时是功能又要改一堆文档时，拆成 `feat` + `docs`。

## scope

仓库里常用的 scope：

| scope | 范围 |
|---|---|
| `server` | Go 服务端（`server/`） |
| `web` | React 前端（`web/`） |
| `deploy` | Docker / compose（`Dockerfile`、`compose.yaml`） |
| `docs` | 需求稿与文档（`docs/`、`README.md`） |
| `memory` | `memory/` 项目状态 |
| `ui` | 界面与设计系统（`web/src/styles`、组件外观） |
| `commit` | 提交规范与钩子本身 |

## 标题

- 祈使/陈述语气，说清「这次提交做了什么」，不写「更新了一些东西」这种空话。
- 末尾不加句号。
- 首行（含 emoji、type、scope）不超过 72 个字符。
- 必须含中文字符（`check-commit.mjs` 会拦）。

## 正文与脚注

- 正文解释**为什么**和**影响面**，可用 `-` 列表；一行别太长。
- 破坏兼容或需要人工处理的改动，写 `BREAKING CHANGE: <说明>`（或标题里 `type(scope)!:`）。
- 需要记录协作者时用 `Co-Authored-By: <名字> <邮箱>` 脚注。

## 示例

```text
✨ feat(server): 代理、蜜柑下载源与更新检测

- 全局代理管所有数据源，下载器直连
- 蜜柑页面 / RSS / 搜索解析，作品级自定义 RSS
- 更新轮询「在看」作品，偏好字幕组发布后自动下载
```

```text
🐛 fix(web): 播放页视频加 crossOrigin 导致海报被拦

去掉 crossOrigin 属性；进度条与跳过区间共用同一套时间轴。
```

```text
📝 docs(memory): 记录 v0.3 实现进度与踩坑
```

```text
📦 build(deploy): Dockerfile + compose.yaml 单机部署
```

```text
🔧 chore(commit): 约定式提交 + gitmoji 规范与 commit-msg 守卫
```

## 机械守卫

`git commit` 时自动校验首行（以及中文标题、长度、emoji 与 type 的对应）。

```bash
# 首次克隆后启用钩子（仓库本地配置）
git config core.hooksPath .githooks

# 手工校验某条提交信息
node scripts/check-commit.mjs --message "✨ feat(web): 我的追番页"
node scripts/check-commit.mjs .git/COMMIT_EDITMSG
```

免检的情况：`Merge ...`、`Revert "..."`、`fixup!` / `squash!`（rebase 自动改写用）。
`git commit --no-verify` 可临时跳过，但不要在正常提交里用。
