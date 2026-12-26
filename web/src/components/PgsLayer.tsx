import { useEffect, useRef } from 'react'
import type { RefObject } from 'react'
import { loadPgs } from '../api/client'
import { PgsTrack, renderPgs } from '../lib/pgs'
import type { PgsBitmap, PgsFrame } from '../lib/pgs'

type Props = {
  fileId: number
  /** 内封字幕里的序号 */
  track: number
  /** 片子是 PQ 的 HDR，字幕颜色也按 PQ 写 */
  pq: boolean
  videoRef: RefObject<HTMLVideoElement | null>
  /** 当前播放位置（秒） */
  position: () => number
  onError: (message: string) => void
}

/** 图形字幕叠在画面上。`<track>` 只认文字，所以自己画；全屏的是整个播放器，字幕会跟着放大。 */
export function PgsLayer({ fileId, track, pq, videoRef, position, onError }: Props) {
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const errorRef = useRef(onError)
  errorRef.current = onError

  useEffect(() => {
    const video = videoRef.current
    const canvas = canvasRef.current
    if (!video || !canvas) return
    let shown: PgsFrame | null = null
    let bitmap: PgsBitmap | null = null
    let warned = false
    const source = document.createElement('canvas')

    // 画面按 contain 放在 <video> 里，字幕以画面宽度为准、上下居中对齐（片子裁掉黑边后，字幕的高度会比画面大）
    const paint = () => {
      const { videoWidth, videoHeight, clientWidth, clientHeight } = video
      if (!shown || !bitmap || !videoWidth || !videoHeight) {
        canvas.hidden = true
        return
      }
      const scale = Math.min(clientWidth / videoWidth, clientHeight / videoHeight) * (videoWidth / shown.width)
      const width = bitmap.width * scale
      const height = bitmap.height * scale
      canvas.hidden = false
      canvas.style.width = `${width}px`
      canvas.style.height = `${height}px`
      canvas.style.left = `${video.offsetLeft + (clientWidth - shown.width * scale) / 2 + bitmap.x * scale}px`
      canvas.style.top = `${video.offsetTop + (clientHeight - shown.height * scale) / 2 + bitmap.y * scale}px`
      // 4K 的字幕缩到窗口大小，交给浏览器直接缩会有锯齿，按屏幕的实际像素重画一遍
      canvas.width = Math.max(1, Math.round(width * devicePixelRatio))
      canvas.height = Math.max(1, Math.round(height * devicePixelRatio))
      const ctx = canvas.getContext('2d')
      if (!ctx) return
      ctx.imageSmoothingQuality = 'high'
      ctx.drawImage(source, 0, 0, canvas.width, canvas.height)
    }

    const update = () => {
      const frame = subs.frameAt(position(), video.duration || undefined)
      if (frame === shown) return
      shown = frame
      bitmap = frame && renderPgs(frame, pq)
      if (bitmap) {
        source.width = bitmap.width
        source.height = bitmap.height
        const pixels = new Uint8ClampedArray(bitmap.pixels.buffer as ArrayBuffer)
        source.getContext('2d')?.putImageData(new ImageData(pixels, bitmap.width, bitmap.height), 0, 0)
      }
      paint()
    }

    const subs = new PgsTrack(
      (at, signal) => loadPgs(fileId, track, at, signal),
      () => {
        warned = false
        update()
      },
      (e) => {
        if (!warned) errorRef.current(e.message)
        warned = true
      },
    )

    // 跟着每一帧画面走；不支持的浏览器跟着屏幕刷新走
    const byFrame = 'requestVideoFrameCallback' in video
    let handle = 0
    const next = () => {
      handle = byFrame ? video.requestVideoFrameCallback(tick) : requestAnimationFrame(tick)
    }
    const tick = () => {
      if (video.readyState > 0) update() // 还没载入时不知道要从哪放起
      next()
    }
    const onSeek = () => {
      subs.seek()
      update()
    }
    tick()
    const resized = new ResizeObserver(paint)
    resized.observe(video)
    video.addEventListener('resize', paint)
    video.addEventListener('seeking', onSeek)
    video.addEventListener('timeupdate', update)
    return () => {
      canvas.hidden = true
      subs.seek()
      if (byFrame) video.cancelVideoFrameCallback(handle)
      else cancelAnimationFrame(handle)
      resized.disconnect()
      video.removeEventListener('resize', paint)
      video.removeEventListener('seeking', onSeek)
      video.removeEventListener('timeupdate', update)
    }
  }, [fileId, track, pq, videoRef, position])

  return <canvas ref={canvasRef} className="player__pgs" hidden aria-hidden />
}
