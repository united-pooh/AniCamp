import { useEffect, useRef, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { CollectionStatus, Work } from '../api/types'
import { COLLECTION_LABEL, COLLECTION_ORDER } from '../lib/format'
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
  style?: React.CSSProperties
}

/** 状态菜单：五种收藏状态 + 清除 + 最爱。 */
export function CollectionMenu({ work, onClose, style }: MenuProps) {
  const { status, favorite } = useCollection(work)
  const ref = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const onDown = (e: MouseEvent | TouchEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) onClose()
    }
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    document.addEventListener('mousedown', onDown)
    document.addEventListener('touchstart', onDown)
    document.addEventListener('keydown', onKey)
    ref.current?.querySelector<HTMLButtonElement>('button')?.focus()
    return () => {
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('touchstart', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [onClose])

  return (
    <div className="menu menu--collection" role="menu" ref={ref} style={style} aria-label={`${work.titleCn} 的收藏状态`}>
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
    </div>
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
      {at && (
        <CollectionMenu
          work={work}
          onClose={() => setAt(null)}
          style={{ position: 'fixed', left: at.x, top: at.y, right: 'auto' }}
        />
      )}
    </div>
  )
}
