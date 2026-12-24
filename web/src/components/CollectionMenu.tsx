import { useRef, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { CollectionStatus, Work } from '../api/types'
import { COLLECTION_LABEL, COLLECTION_ORDER } from '../lib/format'
import { Icon } from './Icon'
import { ImageEditor, MetadataDialog } from './MetadataDialogs'
import { MenuGap, PortalMenu } from './PortalMenu'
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
  /** 给了就在菜单底部（隔开一大段）加上「获取元数据… / 编辑图片…」 */
  onMetadata?: (action: 'refresh' | 'images') => void
}

/**
 * 状态菜单：五种收藏状态 + 清除 + 最爱；底部（隔开一大段）是元数据操作。
 */
export function CollectionMenu({ work, onClose, anchor, at, onMetadata }: MenuProps) {
  const { status, favorite } = useCollection(work)

  return (
    <PortalMenu label={`${work.titleCn} 的菜单`} onClose={onClose} anchor={anchor} at={at}>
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
      {onMetadata && (
        <>
          <MenuGap />
          <button
            type="button"
            role="menuitem"
            onClick={() => {
              onClose()
              onMetadata('refresh')
            }}
          >
            获取元数据…
          </button>
          <button
            type="button"
            role="menuitem"
            onClick={() => {
              onClose()
              onMetadata('images')
            }}
          >
            编辑图片…
          </button>
        </>
      )}
    </PortalMenu>
  )
}

/**
 * 给海报加「右键 / 长按改状态」（D26）。菜单定位在指针处。
 */
export function WithCollectionMenu({ work, children }: { work: Work; children: React.ReactNode }) {
  const [at, setAt] = useState<{ x: number; y: number } | null>(null)
  const [dialog, setDialog] = useState<'refresh' | 'images' | null>(null)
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
      {at && <CollectionMenu work={work} onClose={() => setAt(null)} at={at} onMetadata={setDialog} />}
      {dialog === 'refresh' && <MetadataDialog target={{ scope: 'work', work }} onClose={() => setDialog(null)} />}
      {dialog === 'images' && <ImageEditor target={{ scope: 'work', work }} onClose={() => setDialog(null)} />}
    </div>
  )
}
