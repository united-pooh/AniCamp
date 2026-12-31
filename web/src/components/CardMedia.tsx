import { useReducedMotion } from 'framer-motion'
import { TILT } from '../lib/motion'

type Props = {
  /** 页面过渡的配对名，见 lib/zoom.ts；空着就不参与飞行 */
  zoom?: string
  children: React.ReactNode
}

const CAN_HOVER = window.matchMedia('(hover: hover) and (pointer: fine)').matches

/** 跟着鼠标倾斜：中心是平的，越靠边越斜，亮的一边朝着鼠标。只在指着时才量尺寸，一页上百张卡挂上去不花时间。 */
function lean(e: React.PointerEvent<HTMLDivElement>) {
  if (e.pointerType === 'touch') return
  const el = e.currentTarget
  const box = el.parentElement!.getBoundingClientRect() // 外层不跟着斜，量出来才稳
  const from = (at: number, start: number, size: number) => Math.max(-1, Math.min(1, ((at - start) / size) * 2 - 1))
  const x = from(e.clientX, box.left, box.width)
  const y = from(e.clientY, box.top, box.height)
  el.style.transform = `perspective(${TILT.perspective}px) rotateX(${y * TILT.maxAngle}deg) rotateY(${-x * TILT.maxAngle}deg) scale(${TILT.scale})`
  el.style.setProperty('--glare', String(Math.min(1, Math.hypot(x, y)) * TILT.glare))
  el.style.setProperty('--glare-angle', `${Math.atan2(x, -y)}rad`)
}

function settle(e: React.PointerEvent<HTMLDivElement>) {
  e.currentTarget.style.transform = ''
  e.currentTarget.style.removeProperty('--glare')
}

const TILT_STYLE = { transition: `transform ${TILT.speed}ms ${TILT.ease}, box-shadow var(--dur) var(--ease)` }

/** 作品卡的海报位：跟随鼠标倾斜，点进去时整块飞到详情页。触屏与减弱动态效果下是一张平的图。 */
export function CardMedia({ zoom, children }: Props) {
  const reduce = useReducedMotion()
  return (
    <div className="workcard__media" data-zoom={zoom}>
      {CAN_HOVER && !reduce ? (
        <div className="workcard__tilt" style={TILT_STYLE} onPointerMove={lean} onPointerLeave={settle}>
          {children}
          <span className="glare" aria-hidden />
        </div>
      ) : (
        <div className="workcard__tilt">{children}</div>
      )}
    </div>
  )
}
