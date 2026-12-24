import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, backupUrl } from '../../api/client'
import { useToast } from '../../components/Toast'
import { formatBytes, relativeTime } from '../../lib/format'
import { useStickyMutation } from '../../lib/stickyMutation'
import { useDiagnostics } from './context'

export function MaintenancePage() {
  const toast = useToast()
  const qc = useQueryClient()
  const [confirmReset, setConfirmReset] = useState(false)
  const { data: diag } = useDiagnostics()
  const verify = useStickyMutation('verifyLibrary', () => api.verifyLibrary(), { onError: (e) => toast.push(e.message, 'error') })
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
      toast.push(`已清理 ${r.removedTasks} 个任务及其索引`, 'success')
      setConfirmReset(false)
      qc.invalidateQueries()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  return (
    <>
      <section className="card">
        <h2 className="card__title">诊断</h2>
        <p className="card__desc">各数据源最近一次访问结果，以及本机转码 / 截帧 / 指纹检测工具。</p>
        {diag && (
          <>
            <div className="diag__tools">
              <span className={`chip ${diag.tools.ffmpeg ? 'chip--ok' : ''}`}>ffmpeg {diag.tools.ffmpeg ? '可用' : '缺失'}</span>
              <span className={`chip ${diag.tools.ffprobe ? 'chip--ok' : ''}`}>ffprobe {diag.tools.ffprobe ? '可用' : '缺失'}</span>
              <span className={`chip ${diag.tools.fpcalc ? 'chip--ok' : ''}`}>
                fpcalc {diag.tools.fpcalc ? '可用' : '缺失（指纹检测不可用）'}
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
                    <td className="dim clamp-1">{s.ok ? '正常' : s.error}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </>
        )}
      </section>

      <section className="card">
        <h2 className="card__title">维护</h2>
        <p className="card__desc">
          一致性校验：逐个核对索引里登记的文件是否还在磁盘上，并重写各作品目录的 manifest。备份：数据库快照 + 各作品目录里的 manifest 即完整。
        </p>
        <div className="settings__row">
          <button type="button" className="btn btn--ghost btn--sm" onClick={() => verify.mutate()} disabled={verify.isPending}>
            {verify.isPending ? '校验中…' : '一致性校验'}
          </button>
          {verify.data && (
            <span className="note">
              核对 {verify.data.checked} 个文件，重写 {verify.data.manifests} 份 manifest，
              {verify.data.missing.length === 0 ? '没有失链' : `${verify.data.missing.length} 个文件已不在磁盘上`}
              {` · ${relativeTime(verify.at)}`}
            </span>
          )}
        </div>
        {verify.data && verify.data.missing.length > 0 && (
          <ul className="diag__missing">
            {verify.data.missing.slice(0, 20).map((m) => (
              <li key={m.fileId}>
                {m.workTitle} · {m.logicalName}
                <span className="mono dim"> {m.path}</span>
              </li>
            ))}
          </ul>
        )}
        <div className="settings__row" style={{ marginTop: 14 }}>
          <button type="button" className="btn btn--ghost btn--sm" onClick={() => backup.mutate()} disabled={backup.isPending}>
            {backup.isPending ? '备份中…' : '备份数据库'}
          </button>
          <span className="note">备份放在 {backups?.dir ?? '数据目录/backups'}；恢复时停掉服务端，用备份文件替换 anicamp.db。</span>
        </div>
        {backups && backups.backups.length > 0 && (
          <ul className="diag__missing">
            {backups.backups.slice(0, 5).map((b) => (
              <li key={b.name}>
                <a href={backupUrl(b.name)} download>
                  {b.name}
                </a>
                <span className="dim"> · {formatBytes(b.size)} · {relativeTime(b.modTime)}</span>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="card">
        <h2 className="card__title">清空下载与进度</h2>
        <p className="card__desc">删除全部下载任务、文件索引与观看进度；磁盘上登记过的文件也会删除。作品资料和收藏状态保留。</p>
        {confirmReset ? (
          <div className="settings__row">
            <span className="dim">确认清理全部任务、索引与进度？磁盘上登记过的文件也会被删除。</span>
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
                确认清理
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
