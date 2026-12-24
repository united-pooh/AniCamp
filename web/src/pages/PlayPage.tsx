import { img } from '../lib/art'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import Hls from 'hls.js'
import { api, hlsUrl, streamUrl, subtitleUrl } from '../api/client'
import type { SkipSegment } from '../api/types'
import { PlayerButton } from '../components/PlayerButton'
import { useToast } from '../components/Toast'
import { epLabel, episodeTitle, formatBytes, formatDuration } from '../lib/format'
import {
  ORIGINAL,
  TARGET_LABEL,
  codecLabel,
  formatKbps,
  initialSource,
  pickTarget,
  saveQuality,
} from '../lib/playback'
import type { PlaySource } from '../lib/playback'

const REPORT_INTERVAL = 5000

// 浏览器能转成 WebVTT 的字幕编码；图形字幕（PGS / VobSub）不行
const TEXT_SUBS = new Set(['ass', 'ssa', 'subrip', 'srt', 'webvtt', 'mov_text', 'text'])

type SubOption = { key: string; label: string; src: string }

// 分片是现转的，第一个字节可能要等一会儿；服务端自己最多等 60 秒。
const slowLoad = {
  default: {
    maxTimeToFirstByteMs: 70_000,
    maxLoadTimeMs: 180_000,
    timeoutRetry: { maxNumRetry: 1, retryDelayMs: 0, maxRetryDelayMs: 0 },
    errorRetry: { maxNumRetry: 3, retryDelayMs: 1000, maxRetryDelayMs: 8000 },
  },
}

/** 服务端把失败原因放在 JSON 里，hls.js 只给状态码，这里再问一次。 */
async function serverReason(url: string | undefined): Promise<string> {
  if (!url) return ''
  try {
    const res = await fetch(url, { credentials: 'same-origin' })
    if (res.ok) return ''
    return ((await res.json()) as { error?: string }).error ?? ''
  } catch {
    return '连不上服务器'
  }
}

function pickDefaultSub(subs: SubOption[]): string {
  const zh = subs.find((s) => /chs|sc|简|zh-hans|gb|chi|zh/i.test(s.label))
  return (zh ?? subs[0])?.key ?? ''
}

