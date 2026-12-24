import { img } from '../lib/art'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import Hls from 'hls.js'
import { api, hlsUrl, streamUrl, subtitleUrl } from '../api/client'
import type { SkipSegment } from '../api/types'
import { Icon } from '../components/Icon'
import { MediaSpec, codecName } from '../components/MediaSpec'
import { useToast } from '../components/Toast'
import { channelLabel, epLabel, episodeTitle, formatBitrate, formatBytes, formatDuration } from '../lib/format'
import { fileQuery } from '../lib/pageQueries'

const REPORT_INTERVAL = 5000

// 浏览器能转成 WebVTT 的字幕编码；图形字幕（PGS / VobSub）不行
const TEXT_SUBS = new Set(['ass', 'ssa', 'subrip', 'srt', 'webvtt', 'mov_text', 'text'])

type LiveStats = {
  width: number
  height: number
  ahead: number
  dropped: number
  total: number
  rate: number
  bandwidth: number
  waiting: boolean
}

type SubOption = { key: string; label: string; src: string }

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
  const resumeAt = useRef<number | null>(null)
  const skipped = useRef<Set<string>>(new Set())
  const hlsRef = useRef<Hls | null>(null)

  const { data } = useQuery({
    ...fileQuery(id),
    enabled: Number.isFinite(id) && id > 0,
  })
  // E1 播放协商：探测失败（本机没 ffmpeg）时只能直放
  const { data: probe, isFetched: probed } = useQuery({
    queryKey: ['probe', id],
    queryFn: () => api.probe(id),
    enabled: Number.isFinite(id) && id > 0,
    retry: false,
  })

  const [mode, setMode] = useState<'direct' | 'hls'>('direct')
  const [audio, setAudio] = useState(0)
  const [playing, setPlaying] = useState(false)
  const [pos, setPos] = useState(0)
  const [mediaDur, setMediaDur] = useState(0)
  const [idle, setIdle] = useState(false)
  const [volume, setVolume] = useState(1)
  const [muted, setMuted] = useState(false)
  const [fullscreen, setFullscreen] = useState(false)
  const [hoverAt, setHoverAt] = useState<{ x: number; t: number } | null>(null)
  const [panel, setPanel] = useState<'' | 'versions' | 'tracks' | 'mark'>('')
  const [info, setInfo] = useState(false)
  const [live, setLive] = useState<LiveStats | null>(null)
  const [sub, setSub] = useState<string | null>(null)
  const [segments, setSegments] = useState<SkipSegment[]>([])
  const [mark, setMark] = useState<{ opStart?: number; opEnd?: number; edStart?: number; edEnd?: number; apply: boolean }>({
    apply: true,
  })

  const dur = probe?.duration && probe.duration > 0 ? probe.duration : mediaDur

  // 探测到浏览器大概率放不了（HEVC in MKV、AC3 音轨等）就直接转码
  useEffect(() => {
    if (probe && !probe.directLikely) setMode('hls')
  }, [probe])

  // 挂载视频源：直放用 Range 流；转码用 HLS（Safari 原生，其它浏览器走 hls.js）
  // <video> 要等文件信息回来才渲染：没渲染出来就跑一次、之后又没有依赖变化的话，视频会永远没有 src
  const mounted = Boolean(data)
  useEffect(() => {
    const v = videoRef.current
    if (!v || !probed || !mounted) return
    if (mode === 'direct') {
      v.src = streamUrl(id)
      return
    }
    const url = hlsUrl(id, audio)
    if (Hls.isSupported()) {
      const hls = new Hls({ maxBufferLength: 30 })
      hlsRef.current = hls
      hls.loadSource(url)
      hls.attachMedia(v)
      hls.on(Hls.Events.ERROR, (_, err) => {
        if (err.fatal) toast.push(`转码播放出错：${err.details}`, 'error')
      })
      return () => {
        hlsRef.current = null
        hls.destroy()
      }
    }
    v.src = url
  }, [mode, audio, id, probed, mounted, toast])

  // 播放信息面板：打开时才取。规格里的转码方案按当前音轨算；转码进度只在转码播放时轮询
  const { data: spec } = useQuery({
    queryKey: ['probe', id, audio],
    queryFn: () => api.probe(id, audio),
    enabled: info && Number.isFinite(id) && id > 0,
    retry: false,
  })
  const { data: hlsState } = useQuery({
    queryKey: ['hls-status', id, audio],
    queryFn: () => api.hlsStatus(id, audio),
    enabled: info && mode === 'hls',
    refetchInterval: 2000,
  })
  useEffect(() => {
    if (!info) return
    const read = () => {
      const v = videoRef.current
      if (!v) return
      let ahead = 0
      for (let i = 0; i < v.buffered.length; i++) {
        if (v.buffered.start(i) <= v.currentTime && v.buffered.end(i) >= v.currentTime) ahead = v.buffered.end(i) - v.currentTime
      }
      const q = v.getVideoPlaybackQuality?.()
      const bw = hlsRef.current?.bandwidthEstimate
      setLive({
        width: v.videoWidth,
        height: v.videoHeight,
        ahead,
        dropped: q?.droppedVideoFrames ?? 0,
        total: q?.totalVideoFrames ?? 0,
        rate: v.playbackRate,
        bandwidth: bw && Number.isFinite(bw) ? bw : 0,
        waiting: v.readyState < 3 && !v.paused,
      })
    }
    read()
    const timer = window.setInterval(read, 1000)
    return () => window.clearInterval(timer)
  }, [info, mode])

  const switchSource = (next: { mode?: 'direct' | 'hls'; audio?: number }) => {
    resumeAt.current = videoRef.current?.currentTime ?? 0
    if (next.mode) setMode(next.mode)
    if (next.audio !== undefined) setAudio(next.audio)
  }

  const report = useCallback(
    (finished?: boolean) => {
      const v = videoRef.current
      if (!v || !data || !data.episode) return
      const duration = dur || (Number.isFinite(v.duration) ? v.duration : 0)
      const auto = duration > 0 && v.currentTime / duration > 0.95
      void api
        .progress({
          workId: data.work.id,
          episodeId: data.episode.id,
          fileId: data.file.id,
          positionSec: v.currentTime,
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
    [data, dur, toast, qc],
  )

  // 载入后从上次位置续播（§8.2）；切换版本 / 音轨 / 转码时保留当前位置。
  const onLoadedMetadata = () => {
    const v = videoRef.current
    if (!v) return
    setMediaDur(Number.isFinite(v.duration) ? v.duration : 0)
    if (resumeAt.current !== null) {
      v.currentTime = resumeAt.current
      resumeAt.current = null
      return
    }
    const t = Number(params.get('t'))
    if (Number.isFinite(t) && t > 0) {
      v.currentTime = t
      return
    }
    const p = data?.progress
    if (p && !p.finished && p.positionSec > 1 && (!dur || p.positionSec < dur - 3)) {
      v.currentTime = p.positionSec
      toast.push(`已从 ${formatDuration(p.positionSec)} 继续`)
    }
  }

  const onError = () => {
    if (mode === 'direct' && probe) {
      toast.push('浏览器不能直接播放这个格式，改用转码播放')
      switchSource({ mode: 'hls' })
    } else if (mode === 'direct') {
      toast.push('浏览器不能直接播放这个格式；本机没有 ffmpeg，无法转码', 'error')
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
    v.currentTime = Math.max(0, v.currentTime + delta)
  }, [])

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
        case 'i':
        case 'I':
          setInfo((v) => !v)
          break
        case 'Escape':
          if (info) setInfo(false)
          else if (panel) setPanel('')
          else navigate(-1)
          break
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [toggle, seekBy, navigate, panel, info, applyVolume, toggleMute, toggleFullscreen])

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
  }, [activeSub, subs, mode])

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
      <div className="player" data-zoom-hero="">
        <div className="player__stage">
          <span className="spinner" />
        </div>
      </div>
    )
  }

  const { work, episode, file, versions, next } = data
  const label = episode ? epLabel(episode.type, episode.epNo) : ''
  const audioTracks = probe?.audio ?? []
  const fmt = (t?: number) => (t === undefined ? '—' : formatDuration(t))

  return (
    <div
      className={`player ${idle && !panel ? 'player--idle' : ''}`}
      data-zoom-hero={episode ? `ep-${episode.id}` : undefined}
      onMouseMove={wake}
      ref={playerRef}
    >
      <div className="player__stage">
        <video
          ref={videoRef}
          className="player__video"
          poster={img(work.bannerUrl || work.coverUrl)}
          autoPlay
          playsInline
          onLoadedMetadata={onLoadedMetadata}
          onDurationChange={() => setMediaDur(videoRef.current?.duration || 0)}
          onError={onError}
          onTimeUpdate={() => setPos(videoRef.current?.currentTime ?? 0)}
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
            <track key={`${mode}-${s.key}`} id={s.key} kind="subtitles" label={s.label} src={s.src} />
          ))}
        </video>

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
          <button
            type="button"
            className="player__btn"
            onClick={() => navigate(`/works/${work.id}`)}
            aria-label="返回作品页"
          >
            ‹
          </button>
          <div className="player__titles">
            <div className="player__title">
              {work.titleCn}
              {label ? ` · ${label}` : ''}
            </div>
            <div className="player__sub">
              {episode ? episodeTitle(episode) : file.logicalName} · {formatBytes(file.sizeBytes)}
              {mode === 'hls' ? ' · 转码播放' : ''}
            </div>
          </div>
        </div>

        {info && (
          <aside className="player__info" aria-label="播放信息">
            <div className="player__infohead">
              <strong>播放信息</strong>
              <button type="button" className="player__btn" onClick={() => setInfo(false)} aria-label="关闭播放信息">
                ×
              </button>
            </div>

            <h3>播放方式</h3>
            <dl className="spec">
              <div className="spec__row">
                <dt>当前</dt>
                <dd>{mode === 'hls' ? '转码播放（HLS）' : '直放（原文件，不转码）'}</dd>
              </div>
            </dl>

            <h3>实时</h3>
            <dl className="spec">
              <div className="spec__row">
                <dt>画面</dt>
                <dd>{live && live.width > 0 ? `${live.width}×${live.height}（实际解码）` : '—'}</dd>
              </div>
              <div className="spec__row">
                <dt>缓冲</dt>
                <dd>
                  {live ? `${live.ahead.toFixed(1)} 秒` : '—'}
                  {live?.waiting && <span className="chip">缓冲中</span>}
                </dd>
              </div>
              <div className="spec__row">
                <dt>丢帧</dt>
                <dd>
                  {live ? `${live.dropped} / ${live.total}` : '—'}
                  {live && live.total > 0 && <span className="dim"> （{((live.dropped / live.total) * 100).toFixed(1)}%）</span>}
                </dd>
              </div>
              {mode === 'hls' && (
                <div className="spec__row">
                  <dt>下载带宽</dt>
                  <dd>{live && live.bandwidth > 0 ? formatBitrate(live.bandwidth) : '—'}</dd>
                </div>
              )}
              <div className="spec__row">
                <dt>倍速</dt>
                <dd>{live ? `${live.rate}×` : '—'}</dd>
              </div>
            </dl>

            {mode === 'hls' && (
              <>
                <h3>转码规格</h3>
                {spec ? (
                  <dl className="spec">
                    <div className="spec__row">
                      <dt>视频</dt>
                      <dd>
                        {spec.transcode.video.action === 'copy'
                          ? `不重新编码，只重新封装（源已是 ${codecName(spec.videoCodec)}）`
                          : `重新编码：${spec.transcode.video.encoder} · preset ${spec.transcode.video.preset} · CRF ${spec.transcode.video.crf} · ${spec.transcode.video.pixFmt}`}
                      </dd>
                    </div>
                    <div className="spec__row">
                      <dt>音频</dt>
                      <dd>
                        {codecName(spec.transcode.audio.codec)} · {channelLabel(spec.transcode.audio.channels, '')} ·{' '}
                        {formatBitrate(spec.transcode.audio.bitRate)}
                        <span className="dim">
                          {' '}
                          ← 音轨 {spec.transcode.audio.sourceTrack + 1}（{codecName(spec.transcode.audio.sourceCodec)}）
                        </span>
                      </dd>
                    </div>
                    <div className="spec__row">
                      <dt>封装</dt>
                      <dd>
                        {spec.transcode.container} · 每片 {spec.transcode.segmentSec} 秒
                      </dd>
                    </div>
                    <div className="spec__row">
                      <dt>进度</dt>
                      <dd>
                        {hlsState
                          ? `${formatDuration(hlsState.transcodedSec)} / ${formatDuration(spec.duration)}（${Math.round(
                              (hlsState.transcodedSec / (spec.duration || 1)) * 100,
                            )}%）· ${hlsState.done ? '已转完' : hlsState.active ? `转码中，已跑 ${formatDuration(hlsState.elapsedSec)}` : '未在转码'}`
                          : '—'}
                      </dd>
                    </div>
                    <div className="spec__row">
                      <dt>命令</dt>
                      <dd>
                        <details className="player__cmd">
                          <summary>ffmpeg 参数</summary>
                          <code>{spec.transcode.command}</code>
                        </details>
                      </dd>
                    </div>
                  </dl>
                ) : (
                  <span className="spinner" />
                )}
              </>
            )}

            <h3>源文件</h3>
            {spec ? <MediaSpec info={spec} audio={audio} /> : <span className="player__hint">读取中…</span>}
          </aside>
        )}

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
              {probe && (
                <label className="player__field">
                  <span>播放方式</span>
                  <select
                    className="select"
                    value={mode}
                    onChange={(e) => switchSource({ mode: e.target.value as 'direct' | 'hls' })}
                  >
                    <option value="direct">直放</option>
                    <option value="hls">转码（HLS）</option>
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
            <button
              type="button"
              className="player__btn player__btn--play"
              onClick={toggle}
              aria-label={playing ? '暂停' : '播放'}
            >
              {playing ? '❚❚' : <Icon name="play" size={18} />}
            </button>
            <button type="button" className="player__btn" onClick={() => seekBy(-10)} aria-label="后退 10 秒">
              «
            </button>
            <button type="button" className="player__btn" onClick={() => seekBy(10)} aria-label="前进 10 秒">
              »
            </button>
            <span className="player__time mono">
              {formatDuration(pos)} / {formatDuration(dur)}
            </span>
            <span className="player__spacer" />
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
              className={`player__version ${info ? 'player__version--active' : ''}`}
              onClick={() => setInfo((v) => !v)}
              aria-expanded={info}
              title="播放信息（I）"
            >
              播放信息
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
              <button
                type="button"
                className="player__btn"
                onClick={toggleMute}
                aria-label={muted || volume === 0 ? '取消静音（M）' : '静音（M）'}
              >
                <Icon name={muted || volume === 0 ? 'mute' : 'volume'} size={18} />
              </button>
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
            <button
              type="button"
              className="player__btn"
              onClick={toggleFullscreen}
              aria-label={fullscreen ? '退出全屏（F）' : '全屏（F）'}
            >
              <Icon name={fullscreen ? 'fullscreen-exit' : 'fullscreen'} size={18} />
            </button>
          </div>
        </div>
      </div>
    </div>
  )
}
