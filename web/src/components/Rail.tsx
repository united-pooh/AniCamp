import { useEffect, useRef, useState } from 'react'
import { Icon } from './Icon'

type RailProps = {
  title: string
  subtitle?: string
  action?: React.ReactNode
  children: React.ReactNode
  /** 单张卡宽度，CSS 长度；默认由 CSS 决定 */
  itemWidth?: string
  /** 卡片数量不足一屏时是否仍然铺满 */
  className?: string
}

/**
 * 横向 rail：滚轮/触控板横滑、按钮翻页、方向键移动（§7.4 键盘焦点）。
 * 两端在可滚动时渐隐，提示「还能往这边滑」；内容不足一屏时不出翻页按钮。
 */
export function Rail({ title, subtitle, action, children, itemWidth, className = '' }: RailProps) {
  const trackRef = useRef<HTMLDivElement>(null)
  const [canLeft, setCanLeft] = useState(false)
  const [canRight, setCanRight] = useState(false)

  const measure = () => {
    const el = trackRef.current
    if (!el) return
    setCanLeft(el.scrollLeft > 8)
    setCanRight(el.scrollLeft + el.clientWidth < el.scrollWidth - 8)
  }

  useEffect(() => {
    measure()
    const el = trackRef.current
    if (!el) return
    el.addEventListener('scroll', measure, { passive: true })
    window.addEventListener('resize', measure)
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => {
      el.removeEventListener('scroll', measure)
      window.removeEventListener('resize', measure)
      ro.disconnect()
    }
  }, [children])

  const page = (dir: -1 | 1) => {
    const el = trackRef.current
    if (!el) return
    el.scrollBy({ left: dir * Math.max(320, el.clientWidth * 0.82), behavior: 'smooth' })
  }

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'ArrowRight') {
      e.preventDefault()
      page(1)
    } else if (e.key === 'ArrowLeft') {
      e.preventDefault()
      page(-1)
    }
  }

  const scrollable = canLeft || canRight

  return (
    <section className={`rail ${className}`}>
      <header className="rail__head">
        <div className="rail__titles">
          <h2 className="rail__title">{title}</h2>
          {subtitle && <span className="rail__subtitle">{subtitle}</span>}
        </div>
        <div className="rail__actions">
          {action}
          <div className={`rail__nav ${scrollable ? '' : 'rail__nav--hidden'}`}>
            <button
              type="button"
              className="rail__btn"
              onClick={() => page(-1)}
              disabled={!canLeft}
              aria-label={`${title}：向左翻页`}
            >
              <Icon name="chevron-left" />
            </button>
            <button
              type="button"
              className="rail__btn"
              onClick={() => page(1)}
              disabled={!canRight}
              aria-label={`${title}：向右翻页`}
            >
              <Icon name="chevron-right" />
            </button>
          </div>
        </div>
      </header>
      <div
        className={`rail__viewport ${canLeft ? 'rail__viewport--left' : ''} ${
          canRight ? 'rail__viewport--right' : ''
        }`}
      >
        <div
          className="rail__track"
          ref={trackRef}
          tabIndex={0}
          role="group"
          aria-label={title}
          onKeyDown={onKeyDown}
          style={itemWidth ? ({ '--rail-item': itemWidth } as React.CSSProperties) : undefined}
        >
          {children}
        </div>
      </div>
    </section>
  )
}
