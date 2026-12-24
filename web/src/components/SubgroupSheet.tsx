import { useEffect, useMemo, useState } from 'react'
import type { Episode, Release, Work } from '../api/types'
import { episodeTitle, formatAir, formatBytes, langLabel, statusLabel } from '../lib/format'
import { Sheet } from './Sheet'

type Props = {
  open: boolean
  work: Work
  episode: Episode | null
  onClose: () => void
  onConfirm: (release: Release) => Promise<void> | void
  busy?: boolean
  /** 正在后台从蜜柑拉发布 */
  refreshing?: boolean
}

/**
 * 字幕组选择弹层（§7.3）：按语言分组，作品级偏好置顶高亮并带「上次使用」。
 */
export function SubgroupSheet({ open, work, episode, onClose, onConfirm, busy, refreshing }: Props) {
  const releases = episode?.releases ?? []
  const pref = work.subgroupPref

  const ordered = useMemo(() => {
    const list = [...releases]
    list.sort((a, b) => {
      const ap = a.subgroup === pref ? 0 : 1
      const bp = b.subgroup === pref ? 0 : 1
      if (ap !== bp) return ap - bp
      if (a.publishedAt !== b.publishedAt) return a.publishedAt < b.publishedAt ? 1 : -1
      return a.subgroup.localeCompare(b.subgroup)
    })
    return list
  }, [releases, pref])

  const [selected, setSelected] = useState<number | null>(null)

  useEffect(() => {
    if (!open) return
    const first = ordered[0]
    setSelected(first ? first.id : null)
  }, [open, ordered])

  const groups = useMemo(() => {
    const map = new Map<string, Release[]>()
    for (const r of ordered) {
      const key = langLabel(r.lang)
      map.set(key, [...(map.get(key) ?? []), r])
    }
    return [...map.entries()]
  }, [ordered])

  const chosen = ordered.find((r) => r.id === selected) ?? null

  return (
    <Sheet
      open={open}
      onClose={onClose}
      title={episode ? `选择字幕组 · ${episodeTitle(episode)}` : '选择字幕组'}
      subtitle={`${work.titleCn} · 下发后归档到「${work.seriesName ? `${work.seriesName} / ` : ''}${work.titleCn}」`}
      footer={
        <>
          <button type="button" className="btn btn--subtle" onClick={onClose}>
            取消
          </button>
          <button
            type="button"
            className="btn btn--primary"
            disabled={!chosen || busy}
            onClick={() => chosen && onConfirm(chosen)}
          >
            {busy ? '下发中…' : '确认下发'}
          </button>
        </>
      }
    >
      {ordered.length === 0 ? (
        <div className="empty">
          <p className="empty__title">{refreshing ? '正在从蜜柑拉取字幕组…' : '这一集还没有字幕组发布'}</p>
          <p>
            {refreshing
              ? '蜜柑比较慢，通常要十几秒，拉到后这里会自动刷新。'
              : '在看的番会按设置的间隔自动检测；也可以到作品页「下载源」里立即拉取，或检查是否已对应蜜柑番剧。'}
          </p>
        </div>
      ) : (
        <div className="relgroups">
          {groups.map(([lang, items]) => (
            <div key={lang}>
              <div className="relgroup__title">
                <span>{lang}</span>
                <span className="dim">{items.length} 个版本</span>
              </div>
              <div className="relgroup__list" role="radiogroup" aria-label={`${lang}版本`}>
                {items.map((r) => {
                  const isPref = r.subgroup === pref
                  const active = r.id === selected
                  return (
                    <button
                      key={r.id}
                      type="button"
                      role="radio"
                      aria-checked={active}
                      className={`rel ${active ? 'rel--selected' : ''} ${isPref ? 'rel--pref' : ''}`}
                      onClick={() => setSelected(r.id)}
                    >
                      <span className="rel__radio" aria-hidden />
                      <span>
                        <span className="rel__name">
                          {r.subgroup}
                          {isPref && <span className="chip chip--pref">上次使用</span>}
                          {r.downloaded && <span className="chip chip--ok">已下载</span>}
                          {(r.taskStatus === 'downloading' || r.taskStatus === 'waiting') && (
                            <span className="chip">{statusLabel(r.taskStatus)}</span>
                          )}
                        </span>
                        <span className="rel__meta">
                          {[r.resolution, r.codec, r.source].filter(Boolean).join(' · ') || '规格未标注'}
                        </span>
                        {r.title && <span className="rel__raw clamp-2">{r.title}</span>}
                      </span>
                      <span className="rel__right">
                        <span className="mono">{formatBytes(r.sizeBytes)}</span>
                        <span>{formatAir(r.publishedAt, '')}</span>
                      </span>
                    </button>
                  )
                })}
              </div>
            </div>
          ))}
        </div>
      )}
    </Sheet>
  )
}
