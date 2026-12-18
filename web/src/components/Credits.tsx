import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'

/** 制作人员与角色声优（§7.1 详情区 staff / cast，来自 bgm）。 */
export function Credits({ workId }: { workId: number }) {
  const { data, isLoading, error } = useQuery({ queryKey: ['credits', workId], queryFn: () => api.credits(workId) })
  if (isLoading) return <div className="skeleton" style={{ height: 80 }} />
  if (error) return <p className="dim">{(error as Error).message}</p>
  if (!data || (data.staff.length === 0 && data.cast.length === 0)) return <p className="dim">bgm 上没有制作人员与角色信息。</p>
  return (
    <dl className="kv">
      {data.staff.map((p) => (
        <div key={p.relation + p.name} style={{ display: 'contents' }}>
          <dt>{p.relation}</dt>
          <dd>{p.name}</dd>
        </div>
      ))}
      {data.cast.map((c) => (
        <div key={c.character} style={{ display: 'contents' }}>
          <dt>{c.character}</dt>
          <dd>
            {c.actors.length ? `CV：${c.actors.join('、')}` : '—'}
            <span className="dim"> · {c.relation}</span>
          </dd>
        </div>
      ))}
    </dl>
  )
}
