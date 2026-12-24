import { useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api/client'
import type { LogEntry } from '../api/types'

const MAX_KEEP = 3000
const LEVELS: { key: LogEntry['level'] | 'ALL'; label: string }[] = [
  { key: 'ALL', label: '全部' },
  { key: 'INFO', label: 'INFO+' },
  { key: 'WARN', label: 'WARN+' },
  { key: 'ERROR', label: 'ERROR' },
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
  const [level, setLevel] = useSessionState<(typeof LEVELS)[number]['key']>('logs.level', 'ALL')
  const [query, setQuery] = useSessionState<string>('logs.query', '')
  const [follow, setFollow] = useState(true)
  const lastSeq = useRef(0)
  const box = useRef<HTMLDivElement>(null)

  // 先拉一屏历史，再接实时推送；断线后带着最后一条的序号重连，不丢也不重复
  useEffect(() => {
    let closed = false
    let es: EventSource | null = null
    let timer: ReturnType<typeof setTimeout> | undefined

    const append = (batch: LogEntry[]) => {
      if (batch.length === 0) return
      lastSeq.current = batch[batch.length - 1].seq
      setEntries((cur) => [...cur, ...batch].slice(-MAX_KEEP))
    }
    const connect = () => {
      es = new EventSource(`/api/v1/logs/stream?since=${lastSeq.current}`)
      es.onopen = () => setLive(true)
      es.onmessage = (ev) => append([JSON.parse(ev.data) as LogEntry])
      es.onerror = () => {
        setLive(false)
        es?.close()
        if (!closed) timer = setTimeout(connect, 3000)
      }
    }
    api
      .logs(500)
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
  }, [])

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
        <div>
          <h1 className="page__title">日志</h1>
          <p className="page__sub">服务端的实时日志，所有登录用户可看。写入前已去掉密码、token 和密钥；完整的日志文件可以导出。</p>
        </div>
      </header>

      <div className="logs__bar">
        <div className="pills" role="tablist" aria-label="日志级别">
          {LEVELS.map((l) => (
            <button
              key={l.key}
              type="button"
              role="tab"
              aria-selected={level === l.key}
              className={`pill ${level === l.key ? 'pill--active' : ''}`}
              onClick={() => setLevel(l.key)}
            >
              {l.label}
            </button>
          ))}
        </div>
        <input
          className="input logs__search"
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
            导出日志文件
          </a>
        </div>
      </div>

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
    </div>
  )
}
