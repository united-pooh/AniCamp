import { useRef, useState } from 'react'
import type { ReactNode, RefObject } from 'react'
import { Select as Base } from '@base-ui/react/select'
import { Drip } from './Drip'
import { Icon } from './Icon'

type Option<T> = { value: T; label: ReactNode }

type Props<T> = {
  value: T
  options: Option<T>[]
  onChange: (value: T) => void
  /** 当前值不在选项里时显示的提示 */
  placeholder?: string
  /** 选项列表挂到哪个元素里；全屏时只显示全屏元素内部的东西，播放器要传自己的容器 */
  container?: RefObject<HTMLElement | null>
  /** 和胶囊、小按钮排在一起时用 sm，一排里高矮一致 */
  size?: 'sm'
  id?: string
  disabled?: boolean
  'aria-label'?: string
}

/**
 * 下拉选择框：键盘、打字定位、贴边翻转由 Base UI 处理，这里只管外观。
 * 播放器里（传了 container）只淡入淡出，不做粘黏：下面放着视频，少打扰。
 */
export function Select<T extends string | number>({ value, options, onChange, placeholder, container, size, ...trigger }: Props<T>) {
  const current = options.find((o) => o.value === value)
  const [open, setOpen] = useState(false)
  const box = useRef<HTMLButtonElement>(null)
  const popup = useRef<HTMLDivElement>(null)
  const actions = useRef<Base.Root.Actions>(null)
  const sticky = !container

  return (
    <Base.Root<T>
      value={current ? current.value : null}
      onValueChange={(v) => v !== null && onChange(v)}
      onOpenChange={(next, details) => {
        // 收起动画走完再移除，由 Drip 通知
        if (!next && sticky) details.preventUnmountOnClose()
        setOpen(next)
      }}
      actionsRef={actions}
    >
      <Base.Trigger ref={box} className={size ? `select select--${size}` : 'select'} {...trigger}>
        <Base.Value className={`select__value ${current ? '' : 'select__value--empty'}`}>{current?.label ?? placeholder ?? ''}</Base.Value>
        <Base.Icon className="select__chevron">
          <Icon name="chevron-down" size={16} />
        </Base.Icon>
      </Base.Trigger>
      <Base.Portal className="select__layer" container={container}>
        <Base.Positioner positionMethod="fixed" sideOffset={8} collisionPadding={8} alignItemWithTrigger={false}>
          <Base.Popup ref={popup} className={`select__popup ${sticky ? '' : 'select__popup--fade'}`}>
            <Base.List className="select__list">
              {options.map((o) => (
                <Base.Item key={o.value} value={o.value} className="select__item">
                  <Base.ItemText className="select__text">{o.label}</Base.ItemText>
                  <Base.ItemIndicator className="select__check">
                    <Icon name="check" size={16} />
                  </Base.ItemIndicator>
                </Base.Item>
              ))}
            </Base.List>
          </Base.Popup>
          {sticky && <Drip panel={popup} anchor={box} open={open} onClosed={() => actions.current?.unmount()} />}
        </Base.Positioner>
      </Base.Portal>
    </Base.Root>
  )
}
