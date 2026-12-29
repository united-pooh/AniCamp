import { img } from '../lib/art'
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import Hls from 'hls.js'
import { AnimatePresence, motion } from 'framer-motion'
import { api, hlsUrl, streamUrl, subtitleUrl } from '../api/client'
import type { SkipSegment } from '../api/types'
import { AssLayer } from '../components/AssLayer'
import { MediaSpec, codecName } from '../components/MediaSpec'
import { PgsLayer } from '../components/PgsLayer'
import { Icon } from '../components/Icon'
import { PlayerButton } from '../components/PlayerButton'
import { ScrubBar } from '../components/ScrubBar'
import { Select } from '../components/Select'
import { useToast } from '../components/Toast'
import { channelLabel, epLabel, episodeTitle, formatBitrate, formatBytes, formatDuration } from '../lib/format'
import { EXIT, SPRING } from '../lib/motion'
import { assQuery, fileQuery, probeQuery } from '../lib/pageQueries'
import { endsFile, skipPrompt } from '../lib/skip'
import type { SkipKind, SkipPrompt } from '../lib/skip'
import {
  AUTO,
  ORIGINAL,
  formatKbps,
  canReencode,
  hlsParams,
  initialSource,
  isOriginal,
  isRemux,
  keepsVideo,
  modeFor,
  qualityLabel,
  saveQuality,
  streamOf,
  tierLabel,
} from '../lib/playback'
import type { PlaySource } from '../lib/playback'

const REPORT_INTERVAL = 5000

// 能转成 WebVTT 的字幕编码。ASS / SSA 有特效，由 AssLayer 画；PGS 是图，由 PgsLayer 画；VobSub 还放不了
const TEXT_SUBS = new Set(['ass', 'ssa', 'subrip', 'srt', 'webvtt', 'mov_text', 'text'])
const ASS_SUBS = new Set(['ass', 'ssa'])
const PGS = 'hdmv_pgs_subtitle'
const NO_SEGMENTS: SkipSegment[] = []
const SEGMENT_NAME: Record<SkipKind, string> = { op: '片头', ed: '片尾' }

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

