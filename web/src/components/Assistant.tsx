import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { AnimatePresence, motion } from 'framer-motion'
import { api } from '../api/client'
import { applyUpdate, parseChatText } from '../lib/chat'
import type { Chat, ChatItem, ChatState, ChatUpdate, Span } from '../lib/chat'
import { EXIT, SPRING } from '../lib/motion'
import { ChangeRow } from './ChangeLog'
import { Icon } from './Icon'
import { useToast } from './Toast'

const RETRY = 3000
/** 离底部这么近就算在看最新的，来了新内容继续往下跟 */
const NEAR = 60

/**
 * 面板开着，或者还在回答时，跟服务器保持连接；对话都在服务器上，重新连上会先收到全部内容。
 * 第一次连上时服务器才发对话编号：connected 之前发消息会进到另一段对话里，看不到回答。
 */
function useChat(open: boolean) {
  const qc = useQueryClient()
  const [chat, setChat] = useState<Chat>({ state: 'idle', items: [] })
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
  return { chat, connected }
}

function Line({ parts }: { parts: Span[] }) {
  return parts.map((s, i) => {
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

function Item({ item, index }: { item: ChatItem; index: number }) {
  switch (item.kind) {
    case 'user':
      return <p className="assistant__mine">{item.text}</p>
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

function Composer({ state, connected }: { state: ChatState; connected: Promise<void> }) {
  const toast = useToast()
  const [text, setText] = useState('')
  const input = useRef<HTMLTextAreaElement>(null)
  const send = useMutation({
    mutationFn: (message: string) => connected.then(() => api.assistantSend(message)),
    onSuccess: () => setText(''),
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const stop = useMutation({ mutationFn: api.assistantStop, onError: (e: Error) => toast.push(e.message, 'error') })
  const submit = () => {
    if (text.trim() && state !== 'running' && !send.isPending) send.mutate(text)
  }

  useLayoutEffect(() => {
    const el = input.current!
    el.style.height = 'auto'
    el.style.height = `${el.scrollHeight + 2}px`
  }, [text])
  // 手机上不自动聚焦，免得键盘一弹出来就挡住对话
  useEffect(() => {
    if (matchMedia('(pointer: fine)').matches) input.current?.focus({ preventScroll: true })
  }, [])

  return (
    <form
      className="assistant__foot"
      onSubmit={(e) => {
        e.preventDefault()
        submit()
      }}
    >
      <textarea
        ref={input}
        className="input assistant__input"
        rows={1}
        maxLength={4000}
        value={text}
        placeholder="输入消息"
        aria-label="输入消息"
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          // 输入法选字时的回车不能当成发送
          if (e.key !== 'Enter' || e.shiftKey || e.nativeEvent.isComposing || e.keyCode === 229) return
          e.preventDefault()
          submit()
        }}
      />
      {state === 'running' ? (
        <button type="button" className="btn btn--ghost" onClick={() => stop.mutate()} disabled={stop.isPending}>
          停止
        </button>
      ) : (
        <button type="submit" className="btn btn--ghost" disabled={!text.trim() || send.isPending}>
          发送
        </button>
      )}
    </form>
  )
}

/** 聊天助手：从右侧滑出，手机上占满屏幕。不挡住页面，可以边看边聊。 */
export function Assistant({ open, onClose, onState }: { open: boolean; onClose: () => void; onState: (s: ChatState) => void }) {
  const toast = useToast()
  const { chat, connected } = useChat(open)
  const list = useRef<HTMLDivElement>(null)
  const follow = useRef(true)
  const fresh = useMutation({
    mutationFn: api.assistantNew,
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const last = chat.items[chat.items.length - 1]
  useEffect(() => onState(chat.state), [chat.state, onState])
  useLayoutEffect(() => {
    if (last?.kind === 'user') follow.current = true
    if (list.current && follow.current) list.current.scrollTop = list.current.scrollHeight
  }, [chat, last, open])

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
            <h2 className="assistant__title">助手</h2>
            <button
              type="button"
              className="btn btn--subtle btn--sm"
              onClick={() => fresh.mutate()}
              disabled={chat.items.length === 0 || fresh.isPending}
            >
              新对话
            </button>
            <button type="button" className="icon-btn" onClick={onClose} aria-label="关闭">
              <Icon name="close" />
            </button>
          </header>
          <div
            className="assistant__list"
            ref={list}
            role="log"
            aria-label="对话"
            onScroll={(e) => {
              const el = e.currentTarget
              follow.current = el.scrollHeight - el.scrollTop - el.clientHeight < NEAR
            }}
          >
            {chat.items.map((it, i) => (
              <Item key={i} item={it} index={i} />
            ))}
            {chat.state === 'running' && last?.kind !== 'text' && <span className="assistant__busy" role="img" aria-label="正在回答" />}
          </div>
          <Composer state={chat.state} connected={connected} />
        </motion.aside>
      )}
    </AnimatePresence>
  )
}
