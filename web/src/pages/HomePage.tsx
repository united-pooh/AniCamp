import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { BoardCard, HomePayload, Work } from '../api/types'
import { CardMedia } from '../components/CardMedia'
import { WithCollectionMenu } from '../components/CollectionMenu'
import { Icon } from '../components/Icon'
import { Pills } from '../components/Pills'
import { Poster } from '../components/Poster'
import { Rail } from '../components/Rail'
import { SearchResults } from '../components/SearchResults'
import { useToast } from '../components/Toast'
import { formatDuration, relativeTime, WEEKDAYS } from '../lib/format'
import { usePageState } from '../lib/pageMemory'
import { homeQuery } from '../lib/pageQueries'

type GroupKey = 'continue' | 'ready' | 'updates' | 'waiting'

// 「我的追番」四组，能马上做的在前（§8.3）
const GROUPS: { key: GroupKey; title: string }[] = [
  { key: 'continue', title: '继续观看' },
  { key: 'ready', title: '待看' },
  { key: 'updates', title: '有更新' },
  { key: 'waiting', title: '等字幕' },
]

const epText = (n: number) => `第 ${Number.isInteger(n) ? n : n.toFixed(1)} 话`

function daysSince(iso: string): number {
  const t = new Date(iso).getTime()
  if (!iso || Number.isNaN(t) || t <= 0) return 0
  return Math.max(0, Math.floor((Date.now() - t) / 86400000))
}

function cardLine(group: GroupKey, c: BoardCard): string {
  switch (group) {
    case 'continue':
      return `看到${epText(c.firstEpNo)} · 剩 ${formatDuration(Math.max(0, c.durationSec - c.positionSec))}`
    case 'ready':
      return c.count > 1 ? `${epText(c.firstEpNo)}起 · 共 ${c.count} 集` : epText(c.firstEpNo)
    case 'updates':
      if (c.downloading > 0) return `下载中 ${Math.round(c.taskPct * 100)}%`
      return c.work.subgroupPref ? `${c.work.subgroupPref} 已发布` : `${epText(c.firstEpNo)}已有字幕组发布`
    case 'waiting': {
      const d = daysSince(c.since)
      return `${epText(c.firstEpNo)}已播出${d > 0 ? ` · 已等 ${d} 天` : ''}`
    }
  }
}

function BoardPoster({ group, card, isNew }: { group: GroupKey; card: BoardCard; isNew: boolean }) {
  const w = card.work
  const extra = group === 'waiting' && card.otherGroups > 0 ? `其他组已发布 ${card.otherGroups} 个，可先下` : ''
  return (
    <WithCollectionMenu work={w}>
      <Link
        className="workcard bcard"
        to={`/works/${w.id}?eps=${card.episodeIds.join(',')}`}
        aria-label={`${w.titleCn}，${GROUPS.find((g) => g.key === group)?.title} ${card.count} 集${isNew ? '，新' : ''}`}
      >
        <CardMedia zoom={`work-${w.id}`}>
          <Poster src={w.coverUrl} title={w.titleCn} accent={w.accentColor} ratio="poster">
            <span className="badge badge--corner">{card.count} 集</span>
            {isNew && <span className="bcard__new">新</span>}
            {group === 'updates' && card.downloading > 0 && (
              <span className="workcard__bar" aria-hidden>
                <span className="workcard__fill" style={{ width: `${Math.round(card.taskPct * 100)}%` }} />
              </span>
            )}
          </Poster>
        </CardMedia>
        <div className="workcard__meta">
          <span className="workcard__title clamp-2">{w.titleCn}</span>
          <span className="workcard__sub dim">{cardLine(group, card)}</span>
          {extra && <span className="bcard__hint">{extra}</span>}
        </div>
      </Link>
    </WithCollectionMenu>
  )
}

function CalendarPoster({ work }: { work: Work }) {
  const doing = work.collection === 'doing'
  const aired = work.stat.latestAiredEp
  return (
    <WithCollectionMenu work={work}>
      <Link className="workcard" to={`/works/${work.id}`} aria-label={work.titleCn}>
        <CardMedia zoom={`work-${work.id}`}>
          <Poster src={work.coverUrl} title={work.titleCn} accent={work.accentColor} ratio="poster">
            {doing && <span className="badge badge--follow">在看</span>}
            {work.favorite && (
              <span className="badge badge--fav" aria-label="最爱">
                ♥
              </span>
            )}
          </Poster>
        </CardMedia>
        <div className="workcard__meta">
          <span className="workcard__title clamp-2">{work.titleCn}</span>
          <span className="workcard__sub dim">
            {work.airTime ? `${work.airTime} · ` : ''}
            {aired > 0 ? `更新至${epText(aired)}` : '尚未开播'}
          </span>
          {doing && (
            <span className="workcard__sub">
              {work.stat.latestWatchedEp > 0 ? `看到${epText(work.stat.latestWatchedEp)}` : '还没开始看'}
            </span>
          )}
        </div>
      </Link>
    </WithCollectionMenu>
  )
}

function Notices({ data }: { data: HomePayload }) {
  const failing = data.failing ?? []
  return (
    <>
      {data.catalog.running && (
        <div className="notice" role="status">
          <span className="notice__dot notice__dot--busy" aria-hidden />
          正在同步放送表{data.catalog.progress ? `（${data.catalog.progress}）` : ''}…
        </div>
      )}
      {data.pendingCount > 0 && (
        <Link className="notice notice--action" to="/pending">
          <span className="notice__dot" aria-hidden />
          <span className="notice__text">
            {data.pendingCount} 部番没对上蜜柑番剧，查不到更新
          </span>
          <span className="notice__go">去处理 →</span>
        </Link>
      )}
      {failing.length > 0 && (
        <Link className="notice notice--danger notice--action" to="/settings/network">
          <span className="notice__dot" aria-hidden />
          <span className="notice__text">
            {failing
              .slice(0, 2)
              .map((f) => `${f.name}${f.viaProxy ? '经代理' : ''}不可达`)
              .join('；')}
            {failing.length > 2 ? ` 等 ${failing.length} 个数据源` : ''}
          </span>
          <span className="notice__go">查看 →</span>
        </Link>
      )}
    </>
  )
}

