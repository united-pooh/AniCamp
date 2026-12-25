import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { AnimatePresence, motion } from 'framer-motion'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { BulkOp, Task } from '../api/types'
import { DeleteTasksSheet } from '../components/DeleteTasksSheet'
import { Highlight } from '../components/Highlight'
import { Icon } from '../components/Icon'
import { Pills } from '../components/Pills'
import { SearchBox } from '../components/SearchBox'
import { Select } from '../components/Select'
import { useToast } from '../components/Toast'
import { formatBytes, formatDuration, statusLabel } from '../lib/format'
import { EXIT, SPRING } from '../lib/motion'
import { usePageState } from '../lib/pageMemory'
import { BULK_FITS, addedSince, inStatus, sortTasks } from '../lib/taskList'
import type { Since, Sort, StatusFilter } from '../lib/taskList'
import { NO_OPTIONS, compileSearch, matchesFields } from '../lib/textSearch'

const STATUSES: { key: StatusFilter; label: string }[] = [
  { key: 'open', label: '未完成' },
  { key: 'active', label: '进行中' },
  { key: 'failed', label: '失败' },
  { key: 'done', label: '已完成' },
]

const SINCE: { value: Since; label: string }[] = [
  { value: 'any', label: '不限时间' },
  { value: 'today', label: '今天添加' },
  { value: 'week', label: '最近 7 天' },
  { value: 'month', label: '最近 30 天' },
]

const SORTS: { value: Sort; label: string }[] = [
  { value: 'newest', label: '最新添加' },
  { value: 'oldest', label: '最早添加' },
  { value: 'progress-desc', label: '进度从高到低' },
  { value: 'progress-asc', label: '进度从低到高' },
]

const BULK_BUTTONS: { op: keyof typeof BULK_FITS; label: string }[] = [
  { op: 'pause', label: '暂停' },
  { op: 'resume', label: '继续' },
  { op: 'retry', label: '重试' },
]

