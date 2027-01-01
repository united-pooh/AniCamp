import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import type { RefObject } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { UseMutationResult } from '@tanstack/react-query'
import { Link, useLocation } from 'react-router-dom'
import { AnimatePresence, motion } from 'framer-motion'
import { api } from '../api/client'
import { episodeAsks, episodePageName, otherAsks, pageRef, seriesAsks, workAsks } from '../lib/ask'
import type { Ask, PageRef } from '../lib/ask'
import { applyUpdate, parseChatText } from '../lib/chat'
import type { Chat, ChatItem, ChatState, ChatUpdate, Span } from '../lib/chat'
import { EXIT, SPRING } from '../lib/motion'
import { episodeQuery, seriesQuery, workQuery } from '../lib/pageQueries'
import { isPhone } from '../lib/screen'
import { AssistantFace } from './AssistantFace'
import { ChangeRow } from './ChangeLog'
import { Icon } from './Icon'
import { useSubject } from './SubjectSheet'
import { useToast } from './Toast'

const RETRY = 3000
const MODEL_PAGE = '/settings/assistant'
/** 离底部这么近就算在看最新的，来了新内容继续往下跟 */
const NEAR = 60

/**
 * 面板开着，或者还在回答时，跟服务器保持连接；对话都在服务器上，重新连上会先收到全部内容。
 * 第一次连上时服务器才发对话编号：connected 之前发消息会进到另一段对话里，看不到回答。
 */
function useChat(open: boolean) {
  const qc = useQueryClient()
  const [chat, setChat] = useState<Chat>({ state: 'idle', items: [] })
  const [loaded, setLoaded] = useState(false)
  const [{ connected, markConnected }] = useState(() => {
    let markConnected = () => {}
    const connected = new Promise<void>((resolve) => (markConnected = resolve))
    return { connected, markConnected }
  })
  const active = open || chat.state !== 'idle'
  useEffect(() => {
    if (!active) return
    let es: EventSource
    let timer: ReturnType<typeof setTimeout> | undefined
    const connect = () => {
      es = new EventSource('/api/v1/assistant/stream')
      es.onmessage = (ev) => {
        const u = JSON.parse(ev.data as string) as ChatUpdate
        markConnected()
        setLoaded(true)
        setChat((cur) => applyUpdate(cur, u))
        const changed = u.items.some((it) => it.kind === 'changes' && (it.state === 'applied' || it.state === 'failed'))
        // 助手改过的标题、系列在各个页面都会显示
        if (!u.full && (changed || u.state === 'idle')) void qc.invalidateQueries()
      }
      es.onerror = () => {
        es.close()
        timer = setTimeout(connect, RETRY)
      }
    }
    connect()
    return () => {
      es.close()
      clearTimeout(timer)
    }
  }, [active, qc, markConnected])
  return { chat, loaded, connected }
}

type OpenPage = { ref: PageRef; name: string }

/** 现在开着哪一页、在这一页上值得问什么。用的是页面自己取好的数据，不另外发请求。 */
function useOpenPage(failed: number): { page: OpenPage | null; asks: Ask[] } {
  const { pathname } = useLocation()
  const ref = pageRef(pathname)
  const id = (kind: PageRef['kind']) => (ref?.kind === kind ? ref.id : 0)
  const work = useQuery({ ...workQuery(id('work')), enabled: false }).data
  const episode = useQuery({ ...episodeQuery(id('episode')), enabled: false }).data
  const series = useQuery({ ...seriesQuery(id('series')), enabled: false }).data
  if (ref?.kind === 'work' && work) return { page: { ref, name: work.work.titleCn }, asks: workAsks(work) }
  if (ref?.kind === 'episode' && episode) return { page: { ref, name: episodePageName(episode) }, asks: episodeAsks(episode) }
  if (ref?.kind === 'series' && series) return { page: { ref, name: series.name }, asks: seriesAsks(series.works.length) }
  return { page: null, asks: ref ? [] : otherAsks(pathname, failed) }
}

function Line({ parts }: { parts: Span[] }) {
  const openSubject = useSubject()
  return parts.map((s, i) => {
    if (s.to?.startsWith('/subjects/')) {
      const bgmId = Number(s.to.split('/')[2])
      return (
        <button key={i} type="button" className="assistant__link" onClick={() => openSubject({ bgmId, title: s.text })}>
          {s.text}
        </button>
      )
    }
    if (s.to) {
      return (
        <Link key={i} to={s.to}>
          {s.text}
        </Link>
      )
    }
    if (s.style === 'bold') return <strong key={i}>{s.text}</strong>
    if (s.style === 'code') return <code key={i}>{s.text}</code>
    return <span key={i}>{s.text}</span>
  })
}

function Answer({ text }: { text: string }) {
  return (
    <div className="assistant__answer">
      {parseChatText(text).map((b, i) => {
        if (b.kind === 'code') return <pre key={i}>{b.text}</pre>
        const lines = b.lines.map((parts, n) => (b.kind === 'list' ? <li key={n}><Line parts={parts} /></li> : <p key={n}><Line parts={parts} /></p>))
        if (b.kind === 'text') return <div key={i}>{lines}</div>
        return b.start === null ? <ul key={i}>{lines}</ul> : <ol key={i} start={b.start}>{lines}</ol>
      })}
    </div>
  )
}

