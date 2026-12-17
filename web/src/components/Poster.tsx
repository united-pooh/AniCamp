import { useState } from 'react'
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
  children,
}: Props) {
  const [failed, setFailed] = useState(false)
  const color = accentOf(title, accent)
  const showImage = src && !failed

  return (
    <div
      className={`poster poster--${ratio} ${backdrop ? 'poster--backdrop' : ''} ${className}`}
      style={{ '--accent-work': color } as React.CSSProperties}
    >
      {showImage ? (
        <img
          src={src}
          alt=""
          loading="lazy"
          decoding="async"
          onError={() => setFailed(true)}
          style={ratio === 'wide' && !backdrop ? { objectPosition: `${focus % 100}% ${(focus * 7) % 100}%` } : undefined}
        />
      ) : (
        <div className="poster__fallback" aria-hidden>
          <span className="poster__glyph">{title.slice(0, 1)}</span>
          <span className="poster__name">{title}</span>
        </div>
      )}
      <div className="poster__scrim" aria-hidden />
      {children}
    </div>
  )
}
