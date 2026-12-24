import { useMemo } from 'react'
import type { Release } from '../api/types'
import { formatAir, formatBytes, packRange, statusLabel } from '../lib/format'

type Props = {
  packs: Release[]
  pref: string
  selected: number | null
  onSelect: (id: number) => void
}

/** 「批量下载 · 合集」：整季合集按字幕组分组，上次用过的字幕组排前面。 */
export function PackList({ packs, pref, selected, onSelect }: Props) {
  const groups = useMemo(() => {
    const map = new Map<string, Release[]>()
    const ordered = [...packs].sort((a, b) => (a.publishedAt < b.publishedAt ? 1 : -1))
    for (const p of ordered) map.set(p.subgroup, [...(map.get(p.subgroup) ?? []), p])
    return [...map.entries()].sort(([a], [b]) => (a === pref ? -1 : b === pref ? 1 : 0))
  }, [packs, pref])

  if (packs.length === 0) {
    return (
      <div className="empty">
        <p className="empty__title">蜜柑上还没有这部番的合集</p>
        <p>合集一般在完结或出 BD 后才有；可以先在「逐集」里按字幕组下载。</p>
      </div>
    )
  }

  return (
    <div className="relgroups">
      {groups.map(([subgroup, items]) => (
        <div key={subgroup}>
          <div className="relgroup__title relgroup__title--name">
            <span>
              {subgroup}
              {subgroup === pref && <span className="chip chip--pref">上次使用</span>}
            </span>
            <span className="dim">{items.length} 个合集</span>
          </div>
          <div className="relgroup__list" role="radiogroup" aria-label={`${subgroup}的合集`}>
            {items.map((p) => {
              const active = p.id === selected
              return (
                <button
                  key={p.id}
                  type="button"
                  role="radio"
                  aria-checked={active}
                  className={`rel ${active ? 'rel--selected' : ''}`}
                  onClick={() => onSelect(p.id)}
                >
                  <span className="rel__radio" aria-hidden />
                  <span>
                    <span className="rel__name">
                      {packRange(p)}
                      {p.downloaded && <span className="chip chip--ok">已下载</span>}
                      {(p.taskStatus === 'downloading' || p.taskStatus === 'waiting') && (
                        <span className="chip">{statusLabel(p.taskStatus)}</span>
                      )}
                    </span>
                    <span className="rel__meta">
                      {[p.resolution, p.codec, p.source].filter(Boolean).join(' · ') || '规格未标注'}
                    </span>
                    {p.title && <span className="rel__raw clamp-2">{p.title}</span>}
                  </span>
                  <span className="rel__right">
                    <span className="mono">{formatBytes(p.sizeBytes)}</span>
                    <span>{formatAir(p.publishedAt, '')}</span>
                  </span>
                </button>
              )
            })}
          </div>
        </div>
      ))}
    </div>
  )
}
