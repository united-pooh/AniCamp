import type {
  BgmHit,
  CollectionStatus,
  ContinueItem,
  Diagnostics,
  FileInfo,
  HomePayload,
  MediaProbe,
  ProbeResult,
  Proxy,
  RefreshResult,
  Series,
  Settings,
  SkipSegment,
  SourceCandidate,
  Task,
  TranscodeConfig,
  TranscodeInfo,
  User,
  Work,
  WorkDetail,
  WorkSources,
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

const put = <T>(path: string, body: unknown) => req<T>(path, { method: 'PUT', body: JSON.stringify(body) })

const del = <T>(path: string) => req<T>(path, { method: 'DELETE' })

export const api = {
  me: () => req<{ setupRequired: boolean; user: User | null }>('/auth/me'),
  setup: (b: { username: string; password: string; archiveRoot: string }) =>
    post<{ user: User }>('/auth/setup', b),
  login: (b: { username: string; password: string }) => post<{ user: User }>('/auth/login', b),
  logout: () => post<{ ok: boolean }>('/auth/logout'),

  settings: () => req<Settings>('/settings'),
  putSettings: (b: Partial<Settings>) => req<Settings>('/settings', { method: 'PUT', body: JSON.stringify(b) }),
  testDownloader: (name: string) => post<{ ok: boolean; error?: string }>('/downloaders/test', { name }),
  testProxy: (proxy?: Proxy) => post<{ viaProxy: boolean; results: ProbeResult[] }>('/proxy/test', { proxy }),
  diagnostics: () => req<Diagnostics>('/diagnostics'),
  transcode: () => req<TranscodeInfo>('/transcode'),
  putTranscode: (b: TranscodeConfig) => put<TranscodeInfo>('/transcode', b),
  clearTranscodeCache: () => del<{ cache: TranscodeInfo['cache']; freed: number }>('/transcode/cache'),
  syncCatalog: () => post<{ started: boolean }>('/catalog/sync'),
  verifyLibrary: () =>
    post<{
      checked: number
      manifests: number
      missing: { fileId: number; workId: number; workTitle: string; logicalName: string; path: string }[]
    }>('/library/verify'),
  backup: () => post<{ name: string; size: number }>('/backup'),
  backups: () => req<{ backups: { name: string; size: number; modTime: string }[]; dir: string }>('/backups'),
  syncAccount: () =>
    post<{ username: string; remote: number; adopted: number; imported: number; kept: number }>('/account/bgm/sync'),

  home: () => req<HomePayload>('/home'),
  homeSeen: (at: string) => post<{ ok: boolean }>('/home/seen', { at }),
  refreshTracker: () => post<{ queued: boolean }>('/tracker/refresh'),
  pending: () => req<{ works: Work[] }>('/pending'),
  works: (params: Record<string, string | number | boolean | undefined> = {}) => {
    const q = new URLSearchParams()
    for (const [k, v] of Object.entries(params)) {
      if (v !== undefined && v !== '') q.set(k, String(v))
    }
    const s = q.toString()
    return req<{ works: Work[] }>(`/works${s ? `?${s}` : ''}`)
  },
  work: (id: number) => req<WorkDetail>(`/works/${id}`),
  setCollection: (id: number, status: CollectionStatus) =>
    put<{ status: CollectionStatus }>(`/works/${id}/collection`, { status }),
  setFavorite: (id: number, favorite: boolean) => put<{ favorite: boolean }>(`/works/${id}/favorite`, { favorite }),
  workPrefs: (
    id: number,
    b: {
      titleOverride?: string
      autoDownload?: boolean
      autoEpFrom?: number
      autoEpTo?: number
      excludes?: string[]
      subgroupPref?: string
    },
  ) => put<Work>(`/works/${id}/prefs`, b),
  workSources: (id: number) => req<WorkSources>(`/works/${id}/sources`),
  credits: (id: number) =>
    req<{
      staff: { name: string; relation: string }[]
      cast: { character: string; relation: string; actors: string[]; image: string }[]
    }>(`/works/${id}/credits`),
  setMikan: (id: number, mikanId: number) => put<WorkSources>(`/works/${id}/sources/mikan`, { mikanId }),
  addRSS: (id: number, url: string, isBackup: boolean) =>
    post<WorkSources>(`/works/${id}/sources/rss`, { url, isBackup }),
  deleteRSS: (id: number, rid: number) => del<WorkSources>(`/works/${id}/sources/rss/${rid}`),
  refreshWork: (id: number) => post<RefreshResult>(`/works/${id}/refresh`),
  downloadMissing: (id: number, subgroup: string) =>
    post<{ created: number; noRelease: number }>(`/works/${id}/download-missing`, { subgroup }),
  mergeWork: (id: number, into: number) => post<{ workId: number }>(`/works/${id}/merge`, { into }),
  deleteWork: (id: number) => del<{ ok: boolean }>(`/works/${id}`),
  mikanSearch: (q: string) => req<{ candidates: SourceCandidate[] }>(`/mikan/search?q=${encodeURIComponent(q)}`),
  bgmSearch: (q: string) => req<{ results: BgmHit[] }>(`/bgm/search?q=${encodeURIComponent(q)}`),
  bgmImport: (bgmId: number) => post<{ workId: number }>('/bgm/import', { bgmId }),
  series: () => req<{ series: Series[] }>('/series'),
  seriesDetail: (id: number) => req<Series>(`/series/${id}`),
  editSeries: (id: number, b: { name?: string; workIds?: number[] }) => put<Series>(`/series/${id}`, b),
  mergeSeries: (id: number, from: number) => post<Series>(`/series/${id}/merge`, { from }),
  removeFromSeries: (id: number, workId: number) => del<{ ok: boolean }>(`/series/${id}/works/${workId}`),
  createSeries: (name: string, workIds: number[]) => post<{ id: number }>('/series', { name, workIds }),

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
  probe: (id: number) => req<MediaProbe>(`/files/${id}/probe`),
  skips: (id: number, duration: number) =>
    req<{ segments: SkipSegment[]; autoSkip: boolean }>(`/files/${id}/skips?duration=${Math.round(duration)}`),
  setSkip: (id: number, b: { kind: 'op' | 'ed'; startSec: number; endSec: number; applyToSubgroup: boolean }) =>
    post<{ applied: number }>(`/files/${id}/skips`, b),
  deleteSkip: (id: number, kind: 'op' | 'ed') => del<{ ok: boolean }>(`/files/${id}/skips/${kind}`),
  remapFile: (id: number, episodeId: number) => put<{ ok: boolean }>(`/files/${id}`, { episodeId }),
  deleteFile: (id: number, deleteFile: boolean) => del<{ ok: boolean }>(`/files/${id}?deleteFile=${deleteFile}`),

  progress: (b: {
    workId: number
    episodeId: number
    fileId: number
    positionSec: number
    durationSec: number
    finished: boolean
  }) => post<{ ok: boolean; autoCollection: CollectionStatus }>('/progress', b),
  markProgress: (b: { workId: number; episodeId: number; finished: boolean }) =>
    post<{ ok: boolean; autoCollection: CollectionStatus }>('/progress/mark', b),
  resetProgress: (b: { workId: number; episodeId: number }) => post<{ ok: boolean }>('/progress/reset', b),
  continueWatching: () => req<{ items: ContinueItem[] }>('/continue'),

  resetLibrary: () => post<{ removedTasks: number }>('/library/reset', { confirm: true }),
}

export const streamUrl = (fileId: number) => `/api/v1/files/${fileId}/stream`
/** at 是起播秒数：服务端从那附近开始转，不白转片头。 */
export const hlsUrl = (fileId: number, o: { audio: number; quality: string; target: string; at: number }) =>
  `/api/v1/files/${fileId}/hls/index.m3u8?${new URLSearchParams({
    audio: String(o.audio),
    q: o.quality,
    target: o.target,
    t: o.at.toFixed(1),
  })}`
export const subtitleUrl = (fileId: number, track: string) => `/api/v1/files/${fileId}/subtitles/${track}`
export const backupUrl = (name: string) => `/api/v1/backups/${encodeURIComponent(name)}`
