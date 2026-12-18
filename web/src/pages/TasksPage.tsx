import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { Task } from '../api/types'
import { Sheet } from '../components/Sheet'
import { useToast } from '../components/Toast'
import { formatBytes, formatDuration, statusLabel } from '../lib/format'

type Filter = 'all' | 'active' | 'done' | 'failed'

const DONE_COLLAPSE_AT = 8

export function TasksPage() {
  const qc = useQueryClient()
  const toast = useToast()
  const [filter, setFilter] = useState<Filter>('all')
  const [confirmTask, setConfirmTask] = useState<Task | null>(null)
  const [doneOpen, setDoneOpen] = useState<boolean | null>(null)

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

  const del = useMutation({
    mutationFn: ({ id, deleteFiles }: { id: number; deleteFiles: boolean }) =>
      api.deleteTask(id, deleteFiles),
    onSuccess: () => {
      toast.push('任务已删除')
      setConfirmTask(null)
      qc.invalidateQueries({ queryKey: ['tasks'] })
      qc.invalidateQueries({ queryKey: ['home'] })
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  const tasks = data?.tasks ?? []
  const counts = useMemo(
    () => ({
      all: tasks.length,
      active: tasks.filter((t) => t.status !== 'completed' && t.status !== 'failed').length,
      done: tasks.filter((t) => t.status === 'completed').length,
      failed: tasks.filter((t) => t.status === 'failed').length,
    }),
    [tasks],
  )

  const visible = useMemo(() => {
    return tasks.filter((t) => {
      if (filter === 'active') return t.status === 'downloading' || t.status === 'waiting' || t.status === 'paused'
      if (filter === 'done') return t.status === 'completed'
      if (filter === 'failed') return t.status === 'failed'
      return true
    })
  }, [tasks, filter])

  // 进行中 / 失败用完整卡片；已完成折叠成紧凑行，免得历史记录淹没「现在在发生什么」。
  // 没有进行中的任务时历史就是页面全部内容，默认展开——否则整页只剩一行「已完成」。
  const running = visible.filter((t) => t.status !== 'completed')
  const done = visible.filter((t) => t.status === 'completed')
  const doneCollapsed =
    filter !== 'all' ? false : (doneOpen ?? (running.length > 0 && done.length > DONE_COLLAPSE_AT))

  const card = (t: Task) => (
    <article key={t.id} className="task">
      <div>
        <div className="task__name">
          <span className={`statusdot statusdot--${t.status}`} aria-hidden />
          {t.logicalName}
          {t.isCollection && (
            <span className="chip" style={{ marginLeft: 8 }}>
              合集
            </span>
          )}
        </div>
        <div className="task__sub">
          <Link to={`/works/${t.workId}`}>{t.workTitle}</Link> · {t.subgroup} {t.resolution} ·{' '}
          {t.downloader} · {statusLabel(t.status)}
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
          <button type="button" className="btn btn--danger btn--sm" onClick={() => setConfirmTask(t)}>
            删除
          </button>
        </div>
      </div>
    </article>
  )

  const row = (t: Task) => (
    <div key={t.id} className="taskrow">
      <span className="statusdot statusdot--completed" aria-hidden />
      <span className="taskrow__name" title={t.logicalName}>
        {t.logicalName}
        {t.isCollection && (
          <span className="chip" style={{ marginLeft: 8 }}>
            合集
          </span>
        )}
      </span>
      <span className="taskrow__meta dim">
        <Link to={`/works/${t.workId}`}>{t.workTitle}</Link> · {t.subgroup} {t.resolution}
        {t.totalBytes > 0 && ` · ${formatBytes(t.totalBytes)}`}
      </span>
      <button type="button" className="btn btn--subtle btn--sm" onClick={() => setConfirmTask(t)}>
        删除
      </button>
    </div>
  )

  return (
    <div className="page">
      <header className="page__head">
        <div>
          <h1 className="page__title">任务</h1>
          <p className="page__sub">下发到下载器的任务；归档路径在创建时就已确定。</p>
        </div>
      </header>

      <div className="pills" style={{ marginBottom: 18 }}>
        {(
          [
            ['all', '全部', counts.all],
            ['active', '进行中', counts.active],
            ['done', '已完成', counts.done],
            ['failed', '失败', counts.failed],
          ] as [Filter, string, number][]
        ).map(([key, label, n]) => (
          <button
            key={key}
            type="button"
            className={`pill ${filter === key ? 'pill--active' : ''}`}
            onClick={() => setFilter(key)}
          >
            {label}
            <span className="dim" style={{ marginLeft: 6 }}>
              {n}
            </span>
          </button>
        ))}
      </div>

      {isLoading && <div className="skeleton" style={{ height: 120 }} />}

      {!isLoading && visible.length === 0 && (
        <div className="empty">
          <p className="empty__title">这里还没有任务</p>
          <p>到作品详情页点选未下载的剧集即可下发。</p>
        </div>
      )}

      {running.length > 0 && <div className="tasklist">{running.map(card)}</div>}

      {done.length > 0 && (
        <section className="taskgroup">
          <button
            type="button"
            className="taskgroup__head"
            aria-expanded={!doneCollapsed}
            onClick={() => setDoneOpen(!doneCollapsed)}
          >
            <span className="taskgroup__title">已完成</span>
            <span className="dim">{done.length} 个</span>
            <span className="taskgroup__chev" aria-hidden>
              {doneCollapsed ? '展开' : '收起'}
            </span>
          </button>
          {!doneCollapsed && <div className="taskrows">{done.map(row)}</div>}
        </section>
      )}

      <Sheet
        open={!!confirmTask}
        onClose={() => setConfirmTask(null)}
        title="删除任务"
        subtitle={confirmTask?.logicalName}
        footer={
          <>
            <button type="button" className="btn btn--subtle" onClick={() => setConfirmTask(null)}>
              取消
            </button>
            <button
              type="button"
              className="btn btn--ghost"
              disabled={(confirmTask?.fileCount ?? 0) > 0}
              title={(confirmTask?.fileCount ?? 0) > 0 ? '这个任务已入库文件，不能只删任务' : undefined}
              onClick={() => confirmTask && del.mutate({ id: confirmTask.id, deleteFiles: false })}
            >
              只删任务
            </button>
            <button
              type="button"
              className="btn btn--danger"
              onClick={() => confirmTask && del.mutate({ id: confirmTask.id, deleteFiles: true })}
            >
              连同文件删除
            </button>
          </>
        }
      >
        {(confirmTask?.fileCount ?? 0) > 0 ? (
          <p className="dim">
            这个任务已入库 {confirmTask?.fileCount} 个文件。文件靠任务的归档路径定位，
            <strong>只删任务会让这些文件失去路径、播放失效</strong>；要清掉记录请连同文件一起删，
            或先在作品页删除对应版本。
          </p>
        ) : (
          <p className="dim">默认不删源文件（C8）。「连同文件删除」会删掉这个任务登记在索引里的文件，并同步更新 manifest。</p>
        )}
      </Sheet>
    </div>
  )
}
