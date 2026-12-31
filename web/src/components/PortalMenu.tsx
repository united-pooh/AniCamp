import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { usePresence } from 'framer-motion'
import { Drip } from './Drip'

type Props = {
  label: string
  onClose: () => void
  /** 贴着哪个元素展开（下拉菜单） */
  anchor?: React.RefObject<HTMLElement | null>
  /** 直接指定视口坐标（右键 / 长按菜单） */
  at?: { x: number; y: number }
  children: React.ReactNode
}

/**
 * 挂在 body 上的弹出菜单，避免被 hero / rail 的 overflow: hidden 裁掉。
 * 右键时贴着指针，点按钮时贴着按钮；点外面 / Esc 关闭；打开后焦点落到第一项。
 * 从按钮里挤出来，或从指针处摊开。收起动画要靠外层的 AnimatePresence，所以条件渲染它的地方都要包一层。
 */
export function PortalMenu({ label, onClose, anchor, at, children }: Props) {
  const ref = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null)
  const [present, remove] = usePresence()

  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const gap = 8
    const w = el.offsetWidth
    const h = el.offsetHeight
    const vw = window.innerWidth
    const vh = window.innerHeight
    let left = gap
    let top = gap
    if (at) {
      left = at.x
      top = at.y
    } else if (anchor?.current) {
      const r = anchor.current.getBoundingClientRect()
      left = r.left
      top = r.bottom + 8
      if (top + h > vh - gap) top = Math.max(gap, r.top - h - 8)
    }
    left = Math.max(gap, Math.min(left, vw - w - gap))
    top = Math.max(gap, Math.min(top, vh - h - gap))
    setPos({ left, top })
  }, [at, anchor])

  // 首次定位前是 visibility: hidden，focus() 要等定位生效后再调用
  useEffect(() => {
    if (pos) ref.current?.querySelector<HTMLElement>('button, a')?.focus()
  }, [pos])

  useEffect(() => {
    if (!present) return
    const onDown = (e: MouseEvent | TouchEvent) => {
      const target = e.target as Node
      if (ref.current?.contains(target)) return
      if (anchor?.current?.contains(target)) return
      onClose()
    }
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    document.addEventListener('mousedown', onDown)
    document.addEventListener('touchstart', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('touchstart', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [onClose, anchor, present])

  return createPortal(
    <>
      <div
        className="menu menu--portal"
        role="menu"
        ref={ref}
        style={{ ...(pos ?? { visibility: 'hidden' }), pointerEvents: present ? 'auto' : 'none' }}
        aria-label={label}
      >
        {children}
      </div>
      {pos && <Drip panel={ref} anchor={anchor} at={at} open={present} onClosed={() => remove?.()} style={{ position: 'fixed', ...pos }} />}
    </>,
    document.body,
  )
}

/** 菜单里「设置状态」和「获取元数据」这两组之间的大间隔：一条线加上下留白，避免点错。 */
export function MenuGap() {
  return <div className="menu__sep menu__sep--wide" role="separator" />
}
