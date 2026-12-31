// 与服务端 DTO 对应的类型（/api/v1）。

export type User = {
  id: number
  username: string
  isAdmin: boolean
  createdAt: string
}

/** 首次设置走到哪一步；空 = 已经做完 */
export type SetupStep = '' | 'proxy' | 'downloader'

/** setupStep 旧版服务端不返回，按已做完处理 */
export type Session = { user: User; setupStep?: SetupStep }

export type WorkStat = {
  workId: number
  totalMain: number
  downloadedMain: number
  watchedMain: number
  airedMain: number
  lastEpisodeId: number
  lastFileId: number
  lastPositionSec: number
  lastDurationSec: number
  lastFinished: boolean
  lastUpdatedAt: string
  latestAiredEp: number
  latestWatchedEp: number
  nextAirAt: string
}

/** 正片各集的状态，一个字母一集（含义见 lib/lights.ts）；cells 的第一个字母是第 from+1 集，长番只给看到的位置附近一段 */
export type Lights = {
  total: number
  from: number
  cells: string
  /** 现在点播放该放的文件，没有能看的是 0 */
  playFile: number
  playEp: number
}

// 收藏状态（D26），与 bgm 一致：想看 / 在看 / 看过 / 搁置 / 抛弃
export type CollectionStatus = '' | 'wish' | 'doing' | 'collect' | 'on_hold' | 'dropped'

export type SourceCandidate = { mikanId: number; title: string }

/** 蜜柑搜索结果：cover 是蜜柑海报，workId 非 0 表示已经在库里 */
export type MikanHit = SourceCandidate & { cover: string; workId: number }

export type Work = {
  id: number
  seriesId: number
  seriesName: string
  sortOrder: number
  bgmSubjectId: number
  anilistId: number
  titleCn: string
  titleOrig: string
  titleRomaji: string
  coverUrl: string
  bannerUrl: string
  coverCustom: number
  bannerCustom: number
  accentColor: string
  year: number
  season: string
  airDate: string
  weekday: number
  airTime: string
  episodesCount: number
  summary: string
  tags: string[]
  rating: number
  popularity: number
  studio: string
  format: string
  status: string
  subgroupPref: string
  titleAuto: string
  titleOverride: string
  mikanId: number
  tmdbId: string
  malId: number
  airEnd: string
  autoDownload: boolean
  autoEpFrom: number
  autoEpTo: number
  excludes: string[]
  /** search = 蜜柑还没建番剧页，按名字找到了发布 */
  sourceState: '' | 'ok' | 'pending' | 'search'
  sourceCandidates: SourceCandidate[]
  sourceError: string
  releasesAt: string
  syncedAt: string
  episodesAt: string
  collection: CollectionStatus
  favorite: boolean
  /** 已经移出媒体库 */
  removed: boolean
  stat: WorkStat
  lights: Lights
}

// bgm EpType：0 本篇 / 1 特别篇 / 2 OP / 3 ED / 4 PV / 5 其它附加
export type EpisodeType = 0 | 1 | 2 | 3 | 4 | 5

export type Release = {
  id: number
  episodeId: number
  subgroup: string
  lang: string
  resolution: string
  codec: string
  source: string
  sizeBytes: number
  publishedAt: string
  isDefault: boolean
  title: string
  infohash: string
  origin: string
  firstSeenAt: string
  /** 整季合集：挂在起始集上，集数范围见 epFrom / epTo（标题没写范围时为 0） */
  pack: boolean
  epFrom: number
  epTo: number
  downloaded: boolean
  taskId: number
  taskStatus: string
  taskPct: number
}

export type FileItem = {
  id: number
  workId: number
  episodeId: number
  releaseId: number
  role: 'main' | 'sp' | 'extra' | 'sub'
  /** 相对归档目录；在其他视频目录里的是完整路径 */
  path: string
  /** 在其他视频目录里：能放，不能删 */
  readOnly: boolean
  logicalName: string
  sizeBytes: number
  hash: string
  taskId: number
  subgroup: string
  lang: string
  resolution: string
  codec: string
  source: string
  addedAt: string
}

export type Progress = {
  userId: number
  workId: number
  episodeId: number
  fileId: number
  positionSec: number
  durationSec: number
  finished: boolean
  updatedAt: string
}

export type Episode = {
  id: number
  workId: number
  type: EpisodeType
  sort: number
  epNo: number
  title: string
  summary: string
  durationSec: number
  airDate: string
  bgmEpId: number
  titleOrig: string
  airAt: string
  stillUrl: string
  stillCustom: number
  releases: Release[]
  files: FileItem[]
  progress: Progress | null
  aired: boolean
  coverUrl: string
}

