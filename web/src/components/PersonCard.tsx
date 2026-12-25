import { Link } from 'react-router-dom'
import { personImageUrl } from '../api/client'
import type { PersonRow } from '../api/types'
import { Poster } from './Poster'

type FaceProps = {
  name: string
  image?: string
  /** 公司标志：完整显示，不按头像裁 */
  logo?: boolean
  /** 点进去时头像飞到人物页 */
  zoom?: string
  /** 整张卡点到哪去 */
  to?: string
  children?: React.ReactNode
}

/** 圆头像 + 名字 + 几行小字：制作人员、角色、人物列表共用。 */
export function FaceCard({ name, image, logo, zoom, to, children }: FaceProps) {
  const body = (
    <>
      <div className="credit__media" data-zoom={zoom}>
        <Poster src={image} title={name} className={`credit__avatar ${logo ? 'credit__avatar--logo' : ''}`} />
      </div>
      <p className="credit__name" title={name}>
        {name}
      </p>
      {children}
    </>
  )
  return to ? (
    <Link className="credit" to={to}>
      {body}
    </Link>
  ) : (
    <div className="credit">{body}</div>
  )
}

export function PersonCard({ person }: { person: PersonRow }) {
  return (
    <FaceCard
      name={person.name}
      image={personImageUrl(person.id)}
      logo={person.company}
      zoom={`person-${person.id}`}
      to={`/people/${person.id}`}
    >
      <p className="credit__detail">{person.tags.join('、')}</p>
    </FaceCard>
  )
}
