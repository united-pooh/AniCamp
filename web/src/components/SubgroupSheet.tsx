import { useEffect, useMemo, useState } from 'react'
import type { Episode, Release, Work } from '../api/types'
import { formatBytes, formatDate, langLabel } from '../lib/format'
import { Sheet } from './Sheet'

type Props = {
  open: boolean
  work: Work
  episode: Episode | null
  onClose: () => void
  onConfirm: (release: Release) => Promise<void> | void
  busy?: boolean
}

/**
 * 字幕组选择弹层（§7.3）：按语言分组，作品级偏好置顶高亮并带「上次使用」。
 */
export function SubgroupSheet({ open, work, episode, onClose, onConfirm, busy }: Props) {
  const releases = episode?.releases ?? []
  const pref = work.subgroupPref

  const ordered = useMemo(() => {
    const list = [...releases]
    list.sort((a, b) => {
      const ap = a.subgroup === pref ? 0 : 1
      const bp = b.subgroup === pref ? 0 : 1
      if (ap !== bp) return ap - bp
      if (a.isDefault !== b.isDefault) return a.isDefault ? -1 : 1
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
      title={episode ? `选择字幕组 · ${episode.title}` : '选择字幕组'}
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
          <p className="empty__title">这一集还没有可用发布</p>
          <p>接入蜜柑计划等下载源后，这里会列出可选字幕组。</p>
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
                          {r.taskStatus === 'downloading' && <span className="chip">下载中</span>}
                        </span>
                        <span className="rel__meta">
                          {r.resolution} · {r.codec} · {r.source}
                        </span>
                      </span>
                      <span className="rel__right">
                        <span className="mono">{formatBytes(r.sizeBytes)}</span>
                        <span>{formatDate(r.publishedAt)}</span>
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
