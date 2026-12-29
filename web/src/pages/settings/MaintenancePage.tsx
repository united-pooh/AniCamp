import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, backupUrl } from '../../api/client'
import { useToast } from '../../components/Toast'
import { formatBytes, relativeTime } from '../../lib/format'
import { useStickyMutation } from '../../lib/stickyMutation'
import { useDiagnostics } from './context'
import { FileCheck } from './FileCheck'
import { TrashCard } from './TrashCard'

const BACKUP_KIND = { '': '手动', auto: '自动', upgrade: '升级前', reset: '清空前' }

export function MaintenancePage() {
  const toast = useToast()
  const qc = useQueryClient()
  const [confirmReset, setConfirmReset] = useState(false)
  const { data: diag } = useDiagnostics()
  const { data: backups, refetch: refetchBackups } = useQuery({ queryKey: ['backups'], queryFn: api.backups })
  const backup = useStickyMutation('backup', () => api.backup(), {
    onSuccess: (r) => {
      toast.push(`已备份 ${r.name}（${formatBytes(r.size)}）`, 'success')
      void refetchBackups()
    },
    onError: (e) => toast.push(e.message, 'error'),
  })
  const resetLib = useMutation({
    mutationFn: api.resetLibrary,
    onSuccess: (r) => {
      toast.push(`已清理 ${r.removedTasks} 个任务`, 'success')
      setConfirmReset(false)
      qc.invalidateQueries()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  return (
    <>
      <section className="card">
        <h2 className="card__title">诊断</h2>
        {diag && (
          <>
            <div className="diag__tools">
              <span className={`chip ${diag.tools.ffmpeg ? 'chip--ok' : ''}`}>ffmpeg {diag.tools.ffmpeg ? '可用' : '缺失'}</span>
              <span className={`chip ${diag.tools.ffprobe ? 'chip--ok' : ''}`}>ffprobe {diag.tools.ffprobe ? '可用' : '缺失'}</span>
              <span className={`chip ${diag.tools.fpcalc ? 'chip--ok' : ''}`}>
                fpcalc {diag.tools.fpcalc ? '可用' : '缺失'}
              </span>
            </div>
            <table className="probe" aria-label="数据源状态">
              <tbody>
                {diag.sources.length === 0 && (
                  <tr>
                    <td className="dim">还没有访问过任何数据源</td>
                  </tr>
                )}
                {diag.sources.map((s) => (
                  <tr key={s.name}>
                    <td>
                      <span className={`probe__dot ${s.ok ? 'probe__dot--ok' : ''}`} aria-hidden />
                      {s.name}
                      {s.viaProxy ? '（经代理）' : ''}
                    </td>
                    <td className="dim">{relativeTime(s.checkedAt)}</td>
                    <td className="dim">
                      <span className="clamp-2" title={s.error || undefined}>
                        {s.ok ? '正常' : s.error}
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </>
        )}
      </section>

      <section className="card">
        <h2 className="card__title">维护</h2>
        <FileCheck />
        <div className="settings__row" style={{ marginTop: 14 }}>
          <button type="button" className="btn btn--ghost btn--sm" onClick={() => backup.mutate()} disabled={backup.isPending}>
            {backup.isPending ? '备份中…' : '立即备份'}
          </button>
          {backups && <span className="note mono probe__path">{backups.dir}</span>}
        </div>
        {backups?.copy && (
          <p className="note">
            番剧盘上也有一份 · {relativeTime(backups.copy.modTime)} <span className="mono probe__path">{backups.copy.dir}</span>
          </p>
        )}
        {backups?.error && (
          <p className="note">
            <span className="probe__dot" aria-hidden /> 自动备份失败：{backups.error}
          </p>
        )}
        {backups && backups.backups.length > 0 && (
          <ul className="diag__missing">
            {backups.backups.slice(0, 12).map((b) => (
              <li key={b.name}>
                <a href={backupUrl(b.name)} download>
                  {b.name}
                </a>
                <span className="dim"> · {BACKUP_KIND[b.kind]} · {formatBytes(b.size)} · {relativeTime(b.modTime)}</span>
              </li>
            ))}
          </ul>
        )}
      </section>

      <TrashCard />

      <section className="card">
        <h2 className="card__title">清空下载与进度</h2>
        <p className="card__desc">删除全部下载、观看进度和视频；收藏状态保留。</p>
        {confirmReset ? (
          <div className="settings__row">
            <span className="dim">确定清空？视频在回收站里留 30 天，进度会先备份。</span>
            <div style={{ display: 'flex', gap: 8 }}>
              <button type="button" className="btn btn--subtle btn--sm" onClick={() => setConfirmReset(false)}>
                取消
              </button>
              <button
                type="button"
                className="btn btn--danger btn--sm"
                onClick={() => resetLib.mutate()}
                disabled={resetLib.isPending}
              >
                确认清空
              </button>
            </div>
          </div>
        ) : (
          <button type="button" className="btn btn--danger btn--sm" onClick={() => setConfirmReset(true)}>
            清空下载与进度
          </button>
        )}
      </section>
    </>
  )
}
