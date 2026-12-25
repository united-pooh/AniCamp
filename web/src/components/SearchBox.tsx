import { useId } from 'react'
import type { SearchOptions } from '../lib/textSearch'
import { Icon } from './Icon'
import type { IconName } from './Icon'

const TOGGLES: { key: keyof SearchOptions; icon: IconName; label: string }[] = [
  { key: 'matchCase', icon: 'match-case', label: '区分大小写' },
  { key: 'wholeWord', icon: 'whole-word', label: '全字匹配' },
  { key: 'regex', icon: 'regex', label: '正则表达式' },
]

type Props = {
  value: string
  onChange: (value: string) => void
  options: SearchOptions
  onOptionsChange: (options: SearchOptions) => void
  invalid: boolean
  placeholder: string
  label: string
}

/** 带「区分大小写 / 全字匹配 / 正则表达式」开关的搜索框；匹配规则在 lib/textSearch.ts。 */
export function SearchBox({ value, onChange, options, onOptionsChange, invalid, placeholder, label }: Props) {
  const errorId = useId()
  return (
    <div className="searchbox">
      <div className="searchbox__field">
        <Icon name="search" size={16} />
        <input
          className="input"
          type="search"
          value={value}
          placeholder={placeholder}
          aria-label={label}
          aria-invalid={invalid}
          aria-describedby={invalid ? errorId : undefined}
          onChange={(e) => onChange(e.target.value)}
        />
        <div className="searchbox__opts" role="group" aria-label="搜索选项">
          {TOGGLES.map((t) => (
            <button
              key={t.key}
              type="button"
              className="searchbox__opt"
              aria-label={t.label}
              aria-pressed={options[t.key]}
              data-tip={t.label}
              data-tip-side="bottom"
              onClick={() => onOptionsChange({ ...options, [t.key]: !options[t.key] })}
            >
              <Icon name={t.icon} />
            </button>
          ))}
        </div>
      </div>
      {invalid && (
        <p id={errorId} className="searchbox__error" role="alert">
          正则表达式有误
        </p>
      )}
    </div>
  )
}