function HomeSkeleton() {
  return (
    <>
      <div className="skeleton" style={{ height: 32, width: 180, marginBottom: 20 }} />
      <div className="skeleton" style={{ height: 260 }} />
    </>
  )
}

export function HomePage() {
  const { data } = useQuery({
    ...homeQuery(),
    refetchInterval: (q) => {
      const d = q.state.data
      return d && (d.tracker.running || d.catalog.running) ? 4000 : 60000
    },
  })

  // 「新」标记：本次打开时是新的就一直显示到离开页面；看过一眼就上报（下次不再是新）。
  const [newKeys, setNewKeys] = useState<Set<string>>(new Set())
  const acked = useRef(false)
  useEffect(() => {
    if (!data) return
    const keys = new Set(newKeys)
    let changed = false
    for (const g of GROUPS) {
      for (const c of data.board[g.key]) {
        const k = `${g.key}:${c.workId}`
        if (c.isNew && !keys.has(k)) {
          keys.add(k)
          changed = true
        }
      }
    }
    if (changed) setNewKeys(keys)
    if (!acked.current) {
      acked.current = true
      void api.homeSeen(data.generatedAt)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data])

  const [q, setQ] = usePageState('q', '')
  const [keyword, setKeyword] = useState(q.trim())
  const [composing, setComposing] = useState(false)
  useEffect(() => {
    if (composing) return // 拼音还没选字
    const next = q.trim()
    const t = window.setTimeout(() => setKeyword(next), next ? 250 : 0)
    return () => window.clearTimeout(t)
  }, [q, composing])

  return (
    <div className="page home">
      <div className="library__search home__search">
        <Icon name="search" size={16} />
        <input
          className="input"
          type="search"
          placeholder="番名、系列、声优、制作人员"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onCompositionStart={() => setComposing(true)}
          onCompositionEnd={() => setComposing(false)}
          aria-label="搜索番、系列和人物"
        />
      </div>
      {keyword ? <SearchResults keyword={keyword} /> : data ? <Board data={data} newKeys={newKeys} /> : <HomeSkeleton />}
    </div>
  )
}

function Board({ data, newKeys }: { data: HomePayload; newKeys: Set<string> }) {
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

  const [weekday, setWeekday] = usePageState<number | null>('weekday', null)

  const day = weekday ?? data.todayWeekday
  const dayWorks = data.week.find((d) => d.weekday === day)?.works ?? []
  const total = GROUPS.reduce((n, g) => n + data.board[g.key].length, 0)
  const tracker = data.tracker

  return (
    <>
      <header className="page__head">
        <div>
          <h1 className="page__title">我的追番</h1>
          <p className="page__sub">
            {tracker.running
              ? '正在检测字幕组更新…'
              : tracker.lastAt && !tracker.lastAt.startsWith('0001')
                ? `上次检测 ${relativeTime(tracker.lastAt)}${tracker.newReleases > 0 ? ` · 新发布 ${tracker.newReleases} 条` : ''}`
                : '还没检测过字幕组更新'}
          </p>
        </div>
        <button
          type="button"
          className="btn btn--subtle"
          onClick={() => refresh.mutate()}
          disabled={tracker.running || refresh.isPending}
        >
          <Icon name="tasks" size={15} />
          {tracker.running ? '检测中…' : '立即刷新'}
        </button>
      </header>

      <Notices data={data} />

      {total === 0 ? (
        <div className="allcaught">
          <span className="allcaught__mark" aria-hidden>
            ✓
          </span>
          都看完了
        </div>
      ) : (
        GROUPS.map((g) => {
          const cards = data.board[g.key]
          if (cards.length === 0) return null
          return (
            <Rail key={g.key} title={g.title} subtitle={`${cards.length} 部`} className="rail--board">
              {cards.map((c) => (
                <BoardPoster key={c.workId} group={g.key} card={c} isNew={newKeys.has(`${g.key}:${c.workId}`)} />
              ))}
            </Rail>
          )
        })
      )}

      <section className="calendar" aria-labelledby="calendar-title">
        <header className="rail__head">
          <div className="rail__titles">
            <h2 className="rail__title" id="calendar-title">
              放送日历
            </h2>
          </div>
        </header>
        <Pills
          tabs
          label="星期"
          items={data.week.map((d) => ({
            key: d.weekday,
            label: `${WEEKDAYS[d.weekday]}${d.weekday === data.todayWeekday ? ' · 今天' : ''}`,
            count: d.works.length,
          }))}
          value={day}
          onChange={setWeekday}
        />
        {dayWorks.length === 0 ? (
          <div className="empty">
            <p className="empty__title">
              {data.catalogEmpty ? '还没有放送数据' : `${WEEKDAYS[day]}没有放送`}
            </p>
            {data.catalogEmpty && !data.catalog.running && (
              <p>{data.catalog.lastErr || '可以在「设置 → 数据源」里同步'}</p>
            )}
          </div>
        ) : (
          <div className="calendar__grid" role="tabpanel">
            {dayWorks.map((w) => (
              <CalendarPoster key={w.id} work={w} />
            ))}
          </div>
        )}
      </section>
    </>
  )
}
