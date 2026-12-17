import type {
  ContinueItem,
  FileInfo,
  HomePayload,
  Series,
  Settings,
  Task,
  User,
  Work,
  WorkDetail,
} from './types'

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`/api/v1${path}`, {
    credentials: 'same-origin',
    headers: init?.body ? { 'Content-Type': 'application/json' } : undefined,
    ...init,
  })
  if (!res.ok) {
    let msg = `HTTP ${res.status}`
    try {
      const body = (await res.json()) as { error?: string }
      if (body.error) msg = body.error
    } catch {
      /* 响应不是 JSON，保留状态码 */
    }
    throw new ApiError(res.status, msg)
  }
  return (await res.json()) as T
}

const post = <T>(path: string, body?: unknown) =>
  req<T>(path, { method: 'POST', body: body === undefined ? undefined : JSON.stringify(body) })

export const api = {
  me: () => req<{ setupRequired: boolean; user: User | null }>('/auth/me'),
  setup: (b: { username: string; password: string; archiveRoot: string }) =>
    post<{ user: User; demoSeeded: boolean }>('/auth/setup', b),
  login: (b: { username: string; password: string }) => post<{ user: User }>('/auth/login', b),
  logout: () => post<{ ok: boolean }>('/auth/logout'),

  settings: () => req<Settings>('/settings'),
  putSettings: (b: Partial<Settings>) => req<Settings>('/settings', { method: 'PUT', body: JSON.stringify(b) }),
  testDownloader: (name: string) => post<{ ok: boolean; error?: string }>('/downloaders/test', { name }),

  home: () => req<HomePayload>('/home'),
  works: (params: Record<string, string | number | boolean | undefined> = {}) => {
    const q = new URLSearchParams()
    for (const [k, v] of Object.entries(params)) {
      if (v !== undefined && v !== '') q.set(k, String(v))
    }
    const s = q.toString()
    return req<{ works: Work[] }>(`/works${s ? `?${s}` : ''}`)
  },
  work: (id: number) => req<WorkDetail>(`/works/${id}`),
  follow: (id: number, follow: boolean) => post<{ followed: boolean }>(`/works/${id}/follow`, { follow }),
  series: () => req<{ series: Series[] }>('/series'),
  seriesDetail: (id: number) => req<Series>(`/series/${id}`),

  tasks: (status?: string) => req<{ tasks: Task[] }>(`/tasks${status ? `?status=${status}` : ''}`),
  createTask: (b: {
    workId: number
    episodeId: number
    releaseId: number
    downloader?: string
    collection?: boolean
    files?: string[]
  }) => post<Task>('/tasks', b),
  taskOp: (id: number, op: 'pause' | 'resume' | 'retry') => post<Task>(`/tasks/${id}/${op}`),
  deleteTask: (id: number, deleteFiles = false) =>
    req<{ ok: boolean }>(`/tasks/${id}?deleteFiles=${deleteFiles}`, { method: 'DELETE' }),

  fileInfo: (id: number) => req<FileInfo>(`/files/${id}`),

  progress: (b: {
    workId: number
    episodeId: number
    fileId: number
    positionSec: number
    durationSec: number
    finished: boolean
  }) => post<{ ok: boolean }>('/progress', b),
  markProgress: (b: { workId: number; episodeId: number; finished: boolean }) =>
    post<{ ok: boolean }>('/progress/mark', b),
  resetProgress: (b: { workId: number; episodeId: number }) => post<{ ok: boolean }>('/progress/reset', b),
  continueWatching: () => req<{ items: ContinueItem[] }>('/continue'),

  resetLibrary: () => post<{ removedTasks: number }>('/library/reset', { confirm: true }),
}

export const streamUrl = (fileId: number) => `/api/v1/files/${fileId}/stream`
