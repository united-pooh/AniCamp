import { useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../../api/client'
import { useToast } from '../../components/Toast'
import { formatBytes, relativeTime } from '../../lib/format'
import { daysLeft, groupTrash } from '../../lib/trash'

/** 回收站：删掉的视频先放在这里，到期自动清。空的时候整块不显示。 */
export function TrashCard() {
  const toast = useToast()
  const qc = useQueryClient()
  const [confirm, setConfirm] = useState(false)
  const { data } = useQuery({ queryKey: ['trash'], queryFn: api.trash })
  const groups = useMemo(() => groupTrash(data?.files ?? []), [data])
  const fail = (e: Error) => toast.push(e.message, 'error')
  const restore = useMutation({
    mutationFn: api.restoreTrash,
    onSuccess: (r) => {
      if (r.restored) toast.push(`恢复了 ${r.restored} 个文件`, 'success')
      if (r.error) toast.push(r.error, 'error')
    },
    onError: fail,
    onSettled: () => qc.invalidateQueries(),
  })
  const empty = useMutation({
    mutationFn: api.emptyTrash,
    onSuccess: (r) => toast.push(`腾出 ${formatBytes(r.freed)}`, 'success'),
    onError: fail,
    onSettled: () => {
      setConfirm(false)
      void qc.invalidateQueries({ queryKey: ['trash'] })
    },
  })

  if (!data || groups.length === 0) return null
  const busy = restore.isPending || empty.isPending
  const total = groups.reduce((n, g) => n + g.bytes, 0)

  return (
    <section className="card">
      <div className="fcheck__head">
        <h2 className="card__title">回收站</h2>
        <span className="note num">{formatBytes(total)}</span>
      </div>
      <ul className="fcheck__list">
        {groups.map((g) => (
          <li key={g.key} className="fcheck__row">
            <div className="fcheck__main">
              {g.title}
              <span className="dim">
                {' '}
                · {g.ids.length === 1 ? g.name : `${g.ids.length} 个文件`} · {formatBytes(g.bytes)}
              </span>
              <span className="fcheck__path">
                {relativeTime(g.deletedAt)}删除 · 还留 {daysLeft(g.deletedAt, data.keepDays)} 天
              </span>
            </div>
            <div className="fcheck__actions">
              <button type="button" className="btn btn--subtle btn--sm" disabled={busy} onClick={() => restore.mutate(g.ids)}>
                恢复
              </button>
            </div>
          </li>
        ))}
      </ul>
      <div className="settings__row">
        <button
          type="button"
          className="btn btn--subtle btn--sm"
          disabled={busy}
          onClick={() => restore.mutate(groups.flatMap((g) => g.ids))}
        >
          全部恢复
        </button>
        {confirm ? (
          <button type="button" className="btn btn--danger btn--sm" disabled={busy} onClick={() => empty.mutate()}>
            {empty.isPending ? '清空中…' : '确认清空，不能恢复'}
          </button>
        ) : (
          <button type="button" className="btn btn--subtle btn--sm" disabled={busy} onClick={() => setConfirm(true)}>
            清空回收站…
          </button>
        )}
      </div>
    </section>
  )
}
