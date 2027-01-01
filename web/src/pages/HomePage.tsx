import { useEffect, useRef } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AnimatePresence, motion, useReducedMotion } from 'framer-motion'
import { api } from '../api/client'
import type { HomePayload, Work } from '../api/types'
import { WithCollectionMenu, useCollection } from '../components/CollectionMenu'
import { Icon } from '../components/Icon'
import { Lights } from '../components/Lights'
import { Poster } from '../components/Poster'
import { useToast } from '../components/Toast'
import { WorkCard } from '../components/WorkCard'
import { ambientStyle, useAmbient } from '../lib/ambient'
import { hideBroken, img } from '../lib/art'
import { fullArt, usePacked } from '../lib/coverPack'
import { followRows } from '../lib/board'
import type { FollowRow } from '../lib/board'
import { epNumber, formatDuration, formatWhen, pct, relativeTime, wholePercent, WEEKDAYS } from '../lib/format'
import { countCells } from '../lib/lights'
import { PAGE_FADE } from '../lib/motion'
import { usePageState } from '../lib/pageMemory'
import { homeQuery } from '../lib/pageQueries'

/** 在追的番先列这么多，再多要点一下，放送表才不会被压到最底下；和服务端 home_art.go 的 followRows 一致 */
const FOLLOW_ROWS = 12

const ep = (n: number) => `第 ${epNumber(n)} 话`

function daysSince(iso: string): number {
  const t = new Date(iso).getTime()
  return iso && t > 0 ? Math.max(0, Math.floor((Date.now() - t) / 86400000)) : 0
}

export function HomePage() {
  const { data } = useQuery({
    ...homeQuery(),
    refetchInterval: (q) => {
      const d = q.state.data
      return d && (d.tracker.running || d.catalog.running) ? 4000 : 60000
    },
  })

  // 「新」标记：本次打开时是新的就一直显示到离开页面；看过一眼就上报（下次不再是新）
  const fresh = useRef(new Set<number>())
  const acked = useRef(false)
  useEffect(() => {
    if (!data || acked.current) return
    acked.current = true
    void api.homeSeen(data.generatedAt)
  }, [data])

  if (!data) return <div className="stage stage--loading skeleton" />

  const rows = followRows(data)
  for (const r of rows) if (r.isNew) fresh.current.add(r.work.id)
  return (
    <div className="home">
      <Stage data={data} rows={rows} />
      <Notices data={data} />
      <Follow data={data} rows={rows} fresh={fresh.current} />
      <Week data={data} />
    </div>
  )
}

// ---- 舞台：打开就知道接着看什么 ----

