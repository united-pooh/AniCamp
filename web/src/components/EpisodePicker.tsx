import { useRef, useState } from 'react'
import type { Episode } from '../api/types'
import { episodeTitle, formatAir } from '../lib/format'

type Props = {
  episodes: Episode[]
  /** 正在下载的集：标出来，但不能再选 */
  busy: Set<number>
  selected: Set<number>
  onChange: (next: Set<number>) => void
}

type Range = { from: string; to: string }

const cellAt = (el: Element | null) => Number(el?.closest<HTMLElement>('[data-ep-index]')?.dataset.epIndex ?? -1)

/** 选中的正好是连续一段时，返回这一段的首尾集数；跳着选时留空。 */
function rangeOf(free: Episode[], selected: Set<number>): Range {
  const first = free.findIndex((e) => selected.has(e.id))
  if (first < 0) return { from: '', to: '' }
  const span = free.slice(first, first + selected.size)
  if (span.length < selected.size || !span.every((e) => selected.has(e.id))) return { from: '', to: '' }
  return { from: String(span[0].epNo), to: String(span[span.length - 1].epNo) }
}

/** 批量选集：数字方格可点、可按住拖选、可按 Shift 连选，也可以直接填「从第几集到第几集」。 */
export function EpisodePicker({ episodes, busy, selected, onChange }: Props) {
  const free = episodes.filter((e) => !busy.has(e.id))
  const [range, setRange] = useState(() => rangeOf(free, selected))
  const anchor = useRef<number | null>(null)
  const dragged = useRef(false)

  const apply = (next: Set<number>) => {
    onChange(next)
    setRange(rangeOf(free, next))
  }

  const withSpan = (base: Set<number>, a: number, b: number, add: boolean) => {
    const next = new Set(base)
    for (const e of episodes.slice(Math.min(a, b), Math.max(a, b) + 1)) {
      if (busy.has(e.id)) continue
      if (add) next.add(e.id)
      else next.delete(e.id)
    }
    return next
  }

  const typeRange = (part: Partial<Range>) => {
    const next = { ...range, ...part }
    setRange(next)
    if (!next.from && !next.to) return
    const from = next.from ? Number(next.from) : -Infinity
    const to = next.to ? Number(next.to) : Infinity
    onChange(new Set(free.filter((e) => e.epNo >= from && e.epNo <= to).map((e) => e.id)))
  }

  const pick = (index: number, extend: boolean) => {
    if (dragged.current || busy.has(episodes[index].id)) return
    const from = extend && anchor.current !== null ? anchor.current : index
    apply(withSpan(selected, from, index, from !== index || !selected.has(episodes[index].id)))
    anchor.current = index
  }

  const startDrag = (down: React.PointerEvent) => {
    const from = cellAt(down.target as Element)
    if (down.button !== 0 || from < 0) return
    const base = selected
    const add = !base.has(episodes[from].id)
    let last = from
    const move = (e: PointerEvent) => {
      const to = cellAt(document.elementFromPoint(e.clientX, e.clientY))
      if (to < 0 || to === last) return
      last = to
      dragged.current = true
      apply(withSpan(base, from, to, add))
    }
    const stop = (e: PointerEvent) => {
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', stop)
      window.removeEventListener('pointercancel', stop)
      // 手机上变成了上下滚动，不算选集
      if (e.type === 'pointercancel' && dragged.current) apply(base)
      // 松手后紧跟的那次 click 不算点选
      window.setTimeout(() => (dragged.current = false))
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', stop)
    window.addEventListener('pointercancel', stop)
  }

  const rangeInput = (key: keyof Range, label: string) => (
    <input
      className="input epick__num"
      inputMode="decimal"
      aria-label={label}
      value={range[key]}
      onChange={(e) => typeRange({ [key]: e.target.value.replace(/[^\d.]/g, '') })}
    />
  )

  return (
    <>
      <div className="epick__bar">
        <span className="epick__range">
          从第 {rangeInput('from', '从第几集')} 集 到第 {rangeInput('to', '到第几集')} 集
        </span>
        <span className="epick__quick">
          <button type="button" className="btn btn--subtle btn--sm" onClick={() => apply(new Set(free.map((e) => e.id)))}>
            全选
          </button>
          <button type="button" className="btn btn--subtle btn--sm" onClick={() => apply(new Set())}>
            清空
          </button>
        </span>
      </div>

      <div className="epick__grid" role="group" aria-label="选择集数" onPointerDown={startDrag}>
        {episodes.map((e, i) => {
          const downloading = busy.has(e.id)
          const on = selected.has(e.id)
          const note = downloading ? '下载中' : e.progress?.finished ? '看过' : ''
          const info = [
            `第 ${e.epNo} 集`,
            episodeTitle(e),
            formatAir(e.airAt, e.airDate),
            `${e.releases.length} 个可选版本`,
            note,
          ]
          return (
            <button
              key={e.id}
              type="button"
              role="checkbox"
              aria-checked={on}
              aria-disabled={downloading}
              aria-label={info.filter(Boolean).join('，')}
              title={info.filter(Boolean).join(' · ')}
              data-ep-index={i}
              className={`epick__cell ${on ? 'epick__cell--on' : ''} ${downloading ? 'epick__cell--busy' : ''}`}
              onClick={(ev) => pick(i, ev.shiftKey)}
            >
              <span className="mono">{e.epNo}</span>
              {note && <span className="epick__note">{note}</span>}
            </button>
          )
        })}
      </div>
      <p className="field__hint epick__hint">
        按住拖动可以连着选。<span className="epick__mouse">鼠标停在方格上能看到标题和日期。</span>
      </p>
    </>
  )
}
