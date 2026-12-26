// PGS 图形字幕（蓝光字幕）：每条字幕是一张带调色板的图。服务端原样给 .sup 数据，这里解码。

type PgsImage = { width: number; height: number; data: Uint8Array }
type PgsItem = {
  x: number
  y: number
  image: PgsImage
  /** 256 色，每色 4 字节：Y、Cr、Cb、不透明度 */
  palette: Uint8Array
  crop?: { x: number; y: number; width: number; height: number }
}
/** 从 at 秒起画面上的字幕，直到下一个 PgsFrame；items 为空就是没有字幕。 */
export type PgsFrame = { at: number; width: number; height: number; items: PgsItem[] }
export type PgsPart = { start: number; end: number; frames: PgsFrame[] }
export type PgsBitmap = { x: number; y: number; width: number; height: number; pixels: Uint32Array }

const SEGMENT = { palette: 0x14, object: 0x15, composition: 0x16, end: 0x80 }

const clamp = (v: number) => Math.max(0, Math.min(255, Math.round(v)))

/** PQ 编码值（0–1）换成相对 SDR 白（203 尼特）的线性亮度。 */
function pqToLinear(v: number): number {
  const p = Math.max(v, 0) ** (32 / 2523)
  return ((Math.max(p - 0.8359375, 0) / (18.8515625 - 18.6875 * p)) ** (16384 / 2610) * 10000) / 203
}
const srgb = (v: number) => clamp(255 * (v <= 0.0031308 ? 12.92 * Math.max(v, 0) : 1.055 * v ** (1 / 2.4) - 0.055))

/** 调色板存的是 YCbCr（16–235）：高清用 BT.709，标清用 BT.601。返回 ImageData 里的一个像素（RGBA 按小端拼成 32 位）。 */
function sdrPixel(y: number, cr: number, cb: number, alpha: number, hd: boolean): number {
  const l = (y - 16) * 1.164384
  const [rv, gu, gv, bu] = hd ? [1.792741, 0.213249, 0.532909, 2.112402] : [1.596027, 0.391762, 0.812968, 2.017232]
  const r = clamp(l + rv * (cr - 128))
  const g = clamp(l - gu * (cb - 128) - gv * (cr - 128))
  const b = clamp(l + bu * (cb - 128))
  return ((alpha << 24) | (b << 16) | (g << 8) | r) >>> 0
}

/** 4K HDR 碟的字幕和画面一样按 PQ、BT.2020 写，白字的 Y 只有 150 上下，当成 SDR 会发灰。 */
function pqPixel(y: number, cr: number, cb: number, alpha: number): number {
  const l = (y - 16) * 1.164384
  const r = pqToLinear((l + 1.678674 * (cr - 128)) / 255)
  const g = pqToLinear((l - 0.187326 * (cb - 128) - 0.650424 * (cr - 128)) / 255)
  const b = pqToLinear((l + 2.141772 * (cb - 128)) / 255)
  const sr = srgb(1.660491 * r - 0.587641 * g - 0.07285 * b)
  const sg = srgb(-0.12455 * r + 1.1329 * g - 0.008349 * b)
  const sb = srgb(-0.018151 * r - 0.100579 * g + 1.11873 * b)
  return ((alpha << 24) | (sb << 16) | (sg << 8) | sr) >>> 0
}

const PQ_MAX = 180 // 按 PQ 是 1000 尼特，字幕不会这么亮；超过它说明是从 SDR 蓝光拿来的字幕

function toPixels(palette: Uint8Array, height: number, pq: boolean): Uint32Array {
  let brightest = 0
  for (let i = 0; i < 1024; i += 4) if (palette[i + 3]) brightest = Math.max(brightest, palette[i])
  const out = new Uint32Array(256)
  for (let n = 0; n < 256; n++) {
    const [y, cr, cb, alpha] = palette.subarray(n * 4, n * 4 + 4)
    if (alpha) out[n] = pq && brightest <= PQ_MAX ? pqPixel(y, cr, cb, alpha) : sdrPixel(y, cr, cb, alpha, height > 576)
  }
  return out
}

