# AniCamp 设计系统

> 面向人和其他 agent 的**界面契约**。写/改 `web/` 下任何界面之前先读这份；
> 取值的唯一来源是 [`web/src/styles/tokens.css`](../web/src/styles/tokens.css)，
> 守卫脚本是 `npm run check:design`（`web/scripts/check-design.mjs`）。

## 1. 概念：夜里的营地，亮着的灯

底色是夜里的松林，**亮着的灯就是现在能看的那一集**。打开任何一页，先看到哪里亮着，点下去就能看。

四条不可协商：

1. **灯色只有一个意思**：`--lamp`（黄）只表示「现在就能看」——播放按钮、亮着的格子、看到哪了。别的主操作、选中态、焦点环、普通进度条一律用纸色 `--accent`。一个页面里黄色的东西点下去都能播，不能播的不许用黄色。
2. **一集一格，全站同一串**：剧集状态只用灯串表达（见 §3），不另造徽标、圆点、百分比去说同一件事。
3. **透明度只有一档**：`--tint-subtle / --tint / --tint-hover / --tint-active / --tint-strong`（白色叠加）与 `--glass / --glass-strong / --scrim`（深色玻璃/遮罩）。组件 CSS 里不允许出现裸 `rgba()`。
4. **动效只有一套**：CSS 里位移类用 `--dur` + `--ease`，图片缩放用 `--dur-image`；弹簧、页面过渡、倾斜的参数只在 `web/src/lib/motion.ts`；`prefers-reduced-motion` 下位移降为瞬时。

每部番自己的颜色从封面取（`lib/ambient.ts`：`useAmbient()` + `ambientStyle()`，写进 `--ambient`），只铺在首页舞台、作品页、系列页、剧集页的背景上，不用在按钮和文字上。

字体三种：番名大字用得意黑（`.display`），集数、时刻、日期用 Barlow Condensed（`.num`），其余用系统字体。两个字体都随前端一起打包，不连外网。

## 2. Token 速查

| 类别 | token | 用途 |
|---|---|---|
| 底色 | `--bg` `--surface` `--surface-2` `--surface-3` | 页面底 → 卡片 → 悬浮层，逐级提亮 |
| 文字 | `--text` `--text-dim` `--text-faint` | 主 / 次 / 弱 |
| 图上文字 | `--on-image` `--on-image-dim` `--text-soft` | 压在图片上的文字 |
| 灯 | `--lamp` `--lamp-hover` `--lamp-ink` `--lamp-soft` `--lamp-glow` | 只表示现在就能看 |
| 主操作 | `--accent` `--accent-ink` `--accent-soft` | 纸色：主按钮、选中态、焦点环、普通进度 |
| 灯串 | `--cell-seen` `--cell-line` `--cell-dim` | 看过 / 能下载 / 其它 |
| 封面色 | `--ambient` | 页面背景，由 `lib/ambient.ts` 写入 |
| 语义 | `--ok` `--warn` `--danger` 及 `-soft / -solid / -text / -ink` | 状态 |
| 白色叠加 | `--tint-subtle` `--tint` `--tint-hover` `--tint-active` `--tint-strong` | hover / active / 描边 / 进度槽 |
| 玻璃遮罩 | `--glass` `--glass-strong` `--scrim` `--ink` | 浮在图片上的层、弹层遮罩、播放器渐变 |
| 模糊 | `--blur-sm` `--blur-md` `--blur-lg` `--blur-hero` | 徽标 / 侧栏 / 卡片铺底 / hero 铺底 |
| 圆角 | `--radius-2xs` `--radius-xs` `--radius-sm` `--radius-md` `--radius-card` `--radius-lg` `--radius-sheet` `--radius-pill` | 3 / 6 / 8 / 10 / 12 / 14 / 18 / 999 |
| 阴影 | `--shadow-card` `--shadow-card-hover` `--shadow-pop` `--shadow-glow` `--shadow-text` | 卡片 / 悬停 / 弹层 / 强调发光 / 图上文字 |
| 整体放大 | `--ui` | 默认 1，4K 屏 1.25；字号、间距、按钮、图标都乘它 |
| 间距 | `--space-1…10` | 4 / 8 / 12 / 16 / 20 / 24 / 32 / 40（已乘 `--ui`） |
| 字号 | `--text-xs…2xl` | 11.5 → 28（已乘 `--ui`） |
| 动效 | `--dur-fast` `--dur` `--dur-slow` `--dur-image` `--ease` `--scale-hover` | 140 / 200 / 420 / 600ms |
| 层级 | `--z-rail` `--z-sidebar` `--z-tent` `--z-menu` `--z-tabbar` `--z-assistant` `--z-sheet` `--z-toast` `--z-player` `--z-select` | 应用级层；**0–3 留给组件内部叠放** |
| 布局 | `--sidebar-w` `--gutter` `--tent` `--rail-gap` | 外壳与栅格 |
| 随屏宽长大 | `--poster-w` `--hero-cover` `--row-cover` `--ep-w` `--ep-still` | 海报、作品页封面、列表小海报、剧集行和剧照；1440 及以下是原尺寸 |
| 一栏多宽 | `--row-w` `--form-w` `--measure` | 一行番最窄多少才分栏 / 设置页 / 一段文字 |