export type SeriesProgress = {
  watchedEpisodes: number
  totalEpisodes: number
  downloadedEpisodes: number
  lastWorkId: number
  lastEpisodeId: number
  lastPositionSec: number
  lastDurationSec: number
  lastUpdatedAt: string
}

export type Series = {
  id: number
  name: string
  locked: boolean
  works: Work[]
  progress: SeriesProgress
}

export type ContinueItem = {
  workId: number
  workTitle: string
  coverUrl: string
  bannerUrl: string
  accentColor: string
  episodeId: number
  episodeNo: number
  episodeType: number
  episodeTitle: string
  fileId: number
  positionSec: number
  durationSec: number
  finished: boolean
  updatedAt: string
}

export type WeekDay = {
  weekday: number
  works: Work[]
}

// 「我的追番」一张卡（§8.3）
export type BoardCard = {
  workId: number
  count: number
  episodeIds: number[]
  firstEpNo: number
  isNew: boolean
  playFileId: number
  positionSec: number
  durationSec: number
  downloading: number
  taskPct: number
  otherGroups: number
  since: string
  work: Work
  /** 继续观看 / 待看：点播放会放的那一集 */
  episode?: { id: number; epNo: number; title: string; coverUrl: string }
}

export type Board = {
  continue: BoardCard[]
  ready: BoardCard[]
  updates: BoardCard[]
  waiting: BoardCard[]
}

export type SourceStatus = {
  name: string
  ok: boolean
  error: string
  viaProxy: boolean
  checkedAt: string
}

export type TrackerState = {
  running: boolean
  lastAt: string
  nextAt: string
  lastErr: string
  newReleases: number
  autoTasks: number
}

export type CatalogState = {
  running: boolean
  lastAt: string
  lastErr: string
  works: number
  progress: string
}

export type HomePayload = {
  generatedAt: string
  todayWeekday: number
  todayDate: string
  board: Board
  /** 全部在看的番，已经追平的也在 */
  doing: Work[]
  week: WeekDay[]
  pendingCount: number
  failing: SourceStatus[] | null
  /** 归档目录没挂上时的原因，正常时为空 */
  archiveError: string
  tracker: TrackerState
  catalog: CatalogState
  catalogEmpty: boolean
}

/** 备份的来由：每天自动、数据库升级前、手动 */
/** 在盘上、不在媒体库里的文件 */
export type ExtraFile = {
  path: string
  sizeBytes: number
  /** 0 = 认不出是哪部番 */
  workId: number
  workTitle: string
  episodeId: number
  /** 「第 3 集」；认不出时是空串 */
  episode: string
  /** 番和集都认出来了，可以直接加 */
  ready: boolean
}

export type FileReport = {
  checked: number
  /** 换了位置或改了名、已经认回来的 */
  moved: number
  missing: { fileId: number; workId: number; workTitle: string; logicalName: string; path: string }[]
  extra: ExtraFile[]
  doubt: {
    fileId: number
    workId: number
    workTitle: string
    path: string
    episodeId: number
    episode: string
    suggestId: number
    suggest: string
  }[]
  /** 没挂上的其他视频目录，这次没查 */
  offline: string[]
}

/** 回收站里的一个文件 */
export type TrashedFile = {
  id: number
  workId: number
  workTitle: string
  logicalName: string
  sizeBytes: number
  deletedAt: string
}

export type Backup = { name: string; kind: '' | 'auto' | 'upgrade' | 'reset'; size: number; modTime: string }

export type WorkRSS = { id: number; workId: number; url: string; isBackup: boolean }

export type WorkDetail = {
  work: Work
  episodes: Episode[]
  packs: Release[]
  /** 并到这部上的条目 */
  merged: { bgmSubjectId: number; title: string }[]
  series: Series[]
  rss: WorkRSS[]
  refreshing: boolean
}

export type WorkSources = {
  mikanId: number
  state: '' | 'ok' | 'pending' | 'search'
  candidates: SourceCandidate[]
  error: string
  releasesAt: string
  rss: WorkRSS[]
}

export type RefreshResult = {
  workId: number
  items: number
  new: Release[]
  matched: number
  unmatched: number
  collections: number
  excluded: number
  errors: string[]
}

export type Task = {
  id: number
  workId: number
  episodeId: number
  releaseId: number
  downloader: string
  externalId: string
  savePath: string
  status: 'waiting' | 'downloading' | 'paused' | 'completed' | 'failed'
  progress: number
  speedBps: number
  downloadedBytes: number
  totalBytes: number
  error: string
  files: string[]
  isCollection: boolean
  createdAt: string
  updatedAt: string
  workTitle: string
  coverUrl: string
  episodeTitle: string
  episodeNo: number
  episodeType: number
  subgroup: string
  resolution: string
  logicalName: string
  /** 这个任务已入库的文件数 */
  fileCount: number
}