export function parsePgs(buf: ArrayBuffer): PgsFrame[] {
  const view = new DataView(buf)
  const bytes = new Uint8Array(buf)
  const frames: PgsFrame[] = []
  const images = new Map<number, PgsImage>()
  const palettes = new Map<number, Uint8Array>()
  // 大图会拆成几段，先攒着
  let pending: { id: number; width: number; height: number; chunks: Uint8Array[] } | null = null
  let head: { at: number; width: number; height: number; palette: number; objects: (Omit<PgsItem, 'image' | 'palette'> & { id: number })[] } | null = null

  for (let i = 0; i + 13 <= buf.byteLength; ) {
    if (view.getUint16(i) !== 0x5047) break // PG
    const at = view.getUint32(i + 2) / 90000
    const type = bytes[i + 10]
    const p = i + 13
    const next = p + view.getUint16(i + 11)
    if (next > buf.byteLength) break
    i = next

    if (type === SEGMENT.composition && next - p >= 11) {
      // 状态不是 0 时从头开始，前面的图都作废
      if (bytes[p + 7] !== 0) {
        images.clear()
        palettes.clear()
      }
      head = { at, width: view.getUint16(p), height: view.getUint16(p + 2), palette: bytes[p + 9], objects: [] }
      for (let n = bytes[p + 10], o = p + 11; n > 0 && o + 8 <= next; n--) {
        const cropped = (bytes[o + 3] & 0x80) !== 0 && o + 16 <= next
        head.objects.push({
          id: view.getUint16(o),
          x: view.getUint16(o + 4),
          y: view.getUint16(o + 6),
          crop: cropped
            ? { x: view.getUint16(o + 8), y: view.getUint16(o + 10), width: view.getUint16(o + 12), height: view.getUint16(o + 14) }
            : undefined,
        })
        o += cropped ? 16 : 8
      }
    } else if (type === SEGMENT.palette) {
      // 只写了变动的颜色。复制一份再改，前面的字幕还在用旧的
      const palette = palettes.get(bytes[p])?.slice() ?? new Uint8Array(1024)
      for (let o = p + 2; o + 5 <= next; o += 5) palette.set(bytes.subarray(o + 1, o + 5), bytes[o] * 4)
      palettes.set(bytes[p], palette)
    } else if (type === SEGMENT.object && next - p >= 4) {
      const id = view.getUint16(p)
      if (bytes[p + 3] & 0x80 && next - p >= 11) {
        pending = { id, width: view.getUint16(p + 7), height: view.getUint16(p + 9), chunks: [bytes.subarray(p + 11, next)] }
      } else if (pending?.id === id) {
        pending.chunks.push(bytes.subarray(p + 4, next))
      }
      if (bytes[p + 3] & 0x40 && pending) {
        const data = new Uint8Array(pending.chunks.reduce((n, c) => n + c.length, 0))
        let o = 0
        for (const c of pending.chunks) {
          data.set(c, o)
          o += c.length
        }
        images.set(id, { width: pending.width, height: pending.height, data })
        pending = null
      }
    } else if (type === SEGMENT.end && head) {
      const { palette: paletteId, objects, ...frame } = head
      const palette = palettes.get(paletteId)
      const items: PgsItem[] = []
      for (const { id, ...place } of objects) {
        const image = images.get(id)
        if (image && palette) items.push({ ...place, image, palette })
      }
      frames.push({ ...frame, items })
      head = null
    }
  }
  return frames
}

