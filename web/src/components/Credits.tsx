import { Fragment } from 'react'
import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import type { Credits as CreditsData } from '../api/types'
import { creditsQuery } from '../lib/pageQueries'
import { FaceCard } from './PersonCard'
import { Rail } from './Rail'

const TITLE = '制作人员与声优'
const PLACEHOLDERS = 12

function CastCard({ c }: { c: CreditsData['cast'][number] }) {
  // 声优只有一位时整张卡都能点，手机上不用去戳那行小字
  const only = c.voices.length === 1 ? c.voices[0] : undefined
  return (
    <FaceCard name={c.name} image={c.image} to={only && `/people/${only.id}`}>
      <p className="credit__detail">
        {c.voices.length === 0 && '—'}
        {only && <span className="credit__link">CV：{only.name}</span>}
        {!only &&
          c.voices.map((v, i) => (
            <Fragment key={v.id}>
              {i === 0 ? 'CV：' : '、'}
              <Link className="credit__link" to={`/people/${v.id}`}>
                {v.name}
              </Link>
            </Fragment>
          ))}
      </p>
      <p className="credit__note">{c.role}</p>
    </FaceCard>
  )
}

/** 制作人员与角色声优（§7.1 详情区 staff / cast，来自 bgm），横向一行。 */
export function Credits({ workId }: { workId: number }) {
  const { data, isLoading, error } = useQuery(creditsQuery(workId))
  if (error && !data) return <p className="dim">{(error as Error).message}</p>
  if (!isLoading && (!data || (data.staff.length === 0 && data.cast.length === 0)))
    return <p className="dim">bgm 上没有制作人员与角色信息。</p>
  return (
    <Rail title={TITLE} className="rail--inpage rail--faces rail--credits">
      {data
        ? [
            ...data.staff.map((p) => (
              <FaceCard
                key={`staff-${p.id}`}
                name={p.name}
                image={p.image}
                logo={p.company}
                zoom={`person-${p.id}`}
                to={`/people/${p.id}`}
              >
                <p className="credit__detail">{p.jobs.join('、')}</p>
              </FaceCard>
            )),
            ...data.cast.map((c) => <CastCard key={`cast-${c.id}`} c={c} />),
          ]
        : Array.from({ length: PLACEHOLDERS }, (_, i) => (
            <div key={i} className="credit" aria-hidden>
              <div className="credit__media">
                <div className="credit__avatar skeleton" />
              </div>
            </div>
          ))}
    </Rail>
  )
}