function Stage({ data, rows }: { data: HomePayload; rows: FollowRow[] }) {
  const ready = rows.filter((r) => r.kind === 'play')
  const [picked, setPicked] = usePageState<number>('stage', 0)
  const row = ready.find((r) => r.work.id === picked) ?? ready[0] ?? rows.find((r) => r.kind !== 'done')
  const color = useAmbient(row?.work.coverUrl)
  const still = row?.play?.episode?.coverUrl
  const picture = row && (row.work.bannerUrl || row.work.coverUrl)
  const inPack = usePacked(still || (picture && fullArt(picture)))
  const strip = useRef<HTMLDivElement>(null)

  if (!row) return <EmptyStage data={data} rows={rows} />
  const { work, play } = row
  const art = inPack ?? (still || img(picture))

  const onKeyDown = (e: React.KeyboardEvent) => {
    const step = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0
    if (!step) return
    e.preventDefault()
    const at = (ready.indexOf(row) + step + ready.length) % ready.length
    setPicked(ready[at].work.id)
    strip.current?.querySelectorAll<HTMLElement>('[role="radio"]')[at]?.focus()
  }

  return (
    <section className="stage" style={ambientStyle(color)} aria-label={play ? '现在能看' : '接下来'}>
      <AnimatePresence initial={false}>
        <motion.div
          key={`${work.id}:${still || picture}`}
          className={`stage__art ${still || work.bannerUrl ? '' : 'stage__art--cover'}`}
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          transition={PAGE_FADE}
        >
          {art && <img key={art} src={art} alt="" decoding={inPack ? 'sync' : 'async'} onError={hideBroken} />}
        </motion.div>
      </AnimatePresence>
      <div className="stage__body">
        <h1 className="stage__title display">
          <Link to={`/works/${work.id}`} className="clamp-2">
            {work.titleCn}
          </Link>
        </h1>
        <p className="stage__ep">
          {play ? <StageEpisode row={row} /> : <StatusText row={row} />}
        </p>
        <div className="stage__actions">
          {play ? (
            <Link
              className="btn btn--play btn--lg"
              to={`/play/${play.playFileId}`}
              style={{ '--at': play.durationSec ? play.positionSec / play.durationSec : 0 } as React.CSSProperties}
            >
              <Icon name="play" size={20} />
              {play.positionSec > 0 ? '继续播放' : '播放'}
            </Link>
          ) : (
            <RowAction row={row} />
          )}
          <Link className="btn btn--ghost btn--lg" to={`/works/${work.id}`}>
            作品页
          </Link>
        </div>
      </div>

      {ready.length > 1 && (
        <div className="stage__strip" role="radiogroup" aria-label="现在能看的番" ref={strip} onKeyDown={onKeyDown}>
          {ready.map((r) => (
            <button
              key={r.work.id}
              type="button"
              role="radio"
              aria-checked={r === row}
              aria-label={r.work.titleCn}
              title={r.work.titleCn}
              tabIndex={r === row ? 0 : -1}
              className="stage__pick"
              onClick={() => setPicked(r.work.id)}
            >
              <Poster src={r.work.coverUrl} title={r.work.titleCn} accent={r.work.accentColor} />
            </button>
          ))}
        </div>
      )}
    </section>
  )
}

function StageEpisode({ row: { play } }: { row: FollowRow }) {
  if (!play) return null
  const left = play.durationSec - play.positionSec
  return (
    <>
      <span className="stage__num num">{epNumber(play.episode?.epNo ?? play.firstEpNo)}</span>
      <span className="stage__name clamp-1">{play.episode?.title || ep(play.firstEpNo)}</span>
      {play.positionSec > 0 && left > 0 && <span className="stage__left">剩 {formatDuration(left)}</span>}
      {play.count > 1 && <span className="stage__left">共 {play.count} 集能看</span>}
    </>
  )
}

function EmptyStage({ data, rows }: { data: HomePayload; rows: FollowRow[] }) {
  const { catalog, catalogEmpty } = data
  const reduce = useReducedMotion()
  if (catalogEmpty) {
    return (
      <section className="stage stage--empty">
        <div className="stage__body">
          <h1 className="stage__title display">{catalog.running ? '正在同步放送表' : '还没有放送表'}</h1>
          {catalog.running ? (
            <p className="stage__ep stage__ep--busy" role="status">
              <span className="notice__dot notice__dot--busy" aria-hidden />
              {catalog.progress}
            </p>
          ) : (
            <>
              {catalog.lastErr && <p className="stage__ep">{catalog.lastErr}</p>}
              <div className="stage__actions">
                <Link className="btn btn--primary btn--lg" to="/settings/sources">
                  去同步
                </Link>
              </div>
            </>
          )}
        </div>
      </section>
    )
  }
  return (
    <section className="stage stage--empty">
      <div className="stage__body">
        <h1 className="stage__title display">{rows.length ? '都看完了' : '还没有在追的番'}</h1>
        <div className="stage__actions">
          {rows.length ? (
            <Link className="btn btn--primary btn--lg" to="/library">
              去媒体库挑
            </Link>
          ) : (
            <button
              type="button"
              className="btn btn--primary btn--lg"
              onClick={() =>
                document.getElementById('week-title')?.scrollIntoView({ behavior: reduce ? 'instant' : 'smooth' })
              }
            >
              看放送表
            </button>
          )}
        </div>
      </div>
    </section>
  )
}

