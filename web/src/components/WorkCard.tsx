import { Link } from 'react-router-dom'
import type { Work } from '../api/types'
import { COLLECTION_LABEL, epNumber, seasonLabel } from '../lib/format'
import { CardMedia } from './CardMedia'
import { WithCollectionMenu } from './CollectionMenu'
import { Icon } from './Icon'
import { Lights } from './Lights'
import { Poster } from './Poster'

type Props = {
  work: Work
  /** 标题下面那行，默认是季度和评分 */
  note?: React.ReactNode
  /** 海报左上角，例如放送时刻 */
  corner?: React.ReactNode
}

/** 作品卡：点海报进作品页；有能看的，海报上就有灯色播放键。 */
export function WorkCard({ work, note, corner }: Props) {
  const { lights } = work
  const following = work.collection !== '' || /[sprd]/.test(lights.cells)
  return (
    <WithCollectionMenu work={work}>
      <article className="workcard">
        <Link className="workcard__link" to={`/works/${work.id}`} aria-label={work.titleCn}>
          <CardMedia zoom={`work-${work.id}`}>
            <Poster src={work.coverUrl} title={work.titleCn} accent={work.accentColor} ratio="poster">
              {corner && <span className="badge badge--time num">{corner}</span>}
              {work.favorite && (
                <span className="badge badge--fav" aria-label="最爱">
                  <Icon name="heart" size={13} filled />
                </span>
              )}
            </Poster>
          </CardMedia>
          <span className="workcard__meta">
            <span className="workcard__title clamp-2">{work.titleCn}</span>
            <span className="workcard__sub">
              {note ??
                [
                  work.collection && work.collection !== 'doing' && COLLECTION_LABEL[work.collection],
                  seasonLabel(work.season, work.year),
                  work.rating > 0 && work.rating.toFixed(1),
                ]
                  .filter(Boolean)
                  .join(' · ')}
            </span>
            {following && <Lights lights={lights} />}
          </span>
        </Link>
        {lights.playFile > 0 && (
          <span className="workcard__over">
            <Link
              className="playbtn"
              to={`/play/${lights.playFile}`}
              aria-label={`播放 ${work.titleCn} 第 ${epNumber(lights.playEp)} 话`}
            >
              <Icon name="play" size={13} />
              <span className="num">{epNumber(lights.playEp)}</span>
            </Link>
          </span>
        )}
      </article>
    </WithCollectionMenu>
  )
}