export function PlayPage() {
  const { fileId } = useParams()
  const id = Number(fileId)
  const [params] = useSearchParams()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const toast = useToast()
  const videoRef = useRef<HTMLVideoElement>(null)
  const playerRef = useRef<HTMLDivElement>(null)
  const idleTimer = useRef<number | undefined>(undefined)
  // 换源后要接着放的位置；换源前是暂停的就保持暂停
  const resumeAt = useRef<number | null>(null)
  const keepPaused = useRef(false)
  // 当前这一路从几秒开始放：画面出来之前 currentTime 还是 0，不能当成真实进度
  const startedAt = useRef(0)
  const skipped = useRef<Set<string>>(new Set())

  const { data } = useQuery({
    queryKey: ['file', id],
    queryFn: () => api.fileInfo(id),
    enabled: Number.isFinite(id) && id > 0,
  })
  // E1 播放协商：探测失败（本机没 ffmpeg）时只能直放
  const { data: probe, isFetched: probed } = useQuery({
    queryKey: ['probe', id],
    queryFn: () => api.probe(id),
    enabled: Number.isFinite(id) && id > 0,
    retry: false,
  })

  // 换集时页面不重建，用文件 id 区分这一路是不是给当前文件定的
  const [chosen, setChosen] = useState<(PlaySource & { fileId: number }) | null>(null)
  const source = chosen?.fileId === id ? chosen : null
  const mode = source?.mode ?? 'direct'
  const audio = source?.audio ?? 0
  const [loading, setLoading] = useState(true)
  const [playing, setPlaying] = useState(false)
  const [pos, setPos] = useState(0)
  const [mediaDur, setMediaDur] = useState(0)
  const [idle, setIdle] = useState(false)
  const [volume, setVolume] = useState(1)
  const [muted, setMuted] = useState(false)
  const [fullscreen, setFullscreen] = useState(false)
  const [hoverAt, setHoverAt] = useState<{ x: number; t: number } | null>(null)
  const [panel, setPanel] = useState<'' | 'versions' | 'quality' | 'tracks' | 'mark'>('')
  const [sub, setSub] = useState<string | null>(null)
  const [segments, setSegments] = useState<SkipSegment[]>([])
  const [mark, setMark] = useState<{ opStart?: number; opEnd?: number; edStart?: number; edEnd?: number; apply: boolean }>({
    apply: true,
  })

  const dur = probe?.duration && probe.duration > 0 ? probe.duration : mediaDur

  // 换集：上一集留下的位置、暂停状态、已跳过的区间都作废
  useEffect(() => {
    resumeAt.current = null
    keepPaused.current = false
    startedAt.current = 0
    skipped.current.clear()
  }, [id])

  // 探测完定下怎么放：设备上次选的画质 → 默认画质；原画按格式规则决定直放还是转换
  useEffect(() => {
    if (probed) setChosen({ ...initialSource(probe), fileId: id })
  }, [probe, probed, id])

  /** 真实播放位置；换源后画面还没出来时，是打算开始放的位置。 */
  const position = useCallback(() => {
    const t = videoRef.current?.currentTime ?? 0
    return t < 1 ? Math.max(t, startedAt.current) : t
  }, [])

  // 挂载视频源：直放用 Range 流；转码用 HLS（Safari 原生，其它浏览器走 hls.js）
  const loaded = Boolean(data)
  useEffect(() => {
    const v = videoRef.current
    if (!v || !loaded || !source) return
    let at = resumeAt.current
    if (at === null) {
      // 第一次打开：地址里指定的时间，或上次看到的位置（§8.2）
      at = Number(params.get('t')) || 0
      const p = data?.progress
      if (at <= 0 && p && !p.finished && p.positionSec > 1 && (!dur || p.positionSec < dur - 3)) {
        at = p.positionSec
        toast.push(`已从 ${formatDuration(at)} 继续`)
      }
    }
    v.autoplay = !keepPaused.current
    keepPaused.current = false
    startedAt.current = at
    resumeAt.current = at
    setPos(at)
    setLoading(true)
    if (source.mode === 'direct' || !probe) {
      v.src = streamUrl(id)
      return
    }
    const url = hlsUrl(id, { audio: source.audio, quality: source.quality, target: pickTarget(probe), at })
    if (!Hls.isSupported()) {
      v.src = url
      return
    }
    resumeAt.current = null // hls.js 自己会从 startPosition 开始
    const hls = new Hls({
      startPosition: at > 0 ? at : -1,
      maxBufferLength: 30,
      manifestLoadPolicy: slowLoad,
      fragLoadPolicy: slowLoad,
    })
    let recovered = false
    hls.on(Hls.Events.ERROR, (_, err) => {
      if (!err.fatal) return
      if (err.type === Hls.ErrorTypes.MEDIA_ERROR && !recovered) {
        recovered = true
        hls.recoverMediaError()
        return
      }
      hls.stopLoad()
      setLoading(false)
      void serverReason(err.frag?.url ?? err.url).then((why) => toast.push(why || `转码播放出错：${err.details}`, 'error'))
    })
    hls.loadSource(url)
    hls.attachMedia(v)
    return () => hls.destroy()
    // 只在换文件 / 换源时重新挂载；片长、进度等后来才变的数据不能打断播放
  }, [source, loaded, id])

  const switchSource = (next: Partial<PlaySource>) => {
    if (!source) return
    resumeAt.current = position()
    keepPaused.current = Boolean(videoRef.current?.paused) && !loading
    setChosen({ ...source, ...next })
  }

  const pickQuality = (quality: string, nextMode: PlaySource['mode']) => {
    saveQuality(quality)
    setPanel('')
    if (source?.quality === quality && source.mode === nextMode) return
    switchSource({ quality, mode: nextMode })
  }

  const report = useCallback(
    (finished?: boolean) => {
      const v = videoRef.current
      if (!v || !data || !data.episode) return
      const at = position()
      const duration = dur || (Number.isFinite(v.duration) ? v.duration : 0)
      const auto = duration > 0 && at / duration > 0.95
      void api
        .progress({
          workId: data.work.id,
          episodeId: data.episode.id,
          fileId: data.file.id,
          positionSec: at,
          durationSec: duration,
          finished: finished ?? auto,
        })
        .then((r) => {
          if (r.autoCollection === 'doing') {
            toast.push(`已把「${data.work.titleCn}」设为在看`)
          } else if (r.autoCollection === 'collect') {
            toast.push(`「${data.work.titleCn}」正片全部看完，已改为看过`, 'success', {
              label: '撤销',
              onClick: () => {
                void api.setCollection(data.work.id, 'doing').then(() => qc.invalidateQueries({ queryKey: ['home'] }))
              },
            })
          }
        })
        .catch(() => {
          /* 进度上报失败不打断播放 */
        })
    },
    [data, dur, toast, qc, position],
  )

  const fallbackToTranscode = () => {
    toast.push('浏览器不能直接播放这个格式，改用转码播放')
    switchSource({ mode: 'hls' })
  }

  const onLoadedMetadata = () => {
    const v = videoRef.current
    if (!v) return
    setMediaDur(Number.isFinite(v.duration) ? v.duration : 0)
    // 只有声音没有画面：视频编码浏览器解不了，却没有报错
    if (mode === 'direct' && probe?.videoCodec && v.videoWidth === 0) {
      fallbackToTranscode()
      return
    }
    if (resumeAt.current) v.currentTime = resumeAt.current
    resumeAt.current = null
  }

  const onError = () => {
    if (!videoRef.current?.error) return
    if (mode === 'direct' && probe) fallbackToTranscode()
    else if (mode === 'direct') {
      setLoading(false)
      toast.push('浏览器不能直接播放这个格式；服务器上没有 ffmpeg，无法转码', 'error')
    }
  }

  // 跳过片头片尾（D23 / E4）：知道片长后取一次区间
  useEffect(() => {
    if (!data || dur <= 0) return
    let cancelled = false
    api
      .skips(id, dur)
      .then((r) => !cancelled && setSegments(r.segments))
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [id, data, dur])

  const activeSeg = segments.find((s) => pos >= s.startSec && pos < s.endSec - 1)
  useEffect(() => {
    if (!activeSeg || !data?.autoSkip) return
    const key = `${activeSeg.kind}:${activeSeg.startSec}`
    if (skipped.current.has(key)) return
    skipped.current.add(key)
    if (videoRef.current) videoRef.current.currentTime = activeSeg.endSec
    toast.push(activeSeg.kind === 'op' ? '已跳过片头' : '已跳过片尾')
  }, [activeSeg, data?.autoSkip, toast])

  // 播放中每 5 秒上报一次
  useEffect(() => {
    if (!playing) return
    const timer = window.setInterval(() => report(), REPORT_INTERVAL)
    return () => window.clearInterval(timer)
  }, [playing, report])

  // 退出页面时上报
  useEffect(() => {
    return () => {
      report()
    }
  }, [report])

  const wake = () => {
    setIdle(false)
    window.clearTimeout(idleTimer.current)
    idleTimer.current = window.setTimeout(() => {
      if (videoRef.current && !videoRef.current.paused) setIdle(true)
    }, 2600)
  }

  const toggle = useCallback(() => {
    const v = videoRef.current
    if (!v) return
    if (v.paused) void v.play()
    else v.pause()
  }, [])

  const seekBy = useCallback((delta: number) => {
    const v = videoRef.current
    if (!v) return
    v.currentTime = Math.max(0, position() + delta)
  }, [position])

  // 音量 / 静音 / 全屏
  const applyVolume = useCallback((next: number) => {
    const v = videoRef.current
    if (!v) return
    const clamped = Math.max(0, Math.min(1, next))
    v.volume = clamped
    v.muted = clamped === 0
    setVolume(clamped)
    setMuted(v.muted)
  }, [])

  const toggleMute = useCallback(() => {
    const v = videoRef.current
    if (!v) return
    v.muted = !v.muted
    setMuted(v.muted)
  }, [])

  const toggleFullscreen = useCallback(() => {
    if (document.fullscreenElement) void document.exitFullscreen()
    else void playerRef.current?.requestFullscreen?.()
  }, [])

  useEffect(() => {
    const onFs = () => setFullscreen(Boolean(document.fullscreenElement))
    document.addEventListener('fullscreenchange', onFs)
    return () => document.removeEventListener('fullscreenchange', onFs)
  }, [])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.target instanceof HTMLInputElement || e.target instanceof HTMLSelectElement) return
      switch (e.key) {
        case ' ':
        case 'k':
          e.preventDefault()
          toggle()
          break
        case 'ArrowRight':
          e.preventDefault()
          seekBy(5)
          break
        case 'ArrowLeft':
          e.preventDefault()
          seekBy(-5)
          break
        case 'ArrowUp':
          e.preventDefault()
          applyVolume((videoRef.current?.volume ?? 1) + 0.1)
          break
        case 'ArrowDown':
          e.preventDefault()
          applyVolume((videoRef.current?.volume ?? 1) - 0.1)
          break
        case 'm':
        case 'M':
          toggleMute()
          break
        case 'f':
        case 'F':
          toggleFullscreen()
          break
        case 'Escape':
          if (panel) setPanel('')
          else navigate(-1)
          break
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [toggle, seekBy, navigate, panel, applyVolume, toggleMute, toggleFullscreen])

  // 字幕：内封（转成 WebVTT）+ 同一版本带的外挂字幕文件（E5）
  const subs: SubOption[] = useMemo(() => {
    const out: SubOption[] = []
    for (const t of probe?.subtitles ?? []) {
      if (!TEXT_SUBS.has(t.codec)) continue
      out.push({
        key: `e${t.index}`,
        label: t.title || t.language || `内封字幕 ${t.index + 1}`,
        src: subtitleUrl(id, `e${t.index}`),
      })
    }
    for (const f of data?.subFiles ?? []) {
      out.push({ key: `f${f.id}`, label: f.relPath.split('/').pop() ?? `外挂字幕 ${f.id}`, src: subtitleUrl(id, `f${f.id}`) })
    }
    return out
  }, [probe, data, id])

  const activeSub = sub ?? pickDefaultSub(subs)
  useEffect(() => {
    const v = videoRef.current
    if (!v) return
    for (let i = 0; i < v.textTracks.length; i++) {
      const tr = v.textTracks[i]
      tr.mode = tr.id === activeSub ? 'showing' : 'disabled'
    }
  }, [activeSub, subs, source])

  const scrub = (e: React.MouseEvent<HTMLDivElement>) => {
    const v = videoRef.current
    if (!v || !dur) return
    const rect = e.currentTarget.getBoundingClientRect()
    const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width))
    v.currentTime = ratio * dur
  }

  const saveMark = async (kind: 'op' | 'ed') => {
    const start = kind === 'op' ? mark.opStart : mark.edStart
    const end = kind === 'op' ? mark.opEnd : mark.edEnd
    if (start === undefined || end === undefined || end <= start) {
      toast.push('先标开始，再标结束（结束要晚于开始）', 'error')
      return
    }
    try {
      const r = await api.setSkip(id, { kind, startSec: start, endSec: end, applyToSubgroup: mark.apply })
      toast.push(`已保存${kind === 'op' ? '片头' : '片尾'}区间${r.applied > 1 ? `，套用到 ${r.applied} 个文件` : ''}`, 'success')
      const fresh = await api.skips(id, dur)
      setSegments(fresh.segments)
    } catch (e) {
      toast.push(e instanceof Error ? e.message : '保存失败', 'error')
    }
  }

  const clearMark = async (kind: 'op' | 'ed') => {
    await api.deleteSkip(id, kind)
    const fresh = await api.skips(id, dur)
    setSegments(fresh.segments)
    toast.push(`已删除手动标记的${kind === 'op' ? '片头' : '片尾'}`)
  }

  if (!data) {
    return (
      <div className="player">
        <div className="player__stage">
          <span className="spinner" />
        </div>
      </div>
    )
  }

  const { work, episode, file, versions, next } = data
  const label = episode ? epLabel(episode.type, episode.epNo) : ''
  const audioTracks = probe?.audio ?? []
  const playback = probe?.playback
  const tier = playback?.qualities.find((q) => q.id === source?.quality)
  const qualityName = tier ? tier.id : '原画'
  // 现在这一路是怎么来的，写在画质菜单里
  const target = probe ? TARGET_LABEL[pickTarget(probe)] : ''
  const howItPlays = !probe
    ? '服务器上没有 ffmpeg / ffprobe，只能播放原文件。'
    : mode === 'direct'
      ? `正在直放原文件：${codecLabel(probe.videoCodec)}${probe.bitrateKbps ? `，约 ${formatKbps(probe.bitrateKbps)}` : ''}`
      : tier
        ? `正在转码：${codecLabel(probe.videoCodec)} → ${target}${tier.id}，最高 ${formatKbps(tier.videoKbps)}`
        : probe.playback.copyVideo
          ? `正在换封装：${target}，画面不重新编码`
          : `正在转码：${codecLabel(probe.videoCodec)} → ${target}，分辨率不变`
  const fmt = (t?: number) => (t === undefined ? '—' : formatDuration(t))

  return (
    <div
      className={`player ${idle && !panel ? 'player--idle' : ''}`}
      onMouseMove={wake}
      ref={playerRef}
    >
      <div className="player__stage">
        <video
          ref={videoRef}
          className="player__video"
          poster={img(work.bannerUrl || work.coverUrl)}
          playsInline
          onLoadedMetadata={onLoadedMetadata}
          onDurationChange={() => setMediaDur(videoRef.current?.duration || 0)}
          onError={onError}
          onTimeUpdate={() => {
            if ((videoRef.current?.currentTime ?? 0) >= 1) startedAt.current = 0
            setPos(position())
          }}
          onWaiting={() => setLoading(true)}
          onCanPlay={() => setLoading(false)}
          onPlaying={() => setLoading(false)}
          onPlay={() => {
            setPlaying(true)
            wake()
          }}
          onPause={() => {
            setPlaying(false)
            report()
          }}
          onSeeked={() => report()}
          onEnded={() => {
            setPlaying(false)
            report(true)
          }}
          onClick={toggle}
        >
          {subs.map((s) => (
            <track key={`${mode}-${source?.quality}-${audio}-${s.key}`} id={s.key} kind="subtitles" label={s.label} src={s.src} />
          ))}
        </video>

        {loading && (
          <div className="player__loading" role="status">
            <span className="spinner" aria-hidden />
            {mode === 'hls' ? '正在转码…' : '正在载入…'}
          </div>
        )}

        {activeSeg && !data.autoSkip && (
          <button
            type="button"
            className="player__skip"
            onClick={() => {
              if (videoRef.current) videoRef.current.currentTime = activeSeg.endSec
            }}
          >
            {activeSeg.kind === 'op' ? '跳过片头' : '跳过片尾'} →
          </button>
        )}

        <div className="player__top">
          <PlayerButton
            icon="chevron-left"
            label="返回作品页"
            onClick={() => navigate(`/works/${work.id}`)}
            tipSide="bottom"
            tipAlign="start"
          />
          <div className="player__titles">
            <div className="player__title">
              {work.titleCn}
              {label ? ` · ${label}` : ''}
            </div>
            <div className="player__sub">
              {episode ? episodeTitle(episode) : file.logicalName} · {formatBytes(file.sizeBytes)}
              {mode === 'hls' ? ` · ${qualityName}（转码播放）` : ''}
            </div>
          </div>
        </div>

        <div className="player__controls">
          {panel === 'versions' && versions.length > 1 && (
            <div className="player__versions">
              {versions.map((v) => (
                <button
                  key={v.id}
                  type="button"
                  className={`player__version ${v.id === file.id ? 'player__version--active' : ''}`}
                  onClick={() => {
                    report()
                    navigate(`/play/${v.id}?t=${Math.floor(pos)}`)
                  }}
                >
                  {v.relPath.split(']')[0].replace('[', '') || `版本 ${v.id}`}
                </button>
              ))}
            </div>
          )}

          {panel === 'quality' && (
            <div className="player__panel" role="group" aria-label="画质">
              <button
                type="button"
                className={`player__version ${mode === 'direct' ? 'player__version--active' : ''}`}
                aria-pressed={mode === 'direct'}
                onClick={() => pickQuality(ORIGINAL, 'direct')}
              >
                原画 · 直放
              </button>
              {probe && (
                <button
                  type="button"
                  className={`player__version ${mode === 'hls' && !tier ? 'player__version--active' : ''}`}
                  aria-pressed={mode === 'hls' && !tier}
                  onClick={() => pickQuality(ORIGINAL, 'hls')}
                >
                  原画 · 转成 {target}
                </button>
              )}
              {playback?.qualities.map((q) => (
                <button
                  key={q.id}
                  type="button"
                  className={`player__version ${tier?.id === q.id ? 'player__version--active' : ''}`}
                  aria-pressed={tier?.id === q.id}
                  onClick={() => pickQuality(q.id, 'hls')}
                >
                  {q.id} · {formatKbps(q.videoKbps)}
                </button>
              ))}
              <span className="player__hint player__hint--row">{howItPlays}</span>
            </div>
          )}

          {panel === 'tracks' && (
            <div className="player__panel">
              <label className="player__field">
                <span>字幕</span>
                <select className="select" value={activeSub} onChange={(e) => setSub(e.target.value)}>
                  <option value="">关闭</option>
                  {subs.map((s) => (
                    <option key={s.key} value={s.key}>
                      {s.label}
                    </option>
                  ))}
                </select>
              </label>
              {audioTracks.length > 1 && (
                <label className="player__field">
                  <span>音轨</span>
                  <select
                    className="select"
                    value={audio}
                    onChange={(e) => switchSource({ mode: 'hls', audio: Number(e.target.value) })}
                  >
                    {audioTracks.map((t) => (
                      <option key={t.index} value={t.index}>
                        {t.title || t.language || `音轨 ${t.index + 1}`} · {t.codec}
                      </option>
                    ))}
                  </select>
                </label>
              )}
              {subs.length === 0 && <span className="player__hint">这个版本没有可用的文字字幕（图形字幕暂不支持）。</span>}
            </div>
          )}

          {panel === 'mark' && (
            <div className="player__panel player__panel--mark">
              <div className="player__markrow">
                <span>片头</span>
                <button type="button" className="player__version" onClick={() => setMark((m) => ({ ...m, opStart: pos }))}>
                  开始 = {fmt(mark.opStart)}
                </button>
                <button type="button" className="player__version" onClick={() => setMark((m) => ({ ...m, opEnd: pos }))}>
                  结束 = {fmt(mark.opEnd)}
                </button>
                <button type="button" className="player__version player__version--active" onClick={() => saveMark('op')}>
                  保存
                </button>
                <button type="button" className="player__version" onClick={() => clearMark('op')}>
                  删除手动标记
                </button>
              </div>
              <div className="player__markrow">
                <span>片尾</span>
                <button type="button" className="player__version" onClick={() => setMark((m) => ({ ...m, edStart: pos }))}>
                  开始 = {fmt(mark.edStart)}
                </button>
                <button type="button" className="player__version" onClick={() => setMark((m) => ({ ...m, edEnd: pos }))}>
                  结束 = {fmt(mark.edEnd)}
                </button>
                <button type="button" className="player__version player__version--active" onClick={() => saveMark('ed')}>
                  保存
                </button>
                <button type="button" className="player__version" onClick={() => clearMark('ed')}>
                  删除手动标记
                </button>
              </div>
              <label className="player__check">
                <input type="checkbox" checked={mark.apply} onChange={(e) => setMark((m) => ({ ...m, apply: e.target.checked }))} />
                套用到这部番同一字幕组的其它集
              </label>
              <span className="player__hint">
                当前区间：
                {segments.length === 0
                  ? '没有（AniSkip / 指纹检测都还没数据）'
                  : segments
                      .map(
                        (s) =>
                          `${s.kind === 'op' ? '片头' : '片尾'} ${formatDuration(s.startSec)}–${formatDuration(s.endSec)}（${
                            s.source === 'manual' ? '手动' : s.source === 'fingerprint' ? '指纹' : 'AniSkip'
                          }）`,
                      )
                      .join('；')}
              </span>
            </div>
          )}

          <div
            className="player__scrub"
            onClick={scrub}
            onMouseMove={(e) => {
              if (!dur) return
              const rect = e.currentTarget.getBoundingClientRect()
              const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width))
              setHoverAt({ x: ratio * rect.width, t: ratio * dur })
            }}
            onMouseLeave={() => setHoverAt(null)}
            role="slider"
            aria-label="播放进度"
            aria-valuemin={0}
            aria-valuemax={Math.round(dur)}
            aria-valuenow={Math.round(pos)}
            tabIndex={0}
          >
            {hoverAt && (
              <span className="player__scrub-tip mono" style={{ left: hoverAt.x }} aria-hidden>
                {formatDuration(hoverAt.t)}
              </span>
            )}
            <div className="player__scrub-track">
              {segments.map((s) => (
                <span
                  key={`${s.kind}-${s.source}`}
                  className="player__scrub-seg"
                  style={{
                    left: `${dur > 0 ? (s.startSec / dur) * 100 : 0}%`,
                    width: `${dur > 0 ? ((s.endSec - s.startSec) / dur) * 100 : 0}%`,
                  }}
                  aria-hidden
                />
              ))}
              <span className="player__scrub-fill" style={{ width: `${dur > 0 ? (pos / dur) * 100 : 0}%` }} />
            </div>
          </div>

          <div className="player__row">
            <PlayerButton
              icon={playing ? 'pause' : 'play'}
              label={playing ? '暂停（空格）' : '播放（空格）'}
              onClick={toggle}
              size={26}
              className="player__btn--play"
              tipAlign="start"
            />
            <PlayerButton icon="back-10" label="后退 10 秒" onClick={() => seekBy(-10)} size={28} />
            <PlayerButton icon="forward-10" label="前进 10 秒" onClick={() => seekBy(10)} size={28} />
            <span className="player__time mono">
              {formatDuration(pos)} / {formatDuration(dur)}
            </span>
            <span className="player__spacer" />
            <button
              type="button"
              className={`player__version ${panel === 'quality' ? 'player__version--active' : ''}`}
              onClick={() => setPanel((p) => (p === 'quality' ? '' : 'quality'))}
              aria-expanded={panel === 'quality'}
            >
              画质 · {qualityName}
            </button>
            <button
              type="button"
              className={`player__version ${panel === 'tracks' ? 'player__version--active' : ''}`}
              onClick={() => setPanel((p) => (p === 'tracks' ? '' : 'tracks'))}
              aria-expanded={panel === 'tracks'}
            >
              字幕 / 音轨
            </button>
            <button
              type="button"
              className={`player__version ${panel === 'mark' ? 'player__version--active' : ''}`}
              onClick={() => setPanel((p) => (p === 'mark' ? '' : 'mark'))}
              aria-expanded={panel === 'mark'}
            >
              标记片头片尾
            </button>
            {versions.length > 1 && (
              <button
                type="button"
                className={`player__version ${panel === 'versions' ? 'player__version--active' : ''}`}
                onClick={() => setPanel((p) => (p === 'versions' ? '' : 'versions'))}
              >
                版本 ×{versions.length}
              </button>
            )}
            {next && (
              <button
                type="button"
                className="player__version player__version--active"
                onClick={() => {
                  report()
                  navigate(`/play/${next.fileId}`)
                }}
              >
                下一集 {next.label} →
              </button>
            )}
            <span className="player__vol">
              <PlayerButton
                icon={muted || volume === 0 ? 'mute' : 'volume'}
                label={muted || volume === 0 ? '取消静音（M）' : '静音（M）'}
                onClick={toggleMute}
              />
              <input
                className="player__volrange"
                type="range"
                min={0}
                max={1}
                step={0.05}
                value={muted ? 0 : volume}
                onChange={(e) => applyVolume(Number(e.target.value))}
                aria-label="音量"
              />
            </span>
            <PlayerButton
              icon={fullscreen ? 'fullscreen-exit' : 'fullscreen'}
              label={fullscreen ? '退出全屏（F）' : '全屏（F）'}
              onClick={toggleFullscreen}
              tipAlign="end"
            />
          </div>
        </div>
      </div>
    </div>
  )
}
