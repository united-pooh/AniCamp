import { useEffect, useState } from 'react'
import { useQueries, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { Series } from '../api/types'
import { Sheet } from './Sheet'
import { useToast } from './Toast'

type Props = { series: Series; open: boolean; onClose: () => void }

/**
 * 系列批量下发（§8.1）：逐部选字幕组，补下每部已播出、还没下载、也没看过的正片。
 * 选了字幕组就只用它，没发布的集会单独报出来，不会偷偷换组。
 */
export function SeriesBatchSheet({ series, open, onClose }: Props) {
  const qc = useQueryClient()
  const toast = useToast()
  const works = series.works
  const [picked, setPicked] = useState<Record<number, boolean>>({})
  const [groups, setGroups] = useState<Record<number, string>>({})
  const [busy, setBusy] = useState(false)

  // 打开时取每部的发布，列出可选字幕组（作品页同款数据）
  const details = useQueries({
    queries: works.map((w) => ({ queryKey: ['work', w.id], queryFn: () => api.work(w.id), enabled: open })),
  })

  useEffect(() => {
    if (!open) return
    const init: Record<number, boolean> = {}
    const pref: Record<number, string> = {}
    for (const w of works) {
      init[w.id] = w.stat.airedMain > w.stat.downloadedMain
      pref[w.id] = w.subgroupPref
    }
    setPicked(init)
    setGroups(pref)
  }, [open, works])

  const run = async () => {
    setBusy(true)
    let created = 0
    let missing = 0
    const failed: string[] = []
    for (const w of works) {
      if (!picked[w.id]) continue
      try {
        const r = await api.downloadMissing(w.id, groups[w.id] ?? '')
        created += r.created
        missing += r.noRelease
      } catch (e) {
        failed.push(`${w.titleCn}：${e instanceof Error ? e.message : '失败'}`)
      }
    }
    setBusy(false)
    onClose()
    toast.push(
      `已加入下载：${created} 集${missing ? `；${missing} 集所选字幕组还没发布` : ''}${failed.length ? `；${failed.join('；')}` : ''}`,
      failed.length ? 'error' : 'success',
    )
    for (const key of ['series', 'home', 'tasks', 'works']) qc.invalidateQueries({ queryKey: [key] })
  }

  const count = works.filter((w) => picked[w.id]).length

  return (
    <Sheet
      open={open}
      onClose={onClose}
      title={`批量下载 · ${series.name}`}
      subtitle="逐部选字幕组：补下已播出、还没下载、也没看过的正片"
      footer={
        <>
          <button type="button" className="btn btn--subtle" onClick={onClose}>
            取消
          </button>
          <button type="button" className="btn btn--primary" disabled={count === 0 || busy} onClick={run}>
            {busy ? '下发中…' : `下发所选（${count} 部）`}
          </button>
        </>
      }
    >
      <div className="relgroup__list">
        {works.map((w, i) => {
          const d = details[i]?.data
          const subgroups = [...new Set((d?.episodes ?? []).flatMap((e) => e.releases.map((r) => r.subgroup)))].sort()
          // 老作品的章节表是打开弹层时才从 bgm 补的：拿到详情后用最新章节算
          const mains = d?.episodes.filter((e) => e.type === 0)
          const aired = mains ? mains.filter((e) => e.aired).length : w.stat.airedMain
          const downloaded = mains ? mains.filter((e) => e.files.length > 0).length : w.stat.downloadedMain
          const missing = mains
            ? mains.filter((e) => e.aired && e.files.length === 0 && !e.progress?.finished).length
            : Math.max(0, aired - downloaded)
          return (
            <div key={w.id} className="batchrow">
              <label className="check">
                <input
                  type="checkbox"
                  checked={!!picked[w.id]}
                  onChange={(e) => setPicked((p) => ({ ...p, [w.id]: e.target.checked }))}
                  aria-label={`下载 ${w.titleCn}`}
                />
              </label>
              <div className="batchrow__body">
                <span className="rel__name">{w.titleCn}</span>
                <span className="rel__meta">
                  {d ? '' : '读取中… · '}已播出 {aired} 话 · 已下载 {downloaded} 话 · 缺 {missing} 话
                  {d?.refreshing ? ' · 正在从蜜柑拉取字幕组…' : ''}
                </span>
              </div>
              <select
                className="select"
                value={groups[w.id] ?? ''}
                onChange={(e) => setGroups((g) => ({ ...g, [w.id]: e.target.value }))}
                aria-label={`${w.titleCn} 的字幕组`}
              >
                <option value="">每集挑最合适的版本</option>
                {[...new Set([w.subgroupPref, ...subgroups].filter(Boolean))].map((sg) => (
                  <option key={sg} value={sg}>
                    {sg}
                    {sg === w.subgroupPref ? '（偏好）' : ''}
                  </option>
                ))}
              </select>
            </div>
          )
        })}
      </div>
    </Sheet>
  )
}
