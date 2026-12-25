import { useEffect, useLayoutEffect, useRef } from 'react'
import { useReducedMotion } from 'framer-motion'
import { linkCells, mergeCells, stepLinks, type Box, type MergeState } from '../lib/goo'
import { eachFrame } from '../lib/frames'
import { GOO } from '../lib/motion'

/**
 * 批量选集里选中格子的底和边框。相邻的选中格连成一块，边框只沿外轮廓。
 * on 按格子的先后顺序给出选没选中。
 */
export function MergedCells({ on }: { on: boolean[] }) {
  const svg = useRef<SVGSVGElement>(null)
  const layout = useRef<{ cells: Box[]; joints: ReturnType<typeof linkCells>; state: MergeState } | null>(null)
  const stop = useRef<(() => void) | null>(null)
  const latest = useRef(on)
  const reduce = useReducedMotion()
  latest.current = on

  const paint = () => {
    const { cells, joints, state } = layout.current!
    const d = mergeCells(cells, joints, state)
    for (const path of svg.current!.children) path.setAttribute('d', d)
  }

  /** 格子挪了位置（首次显示、窗口变宽）：重新量，直接摆到位 */
  const measure = () => {
    stop.current?.()
    stop.current = null
    // 各边收 1px，留给描边：描完正好和没选中的格子一样大
    const cells = [...svg.current!.parentElement!.querySelectorAll<HTMLElement>('.epick__cell')].map((el) => ({
      x: el.offsetLeft + 1,
      y: el.offsetTop + 1,
      w: el.offsetWidth - 2,
      h: el.offsetHeight - 2,
      r: Math.max(0, parseFloat(getComputedStyle(el).borderTopLeftRadius) - 1),
    }))
    const joints = linkCells(cells)
    const state = { cells: cells.map(() => ({ x: 0, v: 0 })), links: joints.links.map(() => ({ x: 0, v: 0 })) }
    layout.current = { cells, joints, state }
    stepLinks(state, joints.links, (i) => latest.current[i], Infinity, GOO.merge)
    paint()
  }

  useLayoutEffect(() => {
    const grid = svg.current!.parentElement!
    // 开始观察时会先回调一次，首次测量也走这里
    const watch = new ResizeObserver(measure)
    watch.observe(grid)
    return () => {
      watch.disconnect()
      stop.current?.()
    }
  }, [])

  useEffect(() => {
    if (!layout.current) return
    if (layout.current.cells.length !== on.length || reduce) return measure()
    stop.current ??= eachFrame((dt) => {
      const { joints, state } = layout.current!
      const still = stepLinks(state, joints.links, (i) => latest.current[i], dt, GOO.merge)
      paint()
      if (still) stop.current = null
      return !still
    })
  }, [on.map(Number).join('')])

  return (
    <svg ref={svg} className="epick__blob" aria-hidden>
      <path className="epick__edge" />
      <path />
    </svg>
  )
}
