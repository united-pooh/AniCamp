import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { CardMedia } from '../components/CardMedia'
import { Poster } from '../components/Poster'
import { pct } from '../lib/format'
import { seriesListQuery } from '../lib/pageQueries'

export function SeriesListPage() {
  const { data, isLoading } = useQuery(seriesListQuery())

  return (
    <div className="page">
      <header className="page__head">
        <div>
          <h1 className="page__title">系列</h1>
          <p className="page__sub">按 bgm 关联条目（续集 + 前传）自动聚类，按首播时间排序。</p>
        </div>
      </header>

      {isLoading && <div className="skeleton" style={{ height: 220 }} />}

      {data && data.series.length === 0 && (
        <div className="empty">
          <p className="empty__title">还没有系列</p>
          <p>当库里出现有关联条目的作品时，这里会自动聚出系列。</p>
        </div>
      )}

      <div className="library__grid">
        {(data?.series ?? []).map((sr) => {
          const first = sr.works[0]
          return (
            <Link key={sr.id} className="workcard" to={`/series/${sr.id}`}>
              <CardMedia zoom={`series-${sr.id}`}>
                <Poster
                  src={first?.coverUrl}
                  title={sr.name}
                  accent={first?.accentColor}
                  ratio="poster"
                >
                  <span className="badge badge--count">{sr.works.length} 部</span>
                </Poster>
                <span className="workcard__bar" aria-hidden>
                  <span
                    className="workcard__fill"
                    style={{
                      width: `${pct(sr.progress.watchedEpisodes, sr.progress.totalEpisodes)}%`,
                    }}
                  />
                </span>
              </CardMedia>
              <div className="workcard__meta">
                <span className="workcard__title clamp-2">{sr.name}</span>
                <span className="workcard__sub dim">
                  已看 {sr.progress.watchedEpisodes}/{sr.progress.totalEpisodes} 话
                </span>
              </div>
            </Link>
          )
        })}
      </div>
    </div>
  )
}
