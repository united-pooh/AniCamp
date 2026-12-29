import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { SourceCandidate, Work } from '../api/types'
import { relativeTime } from '../lib/format'
import { useToast } from './Toast'

type Props = {
  work: Pick<Work, 'id' | 'titleCn' | 'titleAuto'>
  /** 紧凑模式：待确认列表里用，只显示对应蜜柑的部分 */
  compact?: boolean
}

/**
 * 下载源（D25 / D29）：作品对应的蜜柑番剧 + 挂在作品上的自定义 RSS。
 * 对不上时在这里挑候选、手填蜜柑番剧 ID，或加一条 RSS。
 */
export function SourcePanel({ work, compact = false }: Props) {
  const qc = useQueryClient()
  const toast = useToast()
  const key = ['sources', work.id]
  const { data } = useQuery({ queryKey: key, queryFn: () => api.workSources(work.id) })

  const [query, setQuery] = useState(work.titleAuto || work.titleCn)
  const [results, setResults] = useState<SourceCandidate[] | null>(null)
  const [manual, setManual] = useState('')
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

  return (
    <div className="sources">
      <div className="sources__row">
        <span className="sources__label">蜜柑番剧</span>
        {data.state === 'ok' && data.mikanId > 0 ? (
          <span>
            已对应 <span className="mono">#{data.mikanId}</span>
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
                  <span className="rel__right mono">#{c.mikanId} · 选这个</span>
                </button>
              ))}
            </div>
          )}
          <div className="sources__form">
            <input
              className="input"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              aria-label="在蜜柑搜索"
              placeholder="番剧名"
            />
            <button
              type="button"
              className="btn btn--subtle"
              disabled={!query.trim() || search.isPending}
              onClick={() => search.mutate()}
            >
              {search.isPending ? '搜索中…' : '在蜜柑搜索'}
            </button>
          </div>
          <div className="sources__form">
            <input
              className="input"
              inputMode="numeric"
              value={manual}
              onChange={(e) => setManual(e.target.value.replace(/\D/g, ''))}
              aria-label="蜜柑番剧 ID"
              placeholder="或直接填蜜柑番剧 ID（网址 /Home/Bangumi/ 后面的数字）"
            />
            <button
              type="button"
              className="btn btn--subtle"
              disabled={!manual}
              onClick={() => setMikan.mutate(Number(manual))}
            >
              使用这个 ID
            </button>
          </div>
        </>
      )}

      {!compact && (
        <>
          <div className="sources__row" style={{ marginTop: 18 }}>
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
            <button type="button" className="btn btn--subtle" disabled={!rssUrl.trim()} onClick={() => addRss.mutate()}>
              添加
            </button>
          </div>
          <div className="sources__row" style={{ marginTop: 18 }}>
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
        </>
      )}
    </div>
  )
}
