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
import { Poster } from '../components/Poster'
import { SearchBox } from '../components/SearchBox'
import { Select } from '../components/Select'
import { useToast } from '../components/Toast'
import { epLabel, epNumber, formatBytes, formatDuration, relativeTime, statusLabel, wholePercent } from '../lib/format'
import { EXIT, SPRING } from '../lib/motion'
import { usePageState } from '../lib/pageMemory'
import { BULK_FITS, addedSince, groupByWork, inStatus, sortTasks } from '../lib/taskList'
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

const ACT = {
  pause: { kind: 'pause', icon: 'pause', label: '暂停' },
  resume: { kind: 'resume', icon: 'play', label: '继续' },
  retry: { kind: 'retry', icon: 'refresh', label: '重试' },
} as const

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

  const row = (t: Task) => {
    const running = t.status === 'downloading' || t.status === 'waiting'
    const act = running ? ACT.pause : t.status === 'paused' ? ACT.resume : t.status === 'failed' ? ACT.retry : null
    const left = t.status === 'downloading' && t.speedBps > 0 ? (t.totalBytes - t.downloadedBytes) / t.speedBps : 0
    const label = t.isCollection ? '合集' : t.episodeType === 0 ? epNumber(t.episodeNo) : epLabel(t.episodeType, t.episodeNo)
    return (
      <article key={t.id} className={`task ${selected.has(t.id) ? 'task--picked' : ''}`} title={t.savePath}>
        <label className="check task__check">
          <input type="checkbox" checked={selected.has(t.id)} onChange={() => toggle(t.id)} aria-label={`选中 ${t.logicalName}`} />
        </label>
        <span className={`task__no ${t.isCollection ? 'task__no--pack' : 'num'}`}>{label}</span>
        <span className="task__main">
          <Link className="task__name clamp-1" to={`/works/${t.workId}?eps=${t.episodeId}`}>
            {t.episodeTitle || t.isCollection ? (
              <Highlight text={t.isCollection ? t.logicalName : t.episodeTitle} search={search} />
            ) : (
              `第 ${label} 话`
            )}
          </Link>
          <span className="task__sub clamp-1">
            <Highlight text={t.subgroup} search={search} /> <Highlight text={t.resolution} search={search} />
            {t.totalBytes > 0 && ` · ${formatBytes(t.totalBytes)}`}
          </span>
        </span>
        <span className="task__state">
          {t.status === 'completed' ? (
            <span>{relativeTime(t.updatedAt)}</span>
          ) : t.status === 'failed' ? (
            <span className="task__failed">失败</span>
          ) : (
            <>
              <span>
                {statusLabel(t.status)}
                {t.status === 'downloading' && t.speedBps > 0 && ` ${formatBytes(t.speedBps)}/s`}
              </span>
              <span className="num">
                {wholePercent(t.progress)}%{left > 0 && ` · 剩 ${formatDuration(left)}`}
              </span>
              <span className="meter">
                <span className="meter__fill" style={{ width: `${wholePercent(t.progress)}%` }} />
              </span>
            </>
          )}
        </span>
        <span className="task__actions">
          {act && (
            <button
              type="button"
              className="icon-btn"
              aria-label={`${act.label} ${t.logicalName}`}
              data-tip={act.label}
              onClick={() => op.mutate({ id: t.id, kind: act.kind })}
            >
              <Icon name={act.icon} size={20} />
            </button>
          )}
          <button
            type="button"
            className="icon-btn"
            aria-label={`删除 ${t.logicalName}`}
            data-tip="删除"
            data-tip-align="end"
            onClick={() => askDelete([t])}
          >
            <Icon name="trash" size={20} />
          </button>
        </span>
        {t.error && <span className="task__error">{t.error}</span>}
      </article>
    )
  }

  const group = (list: Task[]) => {
    const { workId, workTitle, coverUrl } = list[0]
    const ids = list.map((t) => t.id)
    const on = ids.filter((id) => selected.has(id)).length
    return (
      <section key={workId} className="taskgroup" aria-label={workTitle}>
        <header className="taskgroup__head">
          <label className="check task__check">
            <input
              type="checkbox"
              checked={on === ids.length}
              ref={(el) => {
                if (el) el.indeterminate = on > 0 && on < ids.length
              }}
              onChange={(e) =>
                setSelected((cur) => {
                  const next = new Set(cur)
                  for (const id of ids) {
                    if (e.target.checked) next.add(id)
                    else next.delete(id)
                  }
                  return next
                })
              }
              aria-label={`选中《${workTitle}》的全部任务`}
            />
          </label>
          <Link className="taskgroup__cover" to={`/works/${workId}`} data-zoom={`work-${workId}`} tabIndex={-1} aria-hidden>
            <Poster src={coverUrl} title={workTitle} />
          </Link>
          <Link className="taskgroup__title clamp-1" to={`/works/${workId}`}>
            <Highlight text={workTitle} search={search} />
          </Link>
          {list.length > 1 && <span className="taskgroup__count">{list.length} 个</span>}
        </header>
        {list.map(row)}
      </section>
    )
  }

  return (
    <div className="page tasks">
      <header className="page__head">
        <h1 className="page__title">下载</h1>
      </header>

      <div className="tasks__bar">
        <SearchBox
          value={q}
          onChange={setQ}
          options={options}
          onOptionsChange={setOptions}
          invalid={search.invalid}
          placeholder="搜索番名、字幕组"
          label="搜索下载"
        />
        <Select value={since} onChange={setSince} options={SINCE} aria-label="添加时间" />
        <Select value={sort} onChange={setSort} options={SORTS} aria-label="排序" />
      </div>

      <Pills
        label="下载状态"
        items={STATUSES.map((s) => ({ ...s, count: matched.filter((t) => inStatus(t, s.key)).length }))}
        value={status}
        onChange={setStatus}
      />

      {isLoading && <div className="skeleton" style={{ height: 120 }} />}

      {!isLoading && !search.invalid && visible.length === 0 && (
        <div className="empty">
          <p className="empty__title">{filtered ? '没有匹配的下载' : '没有下载'}</p>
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
          <div className="taskgroups">{groupByWork(visible).map(group)}</div>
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
              <Icon name="close" />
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