渐变里的色标是唯一例外：hero / 播放器 / 卡片上的遮罩渐变允许自定义色标，但必须从透明过渡到 `--bg` 或 `--ink`。

## 3. 组件契约

| 组件 | 什么时候用 | 变体 |
|---|---|---|
| `Button`（`.btn`） | 一屏只有一个主操作 | `--play`（灯色，只给播放）/ `--primary`（纸色主操作）/ `--ghost`（图片上的次操作）/ `--subtle`（列表内）/ `--danger` / `--active`；尺寸 `--sm` `--lg` |
| `Poster` | 任何封面/剧照位 | `ratio="poster" \| "wide"`；只有竖版封面时传 `backdrop` 模糊铺底，**不许硬裁成 16:9** |
| `Rail` | 横向内容条 | 卡片宽度走 `--rail-item`；自带左右翻页与方向键 |
| `Lights` | 灯串：一部番看到哪、哪集能看 | 传接口给的 `work.lights`；28 集以内全画，更长的只画看到的位置附近 24 格 |
| `EpisodeMap` | 作品页的大灯串 | 每格带集数，点了和点那一集的剧照一样：能看就播放，没下载就选字幕组，没放送的点不了；超过 200 集用不带数字的小格，点了只滚到那一集 |
| `EpisodeCard` | 剧集行 | 状态从同一套灯串字母推导，不要手写状态色；点剧照播放或下载，右键 / ⋯ 是其余操作 |
| `.row` / `.rows` | 一部番一行：海报、名字、灯串、下一步 | 首页「在追」和系列页共用；灯串左边对齐，一眼能比；屏幕宽就分两三栏，番名最多两行 |
| `.playbtn` | 小播放键，里面写集数 | 灯色；只在真的能播时出现 |
| `Finder` | 全局搜索 | ⌘K / Ctrl+K / `/` 打开；番、系列、人物一起搜，停下来再搜 bgm；方向键选，回车进，⌘/Ctrl + 回车直接播；库里没有的打开 `SubjectSheet` |
| `Logo` | 标志：帐篷，门是播放三角 | favicon 用同一个图形 |
| `CardMedia` | 作品卡的海报位 | 传 `zoom` 参与换页飞行；倾斜与反光自带 |
| `PersonCard` / `FaceCard` | 人物的圆头像卡 | `PersonCard` 点开人物页；公司标志不裁切；没有头像时用名字首字 |
| `SubjectSheet` | 库外作品的简介 | 哪里都用 `useSubject()` 打开，不要自己再放一份；只看不加，点「加入媒体库」才写库 |
| `LoadMore` | 长列表滚到底继续加载 | 放在列表末尾 |
| `Pills` | 一排互斥选项 | `tabs` 用于切换内容，默认是筛选；底块自己会滑 |
| `Collapse` | 展开 / 收起 | 传 `open` |
| `Select` | 从一列里选一个 | 基于 Base UI；传 `options`，没选时用 `placeholder`；播放器里传 `container={playerRef}`，否则全屏时看不到选项。不用原生 `<select>`：箭头位置和选项样式改不了 |
| `SearchBox` | 在页面里搜一个列表 | 自带区分大小写 / 全字匹配 / 正则表达式三个开关；规则在 `lib/textSearch.ts`，命中处用 `<Highlight>` 标出 |
| `Sheet` | 弹层 | 桌面居中、手机底部上滑；Esc 关闭、焦点进面板、锁滚动 |
| `PageBoundary` | 页面渲染出错的兜底 | 已包在外壳和路由外层，页面里不用再写；换页自动恢复 |
| `Toast` | 一次性反馈 | `info` / `success` / `error`，通过 `useToast().push`；页面上已经显示的结果不再弹一遍 |
| `PlayerButton` | 播放器里的图标按钮 | 图标居中；`label` 同时是悬浮说明和 `aria-label` |
| `data-tip` | 只有图标、看不出含义的按钮 | 属性值就是说明文字；`data-tip-side="bottom"`、`data-tip-align="start \| end"` 避免贴边溢出 |
| `Assistant` | 聊天助手 | ⌘J / Ctrl+J 或右下角的帐篷打开；右侧滑出（宽 `--assistant-w`），1280 以上页面让出位置，再窄就盖在上面，手机占满屏；不加遮罩，页面照常能用；Esc 关闭，焦点回到帐篷。新页面要在这里有建议，改 `lib/ask.ts` |
| `AssistantTent` | 右下角的帐篷，助手的入口 | 面板开着时收起。电脑上站在右侧页边里（`--gutter` 按 `--tent` 算出来），滚到哪里都不压内容；手机上往下滑收起、往上滑回来，批量操作时也收起。右下角再加固定的东西，要给它让位 |
| `AssistantFace` | 助手的样子：帐篷里探出的一双眼睛 | 只给助手用；回答时传 `busy`。眼睛是纸色，不用灯色 |
| `SubgroupSheet` | 选字幕组 | 偏好置顶 + 「上次使用」chip |

