import Tilt from 'react-parallax-tilt'
import { useReducedMotion } from 'framer-motion'
import { TILT } from '../lib/motion'

type Props = {
  /** 页面过渡的配对名，见 lib/zoom.ts；空着就不参与飞行 */
  zoom?: string
  children: React.ReactNode
}

const CAN_HOVER = window.matchMedia('(hover: hover) and (pointer: fine)').matches

/** 作品卡的海报位：跟随鼠标倾斜，点进去时整块飞到详情页。触屏与减弱动态效果下是一张平的图。 */
export function CardMedia({ zoom, children }: Props) {
  const reduce = useReducedMotion()
  return (
    <div className="workcard__media" data-zoom={zoom}>
      {CAN_HOVER && !reduce ? (
        <Tilt
          className="workcard__tilt"
          tiltMaxAngleX={TILT.maxAngle}
          tiltMaxAngleY={TILT.maxAngle}
          perspective={TILT.perspective}
          scale={TILT.scale}
          transitionSpeed={TILT.speed}
          glareEnable
          glareMaxOpacity={TILT.glare}
          glarePosition="all"
          glareColor="var(--white)"
          glareBorderRadius="var(--radius-card)"
        >
          {children}
        </Tilt>
      ) : (
        <div className="workcard__tilt">{children}</div>
      )}
    </div>
  )
}
