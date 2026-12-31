export const WEEKDAYS = ['', '周一', '周二', '周三', '周四', '周五', '周六', '周日']

const SEASON_ZH: Record<string, string> = {
  WINTER: '冬季',
  SPRING: '春季',
  SUMMER: '夏季',
  FALL: '秋季',
}

export function seasonLabel(season: string, year: number): string {
  const zh = SEASON_ZH[season?.toUpperCase()] ?? ''
  if (!zh) return year ? String(year) : ''
  return year ? `${year} ${zh}` : zh
}

export function pad2(n: number): string {
  return String(Math.floor(n)).padStart(2, '0')
}

/** 合集的集数范围：「第 1–12 话」；标题里没写范围时就叫「整季合集」。 */
export function packRange(p: { epFrom: number; epTo: number }): string {
  return p.epTo > p.epFrom ? `第 ${p.epFrom}–${p.epTo} 话` : '整季合集'
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '—'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = bytes
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v >= 100 || i === 0 ? v.toFixed(0) : v.toFixed(1)} ${units[i]}`
}

export function formatDuration(sec: number): string {
  if (!sec || sec <= 0) return '0:00'
  const s = Math.floor(sec)
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const r = s % 60
  if (h > 0) return `${h}:${pad2(m)}:${pad2(r)}`
  return `${m}:${pad2(r)}`
}

export function formatRemain(position: number, duration: number): string {
  const remain = Math.max(0, duration - position)
  return `剩 ${formatDuration(remain)}`
}

export function pct(part: number, whole: number): number {
  if (!whole || whole <= 0) return 0
  return Math.min(100, Math.max(0, (part / whole) * 100))
}

/** 下载进度（0–1）的整数百分比：向下取整，没下完不会显示 100%。 */
export const wholePercent = (progress: number) => Math.floor(pct(progress, 1))

/** 集号标签：正片 E05、特别篇 SP01、OP01、ED01、PV01。 */
export function epLabel(type: number, epNo: number): string {
  const n = pad2(epNo)
  switch (type) {
    case 1:
      return `SP${n}`
    case 2:
      return `OP${n}`
    case 3:
      return `ED${n}`
    case 4:
      return `PV${n}`
    case 5:
      return `EX${n}`
    default:
      return `E${n}`
  }
}

export function formatDate(iso: string): string {
  if (!iso) return ''
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso)
  if (!m) return iso
  return `${Number(m[2])}月${Number(m[3])}日`
}

export function formatDateFull(iso: string): string {
  if (!iso) return ''
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso)
  if (!m) return iso
  return `${m[1]}年${Number(m[2])}月${Number(m[3])}日`
}

/** 接下来什么时候：近的说「今天 23:30」「周四 23:30」，一周以外说日期。 */
export function formatWhen(iso: string, now = new Date()): string {
  const d = new Date(iso)
  if (!iso || Number.isNaN(d.getTime())) return ''
  const day = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime()
  const days = Math.round((day(d) - day(now)) / 86400000)
  const time = `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  if (days === 0) return `今天 ${time}`
  if (days === 1) return `明天 ${time}`
  if (days > 1 && days < 7) return `${WEEKDAYS[d.getDay() || 7]} ${time}`
  return `${d.getMonth() + 1}月${d.getDate()}日 ${time}`
}

/** 集数：整数不带小数点，13.5 这样的保留一位 */
export const epNumber = (n: number) => (Number.isInteger(n) ? String(n) : n.toFixed(1))

export function relativeTime(iso: string): string {
  if (!iso) return ''
  const t = new Date(iso).getTime()
  if (Number.isNaN(t)) return ''
  const diff = (Date.now() - t) / 1000
  if (diff < 60) return '刚刚'
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`
  if (diff < 86400 * 30) return `${Math.floor(diff / 86400)} 天前`
  return formatDateFull(iso.slice(0, 10))
}

/** 没有 accentColor 时，按标题派生一个稳定的色相。 */
export function deriveAccent(seed: string): string {
  let h = 0
  for (let i = 0; i < seed.length; i++) h = (h * 31 + seed.charCodeAt(i)) % 360
  return `hsl(${h} 58% 54%)`
}

export function accentOf(seed: string, accent?: string): string {
  return accent && accent.startsWith('#') ? accent : deriveAccent(seed)
}

export function statusLabel(status: string): string {
  switch (status) {
    case 'downloading':
      return '下载中'
    case 'waiting':
      return '等待中'
    case 'paused':
      return '已暂停'
    case 'completed':
      return '已完成'
    case 'failed':
      return '失败'
    default:
      return status
  }
}

export function langLabel(lang: string): string {
  switch (lang) {
    case 'zh-Hans':
      return '简体'
    case 'zh-Hant':
      return '繁体'
    case 'zh-Hans+zh-Hant':
      return '简繁'
    case 'ja':
      return '生肉'
    default:
      return '其它'
  }
}

/** 单集主标题（D24）：有中文用中文，没有显示「第 N 话」；附加内容用 OP01 这类标签。 */
export function episodeTitle(ep: { type: number; epNo: number; title: string }): string {
  if (ep.title) return ep.title
  if (ep.type === 0) return `第 ${Number.isInteger(ep.epNo) ? ep.epNo : ep.epNo.toFixed(1)} 话`
  return epLabel(ep.type, ep.epNo)
}

/** 只有中文标题缺失时才显示日文副标题（D24 / Q2）。 */
export function episodeSubtitle(ep: { title: string; titleOrig: string }): string {
  return ep.title ? '' : ep.titleOrig
}

/** 放送时刻：有精确时刻显示到分钟（本地时区），只有日期显示日期。 */
export function formatAir(airAt: string, airDate: string): string {
  if (airAt) {
    const d = new Date(airAt)
    if (!Number.isNaN(d.getTime())) {
      return `${d.getMonth() + 1}月${d.getDate()}日 ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
    }
  }
  return airDate ? formatDate(airDate) : ''
}

export const COLLECTION_LABEL: Record<string, string> = {
  wish: '想看',
  doing: '在看',
  collect: '看过',
  on_hold: '搁置',
  dropped: '抛弃',
}

export const COLLECTION_ORDER = ['doing', 'wish', 'collect', 'on_hold', 'dropped'] as const

/** 码率：bps → 「812 kbps」「2.40 Mbps」；0 / 未知显示「—」。 */
export function formatBitrate(bps: number): string {
  if (!bps || bps <= 0) return '—'
  if (bps < 1_000_000) return `${Math.round(bps / 1000)} kbps`
  return `${(bps / 1_000_000).toFixed(2)} Mbps`
}

/** 声道数 → 「立体声」「5.1」之类；layout 没给时按数量猜。 */
export function channelLabel(channels: number, layout: string): string {
  if (layout) {
    const l = layout.replace(/\(.*\)/, '')
    if (l === 'stereo') return '立体声 2.0'
    if (l === 'mono') return '单声道 1.0'
    return l
  }
  return channels === 2 ? '立体声 2.0' : channels === 1 ? '单声道 1.0' : channels ? `${channels} 声道` : '—'
}

/** 评分：7.4 分；没有评分是空的 */
export const ratingLabel = (score: number) => (score > 0 ? `${score.toFixed(1)}\u00a0分` : '')

/** 库外作品的一行说明：2026 · TV · 7.4 分 */
export const subjectLine = (s: { date: string; format: string; score: number }) =>
  [s.date.slice(0, 4), s.format, ratingLabel(s.score)].filter(Boolean).join(' · ')
