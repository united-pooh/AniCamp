import { useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import { Icon } from '../components/Icon'
import { WorkCard } from '../components/WorkCard'

type Filter = 'all' | 'downloaded' | 'following' | 'unwatched' | 'airing'

export function LibraryPage() {
  const [q, setQ] = useState('')
  const [filter, setFilter] = useState<Filter>('all')

  const { data, isLoading } = useQuery({
    queryKey: ['works', q],
    queryFn: () => api.works({ q, limit: 200 }),
  })

  const works = useMemo(() => {
    const all = data?.works ?? []
    return all.filter((w) => {
      switch (filter) {
        case 'downloaded':
          return w.stat.downloadedMain > 0
        case 'following':
          return w.followed
        case 'unwatched':
          return w.stat.downloadedMain > w.stat.watchedMain
        case 'airing':
          return w.status === 'RELEASING'
        default:
          return true
      }
    })
  }, [data, filter])

  return (
    <div className="page">
      <header className="page__head">
        <div>
          <h1 className="page__title">媒体库</h1>
          <p className="page__sub">索引即库：这里展示的是数据库与 manifest 里的记录，不靠扫描目录。</p>
        </div>
      </header>

      <div className="library__filters">
        <div className="library__search">
          <Icon name="search" size={16} />
          <input
            className="input"
            type="search"
            placeholder="搜索标题 / 别名 / 标签"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            aria-label="搜索作品"
          />
        </div>
        <div className="pills">
          {(
            [
              ['all', '全部'],
              ['downloaded', '已下载'],
              ['following', '追番中'],
              ['unwatched', '有未看'],
              ['airing', '放送中'],
            ] as [Filter, string][]
          ).map(([key, label]) => (
            <button
              key={key}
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
    </div>
  )
}
