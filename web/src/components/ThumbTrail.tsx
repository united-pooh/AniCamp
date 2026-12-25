import { useEffect, useLayoutEffect, useRef } from 'react'
import { useReducedMotion } from 'framer-motion'
import { createThumbRun, type Box } from '../lib/goo'
import { eachFrame } from '../lib/frames'
import { GOO } from '../lib/motion'

/**
 * 选中底块的拉丝层，放在一排选项的容器里（容器要能定位）。
 * 选中项里带 data-thumb 的底块换到了别的选项，就从旧位置拉丝滑过去；停下后这一层清空，露出底块自己。
 * 传 jelly 就不拉丝，底块整块滑过去，只有果冻的拉长和回弹。
 */
export function ThumbTrail({ jelly = false }: { jelly?: boolean }) {
  const svg = useRef<SVGSVGElement>(null)
  const current = useRef<HTMLElement | null>(null)
  const run = useRef<ReturnType<typeof createThumbRun> | null>(null)
  const stop = useRef<(() => void) | null>(null)
  const reduce = useReducedMotion()

  const clear = () => {
    stop.current?.()
    stop.current = null
    run.current = null
    svg.current?.firstElementChild?.setAttribute('d', '')
    const row = svg.current?.parentElement
    row?.removeAttribute('data-trailing')
    row?.removeAttribute('data-covered')
  }

  // 每次渲染都看一眼选中的是谁：导航的选中态由路由决定，这里拿不到它的值
  useLayoutEffect(() => {
    const row = svg.current!.parentElement!
    const thumb = row.querySelector<HTMLElement>('[data-thumb]')
    const next = thumb?.parentElement ?? null
    const before = current.current
    current.current = next
    if (next === before) return
    // 没显示出来的那一份导航（电脑上的标签栏、手机上的侧栏）宽度是 0，不用画
    if (!thumb || !next?.offsetWidth || !before?.offsetWidth || reduce) return clear()

    const radius = parseFloat(getComputedStyle(thumb).borderTopLeftRadius) || 0
    const place = (el: HTMLElement): Box => ({
      x: el.offsetLeft,
      y: el.offsetTop,
      w: el.offsetWidth,
      h: el.offsetHeight,
      r: Math.min(radius, el.offsetWidth / 2, el.offsetHeight / 2),
    })
    run.current ??= createThumbRun(place(before), GOO.thumb, jelly)
    run.current.to(place(next))
    row.setAttribute('data-trailing', '')
    row.removeAttribute('data-covered')

    const path = svg.current!.firstElementChild!
    const draw = (dt: number) => {
      const frame = run.current!.step(dt)
      if (frame.done) {
        clear()
        return false
      }
      path.setAttribute('d', frame.d)
      svg.current!.style.setProperty('--lift', `${Math.round(frame.lift * 100)}%`)
      row.toggleAttribute('data-covered', frame.covers)
      return true
    }
    // 这一帧就画上，不然旧底块已经藏起来、新的还没画，会闪一下
    draw(0)
    stop.current ??= eachFrame(draw)
  })

  useEffect(() => clear, [])

  return (
    <svg ref={svg} className="trail" aria-hidden>
      <path />
    </svg>
  )
}
