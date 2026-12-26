import type { MediaProbe, TranscodeTarget } from '../api/types'

/** 一路播放：直放原文件，或由服务端转成目标格式（HLS 分片）。 */
export type PlaySource = {
  mode: 'direct' | 'hls'
  /** auto、original 或画质档 id（25m、720p…） */
  quality: string
  audio: number
  /** 只换封装放不出来，这次要重新编码 */
  reencode?: boolean
}

export const AUTO = 'auto'
export const ORIGINAL = 'original'
const AUDIO_MIME: Record<string, string> = {
  aac: 'audio/mp4; codecs="mp4a.40.2"',
  mp3: 'audio/mpeg',
  opus: 'audio/webm; codecs="opus"',
  vorbis: 'audio/webm; codecs="vorbis"',
  flac: 'audio/flac',
  ac3: 'audio/mp4; codecs="ac-3"',
  eac3: 'audio/mp4; codecs="ec-3"',
}
const QUALITY_KEY = 'anicamp.quality'

let testEl: HTMLVideoElement | undefined
const plays = (mime: string) => (testEl ??= document.createElement('video')).canPlayType(mime) !== ''
const playsVideo = (codec: string) => plays(`video/${codec === 'vp8' ? 'webm' : 'mp4'}; codecs="${codec}"`)
/** HLS 分片大多经 MSE 播放，它认的编码可能比 <video> 直接放文件少。 */
const streamsVideo = (codec: string) => {
  const mse = (globalThis as { ManagedMediaSource?: typeof MediaSource }).ManagedMediaSource ?? globalThis.MediaSource
  return playsVideo(codec) && (!mse || mse.isTypeSupported(`video/mp4; codecs="${codec}"`))
}

/**
 * 原文件的画面和声音这个浏览器都解得了。声音解不了时浏览器不报错、只是没声，所以认不出的音频也算解不了。
 * 容器能不能开只有真放了才知道，放不了会自动改用转码。
 */
function canDecode(p: MediaProbe): boolean {
  if (p.codecString && !playsVideo(p.codecString)) return false
  const audio = p.audio[0]?.codec
  return !audio || (audio in AUDIO_MIME && plays(AUDIO_MIME[audio]))
}

/** 要重新编码时编成什么。设置里选了 HEVC、但这个浏览器解不了时退回 H.264。 */
export function pickTarget(p: MediaProbe): TranscodeTarget {
  if (p.playback.target !== 'hevc') return p.playback.target
  // 原片就是 HEVC 时服务端会原样发来，得看这一种 HEVC 解不解得了
  const codec = p.videoCodec === 'hevc' && p.playback.copyVideo && p.codecString ? p.codecString : 'hvc1.1.6.L120.B0'
  return streamsVideo(codec) ? 'hevc' : 'h264'
}

/**
 * 服务端只换封装、视频原样发来就能放：不占服务端的编码能力，画质也没有损失。
 * 设置里选了「总是转」的格式照旧转成目标格式。
 */
export const keepsVideo = (p: MediaProbe) =>
  p.playback.copyVideo && streamsVideo(p.codecString) && (p.playback.rule !== 'always' || p.videoCodec === pickTarget(p))

/** 走 HLS 时向服务端要哪一种。要降画质的档位，服务端会自己改为重新编码。 */
export const hlsParams = (p: MediaProbe, s: PlaySource) => ({
  audio: s.audio,
  quality: s.quality,
  target: s.reencode ? ('h264' as const) : pickTarget(p),
  copy: !s.reencode && keepsVideo(p),
})

/** 这一路服务端只换封装，不重新编码。 */
export const isRemux = (p: MediaProbe, s: PlaySource) =>
  s.mode === 'hls' && hlsParams(p, s).copy && (tierOf(p, s.quality)?.sameAsOriginal ?? true)

/** 原样发来的画面放不出来时，还能不能改成重新编码。原片是 H.264 时服务端仍会原样发，改了也没用。 */
export const canReencode = (p: MediaProbe, s: PlaySource) => isRemux(p, s) && p.videoCodec !== 'h264'

/** 不挑画质时怎么放：按「设置 → FFmpeg」里这种编码的规则来。 */
function autoMode(p: MediaProbe): PlaySource['mode'] {
  if (p.playback.rule === 'always') return 'hls'
  if (p.playback.rule === 'never') return 'direct'
  return p.directLikely && canDecode(p) ? 'direct' : 'hls'
}

type Tier = MediaProbe['playback']['qualities'][number]

export const tierOf = (p: MediaProbe | undefined, quality: string): Tier | undefined =>
  p?.playback.qualities.find((q) => q.id === quality)

/** 选这一档看到的就是原画：码率没超，而且不用重新编码。 */
export const isOriginal = (p: MediaProbe, tier: Tier) =>
  tier.sameAsOriginal && (keepsVideo(p) || autoMode(p) === 'direct')

/** 选了某个画质后是直放还是转码。直放只能出第一条音轨，换了音轨就得转。 */
export function modeFor(p: MediaProbe | undefined, quality: string, audio: number): PlaySource['mode'] {
  if (!p) return 'direct'
  if (audio > 0) return 'hls'
  if (quality === ORIGINAL) return canDecode(p) ? 'direct' : 'hls'
  const tier = tierOf(p, quality)
  return tier && !tier.sameAsOriginal ? 'hls' : autoMode(p)
}

/** 开播用哪一路：这台设备上次选的画质优先，其次是设置里的默认画质；那一档被关掉了就用自动。 */
export function initialSource(p: MediaProbe | undefined): PlaySource {
  const wanted = savedQuality() ?? p?.playback.defaultQuality ?? AUTO
  const quality = wanted === ORIGINAL || tierOf(p, wanted) ? wanted : AUTO
  return { mode: modeFor(p, quality, 0), quality, audio: 0 }
}

/** 两个选择实际放的是不是同一路：是的话换画质不用重新载入。 */
export const streamOf = (s: PlaySource) =>
  s.mode === 'direct' ? 'direct' : `hls:${s.quality === AUTO ? ORIGINAL : s.quality}:${s.audio}${s.reencode ? ':reencode' : ''}`

export function qualityLabel(p: MediaProbe | undefined, quality: string): string {
  const tier = tierOf(p, quality)
  if (tier) return tierLabel(tier)
  return quality === ORIGINAL ? '原画' : '自动'
}

export const tierLabel = (q: { height: number; videoKbps: number }) =>
  formatKbps(q.videoKbps) + (q.height > 0 ? ` · ${q.height}p` : '')

export function savedQuality(): string | null {
  try {
    return localStorage.getItem(QUALITY_KEY)
  } catch {
    return null
  }
}

export function saveQuality(quality: string) {
  try {
    localStorage.setItem(QUALITY_KEY, quality)
  } catch {
    /* 隐私模式存不了：只影响下次默认画质 */
  }
}

export function formatKbps(kbps: number): string {
  return kbps >= 1000 ? `${Number((kbps / 1000).toFixed(1))} Mbps` : `${kbps} kbps`
}
