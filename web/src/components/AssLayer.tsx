import { useEffect, useRef } from 'react'
import type { RefObject } from 'react'
import type { AssTrack } from '../api/types'

type Props = {
  ass: AssTrack
  videoRef: RefObject<HTMLVideoElement | null>
  /** 这个浏览器画不了，或者中途出错 */
  onError: () => void
}

/** 特效字幕叠在画面上，由 libass（JASSUB）画：字体、颜色、位置、动画都照字幕写的来。字体只从 AniCamp 拿。 */
export function AssLayer({ ass, videoRef, onError }: Props) {
  const hostRef = useRef<HTMLDivElement>(null)
  const errorRef = useRef(onError)
  errorRef.current = onError

  useEffect(() => {
    const video = videoRef.current
    const host = hostRef.current
    if (!video || !host) return
    let gone = false
    let close = () => {}
    const fail = (e: unknown) => {
      if (gone) return
      console.error('字幕特效画不出来', e)
      errorRef.current()
    }
    const open = async () => {
      const { default: JASSUB } = await import('jassub')
      if (gone) return
      // 画布交给 Worker 以后收不回来，每次都用新的
      const canvas = document.createElement('canvas')
      host.append(canvas)
      close = () => canvas.remove()
      const { content, fallback } = ass
      // 代替用的字体也先载入：等遇到缺的字再载，会先显示成方块
      const fonts = new Set(ass.fonts)
      if (fallback) fonts.add(fallback.url)
      const renderer = new JASSUB({
        video,
        canvas,
        subContent: content,
        fonts: [...fonts],
        defaultFont: fallback?.name,
        queryFonts: false,
      })
      close = () => void renderer.destroy().catch(() => {})
      renderer._worker.addEventListener('error', fail)
      await renderer.ready
      // 平时等视频出下一帧才画；暂停着打开或换字幕时没有下一帧，先照当前位置画一次
      if (!gone && video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA) {
        const { currentTime, videoWidth, videoHeight } = video
        await renderer.manualRender(
          { mediaTime: currentTime, width: videoWidth, height: videoHeight, expectedDisplayTime: performance.now() },
          true,
        )
      }
    }
    open().catch(fail)
    return () => {
      gone = true
      close()
    }
  }, [ass, videoRef])

  return <div ref={hostRef} className="player__ass" aria-hidden />
}
