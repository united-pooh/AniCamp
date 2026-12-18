import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { api } from '../api/client'
import { useToast } from './Toast'

type Props = {
  workId: number
  titleAuto: string
  titleOverride: string
  subgroupPref: string
  autoDownload: boolean
  excludes: string[]
  subgroups: string[]
  onSaved: () => void
}

/** 作品级设置：改名（B2）、偏好字幕组、偏好组一发布就自动下载（D27）、排除词（D5）。 */
export function WorkPrefsForm(p: Props) {
  const toast = useToast()
  const [title, setTitle] = useState(p.titleOverride)
  const [pref, setPref] = useState(p.subgroupPref)
  const [auto, setAuto] = useState(p.autoDownload)
  const [excludes, setExcludes] = useState(p.excludes.join('\n'))

  const save = useMutation({
    mutationFn: () =>
      api.workPrefs(p.workId, {
        titleOverride: title.trim(),
        subgroupPref: pref,
        autoDownload: auto,
        excludes: excludes
          .split(/[\n,，]/)
          .map((x) => x.trim())
          .filter(Boolean),
      }),
    onSuccess: () => {
      toast.push('已保存这部番的设置', 'success')
      p.onSaved()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  const options = pref && !p.subgroups.includes(pref) ? [pref, ...p.subgroups] : p.subgroups

  return (
    <form
      className="formgrid"
      onSubmit={(e) => {
        e.preventDefault()
        save.mutate()
      }}
    >
      <div className="field">
        <label className="field__label" htmlFor="pref-title">
          显示名
        </label>
        <input
          id="pref-title"
          className="input"
          value={title}
          placeholder={p.titleAuto}
          onChange={(e) => setTitle(e.target.value)}
        />
        <span className="field__hint">留空用 bgm 中文名「{p.titleAuto}」；改名不影响已下载文件的归档目录。</span>
      </div>
      <div className="field">
        <label className="field__label" htmlFor="pref-sg">
          偏好字幕组
        </label>
        <select id="pref-sg" className="select" value={pref} onChange={(e) => setPref(e.target.value)}>
          <option value="">不指定（任意字幕组发布就算有更新）</option>
          {options.map((sg) => (
            <option key={sg} value={sg}>
              {sg}
            </option>
          ))}
        </select>
        <span className="field__hint">「有更新 / 等字幕」以它为准；下载时也会自动记住。</span>
      </div>
      <div className="field">
        <span className="field__label">自动下载</span>
        <label className="check">
          <input type="checkbox" checked={auto} disabled={!pref} onChange={(e) => setAuto(e.target.checked)} />
          偏好字幕组一发布就自动下载
        </label>
        <span className="field__hint">{pref ? '只下新出现的发布，不会把旧集全拉下来。' : '先选一个偏好字幕组才能开。'}</span>
      </div>
      <div className="field">
        <label className="field__label" htmlFor="pref-ex">
          排除词
        </label>
        <textarea
          id="pref-ex"
          className="input textarea"
          rows={3}
          value={excludes}
          placeholder={'每行一个，支持正则，例如：\n720p\n繁体'}
          onChange={(e) => setExcludes(e.target.value)}
        />
        <span className="field__hint">命中的发布不会出现；和设置页的全局排除词叠加生效。</span>
      </div>
      <div>
        <button type="submit" className="btn btn--primary" disabled={save.isPending}>
          {save.isPending ? '保存中…' : '保存'}
        </button>
      </div>
    </form>
  )
}
