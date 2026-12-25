import { useEffect, useLayoutEffect, useRef } from 'react'
import { useReducedMotion } from 'framer-motion'
import { createDrip } from '../lib/goo'
import { eachFrame } from '../lib/frames'
import { GOO } from '../lib/motion'

type Props = {
  /** 菜单本身，已经放在最终位置上 */
  panel: React.RefObject<HTMLElement | null>
  /** 从哪个按钮里挤出来 */
  anchor?: React.RefObject<HTMLElement | null>
  /** 没有按钮时，从视口里的这一点摊开 */
  at?: { x: number; y: number }
  open: boolean
  /** 收起走完了，可以移除菜单 */
  onClosed: () => void
  /** 和菜单放在同一个左上角 */
  style?: React.CSSProperties
}

type Motion = { step: (dt: number) => boolean; open: () => void; close: () => void }

/**
 * 菜单的粘黏动效：从按钮里挤出、拉丝、扯断，或从指针处的一滴摊开；收起时原路返回。
 * 自己只画中间那截丝，菜单的形变直接写在 panel 上，停下后全部清掉。
 */
export function Drip({ panel, anchor, at, open, onClosed, style }: Props) {
  const svg = useRef<SVGSVGElement>(null)
  const motion = useRef<Motion | null>(null)
  const stop = useRef<(() => void) | null>(null)
  const closed = useRef(onClosed)
  const reduce = useReducedMotion()
  closed.current = onClosed

  useLayoutEffect(() => {
    stop.current?.()
    if (reduce || (!open && !motion.current)) {
      // 直接收起也要等一帧：外层的 AnimatePresence 这时还没登记完，当场通知会被忽略
      if (!open) stop.current = eachFrame(() => (closed.current(), false))
      return
    }
    if (open) motion.current?.open()
    else motion.current?.close()

    // 第一帧才量位置：下拉框的位置在挂载后才算出来，但赶在这一帧之前
    stop.current = eachFrame((dt) => {
      motion.current ??= prepare(panel.current!, svg.current!, anchor?.current, at)
      const more = motion.current.step(dt)
      if (!more && !open) {
        // 下拉框收起后只是藏着，下次打开时位置可能变了，重新量
        motion.current = null
        for (const path of svg.current!.children) path.setAttribute('d', '')
        closed.current()
      }
      return more
    })
  }, [open, reduce])

  useEffect(() => () => stop.current?.(), [])

  return (
    <svg ref={svg} className="drip__thread" style={style} aria-hidden>
      <path />
      <path className="drip__edge" />
    </svg>
  )
}

function prepare(panel: HTMLElement, svg: SVGSVGElement, anchor?: HTMLElement | null, at?: { x: number; y: number }): Motion {
  const [fill, edge] = svg.children
  const settle = () => {
    panel.removeAttribute('data-dripping')
    panel.style.transform = panel.style.borderRadius = ''
    panel.style.removeProperty('--ink')
  }
  settle()

  const rest = panel.getBoundingClientRect()
  const [w, h] = [rest.width, rest.height]
  const from = anchor?.getBoundingClientRect()
  const run = createDrip(
    {
      panel: { w, h, r: parseFloat(getComputedStyle(panel).borderTopLeftRadius) || 0 },
      anchor: from && { x: from.x - rest.x, y: from.y - rest.y, w: from.width, h: from.height, r: Math.min(from.width, from.height) / 2 },
      point: at && { x: at.x - rest.x, y: at.y - rest.y },
    },
    GOO.drip,
  )
  const origin = at ? { x: at.x - rest.x, y: at.y - rest.y } : { x: 0, y: 0 }
  panel.style.transformOrigin = `${origin.x}px ${origin.y}px`

  return {
    open: run.open,
    close: run.close,
    step(dt) {
      const { box, thread, ink, done } = run.step(dt)
      fill.setAttribute('d', thread)
      // 只描两侧：把路径里连接两侧的那一笔断开
      edge.setAttribute('d', thread.replace('L', 'M').replace('Z', ''))
      if (done && box.h === h) {
        settle()
        return false
      }
      const sx = Math.max(box.w / w, 0.001)
      const sy = Math.max(box.h / h, 0.001)
      panel.setAttribute('data-dripping', '')
      panel.style.transform = `translate(${box.x - origin.x * (1 - sx)}px, ${box.y - origin.y * (1 - sy)}px) scale(${sx}, ${sy})`
      // 圆角跟着缩放会变形，按比例还原
      panel.style.borderRadius = `${box.r / sx}px / ${box.r / sy}px`
      panel.style.setProperty('--ink', String(ink))
      return !done
    },
  }
}
