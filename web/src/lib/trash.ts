import type { TrashedFile } from '../api/types'

export type TrashGroup = { key: string; title: string; name: string; ids: number[]; bytes: number; deletedAt: string }

/** 同一部番同一天删的归成一条，恢复时一起恢复。 */
export function groupTrash(files: TrashedFile[]): TrashGroup[] {
  const groups = new Map<string, TrashGroup>()
  for (const f of files) {
    const key = `${f.workId} ${f.deletedAt.slice(0, 10)}`
    const g = groups.get(key)
    if (g) {
      g.ids.push(f.id)
      g.bytes += f.sizeBytes
      if (f.deletedAt < g.deletedAt) g.deletedAt = f.deletedAt
    } else {
      groups.set(key, { key, title: f.workTitle, name: f.logicalName, ids: [f.id], bytes: f.sizeBytes, deletedAt: f.deletedAt })
    }
  }
  return [...groups.values()]
}

/** 还有几天到期，不足一天算 1 天 */
export function daysLeft(deletedAt: string, keepDays: number, now = Date.now()): number {
  const passed = (now - new Date(deletedAt).getTime()) / 86_400_000
  return Math.max(1, Math.ceil(keepDays - passed))
}
