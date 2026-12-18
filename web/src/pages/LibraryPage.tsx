import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useMutation, useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import type { BgmHit, CollectionStatus } from '../api/types'
import { Icon } from '../components/Icon'
import { Poster } from '../components/Poster'
import { useToast } from '../components/Toast'
import { WorkCard } from '../components/WorkCard'

type Filter = 'all' | CollectionStatus | 'favorite' | 'downloaded' | 'unwatched' | 'airing'

const FILTERS: [Filter, string][] = [
  ['all', '全部'],
  ['doing', '在看'],
  ['wish', '想看'],
  ['collect', '看过'],
  ['on_hold', '搁置'],
  ['dropped', '抛弃'],
  ['favorite', '♥ 最爱'],
  ['downloaded', '已下载'],
  ['unwatched', '有未看'],
  ['airing', '放送中'],
]

export function LibraryPage() {
  const navigate = useNavigate()
  const toast = useToast()
  const [q, setQ] = useState('')
  const [filter, setFilter] = useState<Filter>('all')
  const [remote, setRemote] = useState<BgmHit[] | null>(null)

  const isCollection = ['doing', 'wish', 'collect', 'on_hold', 'dropped'].includes(filter)
  const { data, isLoading } = useQuery({
    queryKey: ['works', q, filter],
    queryFn: () =>
      api.works({
        q,
        limit: 300,
        collection: isCollection ? filter : undefined,
        favorite: filter === 'favorite' ? true : undefined,
        airing: filter === 'airing' ? true : undefined,
      }),
  })

  const works = (data?.works ?? []).filter((w) => {
    if (filter === 'downloaded') return w.stat.downloadedMain > 0
    if (filter === 'unwatched') return w.stat.downloadedMain > w.stat.watchedMain
    return true
  })

  // B6：本地没有就去 bgm 搜，导入后进作品页
  const search = useMutation({
    mutationFn: () => api.bgmSearch(q.trim()),
    onSuccess: (r) => setRemote(r.results),
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const importer = useMutation({
    mutationFn: (bgmId: number) => api.bgmImport(bgmId),
    onSuccess: (r) => navigate(`/works/${r.workId}`),
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  return (
    <div className="page">
      <header className="page__head">
        <div>
          <h1 className="page__title">媒体库</h1>
          <p className="page__sub">索引即库：这里展示的是数据库与 manifest 里的记录，不靠扫描目录。右键或长按海报可以改收藏状态。</p>
        </div>
      </header>

      <div className="library__filters">
        <div className="library__search">
          <Icon name="search" size={16} />
          <input
            className="input"
            type="search"
            placeholder="搜索标题 / 原名 / 标签 / 系列"
            value={q}
            onChange={(e) => {
              setQ(e.target.value)
              setRemote(null)
            }}
            aria-label="搜索作品"
          />
        </div>
        <div className="pills">
          {FILTERS.map(([key, label]) => (
            <button
              key={key || 'none'}
              type="button"
              className={`pill ${filter === key ? 'pill--active' : ''}`}
              onClick={() => setFilter(key)}
            >
              {label}
            </button>
          ))}
        </div>
      </div>

      {isLoading && <div className="skeleton" style={{ height: 240 }} />}

      {!isLoading && works.length === 0 && (
        <div className="empty">
          <p className="empty__title">没有匹配的作品</p>
          <p>换个关键词或筛选条件试试。</p>
        </div>
      )}

      <div className="library__grid">
        {works.map((w) => (
          <WorkCard key={w.id} work={w} showWeekday />
        ))}
      </div>

      {q.trim() && (
        <section className="remote" aria-label="bgm 搜索">
          <div className="sources__row">
            <span className="dim">库里没有想找的番？可以从 bgm 搜索并导入（补番用）。</span>
            <button type="button" className="btn btn--subtle" disabled={search.isPending} onClick={() => search.mutate()}>
              {search.isPending ? '搜索中…' : `在 bgm 搜索「${q.trim()}」`}
            </button>
          </div>
          {remote && remote.length === 0 && <p className="dim">bgm 上没有搜到。</p>}
          {remote && remote.length > 0 && (
            <div className="library__grid">
              {remote.map((h) => (
                <button
                  key={h.bgmId}
                  type="button"
                  className="workcard remote__hit"
                  disabled={importer.isPending}
                  onClick={() => (h.workId ? navigate(`/works/${h.workId}`) : importer.mutate(h.bgmId))}
                >
                  <div className="workcard__media">
                    <Poster src={h.cover} title={h.title} ratio="poster">
                      <span className="badge badge--ghost">{h.workId ? '已在库' : '导入'}</span>
                    </Poster>
                  </div>
                  <div className="workcard__meta">
                    <span className="workcard__title clamp-2">{h.title}</span>
                    <span className="workcard__sub dim">
                      {h.date || '日期未知'}
                      {h.episodes ? ` · ${h.episodes} 话` : ''}
                    </span>
                  </div>
                </button>
              ))}
            </div>
          )}
        </section>
      )}
    </div>
  )
}
