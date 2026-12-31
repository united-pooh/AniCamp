import { useEffect, useState } from 'react'
import { img } from '../lib/art'
import { dropPacked, usePacked } from '../lib/coverPack'
import { accentOf } from '../lib/format'

type Props = {
  src?: string
  title: string
  accent?: string
  /** poster = 2:3 竖版封面；wide = 16:9 横幅/剧照 */
  ratio?: 'poster' | 'wide'
  className?: string
  /** wide 模式下用不同的取景位置，避免每集缩略图长得一样 */
  focus?: number
  /** 只有竖版封面却要塞进 16:9 时：模糊铺底，避免裁出一条黑边 */
  backdrop?: boolean
  /** 主图加载失败时换用的图（D22：单集封面没有时退回作品图） */
  fallbackSrc?: string
  fallbackBackdrop?: boolean
  /** 页面过渡的落点，也是大图位：立刻解码；清楚的那张没到之前先用手上的小图垫着，飞过来时不会空一下 */
  eager?: boolean
  /** 没有图时放什么，默认是标题 */
  blank?: React.ReactNode
  children?: React.ReactNode
}

/**
 * 海报 / 剧照：优先真实图片；加载失败或缺失时退化为程序化海报，
 * 保证离线（bgm 不可达）时界面依然成片。
 */
export function Poster({
  src,
  title,
  accent,
  ratio = 'poster',
  className = '',
  focus = 0,
  backdrop = false,
  fallbackSrc,
  fallbackBackdrop = false,
  eager = false,
  blank,
  children,
}: Props) {
  const [failures, setFailures] = useState(0)
  useEffect(() => setFailures(0), [src])
  const color = accentOf(title, accent)
  const useFallback = failures === 1 || (!src && failures === 0)
  const url = failures === 0 && src ? src : useFallback ? fallbackSrc : undefined
  const small = usePacked(url)
  const current = small && !eager ? small : img(url, 'card')
  const showImage = Boolean(current)
  const now = eager || Boolean(small)
  const isPrimary = failures === 0 && Boolean(src)
  const isBackdrop = isPrimary ? backdrop : fallbackBackdrop

  return (
    <div
      className={`poster poster--${ratio} ${isBackdrop ? 'poster--backdrop' : ''} ${className}`}
      style={{ '--accent-work': color } as React.CSSProperties}
    >
      {small === '' && !eager ? null : showImage ? (
        <img
          key={current}
          src={current}
          alt=""
          loading={now ? 'eager' : 'lazy'}
          decoding={now ? 'sync' : 'async'}
          onError={() => (current === small ? dropPacked(url!) : setFailures(isPrimary && fallbackSrc ? 1 : 2))}
          style={{
            objectPosition:
              ratio === 'wide' && !isBackdrop && !isPrimary ? `${focus % 100}% ${(focus * 7) % 100}%` : undefined,
            background: eager && small ? `center / cover url("${small}")` : undefined,
          }}
        />
      ) : (
        <div className="poster__fallback" aria-hidden>
          {blank ?? (
            <>
              <span className="poster__glyph">{title.slice(0, 1)}</span>
              <span className="poster__name">{title}</span>
            </>
          )}
        </div>
      )}
      <div className="poster__scrim" aria-hidden />
      {children}
    </div>
  )
}
