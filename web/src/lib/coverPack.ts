import { useRef, useSyncExternalStore } from 'react'
import { takeEarly } from './early.ts'

/**
 * 首页的封面包（/api/v1/home/art）：一百多张封面一次传完，不用一张一张排队。
 * 格式：4 字节小端的目录长度、JSON 目录、按目录顺序接在一起的图片。边收边拆，先到的先显示。
 */
type Entry = { k: string; n: number; t: string }

/** 作品图的原图在包里的名字；不加它的是缩小的封面。和服务端的 fullArt 一致。 */
export const fullArt = (url: string) => `full:${url}`

const images = new Map<string, string>()
const coming = new Set<string>()
const listeners = new Set<() => void>()
let opening = false // 包还没到，不知道里面有哪些
let asked: Promise<void> | undefined

/** 包是按页面从上到下排的，前面这么多张够铺满 4K 屏的第一屏。 */
const FIRST = 32
let firstReady = () => {}
const first = new Promise<void>((resolve) => (firstReady = resolve))

/** 第一屏的图到了再画页面，图和字一起出来；网慢就不等，先出字。 */
export const firstScreen = () => (opening || coming.size ? Promise.race([first, new Promise<void>((r) => setTimeout(r, 200))]) : undefined)

/** 屏幕外的图等页面画好、空下来再拆。 */
const idle = () => new Promise<void>((r) => ('requestIdleCallback' in globalThis ? requestIdleCallback(() => r(), { timeout: 300 }) : setTimeout(r, 50)))

const notify = () => listeners.forEach((f) => f())

/** 从流里按字节数取，不拷贝。每次要等网络之前先通知一次，已经拆出来的马上显示。 */
function taker(body: ReadableStream<Uint8Array<ArrayBuffer>>) {
  const reader = body.getReader()
  let rest = new Uint8Array(0)
  return async (n: number) => {
    const parts: Uint8Array<ArrayBuffer>[] = []
    while (n > 0) {
      if (!rest.length) {
        notify()
        const { done, value } = await reader.read()
        if (done) throw new Error('封面包不完整')
        rest = value
      }
      const part = rest.subarray(0, n)
      parts.push(part)
      rest = rest.subarray(part.length)
      n -= part.length
    }
    return parts
  }
}

function join(parts: Uint8Array<ArrayBuffer>[]) {
  if (parts.length === 1) return parts[0]
  const all = new Uint8Array(parts.reduce((n, p) => n + p.length, 0))
  let at = 0
  for (const p of parts) {
    all.set(p, at)
    at += p.length
  }
  return all
}

/** 直接内嵌的图放上页面当场就能画；blob 地址要逐个跟浏览器登记、再各载一次，上百张要多花一百多毫秒。 */
function addressOf(bytes: Uint8Array<ArrayBuffer> & { toBase64?: () => string }, type: string) {
  return bytes.toBase64
    ? `data:${type};base64,${bytes.toBase64()}`
    : URL.createObjectURL(new Blob([bytes], { type }))
}

/** 打开首页时包已经在路上：图先等它。从别的页面过来才去取的不等，没到的照常单独请求。 */
export async function unpack(sent: Promise<Response>, wait = true): Promise<void> {
  opening = wait
  try {
    const res = await sent
    if (!res.ok || !res.body) return
    const take = taker(res.body as ReadableStream<Uint8Array<ArrayBuffer>>)
    const size = new DataView(join(await take(4)).slice().buffer).getUint32(0, true)
    const entries = JSON.parse(new TextDecoder().decode(join(await take(size)))) as Entry[]
    if (wait) for (const e of entries) coming.add(e.k)
    opening = false
    for (const [i, e] of entries.entries()) {
      if (i >= FIRST && i % 16 === 0) {
        notify()
        firstReady()
        await idle()
      }
      images.set(e.k, addressOf(join(await take(e.n)), e.t))
      coming.delete(e.k)
    }
  } catch {
    /* 没收全：缺的那些由页面单独请求 */
  } finally {
    opening = false
    coming.clear()
    notify()
    firstReady()
  }
}

/** 包里的这张图：地址；空串是正在来；undefined 是包里没有，自己去请求。 */
export function packed(key?: string): string | undefined {
  if (!key) return undefined
  return images.get(key) ?? (opening || coming.has(key) ? '' : undefined)
}

const subscribe = (f: () => void) => {
  listeners.add(f)
  return () => void listeners.delete(f)
}

/** 已经在用单独请求的图时，包后来才到也不换，免得图闪一下。 */
export function usePacked(key?: string): string | undefined {
  const now = useSyncExternalStore(subscribe, () => packed(key))
  const first = useRef({ key, url: now })
  if (first.current.key !== key || first.current.url === '') first.current = { key, url: now }
  return now === undefined ? undefined : first.current.url
}

/** 等到知道包里有没有这张为止。 */
export function whenPacked(key: string): Promise<string | undefined> {
  return new Promise((resolve) => {
    const check = () => {
      const url = packed(key)
      if (url === '') return
      stop()
      resolve(url)
    }
    const stop = subscribe(check)
    check()
  })
}

/** 图坏了就当包里没有，改成单独请求。 */
export function dropPacked(key: string) {
  if (images.delete(key)) notify()
}

const sent = takeEarly('/home/art')
if (sent) asked = unpack(sent)

/** 从别的页面去首页之前取好；一次打开只取一回。 */
export const loadPack = () => (asked ??= unpack(fetch('/api/v1/home/art', { credentials: 'same-origin' }), false))
