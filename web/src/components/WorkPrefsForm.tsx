import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useMutation, useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import type { WorkDetail } from '../api/types'
import { Select } from './Select'
import { useToast } from './Toast'

type Props = {
  workId: number
  titleAuto: string
  titleOverride: string
  subgroupPref: string
  autoDownload: boolean
  autoEpFrom: number
  autoEpTo: number
  excludes: string[]
  subgroups: string[]
  merged: WorkDetail['merged']
  onSaved: () => void
}

/** 作品级设置：改名（B2）、偏好字幕组、偏好组一发布就自动下载（D27）、排除词（D5）。 */
export function WorkPrefsForm(p: Props) {
  const toast = useToast()
  const [title, setTitle] = useState(p.titleOverride)
  const [pref, setPref] = useState(p.subgroupPref)
  const [auto, setAuto] = useState(p.autoDownload)
  const [epFrom, setEpFrom] = useState(p.autoEpFrom > 0 ? String(p.autoEpFrom) : '')
  const [epTo, setEpTo] = useState(p.autoEpTo > 0 ? String(p.autoEpTo) : '')
  const [excludes, setExcludes] = useState(p.excludes.join('\n'))

  const save = useMutation({
    mutationFn: () =>
      api.workPrefs(p.workId, {
        titleOverride: title.trim(),
        subgroupPref: pref,
        autoDownload: auto,
        autoEpFrom: Number(epFrom) || 0,
        autoEpTo: Number(epTo) || 0,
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
      </div>
      <div className="field">
        <label className="field__label" htmlFor="pref-sg">
          偏好字幕组
        </label>
        <Select
          id="pref-sg"
          value={pref}
          onChange={setPref}
          options={[{ value: '', label: '不限' }, ...options.map((sg) => ({ value: sg, label: sg }))]}
        />
      </div>
      <div className="field">
        <span className="field__label">自动下载</span>
        <label className="check">
          <input type="checkbox" checked={auto} disabled={!pref} onChange={(e) => setAuto(e.target.checked)} />
          有新集自动下载
        </label>
        {!pref && <span className="field__hint">先选偏好字幕组</span>}
      </div>
      <div className="field">
        <span className="field__label">自动下载集数区间</span>
        <div className="range">
          <input
            className="input"
            inputMode="decimal"
            aria-label="从第几集"
            placeholder="从（不限）"
            value={epFrom}
            onChange={(e) => setEpFrom(e.target.value.replace(/[^\d.]/g, ''))}
          />
          <span className="dim">—</span>
          <input
            className="input"
            inputMode="decimal"
            aria-label="到第几集"
            placeholder="到（不限）"
            value={epTo}
            onChange={(e) => setEpTo(e.target.value.replace(/[^\d.]/g, ''))}
          />
        </div>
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
      </div>
      <div>
        <button type="submit" className="btn btn--primary" disabled={save.isPending}>
          {save.isPending ? '保存中…' : '保存'}
        </button>
      </div>
      {p.merged.length > 0 && <MergedList workId={p.workId} merged={p.merged} />}
      <MergeWork workId={p.workId} />
    </form>
  )
}

/** 以前并到这部上的番；并错了可以拆开。 */
function MergedList({ workId, merged }: Pick<Props, 'workId' | 'merged'>) {
  const toast = useToast()
  const navigate = useNavigate()
  const split = useMutation({
    mutationFn: (bgmId: number) => api.unmergeWork(workId, bgmId),
    onSuccess: (r) => navigate(`/works/${r.workId}`),
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  return (
    <div className="field merge">
      <span className="field__label">已并进来的番</span>
      <span className="field__hint">拆开后，下载和进度留在这部。</span>
      {merged.map((m) => (
        <div key={m.bgmSubjectId} className="settings__row settings__row--split">
          <span>{m.title}</span>
          <button
            type="button"
            className="btn btn--subtle btn--sm"
            disabled={split.isPending}
            onClick={() => split.mutate(m.bgmSubjectId)}
          >
            {split.isPending && split.variables === m.bgmSubjectId ? '拆开中…' : '拆开'}
          </button>
        </div>
      ))}
    </div>
  )
}

/** B2 关联合并：这部作品是误建 / 配错条目时，把它的下载、进度、收藏并到正确的作品上。 */
function MergeWork({ workId }: { workId: number }) {
  const toast = useToast()
  const navigate = useNavigate()
  const [q, setQ] = useState('')
  const [target, setTarget] = useState(0)
  const [confirm, setConfirm] = useState(false)
  const { data } = useQuery({
    queryKey: ['works', 'merge', q],
    queryFn: () => api.works({ q, limit: 12 }),
    enabled: q.trim().length > 0,
  })
  const candidates = (data?.works ?? []).filter((w) => w.id !== workId)
  const merge = useMutation({
    mutationFn: () => api.mergeWork(workId, target),
    onSuccess: (r) => {
      toast.push('已合并', 'success')
      navigate(`/works/${r.workId}`, { replace: true })
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  return (
    <div className="field merge">
      <span className="field__label">合并到另一部作品</span>
      <span className="field__hint">
        下载、进度和收藏转到目标作品，这部会被删除。
      </span>
      <div className="sources__form">
        <input
          className="input"
          value={q}
          onChange={(e) => {
            setQ(e.target.value)
            setTarget(0)
            setConfirm(false)
          }}
          placeholder="搜索库里的目标作品"
          aria-label="搜索目标作品"
        />
        <Select
          value={target}
          onChange={(id) => {
            setTarget(id)
            setConfirm(false)
          }}
          options={candidates.map((w) => ({ value: w.id, label: w.year ? `${w.titleCn}（${w.year}）` : w.titleCn }))}
          placeholder={q.trim() ? (candidates.length ? '选择目标作品…' : '没有匹配的作品') : '先搜索'}
          aria-label="目标作品"
          disabled={candidates.length === 0}
        />
        {confirm ? (
          <button type="button" className="btn btn--danger" disabled={merge.isPending} onClick={() => merge.mutate()}>
            确认合并并删除这部
          </button>
        ) : (
          <button type="button" className="btn btn--subtle" disabled={!target} onClick={() => setConfirm(true)}>
            合并…
          </button>
        )}
      </div>
    </div>
  )
}
