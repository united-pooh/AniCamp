import { Icon } from './Icon'
import type { IconName } from './Icon'

type Props = {
  icon: IconName
  /** 含义：悬浮、键盘聚焦时显示，也给读屏用 */
  label: string
  onClick: () => void
  size?: number
  className?: string
  tipSide?: 'top' | 'bottom'
  tipAlign?: 'start' | 'center' | 'end'
}

/** 播放器里的图标按钮：图标居中，悬浮时说明是干什么的。 */
export function PlayerButton({ icon, label, onClick, size = 24, className = '', tipSide = 'top', tipAlign = 'center' }: Props) {
  return (
    <button
      type="button"
      className={`player__btn ${className}`}
      onClick={onClick}
      aria-label={label}
      data-tip={label}
      data-tip-side={tipSide}
      data-tip-align={tipAlign}
    >
      <Icon name={icon} size={size} />
    </button>
  )
}
