import { ThumbTrail } from './ThumbTrail'

type Item<K> = { key: K; label: React.ReactNode; count?: number }

type Props<K> = {
  items: Item<K>[]
  value: K
  onChange: (key: K) => void
  label?: string
  /** 切换的是下方内容（页签）而不是筛选条件 */
  tabs?: boolean
  className?: string
  style?: React.CSSProperties
}

/** 一排胶囊里选一个；选中的底块会拉着丝滑到新位置。 */
export function Pills<K extends string | number>({ items, value, onChange, label, tabs, className = '', style }: Props<K>) {
  return (
    <div
      className={`pills ${className}`}
      style={style}
      role={tabs ? 'tablist' : 'group'}
      aria-label={label}
    >
      {items.map((it) => {
        const active = it.key === value
        return (
          <button
            key={it.key}
            type="button"
            role={tabs ? 'tab' : undefined}
            aria-selected={tabs ? active : undefined}
            aria-pressed={tabs ? undefined : active}
            className={`pill ${active ? 'pill--active' : ''}`}
            onClick={() => onChange(it.key)}
          >
            {active && <span className="pill__thumb" data-thumb aria-hidden />}
            {it.label}
            {it.count !== undefined && <span className="pill__count">{it.count}</span>}
          </button>
        )
      })}
      <ThumbTrail />
    </div>
  )
}
