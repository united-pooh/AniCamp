import type { Task } from '../api/types'
import { statusLabel } from '../lib/format'
import { inStatus } from '../lib/taskList'
import { Sheet } from './Sheet'

type Props = {
  open: boolean
  tasks: Task[]
  busy: boolean
  onClose: () => void
  onConfirm: (deleteFiles: boolean) => void
}

export function DeleteTasksSheet({ open, tasks, busy, onClose, onConfirm }: Props) {
  const files = tasks.reduce((n, t) => n + t.fileCount, 0)
  const running = tasks.filter((t) => inStatus(t, 'active')).length
  const many = tasks.length > 1

  return (
    <Sheet
      open={open}
      onClose={onClose}
      title="删除任务"
      subtitle={many ? `${tasks.length} 个任务` : tasks[0]?.logicalName}
      footer={
        <>
          <button type="button" className="btn btn--subtle" onClick={onClose}>
            取消
          </button>
          <button type="button" className="btn btn--ghost" disabled={busy} onClick={() => onConfirm(false)}>
            从列表移除
          </button>
          <button type="button" className="btn btn--danger" disabled={busy} onClick={() => onConfirm(true)}>
            连同文件删除
          </button>
        </>
      }
    >
      {many && (
        <ul className="deltasks">
          {tasks.map((t) => (
            <li key={t.id}>
              <span>{t.logicalName}</span>
              <span className="dim">{t.fileCount > 0 ? `${t.fileCount} 个文件` : statusLabel(t.status)}</span>
            </li>
          ))}
        </ul>
      )}
      {running > 0 && <p className="dim">{many ? `没下完的 ${running} 个会停止下载。` : '会停止下载。'}</p>}
      <p className="dim">{files > 0 ? `连同文件删除会删掉 ${files} 个文件，在回收站里留 30 天。` : '没下完的文件删除后不能恢复。'}</p>
    </Sheet>
  )
}
