import type { MediaProbe, TranscodeTarget } from '../api/types'

/** 一路播放：直放原文件，或由服务端转成目标格式（HLS 分片）。 */
export type PlaySource = {
  mode: 'direct' | 'hls'
  /** original 或画质档 id（720p…） */
  quality: string
  audio: number
}

export const ORIGINAL = 'original'
export const TARGET_LABEL: Record<TranscodeTarget, string> = { h264: 'MP4（H.264）', hevc: 'MP4（HEVC）' }
const CODEC_LABEL: Record<string, string> = { h264: 'H.264', hevc: 'HEVC', av1: 'AV1', vp9: 'VP9', vp8: 'VP8' }
const AUDIO_MIME: Record<string, string> = {
  aac: 'audio/mp4; codecs="mp4a.40.2"',
  mp3: 'audio/mpeg',
  opus: 'audio/webm; codecs="opus"',
  vorbis: 'audio/webm; codecs="vorbis"',
  flac: 'audio/flac',
}
const QUALITY_KEY = 'anicamp.quality'

let testEl: HTMLVideoElement | undefined
const plays = (mime: string) => (testEl ??= document.createElement('video')).canPlayType(mime) !== ''
const playsVideo = (codec: string) => plays(`video/${codec === 'vp8' ? 'webm' : 'mp4'}; codecs="${codec}"`)

/** 这个浏览器能不能直接放原文件。容器能不能开只有真放了才知道，放不了会自动改用转码。 */
export function canPlayOriginal(p: MediaProbe): boolean {
  if (!p.directLikely) return false
  if (p.codecString && !playsVideo(p.codecString)) return false
  const audio = AUDIO_MIME[p.audio[0]?.codec ?? '']
  return !audio || plays(audio)
}

/** 设置里选了 HEVC、但这个浏览器解不了时退回 H.264。 */
export function pickTarget(p: MediaProbe): TranscodeTarget {
  if (p.playback.target !== 'hevc') return p.playback.target
  const codec = p.playback.copyVideo && p.codecString ? p.codecString : 'hvc1.1.6.L120.B0'
  return playsVideo(codec) ? 'hevc' : 'h264'
}

/** 原画怎么放：按「设置 → FFmpeg」里这种编码的规则来。 */
export function originalMode(p: MediaProbe): PlaySource['mode'] {
  if (p.playback.rule === 'always') return 'hls'
  if (p.playback.rule === 'never') return 'direct'
  return canPlayOriginal(p) ? 'direct' : 'hls'
}

/** 开播用哪一路：这台设备上次选的画质优先，其次是设置里的默认画质。 */
export function initialSource(p: MediaProbe | undefined): PlaySource {
  if (!p) return { mode: 'direct', quality: ORIGINAL, audio: 0 }
  const wanted = savedQuality() ?? p.playback.defaultQuality
  const quality = fitQuality(wanted, p)
  return { mode: quality === ORIGINAL ? originalMode(p) : 'hls', quality, audio: 0 }
}

/** 想要的那一档这个文件没有时：档位被关掉了就用更低一档，原片本来就不比它高就放原画。 */
function fitQuality(wanted: string, p: MediaProbe): string {
  const tiers = p.playback.qualities
  if (tiers.some((q) => q.id === wanted)) return wanted
  const height = Number.parseInt(wanted, 10)
  if (!Number.isFinite(height) || p.height <= height) return ORIGINAL
  return tiers.filter((q) => q.height < height).sort((a, b) => b.height - a.height)[0]?.id ?? ORIGINAL
}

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

export const codecLabel = (codec: string) => CODEC_LABEL[codec] ?? codec.toUpperCase()

export function formatKbps(kbps: number): string {
  return kbps >= 1000 ? `${Number((kbps / 1000).toFixed(1))} Mbps` : `${kbps} kbps`
}
