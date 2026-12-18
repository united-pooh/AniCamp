import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { CollectionStatus, Work } from '../api/types'
import { COLLECTION_LABEL, COLLECTION_ORDER } from '../lib/format'
import { Icon } from './Icon'
import { useToast } from './Toast'

/** 收藏状态与最爱的修改（D26），改完刷新所有用到作品状态的查询。 */
export function useCollection(work: Pick<Work, 'id' | 'titleCn'>) {
  const qc = useQueryClient()
  const toast = useToast()
  const invalidate = () => {
    for (const key of ['home', 'works', 'series', 'pending']) qc.invalidateQueries({ queryKey: [key] })
    qc.invalidateQueries({ queryKey: ['work', work.id] })
  }
  const status = useMutation({
    mutationFn: (s: CollectionStatus) => api.setCollection(work.id, s),
    onSuccess: (r) => {
      toast.push(r.status ? `「${work.titleCn}」已设为${COLLECTION_LABEL[r.status]}` : `已清除「${work.titleCn}」的收藏状态`)
      invalidate()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const favorite = useMutation({
    mutationFn: (f: boolean) => api.setFavorite(work.id, f),
    onSuccess: (r) => {
      toast.push(r.favorite ? `已把「${work.titleCn}」加入最爱` : `已从最爱移除「${work.titleCn}」`)
      invalidate()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  return { status, favorite }
}

type MenuProps = {
  work: Work
  onClose: () => void
  /** 贴着哪个元素展开（下拉菜单） */
  anchor?: React.RefObject<HTMLElement | null>
  /** 直接指定视口坐标（右键 / 长按菜单） */
  at?: { x: number; y: number }
}

/**
 * 状态菜单：五种收藏状态 + 清除 + 最爱。
 * 挂到 body 上，避免被 hero / rail 的 overflow: hidden 裁掉。
 */
export function CollectionMenu({ work, onClose, anchor, at }: MenuProps) {
  const { status, favorite } = useCollection(work)
  const ref = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null)

  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const gap = 8
    const w = el.offsetWidth
    const h = el.offsetHeight
    const vw = window.innerWidth
    const vh = window.innerHeight
    let left: number
    let top: number
    if (at) {
      left = at.x
      top = at.y
    } else if (anchor?.current) {
      const r = anchor.current.getBoundingClientRect()
      left = r.left
      top = r.bottom + 6
      if (top + h > vh - gap) top = Math.max(gap, r.top - h - 6)
    } else {
      left = gap
      top = gap
    }
    setPos({
      left: Math.max(gap, Math.min(left, vw - w - gap)),
      top: Math.max(gap, Math.min(top, vh - h - gap)),
    })
  }, [at, anchor])

  // 首次定位前是 visibility: hidden，focus() 要等定位生效后再调用（§7 焦点移入菜单）
  useEffect(() => {
    if (pos) ref.current?.querySelector<HTMLButtonElement>('button')?.focus()
  }, [pos])

  useEffect(() => {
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
  }, [onClose, anchor])

  if (typeof document === 'undefined') return null

  return createPortal(
    <div
      className="menu menu--collection menu--portal"
      role="menu"
      ref={ref}
      style={pos ? { left: pos.left, top: pos.top } : { visibility: 'hidden' }}
      aria-label={`${work.titleCn} 的收藏状态`}
    >
      {COLLECTION_ORDER.map((s) => (
        <button
          key={s}
          type="button"
          role="menuitemradio"
          aria-checked={work.collection === s}
          className={work.collection === s ? 'menu__item--active' : ''}
          onClick={() => {
            status.mutate(s)
            onClose()
          }}
        >
          {COLLECTION_LABEL[s]}
          {work.collection === s && <Icon name="check" size={14} />}
        </button>
      ))}
      {work.collection && (
        <button
          type="button"
          role="menuitem"
          onClick={() => {
            status.mutate('')
            onClose()
          }}
        >
          清除状态
        </button>
      )}
      <div className="menu__sep" role="separator" />
      <button
        type="button"
        role="menuitemcheckbox"
        aria-checked={work.favorite}
        onClick={() => {
          favorite.mutate(!work.favorite)
          onClose()
        }}
      >
        {work.favorite ? '♥ 移出最爱' : '♡ 加入最爱'}
      </button>
    </div>,
    document.body,
  )
}

/**
 * 给海报加「右键 / 长按改状态」（D26）。菜单定位在指针处。
 */
export function WithCollectionMenu({ work, children }: { work: Work; children: React.ReactNode }) {
  const [at, setAt] = useState<{ x: number; y: number } | null>(null)
  const timer = useRef<number | null>(null)
  const suppressClick = useRef(false)

  const open = (x: number, y: number) => {
    const w = 180
    const h = 300
    setAt({ x: Math.min(x, window.innerWidth - w - 8), y: Math.min(y, window.innerHeight - h - 8) })
  }

  return (
    <div
      className="ctxwrap"
      onContextMenu={(e) => {
        e.preventDefault()
        open(e.clientX, e.clientY)
      }}
      onTouchStart={(e) => {
        const t = e.touches[0]
        timer.current = window.setTimeout(() => {
          suppressClick.current = true
          open(t.clientX, t.clientY)
        }, 520)
      }}
      onTouchEnd={() => timer.current && window.clearTimeout(timer.current)}
      onTouchMove={() => timer.current && window.clearTimeout(timer.current)}
      onClickCapture={(e) => {
        if (suppressClick.current) {
          e.preventDefault()
          e.stopPropagation()
          suppressClick.current = false
        }
      }}
    >
      {children}
      {at && <CollectionMenu work={work} onClose={() => setAt(null)} at={at} />}
    </div>
  )
}
