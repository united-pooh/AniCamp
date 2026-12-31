import { useState } from 'react'
import { useInfiniteQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import type { Episode, HistoryRecord } from '../api/types'
import { epLabel } from '../lib/format'
import { ChangeRow, when } from './ChangeLog'
import { LoadMore } from './LoadMore'
import { Select } from './Select'

/** 一次操作改了很多项时先显示这么多 */
const FOLD = 6

function Record({ record: r }: { record: HistoryRecord }) {
  const [open, setOpen] = useState(false)
  const rest = r.changes.length - FOLD
  const shown = open || rest <= 1 ? r.changes : r.changes.slice(0, FOLD)
  return (
    <section className="card change">
      <div className="change__head">
        <span className="mono dim">{when(r.at)}</span>
        <span>{r.who}</span>
        <span className="dim">{r.what}</span>
      </div>
      <ul className="change__list">
        {shown.map((c, i) => (
          <ChangeRow key={i} {...c} />
        ))}
      </ul>
      {rest > 1 && (
        <button type="button" className="btn btn--subtle btn--sm" onClick={() => setOpen(!open)} aria-expanded={open}>
          {open ? '收起' : `还有 ${rest} 项`}
        </button>
      )}
    </section>
  )
}

/** 作品页的「改动记录」：谁在什么时候把这部番、这一集改成了什么。 */
export function WorkHistory({ workId, episodes }: { workId: number; episodes: Episode[] }) {
  const [episode, setEpisode] = useState(0)
  const { data, error, isPending, hasNextPage, isFetchingNextPage, fetchNextPage } = useInfiniteQuery({
    queryKey: ['history', workId, episode],
    queryFn: ({ pageParam }) => api.workHistory(workId, episode, pageParam),
    initialPageParam: 0,
    getNextPageParam: (last) => last.next || undefined,
    refetchInterval: 10_000,
  })
  const records = data?.pages.flatMap((p) => p.records) ?? []
  return (
    <div className="changes">
      {episodes.length > 1 && (
        <div className="changes__pick">
          <Select
            value={episode}
            options={[{ value: 0, label: '全部' }, ...episodes.map((e) => ({ value: e.id, label: e.type === 0 ? `第 ${e.epNo} 集` : epLabel(e.type, e.epNo) }))]}
            onChange={setEpisode}
            aria-label="看哪一集的改动"
          />
        </div>
      )}
      {isPending && <div className="skeleton change__skeleton" />}
      {error && !data && <p className="dim">{error.message}</p>}
      {data && records.length === 0 && !hasNextPage && <p className="dim">还没有改动记录</p>}
      {records.map((r) => (
        <Record key={r.id} record={r} />
      ))}
      {hasNextPage && !isFetchingNextPage && <LoadMore key={data?.pages.length} onReach={() => void fetchNextPage()} />}
    </div>
  )
}
