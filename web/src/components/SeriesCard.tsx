import { Link } from 'react-router-dom'
import type { Series } from '../api/types'
import { pct } from '../lib/format'
import { CardMedia } from './CardMedia'
import { Poster } from './Poster'

export function SeriesCard({ series }: { series: Series }) {
  const { progress, works } = series
  return (
    <Link className="workcard" to={`/series/${series.id}`}>
      <CardMedia zoom={`series-${series.id}`}>
        <Poster src={works[0]?.coverUrl} title={series.name} accent={works[0]?.accentColor} ratio="poster">
          <span className="badge badge--count">{works.length} 部</span>
        </Poster>
        <span className="workcard__bar" aria-hidden>
          <span
            className="workcard__fill"
            style={{ width: `${pct(progress.watchedEpisodes, progress.totalEpisodes)}%` }}
          />
        </span>
      </CardMedia>
      <div className="workcard__meta">
        <span className="workcard__title clamp-2">{series.name}</span>
        <span className="workcard__sub dim">
          已看 {progress.watchedEpisodes}/{progress.totalEpisodes} 话
        </span>
      </div>
    </Link>
  )
}
