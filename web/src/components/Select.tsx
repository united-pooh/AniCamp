import type { ReactNode, RefObject } from 'react'
import { Select as Base } from '@base-ui/react/select'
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
  id?: string
  disabled?: boolean
  'aria-label'?: string
}

/** 下拉选择框：键盘、打字定位、贴边翻转由 Base UI 处理，这里只管外观。 */
export function Select<T extends string | number>({ value, options, onChange, placeholder, container, ...trigger }: Props<T>) {
  const current = options.find((o) => o.value === value)

  return (
    <Base.Root<T> value={current ? current.value : null} onValueChange={(v) => v !== null && onChange(v)}>
      <Base.Trigger className="select" {...trigger}>
        <Base.Value className={`select__value ${current ? '' : 'select__value--empty'}`}>{current?.label ?? placeholder ?? ''}</Base.Value>
        <Base.Icon className="select__chevron">
          <Icon name="chevron-down" size={16} />
        </Base.Icon>
      </Base.Trigger>
      <Base.Portal className="select__layer" container={container}>
        <Base.Positioner positionMethod="fixed" sideOffset={6} collisionPadding={8} alignItemWithTrigger={false}>
          <Base.Popup className="select__popup">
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
        </Base.Positioner>
      </Base.Portal>
    </Base.Root>
  )
}