function Notices({ data }: { data: HomePayload }) {
  const failing = data.failing ?? []
  const syncing = data.catalog.running && !data.catalogEmpty // 还是空库时，舞台上已经在说了
  if (!syncing && !data.pendingCount && !failing.length && !data.archiveError) return null
  return (
    <div className="notices">
      {syncing && (
        <div className="notice" role="status">
          <span className="notice__dot notice__dot--busy" aria-hidden />
          正在同步放送表{data.catalog.progress ? `（${data.catalog.progress}）` : ''}…
        </div>
      )}
      {data.pendingCount > 0 && (
        <Link className="notice notice--action" to="/pending">
          <span className="notice__dot" aria-hidden />
          {data.pendingCount} 部番没对上蜜柑番剧，查不到更新
          <Icon name="chevron-right" size={16} />
        </Link>
      )}
      {data.archiveError && (
        <Link className="notice notice--danger notice--action" to="/settings/storage" title={data.archiveError}>
          <span className="notice__dot" aria-hidden />
          归档目录没挂上，视频暂时放不了
          <Icon name="chevron-right" size={16} />
        </Link>
      )}
      {failing.length > 0 && (
        <Link className="notice notice--danger notice--action" to="/settings/network">
          <span className="notice__dot" aria-hidden />
          {failing
            .slice(0, 2)
            .map((f) => `${f.name}${f.viaProxy ? '经代理' : ''}不可达`)
            .join('；')}
          {failing.length > 2 ? ` 等 ${failing.length} 个数据源` : ''}
          <Icon name="chevron-right" size={16} />
        </Link>
      )}
    </div>
  )
}

// ---- 追番：一部一行，灯串对齐，扫一眼就知道哪部有得看 ----

