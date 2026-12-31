---
name: anicamp-design
description: AniCamp 前端设计规范——在 web/ 下新增或修改任何界面（页面、组件、样式）时使用。统一圆角、透明度、动效、配色与组件用法，保证多个 agent 写出来的界面是同一个产品。
---

# AniCamp 设计规范

完整契约见 `docs/design-system.md`；取值唯一来源是 `web/src/styles/tokens.css`。
**改样式前先跑一遍 `npm run check:design`（在 `web/` 下），它会拦下绕过 token 的裸值。**

## 概念：夜里的营地，亮着的灯

底色是夜里的松林，**亮着的灯就是现在能看的那一集**。

## 五条硬规则

1. **灯色只有一个意思**：`--lamp`（黄）只表示「现在就能看」：播放按钮、亮着的格子、看到哪了。主按钮、选中态、焦点环、普通进度条用纸色 `--accent`，其余用 `--text-dim` 或 `--tint-*`。
2. **透明度走 token**：白色叠加用 `--tint-subtle|--tint|--tint-hover|--tint-active|--tint-strong`；浮在图片上的层用 `--glass|--glass-strong`；弹层遮罩用 `--scrim`。**不许写裸 `rgba()`**。
3. **尺寸走 token**：间距只有 `--space-1|2|3|4|6|8|12`（4/8/12/16/24/32/48），由容器用 `gap` 给；字号和行高成对用 `--text-*` + `--lead-*`，字重只有 400 和 600；控件高 `--control-sm|control|control-lg`（32/40/48），一排里只用同一档；圆角 `--radius-sm|md|lg|xl|pill`（4/8/12/16/全圆）。**不许写死 px，也不许在 TSX 里用 `style` 写间距**。
4. **动效走 token**：CSS 位移 `--dur` + `--ease`，图片缩放 `--dur-image`，悬停放大 `--scale-hover`，按下 `--scale-press`；弹簧等 JS 参数只来自 `web/src/lib/motion.ts`。换页动画由 `<PageStage>` 统一管，**页面里不要再写入场动画**（配对与还原的写法见 `docs/design-system.md` §4）。`prefers-reduced-motion` 下位移降为瞬时。
5. **层级走 token**：应用级用 `--z-*`（rail/sidebar/tent/menu/tabbar/sheet/toast/player/select）；0–3 留给组件内部叠放。

## 常用取值

- 底色：`--bg` → `--surface` → `--surface-2` → `--surface-3` 逐级提亮
- 文字：`--text` / `--text-dim` / `--text-faint`；压在图片上用 `--on-image` / `--on-image-dim`
- 阴影：`--shadow-card`（常态）/ `--shadow-card-hover` / `--shadow-pop`（弹层）/ `--shadow-lamp`（亮着的灯）
- 尺寸：控件以外的固定尺寸写 `calc(Npx * var(--ui))`；海报、剧照用 `--poster-w` / `--hero-cover` / `--row-cover` / `--ep-still`；一行一条的列表用 `auto-fit` 分栏（最窄 `--row-w`）；简介限宽 `--measure`；表单页加 `.page--form`
- 模糊：`--blur-sm`（徽标）/ `--blur-md`（侧栏、弹层）/ `--blur-lg`（卡片铺底）/ `--blur-hero`

## 组件怎么选

- 一屏只有一个主操作 → `.btn.btn--primary`；图片上的次操作 → `.btn--ghost`；列表内 → `.btn--subtle`
- 任何封面/剧照位 → `<Poster>`；只有竖版封面却要 16:9 → 用 `wideArt()` 拿 `{src, backdrop}` 传进去，**不要硬裁**
- 横向内容条 → `<Rail>`（自带翻页与方向键）
- 一部番看到哪 → `<Lights>`（传 `work.lights`）；作品页的大灯串 → `<EpisodeMap>`；一部番一行 → `.rows` + `.row`
- 能播就放 `.btn--play` 或 `.playbtn`（里面写集数）；放哪集只看 `lights.playFile`，前端不要自己算
- 剧集 → `<EpisodeCard>`，状态由灯串字母推导，不要手写状态色
- 全局搜索 → `<Finder>`（⌘K / `/`），页面里不要再放一个全局搜索框
- 番名大字 → `.display`；集数、时刻、日期 → `.num`；页面背景的封面色 → `useAmbient()` + `ambientStyle()`
- 作品卡的海报位 → `<CardMedia zoom="work-12">`（倾斜、换页飞行自带）
- 一排互斥选项 → `<Pills>`；自己写的导航用 `<ThumbTrail jelly />` + `data-thumb`（只有果冻，不拉丝）；展开收起 → `<Collapse>`
- 菜单 → `<PortalMenu>`（粘黏的展开和收起自带，不要另写入场动画）
- 图标 → `<Icon>`，尺寸只有 16（跟着文字）/ 20（默认）/ 24（导航、播放器），描边恒为 1.5px；不拿文字字符（« ‹ ✕）当图标；只有图标的按钮加 `data-tip` 说明含义，播放器里用 `<PlayerButton>`
- 从一列里选一个 → `<Select>`（不用原生 `<select>`；播放器里传 `container={playerRef}`）
- 弹层 → `<Sheet>`（Esc、焦点、锁滚动都自带）
- 一次性反馈 → `useToast().push(msg, kind)`；页面上已经显示的结果（设置页保存条的「所有改动已保存」）不再弹一遍

## 文案

用平时说的话：叫「下载」，不叫「任务」「下发」。
默认不写说明文字：页面标题下不放介绍，分组标题旁不放解释，不讲原理、不教操作。
只留填错的原因、删除前的警告、当前状态，和不说就会配错的限制（一行以内，写在控件旁边）。

## 禁止

- 灯色用在不能播放的东西上；第三种强调色；卡片描边；同一件事说两遍；裸 rgba / hex / ms 时长 / blur 数值 / 应用级 z-index；写死的间距、字号、行高、圆角
- 把竖版封面硬裁成 16:9
- 为了好看造假进度或假状态

## 提交前自检

```bash
cd web
npm run check:design   # 裸值守卫
npm run build          # tsc + vite
node scripts/shots.mjs # 桌面 + 手机截图，看一眼没坏
node scripts/motion.mjs # 动画、打断、返回还原（约 15 秒）
```

再问自己：焦点环还在吗？Esc 能关弹层吗？文字压在图上看得清吗？手机上溢出了吗？4K（3840×2160）上右边空着吗？reduced-motion 降级了吗？
