import { useState } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { Work } from '../api/types'
import { Sheet } from './Sheet'
import { useToast } from './Toast'

/** 移出媒体库：看到哪、收藏都留着，重新加入就回来。 */
export function RemoveWorkSheet({ work, onClose }: { work: Work; onClose: () => void }) {
  const toast = useToast()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [files, setFiles] = useState(false)

  const undo = async (trashed: number[]) => {
    try {
      await api.restoreWork(work.id)
      if (trashed.length > 0) await api.restoreTrash(trashed)
    } catch (e) {
      toast.push((e as Error).message, 'error')
    }
    void qc.invalidateQueries()
  }
  const remove = useMutation({
    mutationFn: () => api.removeWork(work.id, files),
    onSuccess: (r) => {
      onClose()
      if (pathname === `/works/${work.id}`) navigate('/library', { replace: true })
      void qc.invalidateQueries()
      toast.push(`已移出「${work.titleCn}」`, 'success', {
        label: '撤销',
        onClick: () => void undo(r.trashed),
      })
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  return (
    <Sheet
      open
      onClose={onClose}
      title="移出媒体库"
      subtitle={work.titleCn}
      footer={
        <>
          <button type="button" className="btn btn--subtle" onClick={onClose}>
            取消
          </button>
          <button type="button" className="btn btn--danger" disabled={remove.isPending} onClick={() => remove.mutate()}>
            {remove.isPending ? '移出中…' : files ? '移出并删除视频' : '移出'}
          </button>
        </>
      }
    >
      <p className="dim">正在下载的会停止。观看进度和收藏会留着，重新加入就回来。</p>
      {work.stat.downloadedMain > 0 && (
        <label className="check">
          <input type="checkbox" checked={files} onChange={(e) => setFiles(e.target.checked)} />
          归档目录里的视频也删除（回收站里留 30 天）
        </label>
      )}
    </Sheet>
  )
}
