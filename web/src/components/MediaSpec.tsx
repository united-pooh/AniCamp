import type { MediaProbe, Track, VideoStream } from '../api/types'
import { channelLabel, formatBitrate, formatBytes, formatDuration } from '../lib/format'

const CODEC_NAMES: Record<string, string> = {
  h264: 'H.264 / AVC',
  hevc: 'H.265 / HEVC',
  av1: 'AV1',
  vp9: 'VP9',
  vp8: 'VP8',
  mpeg4: 'MPEG-4',
  aac: 'AAC',
  ac3: 'Dolby Digital (AC-3)',
  eac3: 'Dolby Digital Plus (E-AC-3)',
  truehd: 'Dolby TrueHD',
  dts: 'DTS',
  flac: 'FLAC',
  opus: 'Opus',
  mp3: 'MP3',
  vorbis: 'Vorbis',
  pcm_s16le: 'PCM 16-bit',
  pcm_s24le: 'PCM 24-bit',
  ass: 'ASS',
  ssa: 'SSA',
  subrip: 'SRT',
  webvtt: 'WebVTT',
  mov_text: 'MOV Text',
  hdmv_pgs_subtitle: 'PGS（图形）',
  dvd_subtitle: 'VobSub（图形）',
}

export const codecName = (c: string) => CODEC_NAMES[c] ?? (c ? c.toUpperCase() : '—')

export function containerLabel(c: string): string {
  if (c.includes('matroska')) return 'Matroska（MKV / WebM）'
  if (c.includes('mp4') || c.includes('mov')) return 'MP4 / MOV'
  if (c.includes('avi')) return 'AVI'
  if (c.includes('mpegts')) return 'MPEG-TS'
  return c || '—'
}

export function videoSummary(v: VideoStream): string {
  const parts = [codecName(v.codec) + (v.profile ? `（${v.profile}${v.level ? ` @ L${v.level}` : ''}）` : '')]
  return parts.join('')
}

export function trackSummary(t: Track): string {
  const parts = [codecName(t.codec) + (t.profile && t.profile !== 'unknown' ? ` ${t.profile}` : '')]
  if (t.channels) parts.push(channelLabel(t.channels, t.channelLayout))
  if (t.sampleRate) parts.push(`${(t.sampleRate / 1000).toFixed(t.sampleRate % 1000 === 0 ? 0 : 1)} kHz`)
  if (t.bitRate) parts.push(formatBitrate(t.bitRate))
  return parts.join(' · ')
}

const trackName = (t: Track, i: number) => t.title || t.language || `轨道 ${i + 1}`

function Row({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="spec__row">
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  )
}

/**
 * ffprobe 出来的媒体规格：容器、视频流、音轨、字幕轨。
 * 剧集详情页的「媒体信息」和播放页的「播放信息」共用，两处看到的一样。
 */
export function MediaSpec({ info, audio }: { info: MediaProbe; audio?: number }) {
  const v = info.video
  return (
    <dl className="spec">
      <Row label="容器">
        {containerLabel(info.container)}
        <span className="dim">
          {' · '}
          {formatDuration(info.duration)} · {formatBytes(info.sizeBytes)} · 整体 {formatBitrate(info.bitRate)}
        </span>
      </Row>
      {v ? (
        <>
          <Row label="视频">
            {videoSummary(v)}
            {v.hdr && <span className="chip chip--pref">{v.hdr}</span>}
          </Row>
          <Row label="画面">
            {v.width}×{v.height}
            {v.fps > 0 && ` · ${Number.isInteger(v.fps) ? v.fps : v.fps.toFixed(3)} fps`}
            {v.bitDepth > 0 && ` · ${v.bitDepth}-bit`}
            {v.pixFmt && <span className="dim"> · {v.pixFmt}</span>}
          </Row>
          <Row label="视频码率">
            {v.bitRateGuessed ? '≈ ' : ''}
            {formatBitrate(v.bitRate)}
            {v.bitRateGuessed && <span className="dim">（容器没写，按「整体 − 音频」估算）</span>}
          </Row>
          {(v.colorSpace || v.colorTransfer || v.colorPrimaries) && (
            <Row label="色彩">
              <span className="dim">
                {[v.colorSpace, v.colorTransfer, v.colorPrimaries].filter(Boolean).join(' / ')}
              </span>
            </Row>
          )}
        </>
      ) : (
        <Row label="视频">没有视频流</Row>
      )}
      {info.audio.map((t, i) => (
        <Row key={`a${t.index}`} label={`音轨 ${i + 1}`}>
          {trackSummary(t)}
          <span className="dim">
            {' · '}
            {trackName(t, i)}
            {t.default ? ' · 默认' : ''}
            {audio === t.index ? ' · 当前播放' : ''}
          </span>
        </Row>
      ))}
      {info.audio.length === 0 && <Row label="音轨">没有音频流</Row>}
      {info.subtitles.map((t, i) => (
        <Row key={`s${t.index}`} label={`字幕 ${i + 1}`}>
          {codecName(t.codec)}
          <span className="dim">
            {' · '}
            {trackName(t, i)}
            {t.default ? ' · 默认' : ''}
          </span>
        </Row>
      ))}
      {info.subtitles.length === 0 && <Row label="字幕">没有内封字幕</Row>}
    </dl>
  )
}
