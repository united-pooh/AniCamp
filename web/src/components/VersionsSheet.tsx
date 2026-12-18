import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { api } from '../api/client'
import type { Episode } from '../api/types'
import { epLabel, episodeTitle, formatBytes } from '../lib/format'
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
      toast.push(b.disk ? '已删除文件和索引' : '已从索引移除（文件还在磁盘上）', 'success')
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
      subtitle="文件不改名、不搬移；这里只改索引。删磁盘文件需要再确认一次。"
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
              <div className="version__path mono">{f.relPath}</div>
              <div className="version__meta dim">{formatBytes(f.sizeBytes)}</div>
              <div className="version__actions">
                <select
                  className="select"
                  aria-label="改绑到"
                  value={target[f.id] ?? ''}
                  onChange={(e) => setTarget((t) => ({ ...t, [f.id]: Number(e.target.value) }))}
                >
                  <option value="">改绑到…</option>
                  {episodes
                    .filter((e) => e.id !== f.episodeId)
                    .map((e) => (
                      <option key={e.id} value={e.id}>
                        {epLabel(e.type, e.epNo)} · {episodeTitle(e)}
                      </option>
                    ))}
                </select>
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
                  从索引移除
                </button>
                {confirmDisk === f.id ? (
                  <button
                    type="button"
                    className="btn btn--danger btn--sm"
                    disabled={remove.isPending}
                    onClick={() => remove.mutate({ id: f.id, disk: true })}
                  >
                    确认删除磁盘文件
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