灯串的状态字母由服务端给（`server/internal/store/lights.go`），前端同一套（`web/src/lib/lights.ts`），两边要一起改：

| 字母 | 意思 | 样子 |
|---|---|---|
| `s` | 看过 | 暗绿，灯熄了 |
| `p` | 看到一半 | 看过的部分暗绿，剩下的灯色 |
| `r` | 下好了没看 | 灯色，亮着 |
| `d` | 下载中 | 灰白，一明一暗 |
| `a` | 有字幕，能下载 | 亮一点的小圆点 |
| `o` | 选的字幕组没发，别的组有 | 暗的小圆点 |
| `w` | 等字幕 | 暗的小圆点 |
| `n` | 放送了，还没查过 | 暗的小圆点 |
| `f` | 还没放送 | 更小的暗点 |

**不画空心框**：一季没下载时，一排空框比番名还抢眼。前四种是一盏灯的大小，其余都缩成线上的小点；作品页的大灯串要写集数，用由亮到暗的底色区分，同样不描边。

「点播放会放哪集」只由服务端定（`playFile`）：先接着看到一半的，再从看过的最后一集往后接，后面没有才回到前面跳过的。首页、媒体库、作品页、搜索用同一个结果，前端不要再算一遍。

徽标（`.badge`）只用这几种：`--ghost`（中性）/ `--accent`（进行中）/ `--danger` / `--check`（已看）/ `--count`（数量）/ `--follow`。

## 4. 动效规范

