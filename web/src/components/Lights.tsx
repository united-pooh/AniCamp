import type { Lights as LightsData } from '../api/types'
import { describeCells } from '../lib/lights'

/**
 * 灯串：一集一格，亮着的就是现在能看的。
 * partial 是看到一半的那集看了多少（0–1）。
 */
export function Lights({ lights, partial = 0.5, className = '' }: { lights: LightsData; partial?: number; className?: string }) {
  if (!lights.total) return null
  const { from, cells, total } = lights
  return (
    <span className={`lights ${className}`} role="img" aria-label={describeCells(cells, total)} title={describeCells(cells, total)}>
      {from > 0 && <span className="lights__more" />}
      {[...cells].map((c, i) => (
        <i key={i} className={`cell cell--${c}`} style={c === 'p' ? ({ '--at': partial } as React.CSSProperties) : undefined} />
      ))}
      {from + cells.length < total && <span className="lights__more" />}
    </span>
  )
}
