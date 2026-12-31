import type {
  AssTrack,
  AssistantConfig,
  AssistantForm,
  Backup,
  ExtraFile,
  FileReport,
  EpisodeDetail,
  HLSState,
  LogEntry,
  ChangeRecord,
  HistoryRecord,
  CollectionStatus,
  ContinueItem,
  Credits,
  Diagnostics,
  Downloaders,
  FileInfo,
  FontState,
  HomePayload,
  McpToken,
  MediaProbe,
  MetadataMode,
  MetadataResult,
  MikanHit,
  PeopleState,
  Person,
  PersonRow,
  ProbeResult,
  Proxy,
  RefreshResult,
  Series,
  Session,
  Settings,
  SetupStep,
  SkipSegment,
  SubjectBrief,
  BulkOp,
  BulkResult,
  Task,
  TranscodeConfig,
  TranscodeInfo,
  User,
  Work,
  WorkDetail,
  WorkSources,
  TrashedFile,
} from './types'

import type { PageRef } from '../lib/ask'
import { takeEarly } from '../lib/early'
import { parsePgs } from '../lib/pgs'
import type { PgsPart } from '../lib/pgs'

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const early = init ? undefined : takeEarly(path)
  const res = await (early ??
    fetch(`/api/v1${path}`, {
      credentials: 'same-origin',
      headers: init?.body && !(init.body instanceof FormData) ? { 'Content-Type': 'application/json' } : undefined,
      ...init,
    }))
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

/** 上传一张图片（multipart）。不能带 JSON 的 Content-Type，让浏览器自己带上 boundary。 */
const upload = <T>(path: string, file: File) => {
  const form = new FormData()
  form.append('file', file)
  return req<T>(path, { method: 'PUT', body: form, headers: {} })
}