export type BulkOp = 'pause' | 'resume' | 'retry' | 'dismiss' | 'delete'

/** skipped：状态对不上，或任务已经不在了；error 是第一条失败的原因 */
export type BulkResult = { done: number; skipped: number; failed: number; error: string }

export type Proxy = { url: string; username: string; password: string }

export type Downloaders = {
  active: string
  qbittorrent: { url: string; username: string; password: string }
  aria2: { url: string; secret: string }
}

export type Settings = {
  archiveRoot: string
  /** 归档目录以外的视频目录，只读 */
  mediaDirs: string[]
  downloaders: Downloaders
  available: string[]
  bgmToken: string
  tmdbKey: string
  proxy: Proxy
  mikanDomain: string
  pollMinutes: number
  globalExcludes: string[]
  autoSkip: boolean
  /** 特效字幕的字体目录 */
  fontDir: string
  /** 备用：目录或一个字体文件 */
  fallbackFont: string
  /** ffmpeg 所在的目录，空 = 自动查找 */
  ffmpegDir: string
  hasData: boolean
  /** 归档目录没挂上时的原因，正常时为空 */
  archiveError: string
}

type FontPlace = { path: string; fonts: number; error: string }

/** scanning：正在扫描时是看过的文件数加一，扫完是 0 */
export type FontState = { main: FontPlace; backup: FontPlace; scanning: number }

/** 一条 ASS / SSA 字幕的原文，和画它要用的字体 */
export type AssTrack = {
  content: string
  fonts: string[]
  /** 缺字体、缺字时用的；null = 服务器上没有中文字体 */
  fallback: { name: string; url: string } | null
  /** 字幕里写了、哪儿都找不到的字体 */
  missing: string[]
}

export type ProbeResult = {
  name: string
  url: string
  required: boolean
  ok: boolean
  status: number
  ms: number
  error: string
}

export type Diagnostics = {
  sources: SourceStatus[]
  tools: { ffmpeg: boolean; ffprobe: boolean; fpcalc: boolean }
  tracker: TrackerState
  catalog: CatalogState
  account: { bound: boolean; username: string; lastPull: string; lastErr: string }
  downloaders: string[]
  viaProxy: boolean
}

export type Track = {
  index: number
  codec: string
  profile: string
  language: string
  title: string
  default: boolean
  channels: number
  channelLayout: string
  sampleRate: number
  bitRate: number
}

export type VideoStream = {
  codec: string
  profile: string
  level: string
  pixFmt: string
  bitDepth: number
  width: number
  height: number
  fps: number
  bitRate: number
  bitRateGuessed: boolean
  colorSpace: string
  colorTransfer: string
  colorPrimaries: string
  hdr: string
}

export type TranscodePlan = {
  segmentSec: number
  video: {
    /** copy = 只换封装，不重新编码 */
    action: 'copy' | 'transcode'
    encoder: string
    preset: string
    crf: number
    pixFmt: string
    /** 0 = 分辨率不变 */
    height: number
    maxKbps: number
    /** 由显卡编码；这时 preset 为空，crf 是显卡的画质值 */
    hardware: boolean
  }
  audio: { codec: string; channels: number; bitRate: number; sourceTrack: number; sourceCodec: string }
  command: string
}

export type MediaProbe = {
  container: string
  videoCodec: string
  codecString: string
  pixFmt: string
  width: number
  height: number
  bitrateKbps: number
  duration: number
  bitRate: number
  sizeBytes: number
  video: VideoStream | null
  audio: Track[]
  subtitles: Track[]
  directLikely: boolean
  playback: {
    rule: ConvertRule
    target: TranscodeTarget
    defaultQuality: string
    /** 每一档的意思是「不超过这个码率」；height 0 = 保持原分辨率 */
    qualities: { id: string; height: number; videoKbps: number; sameAsOriginal: boolean }[]
    /** 视频能原样装进 MP4：浏览器解得了的话只换封装，不重新编码 */
    copyVideo: boolean
    /** 进度条预览图每隔多少秒一张；0 = 没有 */
    previewStep: number
  }
}

export type TranscodeTarget = 'h264' | 'hevc'
export type ConvertRule = 'auto' | 'always' | 'never'
export type Hwaccel = 'auto' | 'off'

export type TranscodeConfig = {
  target: TranscodeTarget
  rules: Record<string, ConvertRule>
  defaultQuality: string
  qualities: { id: string; height: number; videoKbps: number; enabled: boolean }[]
  preset: string
  threads: number
  hwaccel: Hwaccel
  audioKbps: number
  cacheLimitGB: number
}

