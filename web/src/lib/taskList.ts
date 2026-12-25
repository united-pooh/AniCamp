import type { Task } from '../api/types'

export type StatusFilter = 'open' | 'active' | 'failed' | 'done'
export type Since = 'any' | 'today' | 'week' | 'month'
export type Sort = 'newest' | 'oldest' | 'progress-desc' | 'progress-asc'

const DAY_MS = 24 * 60 * 60 * 1000

export function inStatus({ status }: Pick<Task, 'status'>, filter: StatusFilter): boolean {
  switch (filter) {
    case 'open':
      return status !== 'completed'
    case 'active':
      return status === 'waiting' || status === 'downloading' || status === 'paused'
    case 'failed':
      return status === 'failed'
    case 'done':
      return status === 'completed'
  }
}

export function addedSince({ createdAt }: Pick<Task, 'createdAt'>, since: Since, now: Date): boolean {
  const at = new Date(createdAt).getTime()
  switch (since) {
    case 'any':
      return true
    case 'today':
      return at >= new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
    case 'week':
      return at >= now.getTime() - 7 * DAY_MS
    case 'month':
      return at >= now.getTime() - 30 * DAY_MS
  }
}

/** 添加时间只精确到秒，批量下载的一批都相同，所以按编号排先后。 */
export function sortTasks<T extends Pick<Task, 'id' | 'progress'>>(tasks: T[], sort: Sort): T[] {
  switch (sort) {
    case 'newest':
      return tasks.toSorted((a, b) => b.id - a.id)
    case 'oldest':
      return tasks.toSorted((a, b) => a.id - b.id)
    case 'progress-desc':
      return tasks.toSorted((a, b) => b.progress - a.progress || b.id - a.id)
    case 'progress-asc':
      return tasks.toSorted((a, b) => a.progress - b.progress || b.id - a.id)
  }
}

/** 批量操作对哪些任务有效；和服务端 tasks/bulk.go 的判断一致。 */
export const BULK_FITS = {
  pause: ({ status }: Pick<Task, 'status'>) => status === 'waiting' || status === 'downloading',
  resume: ({ status }: Pick<Task, 'status'>) => status === 'paused',
  retry: ({ status }: Pick<Task, 'status'>) => status === 'failed',
}
