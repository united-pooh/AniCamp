import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { AnimatePresence } from 'framer-motion'
import { useQuery } from '@tanstack/react-query'
import type { Person, PersonWork } from '../api/types'
import { CardMedia } from '../components/CardMedia'
import { LoadMore } from '../components/LoadMore'
import { Pills } from '../components/Pills'
import { Poster } from '../components/Poster'
import { SubjectSheet } from '../components/SubjectSheet'
import { usePageState } from '../lib/pageMemory'
import { personQuery } from '../lib/pageQueries'

type Tab = 'voice' | 'staff'
type Open = (work: PersonWork) => void

const STEP = 60
const SEASONS = 4

const year = (w: PersonWork) => w.date.slice(0, 4)
const join = (...parts: (string | undefined)[]) => parts.filter(Boolean).join(' · ')

export function PersonPage() {
  const id = Number(useParams().id)
  const { data, error } = useQuery({ ...personQuery(id), enabled: id > 0 })
  const [picked, setPicked] = usePageState<Tab | null>('tab', null)
  const [shown, setShown] = usePageState('shown', STEP)
  const [outside, setOutside] = useState<PersonWork | null>(null)

  if (error && !data)
    return (
      <div className="page">
        <div className="empty">
          <p className="empty__title">{(error as Error).message}</p>
        </div>
      </div>
    )

  const voices = data?.characters.length ?? 0
  const works = data?.works.length ?? 0
  const tab = picked ?? (voices >= works ? 'voice' : 'staff')
  const total = tab === 'voice' ? voices : works

  return (
    <div className="page">
      <header className="person">
        <div className="person__media" data-zoom-hero={data ? `person-${id}` : ''}>
          {data ? (
            <Poster
              eager
              src={data.image}
              title={data.name}
              className={`credit__avatar ${data.company ? 'credit__avatar--logo' : ''}`}
            />
          ) : (
            <div className="credit__avatar skeleton" aria-hidden />
          )}
        </div>
        <div>
          <h1 className="page__title">{data?.name ?? ' '}</h1>
          {data?.nameOrig && <p className="dim">{data.nameOrig}</p>}
        </div>
      </header>

      {voices > 0 && works > 0 ? (
        <Pills
          tabs
          className="person__tabs"
          label="参与方式"
          items={[
            { key: 'voice' as Tab, label: '配音', count: voices },
            { key: 'staff' as Tab, label: '制作', count: works },
          ]}
          value={tab}
          onChange={(t) => {
            setPicked(t)
            setShown(STEP)
          }}
        />
      ) : (
        total > 0 && (
          <h2 className="work__section-title person__tabs">
            {tab === 'voice' ? '配音' : '制作'} <span className="dim">{total}</span>
          </h2>
        )
      )}

      {!data && <div className="skeleton search__loading" />}
      {data && total === 0 && !data.refreshing && (
        <div className="empty">
          <p className="empty__title">没有动画作品</p>
        </div>
      )}
      {data &&
        (tab === 'voice' ? (
          <div className="roles">
            {data.characters.slice(0, shown).map((c) => (
              <RoleCard key={c.id} character={c} onOutside={setOutside} />
            ))}
          </div>
        ) : (
          <div className="library__grid">
            {data.works.slice(0, shown).map((w) => (
              <StaffWork key={w.bgmId} work={w} onOutside={setOutside} />
            ))}
          </div>
        ))}
      {shown < total && <LoadMore key={shown} onReach={() => setShown((n) => n + STEP)} />}

      <AnimatePresence>
        {outside && <SubjectSheet key={outside.bgmId} work={outside} onClose={() => setOutside(null)} />}
      </AnimatePresence>
    </div>
  )
}

/** 一个角色一张卡，各季列在里面 */
function RoleCard({ character, onOutside }: { character: Person['characters'][number]; onOutside: Open }) {
  const [all, setAll] = useState(false)
  const { name, image, works } = character
  const seasons = all ? works : works.slice(0, SEASONS)
  return (
    <article className="role">
      <Poster src={image} title={name} className="role__image" />
      <div className="role__body">
        <h3 className="role__name">{name}</h3>
        {seasons.map((w) => {
          const line = (
            <>
              <span className="role__title">{w.title}</span>
              <span className="role__meta">{join(w.role, w.kind, year(w))}</span>
            </>
          )
          return w.workId ? (
            <Link key={w.bgmId} className="role__work role__work--library" to={`/works/${w.workId}`}>
              {line}
            </Link>
          ) : (
            <button key={w.bgmId} type="button" className="role__work" onClick={() => onOutside(w)}>
              {line}
            </button>
          )
        })}
        {works.length > seasons.length && (
          <button type="button" className="role__more" onClick={() => setAll(true)}>
            还有 {works.length - seasons.length} 部
          </button>
        )}
      </div>
    </article>
  )
}

function StaffWork({ work, onOutside }: { work: PersonWork; onOutside: Open }) {
  const body = (
    <>
      <CardMedia zoom={work.workId ? `work-${work.workId}` : undefined}>
        <Poster src={work.cover} title={work.title} ratio="poster">
          {work.workId > 0 && <span className="badge badge--ghost">已在库</span>}
        </Poster>
      </CardMedia>
      <div className="workcard__meta">
        <span className="workcard__title clamp-2">{work.title}</span>
        <span className="workcard__sub dim">{join(work.jobs?.join('、'), year(work))}</span>
      </div>
    </>
  )
  return work.workId ? (
    <Link className="workcard" to={`/works/${work.workId}`}>
      {body}
    </Link>
  ) : (
    <button type="button" className="workcard remote__hit" onClick={() => onOutside(work)}>
      {body}
    </button>
  )
}