function Follow({ data, rows, fresh }: { data: HomePayload; rows: FollowRow[]; fresh: Set<number> }) {
  const qc = useQueryClient()
  const toast = useToast()
  const refresh = useMutation({
    mutationFn: api.refreshTracker,
    onSuccess: (r) => {
      toast.push(r.queued ? '开始检测字幕组更新…' : '已经在检测了')
      setTimeout(() => qc.invalidateQueries({ queryKey: ['home'] }), 800)
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const [all, setAll] = usePageState('followAll', false)
  const { tracker } = data
  const checked = tracker.lastAt && !tracker.lastAt.startsWith('0001')
  if (rows.length === 0) return null

  return (
    <section className="follow" aria-labelledby="follow-title">
      <header className="section__head">
        <h2 className="section__title" id="follow-title">
          在追
        </h2>
        <button
          type="button"
          className="btn btn--subtle btn--sm"
          onClick={() => refresh.mutate()}
          disabled={tracker.running || refresh.isPending}
        >
          <Icon name="refresh" size={16} />
          {tracker.running ? '检测中…' : checked ? `${relativeTime(tracker.lastAt)}检测过` : '检测更新'}
        </button>
      </header>
      <ul className="rows">
        {(all ? rows : rows.slice(0, FOLLOW_ROWS)).map((r) => (
          <li key={r.work.id} className={`row row--${r.kind}`}>
            <WithCollectionMenu work={r.work}>
              <article className="row__body">
                <Link className="row__link" to={workLink(r)} aria-label={r.work.titleCn}>
                  <span className="row__cover" data-zoom={`work-${r.work.id}`}>
                    <Poster src={r.work.coverUrl} title={r.work.titleCn} accent={r.work.accentColor} />
                  </span>
                  <span className="row__text">
                    <span className="row__title">
                      <span className="clamp-2">{r.work.titleCn}</span>
                      {fresh.has(r.work.id) && <span className="row__new">新</span>}
                    </span>
                    <span className="row__status clamp-1">
                      <StatusText row={r} />
                    </span>
                  </span>
                  <Lights lights={r.work.lights} partial={r.play?.durationSec ? r.play.positionSec / r.play.durationSec : undefined} />
                </Link>
                <span className="row__action">
                  <RowAction row={r} />
                </span>
              </article>
            </WithCollectionMenu>
          </li>
        ))}
      </ul>
      {!all && rows.length > FOLLOW_ROWS && (
        <button type="button" className="btn btn--ghost follow__all" onClick={() => setAll(true)}>
          显示全部 {rows.length} 部
        </button>
      )}
    </section>
  )
}

/** 点进作品页时，把这一行说的那几集标出来 */
function workLink({ work, play, updates, waiting }: FollowRow): string {
  const ids = (play ?? updates ?? waiting)?.episodeIds
  return `/works/${work.id}${ids?.length ? `?eps=${ids.join(',')}` : ''}`
}

function StatusText({ row }: { row: FollowRow }) {
  const { kind, work, play, updates, waiting } = row
  switch (kind) {
    case 'play': {
      if (!play) return null
      const left = play.durationSec - play.positionSec
      // 放哪一集写在播放键上，这里只说播放键没说的
      const facts = [
        play.positionSec > 0 && left > 0 && `剩 ${formatDuration(left)}`,
        play.count > 1 && `${play.count} 集能看`,
        updates && (updates.downloading > 0 ? `${updates.downloading} 集下载中` : `另有 ${updates.count} 集能下载`),
      ].filter(Boolean)
      return <>{facts.join('，') || play.episode?.title || ep(play.firstEpNo)}</>
    }
    case 'loading':
      return <>{updates && `${ep(updates.firstEpNo)}下载中 ${wholePercent(updates.taskPct)}%`}</>
    case 'get':
      return <>{updates && `${ep(updates.firstEpNo)}${updates.count > 1 ? '起' : ''}有字幕${work.subgroupPref ? `，${work.subgroupPref}` : ''}`}</>
    case 'wait': {
      if (!waiting) return null
      const days = daysSince(waiting.since)
      return (
        <>
          {ep(waiting.firstEpNo)}
          {days > 0 ? `放送 ${days} 天了` : '刚放送'}
          {waiting.otherGroups > 0 ? `，${work.subgroupPref}还没发，别的组有` : '，还没有字幕'}
        </>
      )
    }
    case 'soon': {
      const next = work.stat.latestAiredEp + 1
      return <>{work.stat.latestWatchedEp > 0 ? `追平了，等${ep(next)}` : `等${ep(next)}`}</>
    }
    case 'done':
      return <>{work.stat.totalMain} 话都看完了</>
  }
}

function RowAction({ row }: { row: FollowRow }) {
  const { kind, work, play, updates, waiting } = row
  const { status } = useCollection(work)
  switch (kind) {
    case 'play':
      return play ? (
        <Link className="playbtn" to={`/play/${play.playFileId}`} aria-label={`播放 ${work.titleCn} ${ep(play.episode?.epNo ?? play.firstEpNo)}`}>
          <Icon name="play" size={16} />
          <span className="num">{epNumber(play.episode?.epNo ?? play.firstEpNo)}</span>
        </Link>
      ) : null
    case 'loading':
      return (
        <Link className="loading" to="/tasks" aria-label="查看下载">
          <span className="meter">
            <span className="meter__fill" style={{ width: `${pct(updates?.taskPct ?? 0, 1)}%` }} />
          </span>
          <span className="num">{wholePercent(updates?.taskPct ?? 0)}%</span>
        </Link>
      )
    case 'get':
      return updates ? <GetButton work={work} episodeIds={updates.episodeIds} /> : null
    case 'wait':
      return waiting && waiting.otherGroups > 0 ? (
        <Link className="btn btn--ghost btn--sm" to={`/works/${work.id}?eps=${waiting.episodeIds.join(',')}&get=${waiting.episodeIds[0]}`}>
          换个组
        </Link>
      ) : null
    case 'soon':
      return <span className="row__when">{formatWhen(work.stat.nextAirAt) || (work.weekday > 0 ? WEEKDAYS[work.weekday] : '')}</span>
    case 'done':
      return (
        <button type="button" className="btn btn--subtle btn--sm" onClick={() => status.mutate('collect')}>
          标为看过
        </button>
      )
  }
}

/** 选过字幕组的直接下；没选过的去作品页挑，挑完以后就不用再选。 */
function GetButton({ work, episodeIds }: { work: Work; episodeIds: number[] }) {
  const qc = useQueryClient()
  const toast = useToast()
  const navigate = useNavigate()
  const get = useMutation({
    mutationFn: async () => {
      const { episodes } = await api.work(work.id)
      const items = episodes
        .filter((e) => episodeIds.includes(e.id) && !e.files.length)
        .flatMap((e) => {
          const r = e.releases.find((x) => x.subgroup === work.subgroupPref)
          return r ? [{ episodeId: e.id, releaseId: r.id }] : []
        })
      if (items.length === 0) throw new Error('这几集只有合集，请到作品页下载')
      return api.createTasks(work.id, items)
    },
    onSuccess: (r) => {
      if (r.created > 0) toast.push(`已加入下载：${r.created} 集`, 'success', { label: '查看', onClick: () => navigate('/tasks') })
      if (r.failed > 0) toast.push(`${r.failed} 集没能加入下载：${r.error}`, 'error')
      for (const key of ['home', 'tasks']) void qc.invalidateQueries({ queryKey: [key] })
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const label = `下载 ${episodeIds.length} 集`
  if (!work.subgroupPref) {
    return (
      <Link
        className="btn btn--ghost btn--sm"
        to={`/works/${work.id}?eps=${episodeIds.join(',')}&get=${episodeIds.length > 1 ? 'all' : episodeIds[0]}`}
      >
        {label}
      </Link>
    )
  }
  return (
    <button type="button" className="btn btn--ghost btn--sm" disabled={get.isPending} onClick={() => get.mutate()}>
      {label}
    </button>
  )
}

// ---- 放送表：一周七栏放在追的番，点哪天下面就列出那天全部放送 ----

function dateOf(today: string, offset: number): string {
  const [y, m, d] = today.split('-').map(Number)
  return String(new Date(y, m - 1, d + offset).getDate())
}

function Week({ data }: { data: HomePayload }) {
  const [picked, setPicked] = usePageState<number | null>('weekday', null)
  const day = picked ?? data.todayWeekday
  const mine = (all: Work[]) =>
    all
      .filter((w) => w.collection === 'doing' || w.collection === 'wish')
      .toSorted((a, b) => (a.airTime || '99').localeCompare(b.airTime || '99'))
  const works = data.week.find((d) => d.weekday === day)?.works ?? []
  if (data.catalogEmpty) return null

  return (
    <section className="week" aria-labelledby="week-title">
      <header className="section__head">
        <h2 className="section__title" id="week-title">
          放送表
        </h2>
      </header>
      <div className="week__days" role="tablist" aria-label="星期">
        {data.week.map((d) => {
          const today = d.weekday === data.todayWeekday
          return (
            <div key={d.weekday} className={`day ${d.weekday === day ? 'day--on' : ''} ${today ? 'day--today' : ''}`}>
              <button
                type="button"
                role="tab"
                aria-selected={d.weekday === day}
                aria-label={`${WEEKDAYS[d.weekday]}${today ? '（今天）' : ''}，${d.works.length} 部`}
                className="day__head"
                onClick={() => setPicked(d.weekday)}
              >
                <span className="day__date num">{dateOf(data.todayDate, d.weekday - data.todayWeekday)}</span>
                <span className="day__name">{today ? '今天' : WEEKDAYS[d.weekday]}</span>
              </button>
              <div className="day__mine">
                {mine(d.works).map((w) => (
                  <WithCollectionMenu key={w.id} work={w}>
                    <Link className="slot" to={`/works/${w.id}`} title={w.titleCn}>
                      <span className="slot__cover" data-zoom={`work-${w.id}`}>
                        <Poster src={w.coverUrl} title={w.titleCn} accent={w.accentColor} />
                      </span>
                      <span className="slot__text">
                        <span className="slot__time num">{w.airTime || '—'}</span>
                        <span className="slot__title clamp-2">{w.titleCn}</span>
                      </span>
                      {countCells(w.lights.cells).r || countCells(w.lights.cells).p ? <span className="slot__lit" aria-label="有能看的" /> : null}
                    </Link>
                  </WithCollectionMenu>
                ))}
              </div>
            </div>
          )
        })}
      </div>
      {works.length === 0 ? (
        <p className="week__none">{WEEKDAYS[day]}没有放送</p>
      ) : (
        <div className="week__grid" role="tabpanel" aria-label={WEEKDAYS[day]} key={day}>
          {works.map((w) => (
            <WorkCard
              key={w.id}
              work={w}
              corner={w.airTime}
              note={w.stat.latestAiredEp > 0 ? `放送到${ep(w.stat.latestAiredEp)}` : '还没开播'}
            />
          ))}
        </div>
      )}
    </section>
  )
}
