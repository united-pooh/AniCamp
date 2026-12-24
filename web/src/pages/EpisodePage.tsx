import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { EpisodeDetail, FileVersion, SkipSegment, Task } from '../api/types'
import { MediaSpec } from '../components/MediaSpec'
import { ImageEditor, MetadataDialog } from '../components/MetadataDialogs'
import { Poster } from '../components/Poster'
import { SubgroupSheet } from '../components/SubgroupSheet'
import { useToast } from '../components/Toast'
import { VersionsSheet } from '../components/VersionsSheet'
import { wideArt } from '../lib/art'
import {
  epLabel,
  episodeSubtitle,
  episodeTitle,
  formatAir,
  formatBytes,
  formatDuration,
  langLabel,
  pct,
  relativeTime,
} from '../lib/format'

const SKIP_SOURCE: Record<SkipSegment['source'], string> = { manual: '手动', fingerprint: '指纹', aniskip: 'AniSkip' }
const TASK_STATUS: Record<Task['status'], string> = {
  waiting: '等待中',
  downloading: '下载中',
  paused: '已暂停',
  completed: '已完成',
  failed: '失败',
}

/** 单个文件的 ffprobe 信息：展开才去探测，版本多的时候不会一进页面就跑一堆 ffprobe。 */
function FileProbe({ fileId }: { fileId: number }) {
  const { data, error, isLoading } = useQuery({
    queryKey: ['probe', fileId, 0],
    queryFn: () => api.probe(fileId),
    retry: false,
  })
  if (isLoading) return <div className="skeleton" style={{ height: 120 }} />
  if (error) return <p className="note">读不到媒体信息：{(error as Error).message}</p>
  if (!data) return null
  return (
    <>
      <MediaSpec info={data} />
      <p className="note epfile__verdict">
        {data.directLikely
          ? '浏览器大概率可以直接播放这个文件。'
          : '浏览器大概率放不了这个编码或容器，播放时会走 HLS 转码（播放页按 I 键可以看转码规格）。'}
      </p>
    </>
  )
}

function FileCard({ f, onPlay }: { f: FileVersion; onPlay: () => void }) {
  const [open, setOpen] = useState(false)
  const rel = f.release
  return (
    <section className="card epfile">
      <div className="epfile__head">
        <div className="epfile__tags">
          <strong>{rel?.subgroup || '未知字幕组'}</strong>
          {rel?.resolution && <span className="chip">{rel.resolution}</span>}
          {rel?.codec && <span className="chip">{rel.codec}</span>}
          {rel?.source && <span className="chip">{rel.source}</span>}
          {rel?.lang && <span className="chip">{langLabel(rel.lang)}</span>}
        </div>
        <button type="button" className="btn btn--primary btn--sm" onClick={onPlay}>
          播放
        </button>
      </div>
      <div className="epfile__meta mono clamp-2">{f.relPath}</div>
      <div className="note">
        {formatBytes(f.sizeBytes)} · 入库 {relativeTime(f.addedAt)}
        {f.skips.length > 0 &&
          ' · ' +
            f.skips
              .map(
                (s) =>
                  `${s.kind === 'op' ? '片头' : '片尾'} ${formatDuration(s.startSec)}–${formatDuration(s.endSec)}（${SKIP_SOURCE[s.source]}）`,
              )
              .join('；')}
      </div>
      <button type="button" className="btn btn--ghost btn--sm" onClick={() => setOpen((v) => !v)} aria-expanded={open}>
        {open ? '收起媒体信息' : '查看媒体信息'}
      </button>
      {open && (
        <div className="epfile__probe">
          <FileProbe fileId={f.id} />
        </div>
      )}
    </section>
  )
}

