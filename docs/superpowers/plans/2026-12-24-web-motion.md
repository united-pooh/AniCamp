# 界面动画实现计划

> **给执行者：** 按 superpowers:executing-plans 逐项执行，步骤用复选框记录。

**目标：** 菜单、弹窗、页面切换、选中与展开都有顺滑衔接，海报悬停时立体倾斜。

**做法：** 能用成熟库的都用库：Motion（项目已装的 framer-motion 15）负责菜单、弹窗、选中底块、折叠栏，页面过渡用它自带的 `animateView`；海报倾斜和反光用 `react-parallax-tilt`。自己只写「旧页面的哪个元素对应新页面的哪个元素」和滚动恢复。

**技术栈：** React 19.3、react-router-dom 7（`BrowserRouter`）、framer-motion 15.0.3、react-parallax-tilt 1.7、TanStack Query 5、playwright-core。

**设计：** [2026-12-24-web-motion-design.md](../specs/2026-12-24-web-motion-design.md)

## 全局约束

- 用户 12-24：「如果 react 里有成熟的动效组件库的话就直接用，效果就按照你说的做」。
- 过渡开始前的等待不超过 150ms；动画期间能继续点。
- 「减弱动态效果」：页面直接切换，菜单弹窗只淡入淡出，折叠直接展开，无倾斜。
- 倾斜最多 8 度，只在有鼠标的设备上启用。
- CSS 不写裸值，`npm run check:design` 必须通过；JS 的弹簧参数只在 `web/src/lib/motion.ts`。
- 不做列表增减重排动画。
- 提交信息按 `docs/commit-convention.md`，只提交到本地 `feat/web-motion`，不推送。

## 容易出问题的情况（各自的测试归属）

1. 连续快速点两个页面 → 停在最后点的那页，不卡死（任务 4）。
2. 返回时原卡片不在屏幕里 → 淡入淡出，不从屏幕外飞进来（任务 4）。
3. 同一部番在首页出现两次（待看 + 日历）→ 缩回当初点的那张（任务 4）。
4. 接口慢于 150ms → 照常切换到骨架屏，不冻住（任务 4）。
5. 菜单收起途中在别处再点右键 → 旧菜单原地收起，新菜单从新位置展开（任务 2）。

## 测试方式

`web/scripts/motion.mjs [baseUrl]`：playwright-core + 本机 Chrome。注入脚本包住 `document.startViewTransition`，在 `ready` 时记下所有过渡图层的名字与起止尺寸；其余用 DOM 断言。每个任务先加断言、跑出失败，再实现。

---

### 任务 1：动效基座与按下反馈

**文件：** 新建 `web/src/lib/motion.ts`、`web/scripts/motion.mjs`；改 `web/src/App.tsx`（`MotionConfig reducedMotion="user"`）、`tokens.css`（`--scale-press: 0.97`）、`components.css`、`shell.css`、`pages.css`。

**产出：** `SPRING.menu | sheet | select | zoom`、`FADE.exit | page`、`TILT`。

- [x] 断言：按住 `.btn` 时 `transform` 约为 `scale(0.97)`；先失败
- [x] 实现并通过；提交

### 任务 2：菜单和弹窗

**文件：** 改 `PortalMenu.tsx`、`Sheet.tsx`、`CollectionMenu.tsx`、`EpisodeCard.tsx`、`WorkPage.tsx`、`EpisodePage.tsx`、`Toast.tsx`；新建 `web/src/lib/pressPoint.ts`。

**产出：** `pressPoint(): { x: number; y: number }`（最近一次按下的位置；键盘触发时取当前焦点元素中心）。

- [x] 断言：右键菜单的 `transform-origin` 落在指针处；关闭后 60ms 仍在 DOM、400ms 后移除；「获取元数据」弹窗同样；收起途中再次右键，新菜单出现在新位置；先失败
- [x] 菜单、弹窗改用 `AnimatePresence`；`Sheet` 内层用 `propagate`；`WithCollectionMenu` 去掉写死的 180×300 估算，交给 `PortalMenu` 按真实尺寸收边
- [x] 通过；提交

### 任务 3：选中底块与折叠

**文件：** 新建 `web/src/components/Pills.tsx`、`web/src/components/Collapse.tsx`；改 `AppShell.tsx`、`SettingsLayout.tsx`、六处胶囊、`WorkPage.tsx` / `EpisodePage.tsx` / `TasksPage.tsx` 的折叠处。

**产出：**
- `Pills<K extends string | number>({ items: { key: K; label: ReactNode; count?: number }[]; value: K; onChange(key: K): void; label?: string; tabs?: boolean; className?: string })`
- `Collapse({ open: boolean; children: ReactNode })`

- [x] 断言：点另一个胶囊后 60ms，底块位于新旧位置之间，500ms 后与新胶囊重合；侧栏在页面滚动过的情况下切换，底块竖向始终在侧栏内；折叠栏展开 80ms 时高度在 0 与最终值之间；先失败
- [x] 用 `layoutId`（侧栏改 `position: fixed` 并加 `layoutScroll`；`layoutRoot` 实测无效）与高度动画实现；设置分类内容按路径淡入
- [x] 通过；提交

### 任务 4：页面过渡与返回

**文件：** 新建 `web/src/components/PageStage.tsx`（决定过渡类型、调用 `animateView`）、`web/src/lib/pageMemory.ts`（按历史条目记住滚动与页面状态）；改 `App.tsx`、`Poster.tsx`（`eager`）、`Rail.tsx`、各卡片与详情页的标记、`shell.css`。

**产出：**
- 标记：卡片 `data-zoom="work-12"`，详情页落点 `data-zoom-hero="work-12"`；前缀 `work- | series- | ep-`
- `usePageState<T>(name: string, initial: T)`，用法同 `useState`，返回同一历史条目时还原
- `pageSettled(): Promise<void>`，过渡结束后兑现；`usePageRestored(): boolean`，这一页是不是后退 / 前进回来的
- `lib/pageQueries.ts`：首屏查询与 `preloadPage`；`lib/zoom.ts`：配对规则

配对规则：前进时由按下的卡片飞到同名落点；后退时由落点缩回同名卡片，优先当初点的那张；前进到上级页（播放页、剧集页的返回按钮）也缩回，仅限 `ep-`。两端都必须在视口内，否则只淡入淡出。

- [x] 断言：首页点海报，图层里有一对海报飞行；作品页从顶部开始；后退后竖向、横排位置和星期还原，海报缩回原卡片；同番两张时缩回点的那张；卡片不在视口时没有飞行；连点两次停在最后一页；接口延迟 1 秒时 300ms 内已切换；「减弱动态效果」下 `startViewTransition` 调用 0 次；剧集卡 → 播放页 → 返回；先失败
- [x] 实现并通过；提交

### 任务 5：海报倾斜

**文件：** 装 `react-parallax-tilt`；新建 `web/src/components/CardMedia.tsx`（`{ zoom: string; children }`）；改 `WorkCard.tsx`、`HomePage.tsx`、`SeriesListPage.tsx`、`SeriesPage.tsx`、`components.css`。

- [x] 断言：鼠标移到海报角上，旋转角大于 0 且不超过 8 度，反光可见；移开后归零；触屏与「减弱动态效果」下没有倾斜；媒体库 190 多张卡片时进入页面的长任务不明显增加；先失败
- [x] 实现并通过；提交

### 任务 6：收尾

- [x] 更新 `docs/design-system.md` §4、`.claude/skills/anicamp-design/SKILL.md`、`memory/`
- [x] `npm run build`、`motion.mjs`、`shots.mjs`、`e2e.mjs`；逐帧截图看过；提交