- **参数来源**：CSS 侧在 `tokens.css`，JS 侧在 `web/src/lib/motion.ts`（`SPRING` / `EXIT` / `PAGE_*` / `TILT` / `GOO`），组件里不写裸的 stiffness、duration。
- **悬停**：作品卡跟随鼠标倾斜并带反光（`<CardMedia>`，触屏与减弱动态效果下是平的）；剧集卡整体 `scale(var(--scale-hover))`，图片再叠一层缓慢缩放（`--dur-image`）。
- **按下**：按钮缩到 `--scale-press`，松开弹回。
- **弹窗**：从触发按钮处放大出现，原路收回，收起比展开快；收起途中不接收点击。
- **菜单、下拉框**：从按钮里挤出来，拉丝、扯断；右键 / 长按菜单从指针处的一滴摊开；收起时原路吸回去。由 `<Drip>` 负责，`<PortalMenu>` 和 `<Select>` 已自带。播放器里的下拉框（传了 `container`）只淡入淡出。
- **选中**：胶囊（`<Pills>`）的底块从旧位置拉丝滑到新位置，远了会扯断。导航（侧栏、手机标签栏、设置分类）不拉丝，用 `<ThumbTrail jelly />`：整块滑过去，只有果冻的拉长和回弹。新写一排选项时：容器 `position: relative` 并放一个 `<ThumbTrail />`，选中项里放带 `data-thumb` 的底块；容器要自成层叠上下文，否则拉丝会被盖住。
- **批量选集**：选中格的底和边框由 `<MergedCells>` 画，相邻的连成一块，格子自己不画底色。
- **粘黏只用在这几处小控件**，海报、弹窗、提示、播放页不加。形状都在 `lib/goo.ts` 里直接算成 SVG 路径，不用模糊滤镜；停下后要清空，画面和没有动效时一样。
- **展开**：一律 `<Collapse>`，高度平滑撑开。
- **换页**：由 `<PageStage>` 统一处理，页面里不要再写入场动画。
  - 海报飞行靠配对：卡片写 `data-zoom="work-12"`，详情页落点写 `data-zoom-hero="work-12"`（前缀 `work-` / `series-` / `ep-` / `person-`），规则在 `lib/zoom.ts`。
  - 首屏数据在 `lib/pageQueries.ts` 登记，切换前最多等 150ms，等不到就先切到骨架。
  - 后退要还原的选项用 `usePageState(名字, 初值)`（`lib/pageMemory.ts`），滚动位置自动还原。
  - 进页面后要自己滚动的，先 `await pageSettled()`，并用 `usePageRestored()` 避开后退的情况。
- 进度条：宽度变化 `--dur-slow`，不要用 JS 逐帧。剧集卡上的进度条浮在封面里、不贴边，否则两端会被圆角切掉。
- 横滑区里的卡悬停会放大，滚动区左右要留出余量（见 `.rail--inpage`），否则两端的卡会被裁掉一截。
- 一切位移动效在 `prefers-reduced-motion` 下必须降级为瞬时或纯淡入（`global.css` 已有全局兜底，组件里用 `useReducedMotion()` 决定初值）。

## 5. 图片与文字

- 文字压在图片上**必须**有遮罩：底部渐变到 `--bg`，左侧再压一层，保证 4.5:1 对比度。
- 图片加载失败不能留白：`Poster` 会退化为程序化海报（作品色渐变 + 标题）。
- 首页的图不逐张请求：服务端把封面缩小后和舞台大图打成一个包（`/api/v1/home/art`），`lib/coverPack.ts` 拆开后按地址交给 `Poster`，第一屏的图和文字同时出现。
  - 首页新增图片位时用 `Poster`，并把图加进服务端的 `artOf()`；不在包里的图会退回逐张请求，页面不缺图，只是慢。
  - `Poster` 的 `eager` 只给大图位（作品页、系列页封面）：小图先垫着，清楚的那张到了再盖上。
- 16:9 位优先用横幅；只有竖版封面时用 `wideArt()` 模糊铺底。

## 6. 文案