/** src：给 `<track>` 的 WebVTT 地址；ass：特效字幕，由 AssLayer 画，画不了才用 src；pgs：内封字幕里的序号，由 PgsLayer 画 */
type SubOption = { key: string; label: string; src?: string; ass?: boolean; pgs?: number }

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
  // 这一集里点过「不跳过」的
  const kept = useRef<Set<SkipKind>>(new Set())
  // 片尾是跳过去的：放完接着放下一集
  const edSkipped = useRef(false)
  // 正在自动换到下一集：这一集按看完记，不按停下的位置算
  const finishing = useRef(false)
  const hlsRef = useRef<Hls | null>(null)
  // 这一路解码出错后，已经让 hls.js 原地恢复过一次
  const recovered = useRef(false)
  const qualityRef = useRef<HTMLDivElement>(null)
  // 直放已经失败过的文件：之后不管选哪一档都不再试直放
  const directFailed = useRef(0)
  // 上一次记进操作日志的是哪一路
  const playedAs = useRef<(PlaySource & { fileId: number }) | null>(null)

  const { data } = useQuery({
    ...fileQuery(id),
    enabled: Number.isFinite(id) && id > 0,
  })
  // E1 播放协商：探测失败（本机没 ffmpeg）时只能直放
  const { data: probe, isFetched: probed } = useQuery({
    ...probeQuery(id),
    enabled: Number.isFinite(id) && id > 0,
  })

  // 换集时页面不重建，用文件 id 区分这一路是不是给当前文件定的
  const [chosen, setChosen] = useState<(PlaySource & { fileId: number }) | null>(null)
  const source = chosen?.fileId === id ? chosen : null
  const stream = source ? streamOf(source) : ''
  const mode = source?.mode ?? 'direct'
  const audio = source?.audio ?? 0
  const remux = Boolean(probe && source && isRemux(probe, source))
  const [loading, setLoading] = useState(true)
  const [playing, setPlaying] = useState(false)
  const [pos, setPos] = useState(0)
  const [mediaDur, setMediaDur] = useState(0)
  const [idle, setIdle] = useState(false)
  const [volume, setVolume] = useState(1)
  const [muted, setMuted] = useState(false)
  const [fullscreen, setFullscreen] = useState(false)
  // 指针在进度条上：正看着预览图，控制条不能自己收起来
  const [scrubbing, setScrubbing] = useState(false)
  const [panel, setPanel] = useState<'' | 'versions' | 'quality' | 'tracks' | 'mark'>('')
  const [info, setInfo] = useState(false)
  const [live, setLive] = useState<LiveStats | null>(null)
  // 正在放的这一路在服务端的缓存键：播放途中改了转码设置，看到的仍是这一路的规格
  const [streamKey, setStreamKey] = useState('')
  const [sub, setSub] = useState<string | null>(null)
  // 特效画不出来、只能显示文字的字幕（文件 id:轨道）
  const [plainSubs, setPlainSubs] = useState<string[]>([])
  // 换集后、新的区间取回来之前，不能拿上一集的来用
  const [found, setFound] = useState<{ fileId: number; segments: SkipSegment[] } | null>(null)
  const segments = found?.fileId === id ? found.segments : NO_SEGMENTS
  const [prompt, setPrompt] = useState<SkipPrompt | null>(null)
  const [mark, setMark] = useState<{ opStart?: number; opEnd?: number; edStart?: number; edEnd?: number; apply: boolean }>({
    apply: true,
  })

  const dur = probe?.duration && probe.duration > 0 ? probe.duration : mediaDur

  // 换集：上一集留下的位置、片长、暂停状态、跳过的选择都作废
  useEffect(() => {
    resumeAt.current = null
    keepPaused.current = false
    startedAt.current = 0
    kept.current.clear()
    edSkipped.current = false
    finishing.current = false
    setPos(0)
    setMediaDur(0)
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
  // <video> 要等文件信息回来才渲染：没渲染出来就跑一次、之后又没有依赖变化的话，视频会永远没有 src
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
    // 换集后 <video> 是新建的，音量要重新设上
    v.volume = volume
    v.muted = muted
    v.autoplay = !keepPaused.current
    keepPaused.current = false
    startedAt.current = at
    resumeAt.current = at
    setPos(at)
    setLoading(true)
    setStreamKey('')
    if (source.mode === 'direct' || !probe) {
      v.src = streamUrl(id)
      return
    }
    const url = hlsUrl(id, { ...hlsParams(probe, source), at })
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
    hlsRef.current = hls
    hls.on(Hls.Events.LEVEL_LOADED, (_, d) => setStreamKey(new URL(d.details.fragments[0].url).searchParams.get('k') ?? ''))
    recovered.current = false
    hls.on(Hls.Events.ERROR, (_, err) => {
      if (!err.fatal || (err.type === Hls.ErrorTypes.MEDIA_ERROR && recoverRef.current())) return
      hls.stopLoad()
      setLoading(false)
      void serverReason(err.frag?.url ?? err.url).then((why) => toast.push(why || `转码播放出错：${err.details}`, 'error'))
    })
    hls.loadSource(url)
    hls.attachMedia(v)
    return () => {
      hlsRef.current = null
      hls.destroy()
    }
    // 只在换文件 / 换源时重新挂载；片长、进度等后来才变的数据不能打断播放
  }, [stream, loaded, id])

  // 播放信息面板：打开着、而且正在转码播放时才轮询规格与进度
  const { data: hlsState, error: hlsError } = useQuery({
    queryKey: ['hls-status', id, stream, streamKey],
    queryFn: () => api.hlsStatus(id, { ...hlsParams(probe!, source!), key: streamKey }),
    enabled: info && mode === 'hls' && Boolean(probe && source),
    refetchInterval: 2000,
    retry: false,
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

  const logPlayed = (now: PlaySource & { fileId: number }) => {
    const was = playedAs.current
    if (was && was.fileId === now.fileId && was.quality === now.quality && was.mode === now.mode && was.audio === now.audio) return
    playedAs.current = now
    const event = was?.fileId !== now.fileId ? 'start' : was.audio !== now.audio ? 'audio' : 'quality'
    void api
      .played(now.fileId, { event, mode: probe && isRemux(probe, now) ? 'remux' : now.mode, quality: qualityLabel(probe, now.quality), audio: now.audio })
      .catch(() => {
        /* 只是日志，记不上不影响播放 */
      })
  }

  const switchSource = (next: Partial<Omit<PlaySource, 'mode'>>) => {
    if (!source) return
    const to = { ...source, ...next }
    to.mode = directFailed.current === id ? 'hls' : modeFor(probe, to.quality, to.audio)
    if (streamOf(to) === stream) {
      // 实际放的还是同一路（比如原片码率本来就没超），不打断播放
      if (playing) logPlayed(to)
    } else {
      resumeAt.current = position()
      keepPaused.current = Boolean(videoRef.current?.paused) && !loading
    }
    setChosen(to)
  }

  const pickQuality = (quality: string) => {
    saveQuality(quality)
    setPanel('')
    switchSource({ quality })
  }

  useEffect(() => {
    if (panel !== 'quality') return
    const onDown = (e: PointerEvent) => {
      if (!qualityRef.current?.contains(e.target as Node)) setPanel('')
    }
    document.addEventListener('pointerdown', onDown)
    return () => document.removeEventListener('pointerdown', onDown)
  }, [panel])

  const report = useCallback(
    async (finished?: boolean) => {
      const v = videoRef.current
      if (!v || !data || !data.episode) return
      const at = position()
      const duration = dur || (Number.isFinite(v.duration) ? v.duration : 0)
      const auto = duration > 0 && at / duration > 0.95
      try {
        const r = await api.progress({
          workId: data.work.id,
          episodeId: data.episode.id,
          fileId: data.file.id,
          positionSec: at,
          durationSec: duration,
          finished: finished ?? (finishing.current || auto),
        })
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
        return r
      } catch {
        /* 进度上报失败不打断播放 */
      }
    },
    [data, dur, toast, qc, position],
  )

  /** 停在这里时上报，并先把这一帧要过来：剧集卡的封面会换成它，截帧要一会儿。 */
  const reportStop = useCallback(async () => {
    const r = await report()
    if (r?.coverUrl) new Image().src = r.coverUrl
  }, [report])

  const fallbackToTranscode = () => {
    toast.push(
      probe && keepsVideo(probe)
        ? '浏览器不能直接打开这个文件，改由服务器换个封装再放'
        : '浏览器不能直接播放这个格式，改用转码播放',
    )
    directFailed.current = id
    switchSource({})
  }

  /** 浏览器说解得了、实际放不出来：改让服务端重新编码。没有别的办法时返回 false。 */
  const fallbackToReencode = () => {
    if (!probe || !source || !canReencode(probe, source)) return false
    toast.push('原片的画面这个浏览器放不出来，改为重新编码')
    switchSource({ reencode: true })
    return true
  }

  /** HLS 画面解码出错：先让 hls.js 原地恢复一次，再出错就改为重新编码。没有办法时返回 false。 */
  const recoverMedia = () => {
    if (!hlsRef.current || recovered.current) return fallbackToReencode()
    recovered.current = true
    hlsRef.current.recoverMediaError()
    return true
  }
  const recoverRef = useRef(recoverMedia)
  recoverRef.current = recoverMedia

  const onLoadedMetadata = () => {
    const v = videoRef.current
    if (!v) return
    setMediaDur(Number.isFinite(v.duration) ? v.duration : 0)
    // 只有声音没有画面：视频编码浏览器解不了，却没有报错
    if (mode === 'direct' && probe?.videoCodec && v.videoWidth === 0) {
      fallbackToTranscode()
      return
    }
    if (mode === 'hls' && v.videoWidth === 0 && fallbackToReencode()) return
    if (resumeAt.current !== null) v.currentTime = resumeAt.current
    resumeAt.current = null
  }

  const onError = () => {
    if (!videoRef.current?.error) return
    if (mode === 'direct' && probe) fallbackToTranscode()
    else if (mode === 'hls') {
      // <video> 自己报的解码错误 hls.js 不会上报，不处理的话画面会一直停着
      if (recoverMedia()) return
      setLoading(false)
      toast.push('画面解码出错，放不下去了：文件可能有损坏', 'error')
    } else {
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
      .then((r) => !cancelled && setFound({ fileId: id, segments: r.segments }))
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [id, data, dur])

  // 播放中每 5 秒上报一次
  useEffect(() => {
    if (!playing) return
    const timer = window.setInterval(() => void report(), REPORT_INTERVAL)
    return () => window.clearInterval(timer)
  }, [playing, report])

  // 离开这一集时上报。用 layout effect：普通 effect 清理时 <video> 已经拆掉，读不到位置
  const leave = useRef(() => {})
  useLayoutEffect(() => {
    leave.current = () => {
      // 还没真正放起来就走了：没有新进度，别盖掉原来的
      if ((videoRef.current?.currentTime ?? 0) < 1) return
      // 回到的页面可能赶在上报之前就取了数据，写进去以后再取一次
      void reportStop().then(() => {
        for (const key of ['work', 'episode', 'series', 'home']) void qc.invalidateQueries({ queryKey: [key] })
      })
    }
  }, [reportStop, qc])
  useLayoutEffect(() => () => leave.current(), [id])
  useEffect(() => {
    const onHide = () => leave.current()
    window.addEventListener('pagehide', onHide)
    return () => window.removeEventListener('pagehide', onHide)
  }, [])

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

  const seekTo = useCallback((t: number) => {
    const v = videoRef.current
    if (!v) return
    startedAt.current = t
    setPos(t)
    // 自己挪到片头片尾里，多半就是想看：不倒计时，只给按钮
    setPrompt(skipPrompt(null, segments, t, () => false))
    if (segments.some((s) => s.kind === 'ed' && t < s.endSec)) edSkipped.current = false
    // 还没载入时先记下来，载入后再跳，不然会回到原来打算开始放的位置。
    // 别用 hls.startLoad 提前换位置：它取消旧请求时会把新请求也掐掉，之后一直停在载入中
    if (v.readyState === 0) resumeAt.current = t
    else v.currentTime = t
  }, [segments])

  const seekBy = useCallback((delta: number) => seekTo(Math.max(0, position() + delta)), [position, seekTo])

  const autoSkip = data?.autoSkip ?? false
  const nextFile = data?.next?.fileId

  /** 自动接着放下一集。替换掉这一条历史：连放几集后，按一次 Esc 就回到原来的页面。 */
  const playNext = useCallback(
    (fileId: number) => {
      finishing.current = true
      void report(true) // 换集时 <video> 可能先被拆掉，等离开时再报就读不到位置了
      navigate(`/play/${fileId}`, { replace: true })
    },
    [report, navigate],
  )

  const skip = useCallback(
    (seg: SkipSegment) => {
      const ed = autoSkip && seg.kind === 'ed'
      if (ed && nextFile && endsFile(seg, dur)) {
        playNext(nextFile)
        return
      }
      seekTo(seg.endSec)
      edSkipped.current = ed
    },
    [autoSkip, nextFile, dur, playNext, seekTo],
  )

  // 放进片头片尾：开着自动跳过就先倒计时，数完再跳
  useEffect(() => {
    const now = skipPrompt(prompt, segments, pos, (kind) => autoSkip && !kept.current.has(kind))
    if (now && now.until !== null && pos >= now.until) skip(now.seg)
    else setPrompt(now)
  }, [prompt, segments, pos, autoSkip, skip])

  const keepSegment = (seg: SkipSegment) => {
    kept.current.add(seg.kind)
    setPrompt({ seg, until: null })
  }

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
      if (e.target instanceof Element && e.target.closest('input, .select, .select__layer')) return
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

  // 字幕：内封 + 同一版本带的外挂字幕文件（E5）。ASS / SSA 和 PGS 原样取来画，其余转成 WebVTT
  const subs: SubOption[] = useMemo(() => {
    const out: SubOption[] = []
    for (const t of probe?.subtitles ?? []) {
      if (!TEXT_SUBS.has(t.codec) && t.codec !== PGS) continue
      out.push({
        key: `e${t.index}`,
        label: t.title || t.language || `内封字幕 ${t.index + 1}`,
        ...(t.codec === PGS ? { pgs: t.index } : { src: subtitleUrl(id, `e${t.index}`), ass: ASS_SUBS.has(t.codec) }),
      })
    }
    for (const f of data?.subFiles ?? []) {
      out.push({
        key: `f${f.id}`,
        label: f.path.split('/').pop() ?? `外挂字幕 ${f.id}`,
        src: subtitleUrl(id, `f${f.id}`),
        ass: /\.(ass|ssa)$/i.test(f.path),
      })
    }
    return out
  }, [probe, data, id])

  // 换集后选过的那条可能不在了，回到默认；选的是「关闭」就一直关着
  const activeSub = sub === '' ? sub : (subs.find((s) => s.key === sub)?.key ?? pickDefaultSub(subs))
  const active = subs.find((s) => s.key === activeSub)
  const pgsTrack = active?.pgs
  const styled = Boolean(active?.ass && !plainSubs.includes(`${id}:${activeSub}`))
  const { data: ass, error: assError } = useQuery({ ...assQuery(id, activeSub), enabled: styled })
  const showPlain = useCallback(
    (track: string, why: string) => {
      setPlainSubs((list) => [...list, `${id}:${track}`])
      toast.push(`字幕特效显示不了，先显示文字：${why}`, 'error')
    },
    [id, toast],
  )
  const noFont = Boolean(ass && !ass.fallback && ass.missing.length > 0)
  useEffect(() => {
    if (!styled) return
    if (assError) showPlain(activeSub, assError.message)
    else if (noFont) showPlain(activeSub, '服务器上没有能用的中文字体')
  }, [styled, assError, noFont, activeSub, showPlain])
  useEffect(() => {
    const v = videoRef.current
    if (!v) return
    for (let i = 0; i < v.textTracks.length; i++) {
      const tr = v.textTracks[i]
      tr.mode = tr.id === activeSub && !styled ? 'showing' : 'disabled'
    }
  }, [activeSub, styled, subs, source])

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
      setFound({ fileId: id, segments: fresh.segments })
    } catch (e) {
      toast.push(e instanceof Error ? e.message : '保存失败', 'error')
    }
  }

  const clearMark = async (kind: 'op' | 'ed') => {
    await api.deleteSkip(id, kind)
    const fresh = await api.skips(id, dur)
    setFound({ fileId: id, segments: fresh.segments })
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
  const quality = source?.quality ?? AUTO
  const qualityName = qualityLabel(probe, quality)
  const choices = [
    ...(probe ? [{ id: AUTO, label: '自动', tag: '' }] : []),
    { id: ORIGINAL, label: '原画', tag: probe?.bitrateKbps ? formatKbps(probe.bitrateKbps) : '' },
    ...(probe?.playback.qualities ?? []).map((q) => ({
      id: q.id,
      label: tierLabel(q),
      tag: probe && isOriginal(probe, q) ? '同原画' : '',
    })),
  ]
  const fmt = (t?: number) => (t === undefined ? '—' : formatDuration(t))

  return (
    <div
      className={`player ${idle && !panel && !scrubbing ? 'player--idle' : ''}`}
      data-zoom-hero={episode ? `ep-${episode.id}` : undefined}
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
          onPlaying={() => {
            setLoading(false)
            if (source) logPlayed(source)
          }}
          onPlay={() => {
            setPlaying(true)
            wake()
          }}
          onPause={() => {
            setPlaying(false)
            void reportStop()
          }}
          onSeeked={() => void report()}
          onEnded={() => {
            setPlaying(false)
            if (edSkipped.current && nextFile) playNext(nextFile)
            else void report(true)
          }}
          onClick={toggle}
        >
          {subs.filter((s) => s.src).map((s) => (
            <track key={`${mode}-${source?.quality}-${audio}-${s.key}`} id={s.key} kind="subtitles" label={s.label} src={s.src} />
          ))}
        </video>
        {styled && ass && !noFont && (
          <AssLayer ass={ass} videoRef={videoRef} onError={() => showPlain(activeSub, '浏览器没能画出来')} />
        )}
        {pgsTrack !== undefined && (
          <PgsLayer
            fileId={id}
            track={pgsTrack}
            pq={probe?.video?.colorTransfer === 'smpte2084'}
            videoRef={videoRef}
            position={position}
            onError={(message) => toast.push(`字幕载入失败：${message}`, 'error')}
          />
        )}

        {loading && (
          <div className="player__loading" role="status">
            <span className="spinner" aria-hidden />
            {mode === 'hls' && !remux ? '正在转码…' : '正在载入…'}
          </div>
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
              {mode === 'hls' ? ` · ${qualityName}（${remux ? '换封装' : '转码'}播放）` : ''}
            </div>
          </div>
        </div>

        {info && (
          <aside className="player__info" aria-label="播放信息">
            <div className="player__infohead">
              <strong>播放信息</strong>
              <PlayerButton icon="close" label="关闭播放信息（I）" onClick={() => setInfo(false)} tipSide="bottom" tipAlign="end" />
            </div>

            <h3>播放方式</h3>
            <dl className="spec">
              <div className="spec__row">
                <dt>当前</dt>
                <dd>{`${qualityName} · ${mode === 'direct' ? '直接播放原文件' : (hlsState ? hlsState.plan.video.action === 'copy' : remux) ? '换封装播放' : '转码播放'}`}</dd>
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
                {hlsState ? (
                  <dl className="spec">
                    <div className="spec__row">
                      <dt>视频</dt>
                      <dd>
                        {hlsState.plan.video.action === 'copy'
                          ? `${codecName(probe?.videoCodec ?? '')} · 只换封装，不重新编码`
                          : hlsState.plan.video.hardware
                            ? `重新编码（显卡）：${hlsState.plan.video.encoder} · 画质值 ${hlsState.plan.video.crf} · ${hlsState.plan.video.pixFmt}`
                            : `重新编码（CPU）：${hlsState.plan.video.encoder} · preset ${hlsState.plan.video.preset} · CRF ${hlsState.plan.video.crf} · ${hlsState.plan.video.pixFmt}`}
                        {hlsState.plan.video.height > 0 && ` · ${hlsState.plan.video.height}p，最高 ${formatKbps(hlsState.plan.video.maxKbps)}`}
                      </dd>
                    </div>
                    <div className="spec__row">
                      <dt>音频</dt>
                      <dd>
                        {codecName(hlsState.plan.audio.codec)} · {channelLabel(hlsState.plan.audio.channels, '')} ·{' '}
                        {formatBitrate(hlsState.plan.audio.bitRate)}
                        <span className="dim">
                          {' '}
                          ← 音轨 {hlsState.plan.audio.sourceTrack + 1}（{codecName(hlsState.plan.audio.sourceCodec)}）
                        </span>
                      </dd>
                    </div>
                    <div className="spec__row">
                      <dt>封装</dt>
                      <dd>HLS（MP4 分片）· 每片约 {hlsState.plan.segmentSec} 秒</dd>
                    </div>
                    <div className="spec__row">
                      <dt>进度</dt>
                      <dd>
                        已转 {formatDuration(hlsState.transcodedSec)} / {formatDuration(dur)}（
                        {Math.min(100, Math.round((hlsState.transcodedSec / (dur || 1)) * 100))}%）·{' '}
                        {hlsState.done ? '已转完' : hlsState.active ? '转码中' : '已暂停'}
                      </dd>
                    </div>
                    <div className="spec__row">
                      <dt>命令</dt>
                      <dd>
                        <details className="player__cmd">
                          <summary>ffmpeg 参数</summary>
                          <code>{hlsState.plan.command}</code>
                        </details>
                      </dd>
                    </div>
                  </dl>
                ) : (
                  <span className="player__hint">{hlsError ? hlsError.message : '读取中…'}</span>
                )}
              </>
            )}

            <h3>源文件</h3>
            {probe ? (
              <MediaSpec info={probe} audio={audio} />
            ) : (
              <span className="player__hint">{probed ? '读不到文件信息' : '读取中…'}</span>
            )}
          </aside>
        )}

        <div className="player__dock">
          <div className="player__prompt">
            {prompt?.until === null && (
              <button type="button" className="player__skip" onClick={() => skip(prompt.seg)}>
                跳过{SEGMENT_NAME[prompt.seg.kind]} →
              </button>
            )}
            <AnimatePresence>
              {prompt && prompt.until !== null && (
                <motion.div
                  className="player__notice"
                  initial={{ opacity: 0, y: 6 }}
                  animate={{ opacity: 1, y: 0 }}
                  exit={{ opacity: 0, transition: EXIT.menu }}
                  transition={SPRING.menu}
                >
                  {/* 秒数一直在变，读屏只播报一次 */}
                  <span className="sr-only" role="status">
                    即将跳过{SEGMENT_NAME[prompt.seg.kind]}
                  </span>
                  <span aria-hidden>
                    {Math.max(1, Math.ceil(prompt.until - pos))} 秒后跳过{SEGMENT_NAME[prompt.seg.kind]}
                  </span>
                  <button type="button" className="player__version" onClick={() => keepSegment(prompt.seg)}>
                    不跳过
                  </button>
                </motion.div>
              )}
            </AnimatePresence>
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
                    {v.subgroup || `版本 ${v.id}`}
                  </button>
                ))}
              </div>
            )}

            {panel === 'tracks' && (
              <div className="player__panel">
                <label className="player__field">
                  <span>字幕</span>
                  <Select
                    value={activeSub}
                    onChange={setSub}
                    options={[{ value: '', label: '关闭' }, ...subs.map((s) => ({ value: s.key, label: s.label }))]}
                    container={playerRef}
                  />
                </label>
                {styled && !ass && <span className="player__hint">正在读取字幕…</span>}
                {active?.ass && ass && ass.missing.length > 0 && (
                  <span className="player__hint">缺字体：{ass.missing.join('、')}</span>
                )}
                {audioTracks.length > 1 && (
                  <label className="player__field">
                    <span>音轨</span>
                    <Select
                      value={audio}
                      onChange={(index) => switchSource({ audio: index })}
                      options={audioTracks.map((t) => ({
                        value: t.index,
                        label: `${t.title || t.language || `音轨 ${t.index + 1}`} · ${t.codec}`,
                      }))}
                      container={playerRef}
                    />
                  </label>
                )}
                {subs.length === 0 && <span className="player__hint">没有可用的字幕</span>}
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
                    ? '没有'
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

            <ScrubBar
              fileId={id}
              pos={pos}
              dur={dur}
              segments={segments}
              previewStep={probe?.playback.previewStep ?? 0}
              onSeek={seekTo}
              onActive={setScrubbing}
            />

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
              <div className="player__tools">
                <div className="player__menuwrap" ref={qualityRef}>
                  <button
                    type="button"
                    className={`player__version ${panel === 'quality' ? 'player__version--active' : ''}`}
                    onClick={() => setPanel((p) => (p === 'quality' ? '' : 'quality'))}
                    aria-expanded={panel === 'quality'}
                  >
                    画质 · {qualityName}
                  </button>
                  <AnimatePresence>
                    {panel === 'quality' && (
                      <motion.div
                        className="player__menu"
                        role="group"
                        aria-label="画质"
                        initial={{ opacity: 0, scale: 0.94, y: 6 }}
                        animate={{ opacity: 1, scale: 1, y: 0 }}
                        exit={{ opacity: 0, scale: 0.97, transition: EXIT.menu }}
                        transition={SPRING.menu}
                      >
                        {choices.map((c) => (
                          <button
                            key={c.id}
                            type="button"
                            className={`player__menuitem ${c.id === quality ? 'player__menuitem--active' : ''}`}
                            aria-pressed={c.id === quality}
                            onClick={() => pickQuality(c.id)}
                          >
                            {c.label}
                            {c.tag && <span className="player__menutag">{c.tag}</span>}
                          </button>
                        ))}
                        {!probe && <span className="player__hint">服务器上没有 ffmpeg，不能转码</span>}
                      </motion.div>
                    )}
                  </AnimatePresence>
                </div>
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
                  信息
                </button>
                <button
                  type="button"
                  className={`player__version ${panel === 'mark' ? 'player__version--active' : ''}`}
                  onClick={() => setPanel((p) => (p === 'mark' ? '' : 'mark'))}
                  aria-expanded={panel === 'mark'}
                >
                  片头片尾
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
                    className="playbtn"
                    onClick={() => {
                      void report()
                      navigate(`/play/${next.fileId}`)
                    }}
                  >
                    <Icon name="play" size={12} />
                    下一集 {next.label}
                  </button>
                )}
              </div>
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
    </div>
  )
}