const RESULT: Partial<Record<NonNullable<ChatItem['state']>, string>> = {
  running: '应用中…',
  applied: '已应用',
  cancelled: '没有应用',
  failed: '没有全部改成',
}

function Changes({ item, index }: { item: ChatItem; index: number }) {
  const toast = useToast()
  const decide = useMutation({
    mutationFn: (apply: boolean) => api.assistantConfirm(index, item.version ?? 0, apply),
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const changes = item.changes ?? []
  return (
    <section className="assistant__changes" aria-label="改动">
      <ul className="change__list">
        {changes.map((c, i) => (
          <ChangeRow key={i} object={c.object} field={c.field} before={c.before} after={c.after} />
        ))}
      </ul>
      {item.text && <p className={`assistant__note ${item.state === 'failed' ? 'assistant__note--failed' : ''}`}>{item.text}</p>}
      <div className="assistant__decide">
        {item.state === 'waiting' ? (
          <>
            <button type="button" className="btn btn--subtle btn--sm" onClick={() => decide.mutate(false)} disabled={decide.isPending}>
              取消
            </button>
            <button type="button" className="btn btn--primary btn--sm" onClick={() => decide.mutate(true)} disabled={decide.isPending}>
              应用 {changes.length} 项
            </button>
          </>
        ) : (
          <span className="note">{item.state && RESULT[item.state]}</span>
        )}
      </div>
    </section>
  )
}

function Item({ item, index, page }: { item: ChatItem; index: number; page?: string }) {
  switch (item.kind) {
    case 'user':
      return (
        <div className="assistant__mine">
          {page && <span className="assistant__about">{page}</span>}
          <p>{item.text}</p>
        </div>
      )
    case 'text':
      return <Answer text={item.text ?? ''} />
    case 'changes':
      return <Changes item={item} index={index} />
    case 'tool':
      return (
        <p className="assistant__tool">
          {item.text}
          {item.state === 'failed' && '（失败）'}
        </p>
      )
    case 'note':
      return <p className={`assistant__note ${item.state === 'failed' ? 'assistant__note--failed' : ''}`}>{item.text}</p>
  }
}

type Send = UseMutationResult<{ ok: boolean }, Error, string>
type Input = RefObject<HTMLTextAreaElement | null>

/** 手机上不自动聚焦，免得键盘一弹出来就挡住对话 */
const focusInput = (input: Input) => {
  if (matchMedia('(pointer: fine)').matches) input.current?.focus({ preventScroll: true })
}

type ComposerProps = {
  input: Input
  state: ChatState
  send: Send
  page: OpenPage | null
  about: boolean
  setAbout: (on: boolean) => void
}

function Composer({ input, state, send, page, about, setAbout }: ComposerProps) {
  const toast = useToast()
  const [text, setText] = useState('')
  const stop = useMutation({ mutationFn: api.assistantStop, onError: (e: Error) => toast.push(e.message, 'error') })
  const submit = () => {
    if (text.trim() && state !== 'running' && !send.isPending) send.mutate(text, { onSuccess: () => setText('') })
  }

  useLayoutEffect(() => {
    const el = input.current!
    el.style.height = 'auto'
    el.style.height = `${el.scrollHeight}px`
  }, [text, input])
  useEffect(() => focusInput(input), [input])

  return (
    <form
      className="askbox"
      onSubmit={(e) => {
        e.preventDefault()
        submit()
      }}
    >
      <textarea
        ref={input}
        className="askbox__input"
        rows={1}
        maxLength={4000}
        value={text}
        placeholder="问问助手"
        aria-label="问问助手"
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          // 输入法选字时的回车不能当成发送
          if (e.key !== 'Enter' || e.shiftKey || e.nativeEvent.isComposing || e.keyCode === 229) return
          e.preventDefault()
          submit()
        }}
      />
      <div className="askbox__bar">
        {page && (
          <button type="button" className="askbox__page" aria-pressed={about} aria-label={`带上这一页：${page.name}`} onClick={() => setAbout(!about)}>
            {!about && <Icon name="plus" size={16} />}
            <span>{page.name}</span>
            {about && <Icon name="close" size={16} />}
          </button>
        )}
        {state === 'running' ? (
          <button type="button" className="askbox__send" aria-label="停止" onClick={() => stop.mutate()} disabled={stop.isPending}>
            <Icon name="stop" size={20} />
          </button>
        ) : (
          <button type="submit" className="askbox__send" aria-label="发送" disabled={!text.trim() || send.isPending}>
            <Icon name="arrow-up" size={20} />
          </button>
        )}
      </div>
    </form>
  )
}

