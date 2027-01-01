import { useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api/client'
import type { LogEntry } from '../api/types'
import { ChangeLog } from '../components/ChangeLog'
import { Pills } from '../components/Pills'
import { Select } from '../components/Select'
import { useAuth } from '../lib/auth'

const MAX_KEEP = 3000
/** 用户在页面上做的操作都记在这个模块下 */
const OP_MOD = 'action'
const LEVELS: { value: LogEntry['level'] | 'ALL'; label: string }[] = [
  { value: 'ALL', label: '所有级别' },
  { value: 'INFO', label: 'INFO 及以上' },
  { value: 'WARN', label: 'WARN 及以上' },
  { value: 'ERROR', label: '只看 ERROR' },
]
const RANK: Record<LogEntry['level'], number> = { DEBUG: 0, INFO: 1, WARN: 2, ERROR: 3 }

function stamp(iso: string) {
  const d = new Date(iso)
  const p = (n: number, w = 2) => String(n).padStart(w, '0')
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`
}

function matches(e: LogEntry, q: string) {
  if (!q) return true
  const needle = q.toLowerCase()
  return (
    `${e.mod} ${e.msg}`.toLowerCase().includes(needle) ||
    e.attrs.some((a) => `${a.k}=${a.v}`.toLowerCase().includes(needle))
  )
}

/** 把命中搜索词的片段包上高亮底色（不区分大小写）。 */
function Hit({ text, q }: { text: string; q: string }) {
  if (!q) return <>{text}</>
  const needle = q.toLowerCase()
  const lower = text.toLowerCase()
  const parts: React.ReactNode[] = []
  let from = 0
  for (let at = lower.indexOf(needle); at !== -1; at = lower.indexOf(needle, from)) {
    if (at > from) parts.push(text.slice(from, at))
    parts.push(
      <mark key={at} className="logline__hit">
        {text.slice(at, at + needle.length)}
      </mark>,
    )
    from = at + needle.length
  }
  parts.push(text.slice(from))
  return <>{parts}</>
}

/** 筛选条件在本次浏览器会话里记住，切走再回来不用重新选。 */
function useSessionState<T extends string>(key: string, initial: T) {
  const [v, setV] = useState<T>(() => (sessionStorage.getItem(key) as T | null) ?? initial)
  const set = (next: T) => {
    setV(next)
    sessionStorage.setItem(key, next)
  }
  return [v, set] as const
}

export function LogsPage() {
  const [entries, setEntries] = useState<LogEntry[]>([])
  const [live, setLive] = useState(false)
  const [level, setLevel] = useSessionState<(typeof LEVELS)[number]['value']>('logs.level', 'ALL')
  const [query, setQuery] = useSessionState<string>('logs.query', '')
  const [scope, setScope] = useSessionState<'all' | 'ops' | 'changes'>('logs.scope', 'all')
  const { user } = useAuth()
  const showChanges = scope === 'changes'
  const mod = scope === 'ops' ? OP_MOD : ''
  const [follow, setFollow] = useState(true)
  const lastSeq = useRef(0)
  const box = useRef<HTMLDivElement>(null)

  // 先拉一屏历史，再接实时推送；断线后带着最后一条的序号重连，不丢也不重复
  useEffect(() => {
    if (showChanges) return
    let closed = false
    let es: EventSource | null = null
    let timer: ReturnType<typeof setTimeout> | undefined

    const append = (batch: LogEntry[]) => {
      if (batch.length === 0) return
      lastSeq.current = batch[batch.length - 1].seq
      setEntries((cur) => [...cur, ...batch].slice(-MAX_KEEP))
    }
    const connect = () => {
      es = new EventSource(`/api/v1/logs/stream?since=${lastSeq.current}&mod=${mod}`)
      es.onopen = () => setLive(true)
      es.onmessage = (ev) => append([JSON.parse(ev.data) as LogEntry])
      es.onerror = () => {
        setLive(false)
        es?.close()
        if (!closed) timer = setTimeout(connect, 3000)
      }
    }
    api
      .logs(mod)
      .then((r) => {
        if (closed) return
        setEntries(r.entries)
        lastSeq.current = r.lastSeq
        connect()
      })
      .catch(() => {
        if (!closed) timer = setTimeout(connect, 3000)
      })
    return () => {
      closed = true
      es?.close()
      if (timer) clearTimeout(timer)
    }
  }, [mod, showChanges])

  const shown = useMemo(
    () => entries.filter((e) => (level === 'ALL' || RANK[e.level] >= RANK[level]) && matches(e, query)),
    [entries, level, query],
  )

  useEffect(() => {
    const el = box.current
    if (follow && el) el.scrollTop = el.scrollHeight
  }, [shown, follow])

  const onScroll = () => {
    const el = box.current
    if (!el) return
    setFollow(el.scrollHeight - el.scrollTop - el.clientHeight < 24)
  }

  return (
    <div className="page">
      <header className="page__head">
        <h1 className="page__title">日志</h1>
      </header>

      <div className="logs__bar">
        <Pills
          tabs
          label="日志范围"
          items={[
            { key: 'all', label: '全部日志' },
            { key: 'ops', label: '只看操作' },
            ...(user?.isAdmin ? [{ key: 'changes' as const, label: '改动记录' }] : []),
          ]}
          value={scope}
          onChange={setScope}
        />
        {!showChanges && (
          <>
            <Select size="sm" aria-label="日志级别" value={level} onChange={setLevel} options={LEVELS} />
            <input
              className="input input--sm logs__search"
              type="search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="搜索模块、内容或字段"
              aria-label="搜索日志"
            />
            <div className="logs__actions">
              <span className="note logs__live">
                <span className={`probe__dot ${live ? 'probe__dot--ok' : ''}`} aria-hidden />
                {live ? '实时' : '重连中'}
              </span>
              <button type="button" className="btn btn--subtle btn--sm" onClick={() => setEntries([])}>
                清屏
              </button>
              <a className="btn btn--ghost btn--sm" href="/api/v1/logs/export" download>
                导出
              </a>
            </div>
          </>
        )}
      </div>

      {showChanges ? (
        <ChangeLog />
      ) : (
        <>
          <div className="logs" ref={box} onScroll={onScroll} role="log" aria-live="off" tabIndex={0}>
            {shown.length === 0 && <div className="logs__empty">暂时没有日志</div>}
            {shown.map((e) => (
              <div key={e.seq} className={`logline logline--${e.level.toLowerCase()}`}>
                <span className="logline__time">{stamp(e.time)}</span>
                <span className="logline__level">{e.level}</span>
                {e.mod && (
                  <span className="logline__mod">
                    <Hit text={e.mod} q={query} />
                  </span>
                )}
                <span className="logline__msg">
                  <Hit text={e.msg} q={query} />
                </span>
                {e.attrs.map((a) => (
                  <span key={a.k} className="logline__attr">
                    <span className="logline__k">
                      <Hit text={`${a.k}=`} q={query} />
                    </span>
                    <Hit text={a.v} q={query} />
                  </span>
                ))}
              </div>
            ))}
          </div>
          {!follow && (
            <div className="logs__foot">
              <button type="button" className="btn btn--ghost btn--sm" onClick={() => setFollow(true)}>
                回到最新
              </button>
            </div>
          )}
        </>
      )}
    </div>
  )
}
