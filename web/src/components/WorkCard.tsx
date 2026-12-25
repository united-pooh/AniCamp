import { Link } from 'react-router-dom'
import type { Work } from '../api/types'
import { COLLECTION_LABEL, seasonLabel, WEEKDAYS } from '../lib/format'
import { CardMedia } from './CardMedia'
import { WithCollectionMenu } from './CollectionMenu'
import { Poster } from './Poster'

type Props = {
  work: Work
  /** 显示「今日/周X 放送」 */
  showWeekday?: boolean
}

export function WorkCard({ work, showWeekday = false }: Props) {
  const { stat } = work
  const progressPct = stat.totalMain > 0 ? Math.round((stat.watchedMain / stat.totalMain) * 100) : 0

  return (
    <WithCollectionMenu work={work}>
    <Link className="workcard" to={`/works/${work.id}`} aria-label={work.titleCn}>
      <CardMedia zoom={`work-${work.id}`}>
        <Poster src={work.coverUrl} title={work.titleCn} accent={work.accentColor} ratio="poster">
          {work.collection && (
            <span className={`badge ${work.collection === 'doing' ? 'badge--follow' : 'badge--ghost'}`}>
              {COLLECTION_LABEL[work.collection]}
            </span>
          )}
          {work.favorite && (
            <span className="badge badge--fav" aria-label="最爱">
              ♥
            </span>
          )}
          {stat.downloadedMain > 0 && (
            <span className="badge badge--count">
              {stat.downloadedMain}/{stat.totalMain}
            </span>
          )}
        </Poster>
        {progressPct > 0 && (
          <span className="workcard__bar" aria-hidden>
            <span className="workcard__fill" style={{ width: `${progressPct}%` }} />
          </span>
        )}
      </CardMedia>
      <div className="workcard__meta">
        <span className="workcard__title clamp-2">{work.titleCn}</span>
        <span className="workcard__sub dim">
          {showWeekday && work.weekday > 0 ? `${WEEKDAYS[work.weekday]} · ` : ''}
          {seasonLabel(work.season, work.year)}
          {work.rating > 0 && ` · ${work.rating.toFixed(1)}`}
        </span>
      </div>
    </Link>
    </WithCollectionMenu>
  )
}
