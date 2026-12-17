import { useCallback, useEffect, useRef, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { api, streamUrl } from '../api/client'
import { Icon } from '../components/Icon'
import { useToast } from '../components/Toast'
import { epLabel, formatBytes, formatDuration } from '../lib/format'

const REPORT_INTERVAL = 5000

export function PlayPage() {
  const { fileId } = useParams()
  const id = Number(fileId)
  const [params] = useSearchParams()
  const navigate = useNavigate()
  const toast = useToast()
  const videoRef = useRef<HTMLVideoElement>(null)
  const idleTimer = useRef<number | undefined>(undefined)

  const { data } = useQuery({
    queryKey: ['file', id],
    queryFn: () => api.fileInfo(id),
    enabled: Number.isFinite(id) && id > 0,
  })

  const [playing, setPlaying] = useState(false)
  const [pos, setPos] = useState(0)
  const [dur, setDur] = useState(0)
  const [idle, setIdle] = useState(false)
  const [versionsOpen, setVersionsOpen] = useState(false)

  const report = useCallback(
    (finished?: boolean) => {
      const v = videoRef.current
      if (!v || !data || !data.episode) return
      const duration = Number.isFinite(v.duration) ? v.duration : 0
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
        .catch(() => {
          /* 进度上报失败不打断播放 */
        })
    },
    [data],
  )

  // 载入后从上次位置续播（§8.2）；切换版本时用 ?t= 保留当前位置。
  const onLoadedMetadata = () => {
    const v = videoRef.current
    if (!v) return
    setDur(v.duration || 0)
    const t = Number(params.get('t'))
    if (Number.isFinite(t) && t > 0) {
      v.currentTime = Math.min(t, v.duration || t)
      return
    }
    const p = data?.progress
    if (p && !p.finished && p.positionSec > 1 && p.positionSec < (v.duration || 0) - 3) {
      v.currentTime = p.positionSec
      toast.push(`已从 ${formatDuration(p.positionSec)} 继续`)
    }
  }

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
    v.currentTime = Math.max(0, Math.min(v.duration || 0, v.currentTime + delta))
  }, [])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.target instanceof HTMLInputElement) return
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
        case 'Escape':
          navigate(-1)
          break
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [toggle, seekBy, navigate])

  const scrub = (e: React.MouseEvent<HTMLDivElement>) => {
    const v = videoRef.current
    if (!v || !v.duration) return
    const rect = e.currentTarget.getBoundingClientRect()
    const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width))
    v.currentTime = ratio * v.duration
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

  return (
    <div className={`player ${idle ? 'player--idle' : ''}`} onMouseMove={wake}>
      <div className="player__stage">
        <video
          ref={videoRef}
          className="player__video"
          src={streamUrl(file.id)}
          poster={work.bannerUrl || work.coverUrl}
          autoPlay
          playsInline
          onLoadedMetadata={onLoadedMetadata}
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
        />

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
              {episode?.title ?? file.logicalName} · {formatBytes(file.sizeBytes)}
            </div>
          </div>
        </div>

        <div className="player__controls">
          {versions.length > 1 && versionsOpen && (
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

          <div
            className="player__scrub"
            onClick={scrub}
            role="slider"
            aria-label="播放进度"
            aria-valuemin={0}
            aria-valuemax={Math.round(dur)}
            aria-valuenow={Math.round(pos)}
            tabIndex={0}
          >
            <div className="player__scrub-track">
              <span
                className="player__scrub-fill"
                style={{ width: `${dur > 0 ? (pos / dur) * 100 : 0}%` }}
              />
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
            {versions.length > 1 && (
              <button
                type="button"
                className="player__version"
                onClick={() => setVersionsOpen((v) => !v)}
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
          </div>
        </div>
      </div>
    </div>
  )
}