function Asks({ asks, busy, onAsk }: { asks: Ask[]; busy: boolean; onAsk: (text: string) => void }) {
  return (
    <div className="assistant__blank">
      <AssistantFace size={64} />
      <h3 className="assistant__hello">要我做点什么？</h3>
      <ul className="asks">
        {asks.map((a) => (
          <li key={a.label}>
            <button type="button" className="asks__item" onClick={() => onAsk(a.ask)} disabled={busy}>
              <Icon name={a.icon} size={20} />
              {a.label}
            </button>
          </li>
        ))}
      </ul>
    </div>
  )
}

function NoModel({ onLeave }: { onLeave: () => void }) {
  const here = useLocation().pathname === MODEL_PAGE
  return (
    <div className="assistant__blank assistant__blank--setup">
      <AssistantFace size={64} />
      <h3 className="assistant__hello">还没接上 AI 模型</h3>
      {!here && (
        <Link className="btn btn--primary" to={MODEL_PAGE} onClick={() => isPhone() && onLeave()}>
          去填写
        </Link>
      )}
    </div>
  )
}

type Props = {
  open: boolean
  /** 填没填模型；还在取设置时是 undefined */
  configured: boolean | undefined
  failedTasks: number
  onClose: () => void
  onState: (s: ChatState) => void
}

/** 聊天助手：从右侧滑出，手机上占满屏幕。不挡住页面，可以边看边聊；知道现在开着哪一页。 */
export function Assistant({ open, configured, failedTasks, onClose, onState }: Props) {
  const toast = useToast()
  const { chat, loaded, connected } = useChat(open && !!configured)
  const { page, asks } = useOpenPage(failedTasks)
  const key = page && `${page.ref.kind}-${page.ref.id}`
  // 说了「不带这一页」只管这一页，换一页又带上
  const [skipped, setSkipped] = useState<string | null>(null)
  const about = key !== null && skipped !== key
  const list = useRef<HTMLDivElement>(null)
  const input = useRef<HTMLTextAreaElement>(null)
  const follow = useRef(true)
  const onError = (e: Error) => toast.push(e.message, 'error')
  const fresh = useMutation({ mutationFn: api.assistantNew, onError })
  const send = useMutation({
    mutationFn: (text: string) => connected.then(() => api.assistantSend(text, about && page ? page.ref : null)),
    onError,
  })
  const last = chat.items[chat.items.length - 1]
  useEffect(() => onState(chat.state), [chat.state, onState])
  useLayoutEffect(() => {
    if (last?.kind === 'user') follow.current = true
    if (list.current && follow.current) list.current.scrollTop = list.current.scrollHeight
  }, [chat, last, open])

  let from: string | undefined
  return (
    <AnimatePresence initial={false}>
      {open && (
        <motion.aside
          className="assistant"
          role="dialog"
          aria-label="助手"
          initial={{ x: '100%' }}
          animate={{ x: 0 }}
          exit={{ x: '100%', transition: EXIT.sheet }}
          transition={SPRING.collapse}
          onKeyDown={(e) => {
            if (e.key === 'Escape' && !e.nativeEvent.isComposing) onClose()
          }}
        >
          <header className="assistant__head">
            <AssistantFace size={26} busy={chat.state === 'running'} />
            <h2 className="assistant__title">助手</h2>
            {chat.items.length > 0 && (
              <button
                type="button"
                className="icon-btn"
                data-tip="新对话"
                data-tip-side="bottom"
                aria-label="新对话"
                onClick={() => {
                  fresh.mutate()
                  focusInput(input)
                }}
                disabled={fresh.isPending}
              >
                <Icon name="chat-plus" size={20} />
              </button>
            )}
            <button type="button" className="icon-btn" data-tip="收起" data-tip-side="bottom" data-tip-align="end" onClick={onClose} aria-label="收起">
              <Icon name="collapse-right" size={20} />
            </button>
          </header>
          {configured === false && <NoModel onLeave={onClose} />}
          {configured && (
            <>
              {loaded && chat.items.length === 0 && (
                <Asks
                  asks={asks}
                  busy={send.isPending}
                  onAsk={(text) => {
                    send.mutate(text)
                    focusInput(input)
                  }}
                />
              )}
              <div
                className="assistant__list"
                ref={list}
                role="log"
                aria-label="对话"
                hidden={chat.items.length === 0}
                onClick={(e) => {
                  // 手机上面板占满屏，要看别的页面得先收起来
                  if ((e.target as Element).closest('a') && isPhone()) onClose()
                }}
                onScroll={(e) => {
                  const el = e.currentTarget
                  follow.current = el.scrollHeight - el.scrollTop - el.clientHeight < NEAR
                }}
              >
                {chat.items.map((it, i) => {
                  // 和上一句说的是同一页就不重复写
                  const changed = it.kind === 'user' && it.page !== from
                  if (it.kind === 'user') from = it.page
                  return <Item key={i} item={it} index={i} page={changed ? it.page : undefined} />
                })}
                {chat.state === 'running' && last?.kind !== 'text' && <span className="assistant__busy" role="img" aria-label="正在回答" />}
              </div>
              <Composer input={input} state={chat.state} send={send} page={page} about={about} setAbout={(on) => setSkipped(on ? null : key)} />
            </>
          )}
        </motion.aside>
      )}
    </AnimatePresence>
  )
}
