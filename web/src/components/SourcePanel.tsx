import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { SourceCandidate, Work } from '../api/types'
import { relativeTime } from '../lib/format'
import { Icon } from './Icon'
import { useToast } from './Toast'

type Props = {
  work: Pick<Work, 'id' | 'titleCn' | 'titleAuto'>
  /** 紧凑模式：待确认列表里用，只显示对应蜜柑的部分 */
  compact?: boolean
}

/** 填的是蜜柑番剧的网址或 #编号，就取出编号；只有数字的当番名（有番就叫「86」） */
function mikanIdIn(text: string): number {
  return Number(/\/Bangumi\/(\d+)/i.exec(text)?.[1] ?? /^#(\d+)$/.exec(text.trim())?.[1] ?? 0)
}

/**
 * 下载源（D25 / D29）：作品对应的蜜柑番剧 + 挂在作品上的自定义 RSS。
 * 对不上时在这里挑候选、按名字搜、贴蜜柑番剧的网址，或加一条 RSS。
 */
export function SourcePanel({ work, compact = false }: Props) {
  const qc = useQueryClient()
  const toast = useToast()
  const key = ['sources', work.id]
  const { data } = useQuery({ queryKey: key, queryFn: () => api.workSources(work.id) })

  const [query, setQuery] = useState(work.titleAuto || work.titleCn)
  const [results, setResults] = useState<SourceCandidate[] | null>(null)
  const [rssUrl, setRssUrl] = useState('')
  const [rssBackup, setRssBackup] = useState(false)

  const invalidate = () => {
    qc.invalidateQueries({ queryKey: key })
    qc.invalidateQueries({ queryKey: ['work', work.id] })
    qc.invalidateQueries({ queryKey: ['home'] })
    qc.invalidateQueries({ queryKey: ['pending'] })
  }

  const setMikan = useMutation({
    mutationFn: (id: number) => api.setMikan(work.id, id),
    onSuccess: (_, id) => {
      toast.push(id > 0 ? `已对应到蜜柑番剧 #${id}，正在拉取字幕组…` : '已清除蜜柑对应', 'success')
      invalidate()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const search = useMutation({
    mutationFn: () => api.mikanSearch(query.trim()),
    onSuccess: (r) => setResults(r.candidates),
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const addRss = useMutation({
    mutationFn: () => api.addRSS(work.id, rssUrl.trim(), rssBackup),
    onSuccess: () => {
      toast.push('已添加 RSS，正在拉取…', 'success')
      setRssUrl('')
      setRssBackup(false)
      invalidate()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const delRss = useMutation({
    mutationFn: (rid: number) => api.deleteRSS(work.id, rid),
    onSuccess: invalidate,
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const refresh = useMutation({
    mutationFn: () => api.refreshWork(work.id),
    onSuccess: (r) => {
      const parts = [`拉到 ${r.items} 条`, `匹配 ${r.matched} 条`, `新增 ${r.new.length} 条`]
      if (r.unmatched) parts.push(`${r.unmatched} 条认不出集数`)
      if (r.collections) parts.push(`${r.collections} 个合集（在「批量下载 · 合集」里选）`)
      if (r.excluded) parts.push(`${r.excluded} 条被排除词过滤`)
      toast.push(parts.join('，'), r.errors.length ? 'error' : 'success')
      invalidate()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  if (!data) return <div className="skeleton" style={{ height: 80 }} />

  const pick = (c: SourceCandidate) => setMikan.mutate(c.mikanId)
  const candidates = results ?? data.candidates
  const typedId = mikanIdIn(query)

  return (
    <div className="sources">
      <section className="sources__part" aria-label="蜜柑番剧">
        {!compact && (
          <div className="sources__row">
            <span className="sources__label">蜜柑番剧</span>
            {data.state === 'ok' && data.mikanId > 0 ? (
              <span className="sources__now">
                已对应 #{data.mikanId}
                <button type="button" className="btn btn--subtle btn--sm" onClick={() => setMikan.mutate(0)}>
                  重新对应
                </button>
              </span>
            ) : data.state === 'pending' ? (
              <span className="sources__warn">待确认</span>
            ) : data.state === 'search' ? (
              <span className="dim">还没建番剧页，按名字找到了发布</span>
            ) : (
              <span className="dim">还没对应</span>
            )}
          </div>
        )}
        {data.error && <p className="field__hint sources__warn">{data.error}</p>}

        {data.state !== 'ok' && (
          <>
            {candidates.length > 0 && (
              <div className="sources__cands" role="list" aria-label="蜜柑候选">
                {candidates.map((c) => (
                  <button
                    key={c.mikanId}
                    type="button"
                    role="listitem"
                    className="rel rel--plain"
                    onClick={() => pick(c)}
                    disabled={setMikan.isPending}
                  >
                    <span className="rel__name">{c.title}</span>
                    <span className="rel__go">
                      #{c.mikanId}
                      <Icon name="chevron-right" size={16} />
                    </span>
                  </button>
                ))}
              </div>
            )}
            {results?.length === 0 && <p className="dim">蜜柑上没有这个名字的番</p>}
            <form
              className="sources__form"
              onSubmit={(e) => {
                e.preventDefault()
                if (typedId) setMikan.mutate(typedId)
                else search.mutate()
              }}
            >
              <input
                className="input"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                aria-label="番名，或蜜柑番剧网址"
                placeholder="番名，或蜜柑番剧网址"
              />
              <button type="submit" className="btn btn--ghost" disabled={!query.trim() || search.isPending || setMikan.isPending}>
                {typedId ? `对应到 #${typedId}` : search.isPending ? '搜索中…' : '在蜜柑搜索'}
              </button>
            </form>
          </>
        )}
      </section>

      {!compact && (
        <section className="sources__part" aria-label="自定义 RSS">
          <div className="sources__row">
            <span className="sources__label">自定义 RSS</span>
            <span className="dim">{data.rss.length === 0 ? '没有' : `${data.rss.length} 条`}</span>
          </div>
          {data.rss.map((r) => (
            <div key={r.id} className="sources__rss">
              <span className="chip">{r.isBackup ? '备用' : '主'}</span>
              <span className="mono clamp-1">{r.url}</span>
              <button
                type="button"
                className="btn btn--subtle btn--sm"
                onClick={() => delRss.mutate(r.id)}
                aria-label={`删除 RSS ${r.url}`}
              >
                删除
              </button>
            </div>
          ))}
          <div className="sources__form">
            <input
              className="input"
              value={rssUrl}
              onChange={(e) => setRssUrl(e.target.value)}
              aria-label="RSS 地址"
              placeholder="https://… 字幕组或站点的 RSS"
            />
            <label className="check">
              <input type="checkbox" checked={rssBackup} onChange={(e) => setRssBackup(e.target.checked)} />
              备用
            </label>
            <button type="button" className="btn btn--ghost" disabled={!rssUrl.trim()} onClick={() => addRss.mutate()}>
              添加
            </button>
          </div>
          <div className="sources__row">
            <span className="dim">
              {data.releasesAt ? `上次拉取 ${relativeTime(data.releasesAt)}` : '还没拉取过'}
            </span>
            <button
              type="button"
              className="btn btn--subtle btn--sm"
              disabled={refresh.isPending}
              onClick={() => refresh.mutate()}
            >
              {refresh.isPending ? '拉取中…' : '立即拉取'}
            </button>
          </div>
        </section>
      )}
    </div>
  )
}
