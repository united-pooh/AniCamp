type Props = {
  /** 页面过渡的配对名，见 lib/zoom.ts；空着就不参与飞行 */
  zoom?: string
  children: React.ReactNode
}

/** 作品卡的海报位：点进去时整块飞到详情页。 */
export function CardMedia({ zoom, children }: Props) {
  return (
    <div className="workcard__media" data-zoom={zoom}>
      {children}
    </div>
  )
}
