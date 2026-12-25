import { pageEntry } from './pageMemory'

/**
 * 「卡片 ↔ 详情页」的配对规则。
 *   data-zoom="work-12"       卡片
 *   data-zoom-hero="work-12"  详情页里的落点；留空表示数据还没到，接受任何卡片
 * 前缀：work- 作品、series- 系列、ep- 剧集、person- 人物。
 */
const CARD = '[data-zoom]'
const HERO = '[data-zoom-hero]'
/** 当前这次过渡的落点 */
export const ZOOM_TO = '[data-zoom-to]'

let pressed: HTMLElement | null = null

document.addEventListener(
  'click',
  (e) => {
    const t = e.target as Element
    pressed =
      t.closest<HTMLElement>(CARD) ??
      t.closest('a')?.querySelector<HTMLElement>(CARD) ??
      t.closest('article')?.querySelector<HTMLElement>(CARD) ??
      null
  },
  { capture: true },
)

const all = (selector: string) => [...document.querySelectorAll<HTMLElement>(selector)]
const cards = (key: string) => all(CARD).filter((el) => el.dataset.zoom === key)

/** 至少一半在屏幕里才值得飞，否则会从屏幕外冲进来 */
function onScreen(el: HTMLElement) {
  const r = el.getBoundingClientRect()
  const w = Math.min(r.right, window.innerWidth) - Math.max(r.left, 0)
  const h = Math.min(r.bottom, window.innerHeight) - Math.max(r.top, 0)
  return w > 0 && h > 0 && w * h >= (r.width * r.height) / 2
}

/** 落点可能套着（整块顶部里还有一张海报），取最里面那个 */
const hero = (match: (key: string) => boolean) =>
  all(HERO)
    .filter((el) => match(el.dataset.zoomHero ?? '') && onScreen(el))
    .at(-1)

export type Zoom = { from: HTMLElement; into: () => HTMLElement | undefined }
type Direction = 'push' | 'back' | 'forward'

/** 离开 fromKey 这一页时，从哪个元素起飞；落点要等新页面渲染完再找。 */
export function planZoom(direction: Direction, fromKey: string, toKey: string): Zoom | null {
  const entry = pageEntry(fromKey)

  if (direction !== 'back') {
    const card = direction === 'push' ? pressed : entry.zoom && cards(entry.zoom.key)[entry.zoom.index]
    if (direction === 'push') entry.zoom = null
    if (card?.isConnected && onScreen(card)) {
      const key = card.dataset.zoom!
      entry.zoom = { key, index: cards(key).indexOf(card) }
      return { from: card, into: () => hero((k) => k === key || k === '') }
    }
  }

  const from = hero((k) => k !== '')
  const key = from?.dataset.zoomHero
  // 往前走时只有「剧集」会缩回去：播放页、剧集页的返回按钮是往前跳到作品页的
  if (!from || !key || (direction !== 'back' && !key.startsWith('ep-'))) return null
  return {
    from,
    into: () => {
      const same = cards(key)
      const { zoom } = pageEntry(toKey)
      const origin = zoom?.key === key ? same[zoom.index] : undefined
      return [origin, ...same].find((el) => el && onScreen(el)) ?? hero((k) => k === key)
    },
  }
}
