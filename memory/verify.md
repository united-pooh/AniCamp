# verify

## 怎么跑

```bash
# 服务端（Go 1.26）
cd server
GOPROXY=https://goproxy.cn,direct go run ./cmd/anicamp \
  # 环境变量：ANICAMP_DATA=../data ANICAMP_LISTEN=:8099 ANICAMP_WEB=../web/dist

# 前端
cd web
npm install
npm run build        # tsc --noEmit && vite build，产物 web/dist 由服务端托管
npm run dev          # 开发期 5173，/api 代理到 8099
```

## 2026-12-17 已验证

| 项 | 结果 |
|---|---|
| `go vet ./...` / `go test ./...` | 通过；`internal/archive` 有角色分流与命名测试 |
| `npm run build`（含 `tsc --noEmit`） | 通过 |
| 后端主流程（curl） | setup → 5 个演示任务完成 → 索引 6+4 条 → Range 流 206 → 进度写入 → 继续观看 |
| vcb-s 合集验收（§10-6） | 正片 01/02/12 → main；SP01 → sp；NCOP/NCED → extra；CDs/Scans 不入库；文件未改名；manifest 6 条 |
| 多版本 | 同一集两个字幕组版本并存，manifest 两条 |
| 前端截图 | 桌面 1440×900 与手机 390×844 共 16 张，无前端报错（`node scripts/shots.mjs`） |
| 主流程冒烟 | `node scripts/e2e.mjs`：点未下载集 → 字幕组弹层 → 下发 → Toast → 下载中 → 完成 → 已下载，全程无报错 |

## 没法在本机验证的

- qBittorrent / aria2 适配器（本机无实例）：按官方契约写，首次接入先用设置页「测试连接」。
- bgm.tv 客户端（本机连不上 api.bgm.tv）：端点依据官方 `open-api/v0.yaml` 核对过，运行时未联调。
- ffmpeg 转码、Docker 部署：用户 12-17 指示本轮不做。

## 复验命令

```bash
cd server && GOPROXY=https://goproxy.cn,direct go vet ./... && go test ./...
cd web && npm run build
cd web && node scripts/e2e.mjs http://localhost:8099
node scripts/check-commit.mjs --message "✨ feat(web): 我的追番页"   # 提交规范守卫自测
```

## 提交规范（2026-12-18）

- 约定式提交 + gitmoji 置前，标题与正文中文：见 `docs/commit-convention.md`。
- 守卫：`.githooks/commit-msg` → `scripts/check-commit.mjs`；仓库已设 `core.hooksPath=.githooks`，
  新克隆后要手动再设一次。`git commit --no-verify` 可临时跳过。