export const api = {
  me: () => req<{ setupRequired: boolean; user: User | null; setupStep?: SetupStep }>('/auth/me'),
  setup: (b: { username: string; password: string; archiveRoot: string }) => post<Session>('/auth/setup', b),
  /** 做完或跳过首次设置的一步，返回接下来的步骤 */
  setupNext: (step: SetupStep, skipped: boolean) => post<{ setupStep: SetupStep }>('/setup/next', { step, skipped }),
  login: (b: { username: string; password: string }) => post<Session>('/auth/login', b),
  logout: () => post<{ ok: boolean }>('/auth/logout'),

  settings: () => req<Settings>('/settings'),
  /** 两个字体路径各找到多少字体 */
  fontState: () => req<FontState>('/fonts'),
  /** track 同 subtitleUrl：e0 内封第一条，f12 外挂文件 */
  ass: (fileId: number, track: string) => req<AssTrack>(`/files/${fileId}/subtitles/${track}/ass`),
  /** mod 只取某个模块的日志，空 = 全部 */
  logs: (mod = '', limit = 500) => req<{ entries: LogEntry[]; lastSeq: number }>(`/logs?limit=${limit}&mod=${mod}`),
  /** missingFiles：换了归档根目录，新目录里找不到的视频数 */
  putSettings: (b: Partial<Settings>) =>
    req<Settings & { missingFiles?: number }>('/settings', { method: 'PUT', body: JSON.stringify(b) }),
  confirmArchive: () => post<Settings>('/archive/confirm'),
  /** 测的是传进来的连接，不必先保存 */
  testDownloader: (name: string, { qbittorrent, aria2 }: Downloaders) =>
    post<{ ok: boolean; error?: string }>('/downloaders/test', { name, qbittorrent, aria2 }),
  testProxy: (proxy?: Proxy, requiredOnly = false) =>
    post<{ viaProxy: boolean; results: ProbeResult[] }>('/proxy/test', { proxy, requiredOnly }),
  diagnostics: () => req<Diagnostics>('/diagnostics'),
  transcode: () => req<TranscodeInfo>('/transcode'),
  putTranscode: (b: TranscodeConfig) => put<TranscodeInfo>('/transcode', b),
  clearTranscodeCache: () => del<{ cache: TranscodeInfo['cache']; freed: number }>('/transcode/cache'),
  syncCatalog: () => post<{ started: boolean }>('/catalog/sync'),
  verifyLibrary: () => post<FileReport>('/library/verify'),
  guessExtra: (dir: string, workId: number) =>
    req<{ extra: ExtraFile[] }>(`/library/extra?${new URLSearchParams({ dir, workId: String(workId) })}`),
  adoptFiles: (items: { path: string; workId: number; episodeId: number }[]) =>
    post<{ added: number; failed: number; error: string }>('/library/adopt', { items }),
  trash: () => req<{ files: TrashedFile[]; keepDays: number }>('/trash'),
  restoreTrash: (ids: number[]) => post<{ restored: number; error: string }>('/trash/restore', { ids }),
  emptyTrash: () => del<{ files: number; freed: number }>('/trash'),
  backup: () => post<Backup>('/backup'),
  backups: () => req<{ backups: Backup[]; dir: string; error: string; copy: { dir: string; modTime: string } | null }>('/backups'),
  assistantConfig: () => req<AssistantConfig>('/assistant/config'),
  saveAssistantConfig: (form: AssistantForm) => put<AssistantConfig>('/assistant/config', form),
  testAssistant: (form: AssistantForm) => post<{ ok: boolean; error?: string }>('/assistant/test', form),
  assistantSend: (text: string, page: PageRef | null) => post<{ ok: boolean }>('/assistant/messages', { text, page }),
  assistantStop: () => post<{ ok: boolean }>('/assistant/stop'),
  assistantNew: () => post<{ ok: boolean }>('/assistant/new'),
  assistantConfirm: (item: number, version: number, apply: boolean) =>
    post<{ ok: boolean }>('/assistant/confirm', { item, version, apply }),

  mcpTokens: () => req<{ tokens: McpToken[] }>('/mcp/tokens'),
  newMcpToken: (name: string, canWrite: boolean) => post<{ token: string; info: McpToken }>('/mcp/tokens', { name, canWrite }),
  deleteMcpToken: (id: number) => del<{ ok: boolean }>(`/mcp/tokens/${id}`),
  /** before 只要编号比它小的记录，0 = 从最新的开始 */
  changes: (before = 0) => req<{ calls: ChangeRecord[]; more: boolean }>(`/mcp/calls?before=${before}`),
  /** episode = 0 看整部；before 同上，接着看时填上次的 next，next = 0 就没有更早的了 */
  workHistory: (workId: number, episode: number, before = 0) =>
    req<{ records: HistoryRecord[]; next: number }>(`/works/${workId}/history?episode=${episode}&before=${before}`),
  undoCall: (id: number) => post<{ undone: number; conflicts: string[] | null }>(`/mcp/calls/${id}/undo`),
  undoChange: (id: number) => post<{ undone: number; conflicts: string[] | null }>(`/mcp/changes/${id}/undo`),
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
  credits: (id: number) => req<Credits>(`/works/${id}/credits`),
  setMikan: (id: number, mikanId: number) => put<WorkSources>(`/works/${id}/sources/mikan`, { mikanId }),
  addRSS: (id: number, url: string, isBackup: boolean) =>
    post<WorkSources>(`/works/${id}/sources/rss`, { url, isBackup }),
  deleteRSS: (id: number, rid: number) => del<WorkSources>(`/works/${id}/sources/rss/${rid}`),
  refreshWork: (id: number) => post<RefreshResult>(`/works/${id}/refresh`),
  refreshMetadata: (scope: 'work' | 'episode', id: number, mode: MetadataMode) =>
    post<MetadataResult>(`/${scope === 'work' ? 'works' : 'episodes'}/${id}/metadata`, { mode }),
  uploadEpisodeImage: (id: number, file: File) => upload<{ coverUrl: string }>(`/episodes/${id}/image`, file),
  deleteEpisodeImage: (id: number) => del<{ ok: boolean }>(`/episodes/${id}/image`),
  uploadWorkImage: (id: number, kind: 'poster' | 'banner', file: File) =>
    upload<{ version: number }>(`/works/${id}/image?kind=${kind}`, file),
  deleteWorkImage: (id: number, kind: 'poster' | 'banner') => del<{ ok: boolean }>(`/works/${id}/image?kind=${kind}`),
  downloadMissing: (id: number, subgroup: string) =>
    post<{ created: number; noRelease: number }>(`/works/${id}/download-missing`, { subgroup }),
  mergeWork: (id: number, into: number) => post<{ workId: number }>(`/works/${id}/merge`, { into }),
  unmergeWork: (id: number, bgmId: number) => del<{ workId: number }>(`/works/${id}/merged/${bgmId}`),
  removeWork: (id: number, files: boolean) => del<{ trashed: number[] }>(`/works/${id}?files=${files}`),
  restoreWork: (id: number) => post<{ ok: boolean }>(`/works/${id}/restore`),
  mikanSearch: (q: string) => req<{ candidates: MikanHit[] }>(`/mikan/search?q=${encodeURIComponent(q)}`),
  mikanImport: (mikanId: number) => post<{ workId: number }>('/mikan/import', { mikanId }),

  searchPeople: (q: string) =>
    req<{ people: PersonRow[]; imported: boolean; importing: boolean }>(`/people?${new URLSearchParams({ q })}`),
  person: (id: number) => req<Person>(`/people/${id}`),
  peopleState: () => req<PeopleState>('/people/import'),
  importPeople: () => post<PeopleState>('/people/import'),
  cancelImportPeople: () => del<{ ok: boolean }>('/people/import'),
  searchSubjects: (q: string) => req<{ subjects: SubjectBrief[] }>(`/subjects?q=${encodeURIComponent(q)}`),
  subject: (bgmId: number) => req<SubjectBrief>(`/subjects/${bgmId}`),
  importSubject: (bgmId: number) => post<{ workId: number }>(`/subjects/${bgmId}/import`),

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
  createTasks: (workId: number, items: { episodeId: number; releaseId: number }[]) =>
    post<{ created: number; failed: number; error: string }>('/tasks/batch', { workId, items }),
  taskOp: (id: number, op: 'pause' | 'resume' | 'retry') => post<Task>(`/tasks/${id}/${op}`),
  bulkTasks: (op: BulkOp, ids: number[]) => post<BulkResult>('/tasks/ops', { op, ids }),

  fileInfo: (id: number) => req<FileInfo>(`/files/${id}`),
  probe: (id: number) => req<MediaProbe>(`/files/${id}/probe`),
  hlsStatus: (id: number, o: HLSParams & { key: string }) =>
    req<HLSState>(
      `/files/${id}/hls-status?${new URLSearchParams({ ...hlsQuery(o), k: o.key })}`,
    ),
  /** 只用来记操作日志：画面真正出来时报一次 */
  played: (id: number, b: { event: 'start' | 'quality' | 'audio'; mode: 'direct' | 'remux' | 'hls'; quality: string; audio: number }) =>
    post<{ ok: boolean }>(`/files/${id}/played`, b),
  episode: (id: number) => req<EpisodeDetail>(`/episodes/${id}`),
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
  }) =>
    // keepalive：关掉标签页时发出的这一次也能送到
    req<{ ok: boolean; autoCollection: CollectionStatus; coverUrl: string }>('/progress', {
      method: 'POST',
      body: JSON.stringify(b),
      keepalive: true,
    }),
  markProgress: (b: { workId: number; episodeId: number; finished: boolean }) =>
    post<{ ok: boolean; autoCollection: CollectionStatus }>('/progress/mark', b),
  resetProgress: (b: { workId: number; episodeId: number }) => post<{ ok: boolean }>('/progress/reset', b),
  continueWatching: () => req<{ items: ContinueItem[] }>('/continue'),

  resetLibrary: () => post<{ removedTasks: number }>('/library/reset', { confirm: true }),
}

