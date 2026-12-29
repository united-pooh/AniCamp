export type ChatChange = { object: string; field: string; before: string; after: string }

export type ChatItem = {
  kind: 'user' | 'text' | 'tool' | 'changes' | 'note'
  text?: string
  /** user 时：提问时开着的页面 */
  page?: string
  state?: 'running' | 'done' | 'failed' | 'waiting' | 'applied' | 'cancelled'
  changes?: ChatChange[]
  version?: number
}

export type ChatState = 'idle' | 'running' | 'waiting'
export type Chat = { state: ChatState; items: ChatItem[] }
/** 服务器推来的一次更新；full 是全部内容，否则只有变了的几条 */
export type ChatUpdate = { full: boolean; state: ChatState; items: (ChatItem & { i: number })[] }

export function applyUpdate(chat: Chat, u: ChatUpdate): Chat {
  const items = u.full ? [] : [...chat.items]
  for (const { i, ...item } of u.items) items[i] = item
  return { state: u.state, items }
}

export type Span = { text: string; style?: 'bold' | 'code'; to?: string }
export type Block =
  | { kind: 'text'; lines: Span[][] }
  | { kind: 'list'; start: number | null; lines: Span[][] }
  | { kind: 'code'; text: string }

// 链接只认站内的作品、剧集、系列、人物页，和库外作品的简介；别的地址照原文显示，点不了
const MARKS = /(?:\*\*)?\[([^\][]+)\]\((\/(?:works|episodes|series|people|subjects)\/\d+)\)(?:\*\*)?|\*\*(.+?)\*\*|`([^`]+)`/g
/** 写到一半的链接先只显示名字，免得地址一闪而过 */
const HALF_LINK = /(?:\*\*)?\[([^\][]+)\]\((?:\/[^)]*)?$/

function spans(raw: string): Span[] {
  const line = raw.replace(HALF_LINK, '$1')
  const out: Span[] = []
  let from = 0
  for (const m of line.matchAll(MARKS)) {
    if (m.index > from) out.push({ text: line.slice(from, m.index) })
    if (m[1]) out.push({ text: m[1], to: m[2] })
    else out.push(m[3] ? { text: m[3], style: 'bold' } : { text: m[4], style: 'code' })
    from = m.index + m[0].length
  }
  if (from < line.length) out.push({ text: line.slice(from) })
  return out
}

/** 模型的回答里常见的几种 Markdown：段落、列表、加粗、代码。认不出的照原文显示。 */
export function parseChatText(text: string): Block[] {
  const blocks: Block[] = []
  let code: string[] | null = null
  let gap = true
  for (const line of text.split('\n')) {
    if (/^\s*```/.test(line)) {
      if (code) blocks.push({ kind: 'code', text: code.join('\n') })
      code = code ? null : []
      gap = true
      continue
    }
    if (code) {
      code.push(line)
      continue
    }
    if (!line.trim()) {
      gap = true
      continue
    }
    const last = blocks[blocks.length - 1]
    const item = /^\s*(?:[-*•]|(\d+)[.)、])\s+(.*)$/.exec(line)
    if (item) {
      const start = item[1] ? Number(item[1]) : null
      if (last?.kind === 'list' && (last.start === null) === (start === null)) last.lines.push(spans(item[2]))
      else blocks.push({ kind: 'list', start, lines: [spans(item[2])] })
    } else {
      const title = /^#{1,6}\s+(.*)$/.exec(line)
      const parts: Span[] = title ? [{ text: title[1].replaceAll('**', ''), style: 'bold' }] : spans(line)
      if (last?.kind === 'text' && !gap) last.lines.push(parts)
      else blocks.push({ kind: 'text', lines: [parts] })
    }
    gap = false
  }
  if (code) blocks.push({ kind: 'code', text: code.join('\n') })
  return blocks
}
