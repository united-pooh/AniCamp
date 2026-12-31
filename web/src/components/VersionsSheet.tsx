import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { api } from '../api/client'
import type { Episode } from '../api/types'
import { epLabel, episodeTitle, formatBytes } from '../lib/format'
import { Select } from './Select'
import { Sheet } from './Sheet'
import { useToast } from './Toast'

type Props = {
  episode: Episode | null
  episodes: Episode[]
  onClose: () => void
  onChanged: () => void
}

/** 版本管理：删除版本（C8，默认只删索引）、改绑到另一集（B2 手动映射剧集）。 */
export function VersionsSheet({ episode, episodes, onClose, onChanged }: Props) {
  const toast = useToast()
  const [confirmDisk, setConfirmDisk] = useState<number | null>(null)
  const [target, setTarget] = useState<Record<number, number>>({})

  const remove = useMutation({
    mutationFn: (b: { id: number; disk: boolean }) => api.deleteFile(b.id, b.disk),
    onSuccess: (_, b) => {
      toast.push(b.disk ? '已删除' : '已移出媒体库，文件还在', 'success')
      setConfirmDisk(null)
      onChanged()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const remap = useMutation({
    mutationFn: (b: { id: number; episodeId: number }) => api.remapFile(b.id, b.episodeId),
    onSuccess: () => {
      toast.push('已改绑', 'success')
      onChanged()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  const files = episode?.files ?? []

  return (
    <Sheet
      open={!!episode}
      onClose={onClose}
      title={episode ? `管理版本 · ${epLabel(episode.type, episode.epNo)} ${episodeTitle(episode)}` : '管理版本'}
    >
      {files.length === 0 ? (
        <div className="empty">
          <p className="empty__title">这一集还没有本地文件</p>
        </div>
      ) : (
        <div className="relgroup__list">
          {files.map((f) => (
            <div key={f.id} className="version">
              <div className="version__name">{f.logicalName}</div>
              <div className="version__path mono">{f.path}</div>
              <div className="version__meta dim">{formatBytes(f.sizeBytes)}</div>
              <div className="version__actions">
                <Select
                  aria-label="改绑到"
                  value={target[f.id] ?? 0}
                  onChange={(id) => setTarget((t) => ({ ...t, [f.id]: id }))}
                  options={episodes
                    .filter((e) => e.id !== f.episodeId)
                    .map((e) => ({ value: e.id, label: `${epLabel(e.type, e.epNo)} · ${episodeTitle(e)}` }))}
                  placeholder="改绑到…"
                  size="sm"
                />
                <button
                  type="button"
                  className="btn btn--subtle btn--sm"
                  disabled={!target[f.id] || remap.isPending}
                  onClick={() => remap.mutate({ id: f.id, episodeId: target[f.id] })}
                >
                  改绑
                </button>
                <button
                  type="button"
                  className="btn btn--subtle btn--sm"
                  disabled={remove.isPending}
                  onClick={() => remove.mutate({ id: f.id, disk: false })}
                >
                  移出媒体库（保留文件）
                </button>
                {f.readOnly ? null : confirmDisk === f.id ? (
                  <button
                    type="button"
                    className="btn btn--danger btn--sm"
                    disabled={remove.isPending}
                    onClick={() => remove.mutate({ id: f.id, disk: true })}
                  >
                    确认删除（回收站里留 30 天）
                  </button>
                ) : (
                  <button type="button" className="btn btn--subtle btn--sm" onClick={() => setConfirmDisk(f.id)}>
                    删除文件…
                  </button>
                )}
              </div>
            </div>
          ))}
        </div>
      )}
    </Sheet>
  )
}