export function TasksPage() {
  const qc = useQueryClient()
  const toast = useToast()
  const [q, setQ] = usePageState('q', '')
  const [options, setOptions] = usePageState('options', NO_OPTIONS)
  const [status, setStatus] = usePageState<StatusFilter>('status', 'open')
  const [since, setSince] = usePageState<Since>('since', 'any')
  const [sort, setSort] = usePageState<Sort>('sort', 'newest')
  const [selected, setSelected] = useState<ReadonlySet<number>>(new Set())
  const [deleting, setDeleting] = useState<{ open: boolean; tasks: Task[] }>({ open: false, tasks: [] })

  const { data, isLoading } = useQuery({
    queryKey: ['tasks'],
    queryFn: () => api.tasks(),
    refetchInterval: 2000,
  })

  const op = useMutation({
    mutationFn: ({ id, kind }: { id: number; kind: 'pause' | 'resume' | 'retry' }) =>
      api.taskOp(id, kind),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['tasks'] }),
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  const bulk = useMutation({
    mutationFn: ({ kind, ids }: { kind: BulkOp; ids: number[] }) => api.bulkTasks(kind, ids),
    // 等列表刷新完才算结束，按钮在这之前一直禁用，连点不会重复提交
    onSuccess: async (r, { kind }) => {
      if (r.failed > 0) toast.push(`${r.failed} 个任务操作失败：${r.error}`, 'error')
      if (kind === 'dismiss' || kind === 'delete') {
        if (r.done > 0) toast.push(kind === 'delete' ? `已删除 ${r.done} 个任务和文件` : `已移除 ${r.done} 个任务`)
        setDeleting((d) => ({ ...d, open: false }))
        qc.invalidateQueries({ queryKey: ['home'] })
      }
      await qc.invalidateQueries({ queryKey: ['tasks'] })
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  const tasks = useMemo(() => data?.tasks ?? [], [data])
  const search = useMemo(() => compileSearch(q, options), [q, options])
  const matched = useMemo(() => {
    const now = new Date()
    return tasks.filter(
      (t) =>
        addedSince(t, since, now) &&
        matchesFields(search, [t.logicalName, t.workTitle, t.episodeTitle, t.subgroup, t.resolution]),
    )
  }, [tasks, since, search])
  const visible = useMemo(() => sortTasks(matched.filter((t) => inStatus(t, status)), sort), [matched, status, sort])

  // 只对看得见的任务动手：换了条件或下完离开列表的，勾选也一起去掉
  const picked = useMemo(() => visible.filter((t) => selected.has(t.id)), [visible, selected])
  useEffect(() => {
    if (picked.length !== selected.size) setSelected(new Set(picked.map((t) => t.id)))
  }, [picked, selected])

  const toggle = (id: number) =>
    setSelected((cur) => {
      const next = new Set(cur)
      if (!next.delete(id)) next.add(id)
      return next
    })
  const askDelete = (list: Task[]) => setDeleting({ open: true, tasks: list })
  const filtered = q.trim() !== '' || since !== 'any'

  const checkbox = (t: Task) => (
    <label className="check task__check">
      <input type="checkbox" checked={selected.has(t.id)} onChange={() => toggle(t.id)} aria-label={`选中 ${t.logicalName}`} />
    </label>
  )

  const name = (t: Task) => (
    <>
      <Highlight text={t.logicalName} search={search} />
      {t.isCollection && (
        <span className="chip" style={{ marginLeft: 8 }}>
          合集
        </span>
      )}
    </>
  )

  const origin = (t: Task) => (
    <>
      <Link to={`/works/${t.workId}`}>
        <Highlight text={t.workTitle} search={search} />
      </Link>
      {t.episodeTitle && (
        <>
          {' '}
          · <Highlight text={t.episodeTitle} search={search} />
        </>
      )}{' '}
      · <Highlight text={t.subgroup} search={search} /> <Highlight text={t.resolution} search={search} />
    </>
  )

  const card = (t: Task) => (
    <article key={t.id} className={`task ${selected.has(t.id) ? 'task--picked' : ''}`}>
      {checkbox(t)}
      <div>
        <div className="task__name">
          <span className={`statusdot statusdot--${t.status}`} aria-hidden />
          {name(t)}
        </div>
        <div className="task__sub">
          {origin(t)} · {t.downloader} · {statusLabel(t.status)}
          {t.status === 'downloading' && t.speedBps > 0 && ` · ${formatBytes(t.speedBps)}/s`}
          {t.totalBytes > 0 && ` · ${formatBytes(t.downloadedBytes)} / ${formatBytes(t.totalBytes)}`}
        </div>
        <div className="task__sub mono task__path" title={t.savePath}>
          {t.savePath}
        </div>
        <div className="task__meter">
          <div className="meter">
            <span
              className={`meter__fill ${t.status === 'downloading' ? 'meter__fill--dl' : ''}`}
              style={{ width: `${Math.round(t.progress * 100)}%` }}
            />
          </div>
        </div>
        {t.error && <div className="task__error">{t.error}</div>}
      </div>

      <div className="task__right">
        <span className="task__pct mono">
          {Math.round(t.progress * 100)}%
          {t.status === 'downloading' && t.speedBps > 0 && t.totalBytes > 0 && (
            <> · 剩 {formatDuration((t.totalBytes - t.downloadedBytes) / t.speedBps)}</>
          )}
        </span>
        <div className="task__actions">
          {(t.status === 'downloading' || t.status === 'waiting') && (
            <button
              type="button"
              className="btn btn--ghost btn--sm"
              onClick={() => op.mutate({ id: t.id, kind: 'pause' })}
            >
              暂停
            </button>
          )}
          {t.status === 'paused' && (
            <button
              type="button"
              className="btn btn--ghost btn--sm"
              onClick={() => op.mutate({ id: t.id, kind: 'resume' })}
            >
              继续
            </button>
          )}
          {t.status === 'failed' && (
            <button
              type="button"
              className="btn btn--ghost btn--sm"
              onClick={() => op.mutate({ id: t.id, kind: 'retry' })}
            >
              重试
            </button>
          )}
          <button type="button" className="btn btn--danger btn--sm" onClick={() => askDelete([t])}>
            删除
          </button>
        </div>
      </div>
    </article>
  )

  const row = (t: Task) => (
    <div key={t.id} className={`taskrow ${selected.has(t.id) ? 'taskrow--picked' : ''}`}>
      {checkbox(t)}
      <span className="statusdot statusdot--completed" aria-hidden />
      <span className="taskrow__name" title={t.logicalName}>
        {name(t)}
      </span>
      <span className="taskrow__meta dim">
        {origin(t)}
        {t.totalBytes > 0 && ` · ${formatBytes(t.totalBytes)}`}
      </span>
      <button type="button" className="btn btn--subtle btn--sm" onClick={() => askDelete([t])}>
        删除
      </button>
    </div>
  )

  return (
    <div className="page tasks">
      <header className="page__head">
        <div>
          <h1 className="page__title">任务</h1>
        </div>
      </header>

      <div className="tasks__bar">
        <SearchBox
          value={q}
          onChange={setQ}
          options={options}
          onOptionsChange={setOptions}
          invalid={search.invalid}
          placeholder="搜索番名、字幕组"
          label="搜索任务"
        />
        <Select value={since} onChange={setSince} options={SINCE} aria-label="添加时间" />
        <Select value={sort} onChange={setSort} options={SORTS} aria-label="排序" />
      </div>

      <Pills
        label="任务状态"
        items={STATUSES.map((s) => ({ ...s, count: matched.filter((t) => inStatus(t, s.key)).length }))}
        value={status}
        onChange={setStatus}
      />

      {isLoading && <div className="skeleton" style={{ height: 120 }} />}

      {!isLoading && !search.invalid && visible.length === 0 && (
        <div className="empty">
          <p className="empty__title">{filtered ? '没有匹配的任务' : '这里还没有任务'}</p>
        </div>
      )}

      {visible.length > 0 && (
        <>
          <label className="check tasks__all">
            <input
              type="checkbox"
              checked={picked.length === visible.length}
              ref={(el) => {
                if (el) el.indeterminate = picked.length > 0 && picked.length < visible.length
              }}
              onChange={(e) => setSelected(new Set(e.target.checked ? visible.map((t) => t.id) : []))}
            />
            全选
          </label>
          {status === 'done' ? (
            <div className="taskrows">{visible.map(row)}</div>
          ) : (
            <div className="tasklist">{visible.map(card)}</div>
          )}
        </>
      )}

      <AnimatePresence>
        {picked.length > 0 && (
          <motion.div
            className="bulkbar"
            role="region"
            aria-label="批量操作"
            initial={{ opacity: 0, y: 16 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: 16, transition: EXIT.menu }}
            transition={SPRING.menu}
          >
            <span className="bulkbar__count" aria-live="polite">
              已选 {picked.length}
            </span>
            <div className="bulkbar__ops">
              {BULK_BUTTONS.map((b) => {
                const ids = picked.filter(BULK_FITS[b.op]).map((t) => t.id)
                return (
                  <button
                    key={b.op}
                    type="button"
                    className="btn btn--ghost btn--sm"
                    disabled={ids.length === 0 || bulk.isPending}
                    onClick={() => bulk.mutate({ kind: b.op, ids })}
                  >
                    {b.label}
                    {ids.length > 0 && ` ${ids.length}`}
                  </button>
                )
              })}
              <button
                type="button"
                className="btn btn--danger btn--sm"
                disabled={bulk.isPending}
                onClick={() => askDelete(picked)}
              >
                删除 {picked.length}
              </button>
            </div>
            <button
              type="button"
              className="icon-btn"
              aria-label="取消选择"
              data-tip="取消选择"
              data-tip-align="end"
              onClick={() => setSelected(new Set())}
            >
              <Icon name="close" size={16} />
            </button>
          </motion.div>
        )}
      </AnimatePresence>

      <DeleteTasksSheet
        open={deleting.open}
        tasks={deleting.tasks}
        busy={bulk.isPending}
        onClose={() => setDeleting((d) => ({ ...d, open: false }))}
        onConfirm={(deleteFiles) =>
          bulk.mutate({ kind: deleteFiles ? 'delete' : 'dismiss', ids: deleting.tasks.map((t) => t.id) })
        }
      />
    </div>
  )
}
