import { useEffect, useMemo, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { useMutation, useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import type { CollectionStatus, MikanHit, SubjectBrief, Work } from '../api/types'
import { CardMedia } from '../components/CardMedia'
import { Icon } from '../components/Icon'
import { Pills } from '../components/Pills'
import { Poster } from '../components/Poster'
import { Select } from '../components/Select'
import { useSubject } from '../components/SubjectSheet'
import { useToast } from '../components/Toast'
import { WorkCard } from '../components/WorkCard'
import { COLLECTION_LABEL, seasonLabel, subjectLine } from '../lib/format'
import { usePageState } from '../lib/pageMemory'
import { subjectSearchQuery } from '../lib/pageQueries'

type Filter = 'all' | 'ready' | Exclude<CollectionStatus, ''> | 'favorite' | 'downloaded' | 'airing'
type Order = 'season' | 'rating' | 'name'

const FILTERS: { key: Filter; label: string; match: (w: Work) => boolean }[] = [
  { key: 'all', label: '全部', match: () => true },
  { key: 'ready', label: '能看', match: (w) => w.lights.playFile > 0 },
  ...(['doing', 'wish', 'collect', 'on_hold', 'dropped'] as const).map((key) => ({
    key,
    label: COLLECTION_LABEL[key],
    match: (w: Work) => w.collection === key,
  })),
  { key: 'favorite', label: '最爱', match: (w) => w.favorite },
  { key: 'downloaded', label: '已下载', match: (w) => w.stat.downloadedMain > 0 },
  { key: 'airing', label: '放送中', match: (w) => w.status === 'RELEASING' },
]

const ORDERS: { value: Order; label: string }[] = [
  { value: 'season', label: '按季度' },
  { value: 'rating', label: '按评分' },
  { value: 'name', label: '按名字' },
]

export function LibraryPage() {
  const navigate = useNavigate()
  const toast = useToast()
  const [params] = useSearchParams()
  const [q, setQ] = usePageState('q', params.get('q') ?? '')
  const [filter, setFilter] = usePageState<Filter>('filter', 'all')
  const [order, setOrder] = usePageState<Order>('order', 'season')
  // 停止输入一会儿再去外面搜，免得每敲一个字发一次请求
  const [keyword, setKeyword] = useState(q.trim())
  const [more, setMore] = usePageState('more', params.get('more') === '1')

  useEffect(() => {
    const t = window.setTimeout(() => setKeyword(q.trim()), 400)
    return () => window.clearTimeout(t)
  }, [q])

  const { data, isLoading } = useQuery({
    queryKey: ['works', q.trim()],
    // 平时只列自己的番；搜的时候连放送表上的一起找
    queryFn: () => api.works({ q: q.trim(), mine: q.trim() === '' }),
    placeholderData: (prev) => prev,
  })
  const found = useMemo(() => data?.works ?? [], [data])
  // 一部都没有的筛选不占位置，正选着的那个除外
  const filters = FILTERS.map((f) => ({ ...f, count: found.filter(f.match).length })).filter(
    (f) => f.count > 0 || f.key === 'all' || f.key === filter,
  )
  const groups = useMemo(() => {
    const works = found.filter(FILTERS.find((f) => f.key === filter)!.match)
    if (works.length === 0) return []
    if (order === 'name') return [{ title: '', works: works.toSorted((a, b) => a.titleCn.localeCompare(b.titleCn, 'zh')) }]
    if (order === 'rating') return [{ title: '', works: works.toSorted((a, b) => b.rating - a.rating) }]
    return bySeason(works)
  }, [found, filter, order])

  // 库里搜不到就直接去 bgm 和蜜柑搜。同一部番以 bgm 的为准，蜜柑只补 bgm 没搜到的
  const localEmpty = !isLoading && found.length === 0
  const asking = q.trim() !== '' && (localEmpty || more)
  const remoteOn = asking && keyword === q.trim()
  const bgm = useQuery({ ...subjectSearchQuery(keyword), enabled: remoteOn })
  const mikan = useQuery({
    queryKey: ['mikan-search', keyword],
    queryFn: () => api.mikanSearch(keyword),
    enabled: remoteOn,
    staleTime: 5 * 60_000,
    retry: false,
  })
  const importer = useMutation({
    mutationFn: (mikanId: number) => api.mikanImport(mikanId),
    onSuccess: (r) => navigate(`/works/${r.workId}`),
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const openSubject = useSubject()
  const hits = useMemo(() => {
    const local = new Set(found.map((w) => w.id))
    const subjects = bgm.data?.subjects ?? []
    const names = new Set(subjects.flatMap((s) => [s.title, s.titleOrig]))
    const shows = mikan.data?.candidates.filter((h) => !names.has(h.title)) ?? []
    return [...subjects.map(subjectHit), ...shows.map(mikanHit)].filter((h) => !local.has(h.workId))
  }, [found, bgm.data, mikan.data])
  const searching = !remoteOn || bgm.isFetching || mikan.isFetching
  const errors = [bgm.error, mikan.error].filter((e) => e !== null)

  return (
    <div className="page">
      <header className="page__head library__head">
        <h1 className="page__title">媒体库</h1>
        <div className="library__search">
          <Icon name="search" size={17} />
          <input
            className="input"
            type="search"
            placeholder="搜索番名、标签"
            value={q}
            onChange={(e) => {
              setQ(e.target.value)
              setMore(false)
            }}
            aria-label="搜索作品"
          />
        </div>
      </header>

      {!localEmpty && (
        <div className="library__filters">
          <Pills label="筛选" items={filters} value={filter} onChange={setFilter} />
          <Select value={order} onChange={setOrder} options={ORDERS} aria-label="排序" />
        </div>
      )}

      {isLoading && <div className="skeleton" style={{ height: 240 }} />}

      {!isLoading && !q.trim() && groups.length === 0 && (
        <div className="empty">
          <p className="empty__title">{found.length === 0 ? '媒体库还是空的' : '没有这样的番'}</p>
          {found.length === 0 && (
            <Link className="btn btn--primary" to="/">
              看放送表
            </Link>
          )}
        </div>
      )}

      {groups.map((g) => (
        <section key={g.title} className="library__group" aria-label={g.title || '全部作品'}>
          {g.title && (
            <h2 className="section__title">
              {g.title}
              <span className="section__count num">{g.works.length}</span>
            </h2>
          )}
          <div className="library__grid">
            {g.works.map((w) => (
              <WorkCard key={w.id} work={w} note={g.title ? (w.rating > 0 ? `★ ${w.rating.toFixed(1)}` : '') : undefined} />
            ))}
          </div>
        </section>
      ))}

      {q.trim() && !localEmpty && !more && (
        <div className="remote__ask">
          <span className="dim">库里没有想找的番？</span>
          <button type="button" className="btn btn--subtle" onClick={() => setMore(true)}>
            在 bgm 和蜜柑搜索「{q.trim()}」
          </button>
        </div>
      )}

      {asking && (
        <section className="remote" aria-label="bgm 和蜜柑的搜索结果" aria-busy={searching}>
          {(searching || hits.length > 0) && (
            <p className="dim">
              {localEmpty && `库里没有「${q.trim()}」，`}
              {hits.length === 0 ? '正在 bgm 和蜜柑上搜…' : `bgm 和蜜柑上找到 ${hits.length} 部${searching ? '，还在搜…' : ''}`}
            </p>
          )}
          {!searching && hits.length === 0 && errors.length === 0 && (
            <div className="empty">
              <p className="empty__title">bgm 和蜜柑上{localEmpty ? '也没有' : '没有别的'}「{q.trim()}」</p>
            </div>
          )}
          {errors.map((e) => (
            <p key={e.message} className="sources__warn">
              {e.message}
            </p>
          ))}
          <div className="library__grid">
            {hits.map((h) => (
              <button
                key={h.key}
                type="button"
                className="workcard remote__hit"
                disabled={importer.isPending}
                onClick={() => {
                  if (h.workId) navigate(`/works/${h.workId}`)
                  else if (h.subject) openSubject(h.subject)
                  else importer.mutate(h.mikanId)
                }}
              >
                <CardMedia>
                  <Poster src={h.cover} title={h.title} ratio="poster">
                    <span className="badge badge--ghost">
                      {h.workId ? '已在库' : importer.isPending && importer.variables === h.mikanId ? '加入中…' : '加入'}
                    </span>
                  </Poster>
                </CardMedia>
                <div className="workcard__meta">
                  <span className="workcard__title clamp-2">{h.title}</span>
                  <span className="workcard__sub dim">{h.sub}</span>
                </div>
              </button>
            ))}
          </div>
        </section>
      )}
    </div>
  )
}

type Hit = { key: string; workId: number; title: string; cover: string; sub: string; mikanId: number; subject?: SubjectBrief }

const subjectHit = (s: SubjectBrief): Hit => ({
  key: `bgm-${s.bgmId}`,
  workId: s.workId,
  title: s.title,
  cover: s.cover,
  sub: subjectLine(s),
  mikanId: 0,
  subject: s,
})

const mikanHit = (h: MikanHit): Hit => ({ key: `mikan-${h.mikanId}`, sub: `蜜柑番剧 #${h.mikanId}`, ...h })

const SEASONS = ['', 'WINTER', 'SPRING', 'SUMMER', 'FALL']

/** 按季度分段，新的在前；没开播的和不知道季度的放最后 */
function bySeason(works: Work[]) {
  const groups = new Map<number, { title: string; works: Work[] }>()
  for (const w of works) {
    const season = seasonLabel(w.season, w.year)
    const soon = w.status === 'NOT_YET_RELEASED'
    const rank = soon ? 0 : season ? w.year * 10 + SEASONS.indexOf(w.season) : -1
    const group = groups.get(rank)
    if (group) group.works.push(w)
    else groups.set(rank, { title: soon ? '未开播' : season || '季度未知', works: [w] })
  }
  return [...groups].sort(([a], [b]) => b - a).map(([, g]) => g)
}
