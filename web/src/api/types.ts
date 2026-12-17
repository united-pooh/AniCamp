// 与服务端 DTO 对应的类型（/api/v1）。

export type User = {
  id: number
  username: string
  isAdmin: boolean
  createdAt: string
}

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
}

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
  followed: boolean
  stat: WorkStat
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
  magnet: string
  torrentUrl: string
  publishedAt: string
  isDefault: boolean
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
  role: 'main' | 'sp' | 'extra'
  relPath: string
  logicalName: string
  sizeBytes: number
  hash: string
  taskId: number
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
  releases: Release[]
  files: FileItem[]
  progress: Progress | null
  aired: boolean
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

export type HomePayload = {
  todayWeekday: number
  todayDate: string
  hero: Work | null
  today: Work[]
  week: WeekDay[]
  continue: ContinueItem[]
  season: Work[]
  following: Work[]
  series: Series[]
}

export type WorkDetail = {
  work: Work
  episodes: Episode[]
  series: Series[]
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
  episodeTitle: string
  episodeNo: number
  episodeType: number
  subgroup: string
  resolution: string
  logicalName: string
}

export type Settings = {
  archiveRoot: string
  downloaders: {
    active: string
    qbittorrent: { url: string; username: string; password: string }
    aria2: { url: string; secret: string }
  }
  available: string[]
  bgmToken: string
  hasData: boolean
}

export type FileInfo = {
  file: FileItem
  work: Work
  episode: Episode | null
  versions: FileItem[]
  progress: Progress | null
  next: { episodeId: number; fileId: number; label: string; title: string } | null
}
