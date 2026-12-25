import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { AnimatePresence, motion } from 'framer-motion'
import { EXIT, SPRING } from '../lib/motion'
import { pressPoint } from '../lib/pressPoint'
import { Icon } from './Icon'

type SheetProps = {
  open: boolean
  onClose: () => void
  title: string
  subtitle?: string
  children: React.ReactNode
  footer?: React.ReactNode
  /** 桌面端是否用居中弹层（默认底部弹层） */
  centered?: boolean
}

/**
 * 弹层：朝触发它的位置放大出现、缩回；Esc 关闭；打开时锁滚动并把焦点移进面板。
 * 整个组件被条件渲染时，外面包一层 AnimatePresence 才有收起动画。
 */
export function Sheet({ open, onClose, title, subtitle, children, footer, centered = true }: SheetProps) {
  const panelRef = useRef<HTMLDivElement>(null)
  const [origin, setOrigin] = useState('50% 50%')

  // offsetLeft / offsetTop 不受正在进行的缩放影响，量到的是面板最终位置
  useLayoutEffect(() => {
    const el = panelRef.current
    if (!open || !el) return
    const from = pressPoint()
    setOrigin(`${from.x - el.offsetLeft}px ${from.y - el.offsetTop}px`)
  }, [open])

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation()
        onClose()
      }
    }
    document.addEventListener('keydown', onKey)
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    const t = window.setTimeout(() => {
      const focusable = panelRef.current?.querySelector<HTMLElement>(
        'button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])',
      )
      focusable?.focus()
    }, 60)
    return () => {
      document.removeEventListener('keydown', onKey)
      document.body.style.overflow = prev
      window.clearTimeout(t)
    }
  }, [open, onClose])

  return (
    <AnimatePresence propagate>
      {open && (
        <div className={`sheet ${centered ? 'sheet--centered' : ''}`} role="dialog" aria-modal="true" aria-label={title}>
          <motion.div
            className="sheet__backdrop"
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            transition={EXIT.sheet}
            onClick={onClose}
          />
          <motion.div
            className="sheet__panel"
            ref={panelRef}
            style={{ transformOrigin: origin }}
            initial={{ opacity: 0, scale: 0.86 }}
            animate={{ opacity: 1, scale: 1 }}
            exit={{ opacity: 0, scale: 0.92, transition: EXIT.sheet }}
            transition={SPRING.sheet}
          >
            <header className="sheet__head">
              <div>
                <h2 className="sheet__title">{title}</h2>
                {subtitle && <p className="sheet__subtitle">{subtitle}</p>}
              </div>
              <button type="button" className="icon-btn" onClick={onClose} aria-label="关闭">
                <Icon name="close" />
              </button>
            </header>
            <div className="sheet__body">{children}</div>
            {footer && <footer className="sheet__foot">{footer}</footer>}
          </motion.div>
        </div>
      )}
    </AnimatePresence>
  )
}
