import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useMutation, useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import type { CollectionStatus, MikanHit } from '../api/types'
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
  // 停止输入一会儿再去蜜柑搜，免得每敲一个字发一次请求
  const [keyword, setKeyword] = useState('')
  const [askMikan, setAskMikan] = useState(false)

  useEffect(() => {
    const t = window.setTimeout(() => setKeyword(q.trim()), 400)
    return () => window.clearTimeout(t)
  }, [q])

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

  // 库里搜不到就直接搜蜜柑（下载源在蜜柑）；加入时再经蜜柑页上的 bgm 链接补海报、简介、章节
  const localEmpty = !isLoading && works.length === 0
  const mikanOn = keyword !== '' && keyword === q.trim() && (localEmpty || askMikan)
  const mikan = useQuery({
    queryKey: ['mikan-search', keyword],
    queryFn: () => api.mikanSearch(keyword),
    enabled: mikanOn,
    staleTime: 5 * 60_000,
    retry: false,
  })
  const importer = useMutation({
    mutationFn: (mikanId: number) => api.mikanImport(mikanId),
    onSuccess: (r) => navigate(`/works/${r.workId}`),
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const openHit = (h: MikanHit) => (h.workId ? navigate(`/works/${h.workId}`) : importer.mutate(h.mikanId))
  const hits = mikan.data?.candidates ?? []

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
              setAskMikan(false)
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

      {localEmpty && !q.trim() && (
        <div className="empty">
          <p className="empty__title">没有匹配的作品</p>
          <p>换个筛选条件试试。</p>
        </div>
      )}

      <div className="library__grid">
        {works.map((w) => (
          <WorkCard key={w.id} work={w} showWeekday />
        ))}
      </div>

      {q.trim() && !localEmpty && !askMikan && (
        <div className="remote__ask">
          <span className="dim">库里没有想找的番？</span>
          <button type="button" className="btn btn--subtle" onClick={() => setAskMikan(true)}>
            在蜜柑搜索「{q.trim()}」
          </button>
        </div>
      )}

      {q.trim() && (localEmpty || askMikan) && (
        <section className="remote" aria-label="蜜柑搜索结果" aria-busy={!mikanOn || mikan.isFetching}>
          {!mikanOn || mikan.isFetching ? (
            <p className="dim">
              {localEmpty ? `库里没有「${q.trim()}」，` : ''}正在蜜柑上搜…
            </p>
          ) : mikan.isError ? (
            <div className="empty">
              <p className="empty__title">蜜柑搜索失败</p>
              <p>{(mikan.error as Error).message}</p>
            </div>
          ) : hits.length === 0 ? (
            <div className="empty">
              <p className="empty__title">库里和蜜柑上都没有「{q.trim()}」</p>
              <p>换个写法试试，比如日文原名或更短的关键词。</p>
            </div>
          ) : (
            <>
              <p className="dim">
                {localEmpty ? `库里没有「${q.trim()}」，` : ''}蜜柑上找到 {hits.length} 部。点一下加入媒体库，海报、简介和章节会从 bgm 补上。
              </p>
              <div className="library__grid">
                {hits.map((h) => {
                  const pending = importer.isPending && importer.variables === h.mikanId
                  return (
                    <button
                      key={h.mikanId}
                      type="button"
                      className="workcard remote__hit"
                      disabled={importer.isPending}
                      onClick={() => openHit(h)}
                    >
                      <div className="workcard__media">
                        <Poster src={h.cover} title={h.title} ratio="poster">
                          <span className="badge badge--ghost">{h.workId ? '已在库' : pending ? '加入中…' : '加入'}</span>
                        </Poster>
                      </div>
                      <div className="workcard__meta">
                        <span className="workcard__title clamp-2">{h.title}</span>
                        <span className="workcard__sub dim">蜜柑番剧 #{h.mikanId}</span>
                      </div>
                    </button>
                  )
                })}
              </div>
            </>
          )}
        </section>
      )}
    </div>
  )
}
