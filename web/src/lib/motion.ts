import type { Transition } from 'framer-motion'
import type { DripMotion, MergeMotion, ThumbMotion } from './goo'

/**
 * JS 侧动效参数的唯一来源（CSS 侧在 tokens.css）。手感要调只改这里。
 * 弹簧用「看起来多久到位」描述：visualDuration 是秒，bounce 0 为不回弹。
 */
export const SPRING = {
  menu: { type: 'spring', visualDuration: 0.22, bounce: 0.12 },
  sheet: { type: 'spring', visualDuration: 0.3, bounce: 0.12 },
  collapse: { type: 'spring', visualDuration: 0.3, bounce: 0 },
  zoom: { type: 'spring', visualDuration: 0.4, bounce: 0.06 },
} as const satisfies Record<string, Transition>

/** 收起比展开快：不需要看清，只要知道它回到哪去了。 */
export const EXIT = {
  menu: { duration: 0.12, ease: 'easeOut' },
  sheet: { duration: 0.18, ease: 'easeOut' },
} as const satisfies Record<string, Transition>

/**
 * 粘黏动效（计算在 goo.ts）：k 是拉力，c 是阻力，c 越接近 2√k 越不回弹。
 * 全程约 0.3 秒；改数值后跑 npm test，拖过 0.45 秒会报错。
 */
export const GOO = {
  thumb: {
    stuck: { k: 220, c: 26 },
    head: { k: 640, c: 46 },
    held: { k: 60, c: 16 },
    freed: { k: 1300, c: 68 },
    snap: 2.3,
    squash: { k: 900, c: 34, kick: 220 },
    jelly: { k: 1200, c: 28, kick: 260, rate: 0.009, most: 8 },
    lift: { k: 900, c: 60 },
  },
  drip: {
    wide: { k: 560, c: 40 },
    tall: { k: 460, c: 37 },
    gap: { k: 520, c: 34 },
    hang: 18,
    snap: 13,
    back: { k: 2600, c: 102 },
    drop: 16,
    hold: 0.05,
  },
  merge: { cell: { k: 700, c: 48 }, link: { k: 420, c: 38 } },
} as const satisfies { thumb: ThumbMotion; drip: DripMotion; merge: MergeMotion }

/** 页面之间的淡入淡出 */
export const PAGE_FADE = { duration: 0.2, ease: 'linear' } as const satisfies Transition
export const PAGE_RISE = { duration: 0.28, ease: [0.2, 0.8, 0.2, 1] } as const satisfies Transition

/** 切换前最多等数据多久（毫秒），超过就先切过去显示骨架 */
export const PAGE_WAIT = 150

/** 海报跟随鼠标倾斜 */
export const TILT = {
  maxAngle: 8,
  perspective: 900,
  scale: 1.05,
  glare: 0.22,
  speed: 500,
  ease: 'cubic-bezier(0.03, 0.98, 0.52, 0.99)',
} as const
