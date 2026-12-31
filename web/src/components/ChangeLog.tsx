import { useState } from 'react'
import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { ChangeItem, ChangeRecord } from '../api/types'
import { pad2 } from '../lib/format'
import { Icon } from './Icon'
import { LoadMore } from './LoadMore'
import { useToast } from './Toast'

const TOOLS: Record<string, string> = {
  update_metadata: '修改标题和简介',
  set_mikan: '更换蜜柑番剧',
  assign_series: '修改所属系列',
  undo_changes: '撤销修改',
  fill_metadata: '补齐元数据',
  verify_files: '检查文件',
  backup: '备份',
}
const FIELDS: Record<string, string> = { title: '标题', summary: '简介', mikan: '蜜柑番剧', series: '系列' }
/** 超过这么多字就先收起 */
const LONG = 90

export function when(iso: string) {
  const d = new Date(iso)
  const day = `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  return d.getFullYear() === new Date().getFullYear() ? day : `${d.getFullYear()}-${day}`
}

type RowProps = {
  object: string
  field: string
  before: string
  after: string
  /** 改的是哪个文件 */
  file?: string
  undone?: boolean
  children?: React.ReactNode
}

/** 一项改动：哪一集的什么，从什么改成什么。children 是右边的按钮。 */
export function ChangeRow({ object, field, before, after, file, undone, children }: RowProps) {
  const [open, setOpen] = useState(false)
  const long = before.length + after.length > LONG
  const fold = long && !open ? 'clamp-2' : ''
  return (
    <li className={`change__row ${undone ? 'change__row--undone' : ''}`}>
      <div className="change__what">
        {object && <span className="change__object">{object}</span>}
        <span className="dim change__field">{field}</span>
      </div>
      <div className={`change__diff ${long ? 'change__diff--long' : ''}`}>
        <span className={`change__before ${fold}`}>{before || '空'}</span>
        <span className="change__arrow" role="img" aria-label="改成">
          <Icon name={long ? 'chevron-down' : 'chevron-right'} size={13} />
        </span>
        <span className={fold}>{after || '空'}</span>
        {file && <span className="change__file note">{file}</span>}
      </div>
      <div className="change__acts">
        {long && (
          <button type="button" className="btn btn--subtle btn--sm" onClick={() => setOpen(!open)} aria-expanded={open}>
            {open ? '收起' : '展开'}
          </button>
        )}
        {children}
      </div>
    </li>
  )
}

type Undo = { onUndo: () => void; busy: boolean }

function Row({ change: c, onUndo, busy }: { change: ChangeItem } & Undo) {
  return (
    <ChangeRow object={c.object} field={FIELDS[c.field] ?? c.field} before={c.before} after={c.after} undone={!!c.undoneAt}>
      {c.undoneAt ? (
        <span className="note change__done">已撤销</span>
      ) : (
        <button type="button" className="btn btn--subtle btn--sm" onClick={onUndo} disabled={busy}>
          撤销
        </button>
      )}
    </ChangeRow>
  )
}

function Record({ record: r, onUndo, busy, onUndoOne }: { record: ChangeRecord; onUndoOne: (id: number) => void } & Undo) {
  const left = r.changes.filter((c) => !c.undoneAt).length
  const note = r.error || (r.changes.length === 0 ? r.result : '')
  return (
    <section className="card change">
      <div className="change__head">
        <span className="mono dim">{when(r.at)}</span>
        <span>
          {r.source}
          {r.model && ` · ${r.model}`}
        </span>
        <span className="dim">{TOOLS[r.tool] ?? r.tool}</span>
        {r.status === 'failed' && <span className="chip change__failed">失败</span>}
        {r.status === 'running' && <span className="chip">进行中</span>}
        {left > 1 && (
          <button type="button" className="btn btn--subtle btn--sm change__all" onClick={onUndo} disabled={busy}>
            全部撤销
          </button>
        )}
      </div>
      {(r.prompt || r.reason) && <p className="change__reason">{r.prompt || r.reason}</p>}
      {note && <p className="note change__note">{note}</p>}
      {r.changes.length > 0 && (
        <ul className="change__list">
          {r.changes.map((c) => (
            <Row key={c.id} change={c} onUndo={() => onUndoOne(c.id)} busy={busy} />
          ))}
        </ul>
      )}
    </section>
  )
}

/** 日志页的「修改记录」：AI 改了什么、为什么改，都能撤销。 */
export function ChangeLog() {
  const qc = useQueryClient()
  const toast = useToast()
  const { data, error, isPending, hasNextPage, isFetchingNextPage, fetchNextPage } = useInfiniteQuery({
    queryKey: ['changes'],
    queryFn: ({ pageParam }) => api.changes(pageParam),
    initialPageParam: 0,
    getNextPageParam: (last) => (last.more ? last.calls[last.calls.length - 1].id : undefined),
    refetchInterval: 10_000,
  })
  const undo = useMutation({
    mutationFn: (t: { call?: number; change?: number }) =>
      t.call ? api.undoCall(t.call) : api.undoChange(t.change ?? 0),
    onSuccess: (r) => {
      if (r.conflicts?.length) toast.push(r.conflicts.join('；'), 'error')
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
    // 标题、系列在各个页面都会显示，一起重新取
    onSettled: () => qc.invalidateQueries(),
  })

  if (isPending) return <div className="skeleton change__skeleton" />
  if (error && !data) return <div className="logs__empty">{error.message}</div>
  const records = data.pages.flatMap((p) => p.calls)
  if (records.length === 0) return <div className="logs__empty">还没有修改记录</div>
  return (
    <div className="changes">
      {records.map((r) => (
        <Record
          key={r.id}
          record={r}
          busy={undo.isPending}
          onUndo={() => undo.mutate({ call: r.id })}
          onUndoOne={(id) => undo.mutate({ change: id })}
        />
      ))}
      {hasNextPage && !isFetchingNextPage && <LoadMore key={records.length} onReach={() => void fetchNextPage()} />}
    </div>
  )
}