export function EpisodePage() {
  const { id } = useParams()
  const epId = Number(id)
  const navigate = useNavigate()
  const qc = useQueryClient()
  const toast = useToast()
  const [pickOpen, setPickOpen] = useState(false)
  const [versionsOpen, setVersionsOpen] = useState(false)
  const [dialog, setDialog] = useState<'refresh' | 'images' | null>(null)

  const { data, error } = useQuery({
    queryKey: ['episode', epId],
    queryFn: () => api.episode(epId),
    enabled: Number.isFinite(epId) && epId > 0,
    refetchInterval: (q) => (q.state.data?.tasks.some((t) => t.status === 'downloading' || t.status === 'waiting') ? 3000 : false),
  })
  const workId = data?.work.id
  const { data: workDetail } = useQuery({
    queryKey: ['work', workId],
    queryFn: () => api.work(workId as number),
    enabled: versionsOpen && !!workId,
  })

  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['episode', epId] })
    void qc.invalidateQueries({ queryKey: ['work'] })
    void qc.invalidateQueries({ queryKey: ['home'] })
  }
  const mark = useMutation({
    mutationFn: (finished: boolean) => api.markProgress({ workId: workId as number, episodeId: epId, finished }),
    onSuccess: refresh,
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const reset = useMutation({
    mutationFn: () => api.resetProgress({ workId: workId as number, episodeId: epId }),
    onSuccess: refresh,
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const createTask = useMutation({
    mutationFn: api.createTask,
    onSuccess: () => {
      toast.push('已下发下载', 'success')
      refresh()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  if (error) {
    return (
      <div className="page">
        <div className="empty">
          <p className="empty__title">找不到这一集</p>
          <Link className="btn btn--ghost" to="/">
            回首页
          </Link>
        </div>
      </div>
    )
  }
  if (!data) {
    return (
      <div className="page">
        <div className="skeleton" style={{ height: 320 }} />
      </div>
    )
  }

  const { episode, work, files, subtitles, tasks, prev, next } = data as EpisodeDetail
  const label = epLabel(episode.type, episode.epNo)
  const sub = episodeSubtitle(episode)
  const art = wideArt(work.bannerUrl, work.coverUrl)
  const progress = episode.progress
  const watched = Boolean(progress?.finished)
  const watchPct = progress ? pct(progress.positionSec, progress.durationSec) : 0
  const firstFile = files[0]
  const active = tasks.some((t) => t.status === 'downloading' || t.status === 'waiting')

  return (
    <div className="page epdetail">
      <nav className="epdetail__nav" aria-label="剧集导航">
        <Link className="epdetail__back" to={`/works/${work.id}`}>
          ‹ {work.titleCn}
        </Link>
        <span className="epdetail__pn">
          {prev ? (
            <Link to={`/episodes/${prev.id}`} className="btn btn--subtle btn--sm">
              ‹ 上一集
            </Link>
          ) : null}
          {next ? (
            <Link to={`/episodes/${next.id}`} className="btn btn--subtle btn--sm">
              下一集 ›
            </Link>
          ) : null}
        </span>
      </nav>

      <header className="epdetail__hero">
        <div className="epdetail__still">
          <Poster
            src={episode.coverUrl || undefined}
            fallbackSrc={art.src}
            fallbackBackdrop={art.backdrop}
            title={work.titleCn}
            accent={work.accentColor}
            ratio="wide"
            focus={Math.round(episode.sort * 13)}
          />
        </div>
        <div className="epdetail__info">
          <span className="epdetail__label mono">{label}</span>
          <h1 className="page__title">{episodeTitle(episode)}</h1>
          {sub && <p className="page__sub">{sub}</p>}
          <div className="epdetail__chips">
            <span className="chip">首播 {formatAir(episode.airAt, episode.airDate) || '未知'}</span>
            {episode.durationSec > 0 && <span className="chip">时长 {formatDuration(episode.durationSec)}</span>}
            {!episode.aired && files.length === 0 && <span className="chip">未放送</span>}
            {watched && <span className="chip chip--ok">已看</span>}
            {!watched && watchPct > 0 && <span className="chip">看到 {Math.round(watchPct)}%</span>}
            {active && <span className="chip chip--pref">下载中</span>}
          </div>
          <div className="epdetail__actions">
            {firstFile ? (
              <button type="button" className="btn btn--primary" onClick={() => navigate(`/play/${firstFile.id}`)}>
                播放
              </button>
            ) : (
              <button
                type="button"
                className="btn btn--primary"
                disabled={!episode.aired || episode.releases.length === 0}
                onClick={() => setPickOpen(true)}
              >
                选择字幕组下载
              </button>
            )}
            <button type="button" className="btn btn--ghost" onClick={() => mark.mutate(!watched)} disabled={mark.isPending}>
              {watched ? '标为未看' : '标为已看'}
            </button>
            {progress && (
              <button type="button" className="btn btn--subtle" onClick={() => reset.mutate()} disabled={reset.isPending}>
                重置进度
              </button>
            )}
          </div>
          <div className="epdetail__actions epdetail__actions--meta">
            <button type="button" className="btn btn--ghost btn--sm" onClick={() => setDialog('refresh')}>
              获取元数据…
            </button>
            <button type="button" className="btn btn--ghost btn--sm" onClick={() => setDialog('images')}>
              编辑图片…
            </button>
          </div>
        </div>
      </header>

      <div className="epdetail__body">
        <section className="card">
          <h2 className="card__title">简介</h2>
          <p className="epdetail__summary">{episode.summary || '这一集还没有简介。'}</p>
        </section>

        <section className="card">
          <h2 className="card__title">观看进度</h2>
          {progress ? (
            <>
              <div className="epdetail__bar" aria-hidden>
                <span style={{ width: `${watched ? 100 : watchPct}%` }} />
              </div>
              <p className="note">
                {watched ? '已看完' : `看到 ${formatDuration(progress.positionSec)} / ${formatDuration(progress.durationSec)}`}
                {' · '}更新于 {relativeTime(progress.updatedAt)}
              </p>
            </>
          ) : (
            <p className="note">还没开始看。</p>
          )}
        </section>

        <div className="epdetail__section">
          <div className="epdetail__sectionhead">
            <h2 className="card__title">文件与版本{files.length > 0 ? `（${files.length}）` : ''}</h2>
            <span className="epdetail__sectionactions">
              {episode.releases.length > 0 && (
                <button type="button" className="btn btn--ghost btn--sm" onClick={() => setPickOpen(true)}>
                  {files.length > 0 ? '再下载一个版本' : '选择字幕组下载'}
                </button>
              )}
              {files.length > 0 && (
                <button type="button" className="btn btn--subtle btn--sm" onClick={() => setVersionsOpen(true)}>
                  管理版本…
                </button>
              )}
            </span>
          </div>
          {files.length === 0 && <p className="note">还没有已入库的文件。{episode.releases.length > 0 ? `蜜柑上有 ${episode.releases.length} 个发布可选。` : ''}</p>}
          {files.map((f) => (
            <FileCard key={f.id} f={f} onPlay={() => navigate(`/play/${f.id}`)} />
          ))}
          {subtitles.length > 0 && (
            <p className="note">外挂字幕：{subtitles.map((s) => s.relPath.split('/').pop()).join('、')}</p>
          )}
        </div>

        {tasks.length > 0 && (
          <section className="card">
            <h2 className="card__title">下载任务</h2>
            <ul className="epdetail__tasks">
              {tasks.map((t) => (
                <li key={t.id}>
                  <span className={`chip ${t.status === 'completed' ? 'chip--ok' : ''}`}>{TASK_STATUS[t.status]}</span>
                  <span>
                    {t.subgroup || '未知字幕组'} {t.resolution}
                  </span>
                  <span className="dim">
                    {t.downloader}
                    {t.status === 'downloading' ? ` · ${Math.round(t.progress * 100)}%` : ''} · {relativeTime(t.createdAt)}
                  </span>
                  {t.error && <span className="epdetail__err">{t.error}</span>}
                </li>
              ))}
            </ul>
          </section>
        )}
      </div>

      {dialog === 'refresh' && <MetadataDialog target={{ scope: 'episode', work, episode }} onClose={() => setDialog(null)} />}
      {dialog === 'images' && <ImageEditor target={{ scope: 'episode', work, episode }} onClose={() => setDialog(null)} />}
      <SubgroupSheet
        open={pickOpen}
        work={work}
        episode={episode}
        busy={createTask.isPending}
        onClose={() => setPickOpen(false)}
        onConfirm={async (release) => {
          await createTask.mutateAsync({ workId: work.id, episodeId: episode.id, releaseId: release.id })
          setPickOpen(false)
        }}
      />
      <VersionsSheet
        episode={versionsOpen ? episode : null}
        episodes={workDetail?.episodes ?? [episode]}
        onClose={() => setVersionsOpen(false)}
        onChanged={() => {
          setVersionsOpen(false)
          refresh()
        }}
      />
    </div>
  )
}