/** 头像地址要去 bgm 查，由服务端代劳；没有头像时 404 */
export const personImageUrl = (id: number) => `/api/v1/people/${id}/image`
export const streamUrl = (fileId: number) => `/api/v1/files/${fileId}/stream`
/** at 是起播秒数：服务端从那附近开始转，不白转片头。 */
/** copy：这个浏览器解得了原片，画质不用降时只换封装；否则编码成 target。 */
export type HLSParams = { audio: number; quality: string; target: string; copy: boolean }
const hlsQuery = (o: HLSParams) => ({ audio: String(o.audio), q: o.quality, target: o.target, copy: o.copy ? '1' : '0' })
export const hlsUrl = (fileId: number, o: HLSParams & { at: number }) =>
  `/api/v1/files/${fileId}/hls/index.m3u8?${new URLSearchParams({ ...hlsQuery(o), t: o.at.toFixed(1) })}`
/** 进度条预览图：第 n 张，每张管多少秒见探测结果的 previewStep */
export const previewUrl = (fileId: number, n: number) => `/api/v1/files/${fileId}/previews/${n}`
export const subtitleUrl = (fileId: number, track: string) => `/api/v1/files/${fileId}/subtitles/${track}`
/** 内封 PGS 图形字幕在 at 秒附近的一段；能用在哪几秒由服务端定。 */
export async function loadPgs(fileId: number, track: number, at: number, signal: AbortSignal): Promise<PgsPart> {
  const res = await fetch(`${subtitleUrl(fileId, `e${track}`)}/pgs?at=${at.toFixed(2)}`, { credentials: 'same-origin', signal })
  if (!res.ok) throw new ApiError(res.status, ((await res.json().catch(() => ({}))) as { error?: string }).error ?? `HTTP ${res.status}`)
  const frames = parsePgs(await res.arrayBuffer())
  return { start: Number(res.headers.get('X-Part-Start')), end: Number(res.headers.get('X-Part-End')), frames }
}
export const backupUrl = (name: string) => `/api/v1/backups/${encodeURIComponent(name)}`