成熟的界面不解释自己。**默认不写说明**，写之前先问：删掉它，用户会做错事吗？不会就删。

- **不写**：页面标题下的介绍、分组标题旁的解释（「待看 · 下好了还没看」）、实现原理、操作教学、已经写在占位文字里的内容。
- **要写**：填错的原因、删除前的警告、不可恢复的后果、当前状态（上次检测 3 分钟前）、不说就会配错的限制（一行以内）。
- 说明写在它管的那个控件旁边，不写在页面开头；能改标签就别加说明（「线程数（0 为不限）」）。
- 不出现内部说法：索引、manifest、聚类、下发、任务、需求编号。下载就叫「下载」。

## 7. 布局与响应式

- 外壳：桌面是 80px 窄栏（首页、媒体库、下载、搜索；底部日志、设置、头像），右下角是助手的帐篷，手机是底部标签栏（首页、媒体库、下载、搜索、更多）。
- 首页从上到下：舞台（接着看）→ 提示（有事才出现）→「在追」一部一行（宽屏分栏） →「放送表」七天。
- 宽屏三条规则，新页面照着做：
  1. **放大**：海报、封面、剧照用上面「随屏宽长大」的 token，不写死 px。字号和控件写 `calc(Npx * var(--ui))`；`--ui` 只在宽 ≥ 3000 且高 ≥ 1500 时变成 1.25，带鱼屏不放大。
  2. **分栏**：一行一条的列表用 `repeat(auto-fit, minmax(min(100%, 最窄宽度), 1fr))`，不让一条横跨整个屏幕。作品页下半部、剧集页、下载、待确认都是这样。
  3. **读的和填的不拉宽**：简介用 `--measure`；设置页加 `.page--form`，整块居中。
- 手机上一屏一列，主按钮撑满宽；触屏不显示 `data-tip`。
- 页面内容统一 `padding: 0 var(--gutter)`；rail 用 `Rail` 自带的 gutter，不要重复加。
- 外壳层级固定：侧栏 / 标签栏 / 弹层 / Toast / 播放器，全部走 `--z-*`。

## 8. 无障碍（每次改界面都要过）

- 可见焦点环（`:focus-visible` 已有全局样式，别用 `outline: none` 覆盖）。
- 弹层：Esc 关闭、焦点移入、`aria-modal`；菜单用 `role="menu"` / `menuitem`。
- 状态变化用 `aria-live`（Toast 已内置）；图片 `alt`；图标按钮必须有 `aria-label`，悬浮时要能看到含义（`data-tip`）；图标一律用 `<Icon>`，不要拿 « ‹ ✕ 这类文字字符代替，字体不同就对不齐。
- 键盘可达：rail 支持方向键；播放页支持空格 / ←→ / Esc。

## 9. 禁止事项

- ❌ 组件/页面 CSS 里写裸 `rgba()`、`#hex`、`border-radius: 12px`、`200ms`、`blur(10px)`、`z-index: 60` —— 守卫脚本会拦。
- ❌ 灯色用在不能播放的东西上；第三种强调色（蓝、紫都不行）。
- ❌ 前端自己推算「接着看哪集」。
- ❌ 卡片加描边（用阴影与底色分层）。
- ❌ 把竖版封面硬裁成 16:9。
- ❌ 为了好看造假进度/假状态。

## 10. 改界面的流程

1. 读这份文档 + `tokens.css`。
2. 复用现有组件；确需新组件时，先看能不能用 `Poster` / `Rail` / `Sheet` / `.btn` / `.badge` 拼出来。
3. 需要新取值 → **先加 token，再写样式**（不要在组件里写一次性数值）。
4. `npm run check:design` → `npm run build` → `node scripts/shots.mjs` 看一眼截图（桌面 + 手机）；动到动画、卡片或换页时再跑 `node scripts/motion.mjs`。
5. 自检：焦点环？Esc？文字在图上看得清？手机上不溢出？reduced-motion 下降级了？
