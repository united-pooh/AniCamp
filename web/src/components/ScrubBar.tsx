import { useEffect, useMemo, useReducer, useState } from 'react'
import type { CSSProperties, PointerEvent } from 'react'
import { previewUrl } from '../api/client'
import type { SkipSegment } from '../api/types'
import { formatDuration, pct } from '../lib/format'
import { PreviewQueue } from '../lib/preview'

type Props = {
  fileId: number
  pos: number
  dur: number
  segments: SkipSegment[]
  /** 预览图每隔多少秒一张；0 = 没有，只显示时间 */
  previewStep: number
  onSeek: (t: number) => void
  /** 指针在进度条上（悬浮或拖动）时为 true */
  onActive: (active: boolean) => void
}

/** 播放进度条：悬浮看预览图，按住拖动，松手才跳过去——转码播放时每跳一次服务端都要重新起转。 */
export function ScrubBar({ fileId, pos, dur, segments, previewStep, onSeek, onActive }: Props) {
  // 指针指着第几秒；null = 指针不在进度条上
  const [at, setAt] = useState<number | null>(null)
  const [dragging, setDragging] = useState(false)
  const [, redraw] = useReducer((n: number) => n + 1, 0)

  const count = previewStep > 0 ? Math.ceil(dur / previewStep) : 0
  const queue = useMemo(() => {
    const kept: HTMLImageElement[] = [] // 留着引用，换图时浏览器直接用内存里的，不会闪
    return new PreviewQueue(
      count,
      (n) => {
        const image = new Image()
        image.src = previewUrl(fileId, n)
        kept.push(image)
        return image.decode()
      },
      redraw,
    )
  }, [fileId, count])
  const shot = at === null || count === 0 ? null : Math.min(Math.floor(at / previewStep), count - 1)
  useEffect(() => {
    queue.point(shot)
    return () => queue.point(null)
  }, [queue, shot])
  const status = shot === null ? 'failed' : queue.status(shot)

  const active = at !== null
  useEffect(() => {
    if (!active) return
    onActive(true)
    return () => onActive(false)
  }, [active, onActive])

  // 拖到一半按 Esc：放弃这次拖动，不退出播放页
  useEffect(() => {
    if (!dragging) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      e.stopPropagation()
      setDragging(false)
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [dragging])

  const timeAt = (e: PointerEvent<HTMLDivElement>) => {
    const rect = e.currentTarget.getBoundingClientRect()
    return Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width)) * dur
  }
  const follow = (e: PointerEvent<HTMLDivElement>) => {
    if (dur && e.isPrimary && (dragging || e.pointerType !== 'touch')) setAt(timeAt(e))
  }
  const shown = dragging && at !== null ? at : pos

  return (
    <div
      className={`player__scrub ${dragging ? 'player__scrub--drag' : ''}`}
      onPointerDown={(e) => {
        if (!dur || !e.isPrimary || e.button !== 0) return
        e.currentTarget.setPointerCapture(e.pointerId) // 拖出进度条也继续跟着
        setDragging(true)
        setAt(timeAt(e))
      }}
      onPointerEnter={follow} // 控制条在鼠标底下冒出来时，鼠标没动也要出图
      onPointerMove={follow}
      onPointerUp={(e) => {
        if (!dragging || !e.isPrimary) return
        onSeek(timeAt(e))
        setDragging(false)
        if (e.pointerType === 'touch') setAt(null)
      }}
      onPointerCancel={() => {
        setDragging(false)
        setAt(null)
      }}
      onPointerLeave={() => {
        if (!dragging) setAt(null)
      }}
      role="slider"
      aria-label="播放进度"
      aria-valuemin={0}
      aria-valuemax={Math.round(dur)}
      aria-valuenow={Math.round(shown)}
      aria-valuetext={formatDuration(shown)}
      tabIndex={0}
      style={{ '--at': `${pct(at ?? 0, dur)}%`, '--shown': `${pct(shown, dur)}%` } as CSSProperties}
    >
      {shot !== null && status !== 'failed' && (
        <span className="player__preview" aria-hidden>
          {status === 'ready' && <img src={previewUrl(fileId, shot)} alt="" decoding="sync" draggable={false} />}
        </span>
      )}
      {at !== null && (
        <span className="player__scrub-tip mono" aria-hidden>
          {formatDuration(at)}
        </span>
      )}
      <div className="player__scrub-track">
        {segments.map((s) => (
          <span
            key={`${s.kind}-${s.source}`}
            className="player__scrub-seg"
            style={{ left: `${pct(s.startSec, dur)}%`, width: `${pct(s.endSec - s.startSec, dur)}%` }}
            aria-hidden
          />
        ))}
        <span className="player__scrub-fill" />
      </div>
      <span className="player__scrub-thumb" aria-hidden />
    </div>
  )
}