export type TranscodeInfo = {
  config: TranscodeConfig
  defaults: TranscodeConfig
  ffmpeg: {
    path: string
    probe: string
    version: string
    encoders: Record<TranscodeTarget, boolean>
    /** device 为空 = 没有能用的显卡，reason 是原因 */
    hardware: { device: string; encoders: Record<TranscodeTarget, boolean>; reason: string }
    /** 部署时用环境变量指定的目录；有它时网页上不能改路径 */
    envDir: string
    /** 指定的目录里没有 ffmpeg，path 是别处找到的 */
    dirMissing: boolean
  }
  cache: { bytes: number; entries: number }
}

/** 正在播放的这一路转码：规格与进度。 */
export type HLSState = {
  plan: TranscodePlan
  active: boolean
  done: boolean
  segments: number
  transcodedSec: number
}

export type FileVersion = FileItem & {
  skips: SkipSegment[]
}

export type EpisodeRef = { id: number; type: EpisodeType; epNo: number; title: string }

export type EpisodeDetail = {
  episode: Episode
  work: Work
  files: FileVersion[]
  subtitles: FileItem[]
  tasks: Task[]
  prev: EpisodeRef | null
  next: EpisodeRef | null
}

export type SkipSegment = {
  fileId: number
  kind: 'op' | 'ed'
  startSec: number
  endSec: number
  source: 'manual' | 'fingerprint' | 'aniskip'
}

export type FileInfo = {
  file: FileItem
  work: Work
  episode: Episode | null
  versions: FileItem[]
  progress: Progress | null
  next: { episodeId: number; fileId: number; label: string; title: string } | null
  subFiles: FileItem[]
  autoSkip: boolean
}

export type LogEntry = {
  seq: number
  time: string
  level: 'DEBUG' | 'INFO' | 'WARN' | 'ERROR'
  mod: string
  msg: string
  attrs: { k: string; v: string }[]
}

/** MCP 的访问令牌；原文只在新建时返回一次 */
export type McpToken = {
  id: number
  name: string
  tail: string
  canWrite: boolean
  createdAt: string
  lastUsedAt: string
}

export type ModelKind = 'openai' | 'anthropic'

/** 助手用的模型；API Key 只能写，读回来只知道有没有 */
export type AssistantConfig = { kind: ModelKind | ''; baseUrl: string; model: string; hasKey: boolean }
export type AssistantForm = { kind: ModelKind; baseUrl: string; model: string; apiKey: string }

export type ChangeItem = {
  id: number
  object: string
  field: string
  before: string
  after: string
  undoneAt: string
}

/** 一次修改或维护操作 */
export type ChangeRecord = {
  id: number
  at: string
  source: string
  model: string
  prompt: string
  reason: string
  tool: string
  status: 'running' | 'done' | 'failed'
  result: string
  error: string
  changes: ChangeItem[]
}

/** 改动记录里的一次操作：这部番、这一集被谁改成了什么 */
export type HistoryRecord = {
  id: number
  at: string
  who: string
  what: string
  changes: { object: string; field: string; before: string; after: string; file: string }[]
}

export type MetadataMode = 'missing' | 'replace'

export type MetadataResult = {
  work: boolean
  episodes: number
  stills: number
  banner: boolean
  stillsError?: string
}

// ---- 人物 ----

export type Credits = {
  staff: { id: number; name: string; jobs: string[]; image: string; company: boolean }[]
  cast: { id: number; name: string; role: string; image: string; voices: { id: number; name: string }[] }[]
  /** 后台正在从 bgm 更新，过一会儿再取一次 */
  refreshing: boolean
}

export type PersonRow = { id: number; name: string; nameOrig: string; company: boolean; tags: string[] }

export type PersonWork = {
  bgmId: number
  /** 0 = 不在库里 */
  workId: number
  title: string
  date: string
  score: number
  cover: string
  role?: string
  /** 译制配音的种类（中配 / 英配 …），原版没有 */
  kind?: string
  jobs?: string[]
}

export type Person = {
  id: number
  name: string
  nameOrig: string
  company: boolean
  image: string
  characters: { id: number; name: string; image: string; works: PersonWork[] }[]
  works: PersonWork[]
  refreshing: boolean
}

export type PeopleState = {
  running: boolean
  stage: string
  /** 字节 */
  done: number
  total: number
  error: string
  importedAt: string
  people: number
  works: number
}

/** 库外作品的简介 */
export type SubjectBrief = {
  bgmId: number
  workId: number
  title: string
  titleOrig: string
  cover: string
  date: string
  score: number
  format: string
  episodes: number
  summary: string
}
