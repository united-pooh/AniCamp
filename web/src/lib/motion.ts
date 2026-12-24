import type { Transition } from 'framer-motion'

/**
 * JS 侧动效参数的唯一来源（CSS 侧在 tokens.css）。手感要调只改这里。
 * 弹簧用「看起来多久到位」描述：visualDuration 是秒，bounce 0 为不回弹。
 */
export const SPRING = {
  menu: { type: 'spring', visualDuration: 0.22, bounce: 0.12 },
  sheet: { type: 'spring', visualDuration: 0.3, bounce: 0.12 },
  select: { type: 'spring', visualDuration: 0.26, bounce: 0.14 },
  collapse: { type: 'spring', visualDuration: 0.3, bounce: 0 },
  zoom: { type: 'spring', visualDuration: 0.4, bounce: 0.06 },
} as const satisfies Record<string, Transition>

/** 收起比展开快：不需要看清，只要知道它回到哪去了。 */
export const EXIT = {
  menu: { duration: 0.12, ease: 'easeOut' },
  sheet: { duration: 0.18, ease: 'easeOut' },
} as const satisfies Record<string, Transition>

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
} as const