/** 行程编码解成一像素一个颜色号。 */
function decodeImage({ width, height, data }: PgsImage): Uint8Array {
  const out = new Uint8Array(width * height)
  let x = 0
  let y = 0
  for (let i = 0; i < data.length && y < height; ) {
    let color = data[i++]
    let run = 1
    if (color === 0) {
      const flag = data[i++]
      if (flag === 0) {
        x = 0
        y++
        continue
      }
      run = flag & 0x3f
      if (flag & 0x40) run = (run << 8) | data[i++]
      if (flag & 0x80) color = data[i++]
    }
    const from = y * width + x
    x = Math.min(x + run, width)
    out.fill(color, from, y * width + x)
  }
  return out
}

/** 把一刻的几张图拼成一张，只有字幕占的那一块；没有字幕返回 null。pq：片子是 PQ 的 HDR。 */
export function renderPgs(frame: PgsFrame, pq = false): PgsBitmap | null {
  if (!frame.items.length) return null
  const rects = frame.items.map((it) => {
    const crop = it.crop ?? { x: 0, y: 0, width: it.image.width, height: it.image.height }
    return { it, crop, right: Math.min(it.x + crop.width, frame.width), bottom: Math.min(it.y + crop.height, frame.height) }
  })
  const left = Math.min(...rects.map((r) => r.it.x))
  const top = Math.min(...rects.map((r) => r.it.y))
  const width = Math.max(...rects.map((r) => r.right)) - left
  const height = Math.max(...rects.map((r) => r.bottom)) - top
  if (width <= 0 || height <= 0) return null
  const pixels = new Uint32Array(width * height)
  for (const { it, crop, right, bottom } of rects) {
    const colors = decodeImage(it.image)
    const palette = toPixels(it.palette, frame.height, pq)
    for (let y = it.y; y < bottom; y++) {
      for (let x = it.x; x < right; x++) {
        const sx = x - it.x + crop.x
        const sy = y - it.y + crop.y
        if (sx >= it.image.width || sy >= it.image.height) continue
        const c = palette[colors[sy * it.image.width + sx]]
        if (c >>> 24) pixels[(y - top) * width + x - left] = c
      }
    }
  }
  return { x: left, y: top, width, height, pixels }
}

const AHEAD = 60 // 离段尾这么多秒就取下一段
const RETRY = 5000

/** 跟着播放位置一段一段取字幕。 */
export class PgsTrack {
  private parts: PgsPart[] = []
  private loading: AbortController | null = null
  private retryAt = 0
  private load: (at: number, signal: AbortSignal) => Promise<PgsPart>
  private onLoad: () => void
  private onError: (e: Error) => void

  constructor(load: (at: number, signal: AbortSignal) => Promise<PgsPart>, onLoad: () => void, onError: (e: Error) => void) {
    this.load = load
    this.onLoad = onLoad
    this.onError = onError
  }

  /** t 秒的字幕；还没取到时返回 null。duration 之后不再取。 */
  frameAt(t: number, duration = Infinity): PgsFrame | null {
    const part = this.parts.find((p) => p.start <= t && t < p.end)
    if (!part) {
      this.fetch(t)
      return null
    }
    if (part.end - t < AHEAD && part.end < duration && !this.parts.some((p) => p.start === part.end)) this.fetch(part.end)
    let lo = 0
    let hi = part.frames.length
    while (lo < hi) {
      const mid = (lo + hi) >> 1
      if (part.frames[mid].at <= t) lo = mid + 1
      else hi = mid
    }
    return part.frames[lo - 1] ?? null
  }

  /** 换了位置：不等正在取的那一段。 */
  seek() {
    this.loading?.abort()
    this.loading = null
    this.retryAt = 0
  }

  private fetch(at: number) {
    if (this.loading || Date.now() < this.retryAt) return
    const ctl = new AbortController()
    this.loading = ctl
    this.load(at, ctl.signal).then(
      (part) => {
        if (this.loading !== ctl) return
        this.loading = null
        this.parts = [...this.parts.slice(-3), part] // 一段几 MB，只留最近几段
        this.onLoad()
      },
      (e: Error) => {
        if (this.loading !== ctl) return
        this.loading = null
        this.retryAt = Date.now() + RETRY
        this.onError(e)
      },
    )
  }
}
