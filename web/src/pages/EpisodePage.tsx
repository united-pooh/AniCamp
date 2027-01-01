import { useRef, useState } from 'react'
import { AnimatePresence } from 'framer-motion'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { EpisodeDetail, FileVersion, SkipSegment, Task } from '../api/types'
import { Collapse } from '../components/Collapse'
import { Icon } from '../components/Icon'
import { MediaSpec } from '../components/MediaSpec'
import { MetadataDialogs } from '../components/MetadataDialogs'
import type { MetadataAction } from '../components/MetadataDialogs'
import { PortalMenu } from '../components/PortalMenu'
import { Poster } from '../components/Poster'
import { SubgroupSheet } from '../components/SubgroupSheet'
import { useToast } from '../components/Toast'
import { VersionsSheet } from '../components/VersionsSheet'
import { ambientStyle, useAmbient } from '../lib/ambient'
import { episodeQuery, workQuery } from '../lib/pageQueries'
import { keepsVideo } from '../lib/playback'
import {
  epLabel,
  epNumber,
  episodeSubtitle,
  episodeTitle,
  formatAir,
  formatBytes,
  formatDuration,
  langLabel,
  pct,
  relativeTime,
  wholePercent,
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
        {data.directLikely ? '可以直接播放' : keepsVideo(data) ? '服务器换个封装就能放，不用重新编码' : '需要转码播放'}
      </p>
    </>
  )
}

/** 只有一个文件时不给 onPlay：上面已经有播放键了 */
function FileCard({ f, onPlay }: { f: FileVersion; onPlay?: () => void }) {
  const [open, setOpen] = useState(false)
  return (
    <section className="card epfile">
      <div className="epfile__head">
        <div className="epfile__tags">
          <strong>{f.subgroup || '未知字幕组'}</strong>
          {f.resolution && <span className="chip">{f.resolution}</span>}
          {f.codec && <span className="chip">{f.codec}</span>}
          {f.source && <span className="chip">{f.source}</span>}
          {f.lang && <span className="chip">{langLabel(f.lang)}</span>}
        </div>
        {onPlay && (
          <button type="button" className="playbtn" onClick={onPlay}>
            <Icon name="play" size={16} />
            播放
          </button>
        )}
      </div>
      <div className="epfile__meta mono clamp-2">{f.path}</div>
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
      <Collapse open={open}>
        <div className="epfile__probe">
          <FileProbe fileId={f.id} />
        </div>
      </Collapse>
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
  const [dialog, setDialog] = useState<MetadataAction | null>(null)
  const [more, setMore] = useState(false)
  const moreRef = useRef<HTMLButtonElement>(null)

  const { data, error } = useQuery({
    ...episodeQuery(epId),
    enabled: Number.isFinite(epId) && epId > 0,
    refetchInterval: (q) => (q.state.data?.tasks.some((t) => t.status === 'downloading' || t.status === 'waiting') ? 3000 : false),
  })
  const workId = data?.work.id
  const color = useAmbient(data?.work.coverUrl)
  const { data: workDetail } = useQuery({
    ...workQuery(workId as number),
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
      toast.push('已加入下载', 'success')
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
  const progress = episode.progress
  const watched = Boolean(progress?.finished)
  const watchPct = progress ? pct(progress.positionSec, progress.durationSec) : 0
  const firstFile = files[0]
  // 下好的已经列在「文件」里了
  const unfinished = tasks.filter((t) => t.status !== 'completed')
  const active = tasks.some((t) => t.status === 'downloading' || t.status === 'waiting')

  return (
    <div className="page epdetail" style={ambientStyle(color)}>
      <header className="epdetail__hero">
        <div className="epdetail__still" data-zoom-hero={`ep-${epId}`}>
          <Poster
            src={episode.coverUrl || undefined}
            title={work.titleCn}
            accent={work.accentColor}
            ratio="wide"
            eager
            blank={<span className="epcard__plate num">{episode.type === 0 ? epNumber(episode.epNo) : label}</span>}
          />
        </div>
        <div className="epdetail__info">
          <nav className="epdetail__nav" aria-label="剧集导航">
            <Link className="epdetail__back" to={`/works/${work.id}`}>
              {work.titleCn}
            </Link>
            {prev && (
              <Link to={`/episodes/${prev.id}`} className="icon-btn" aria-label="上一集" data-tip="上一集">
                <Icon name="chevron-left" size={20} />
              </Link>
            )}
            {next && (
              <Link to={`/episodes/${next.id}`} className="icon-btn" aria-label="下一集" data-tip="下一集">
                <Icon name="chevron-right" size={20} />
              </Link>
            )}
          </nav>
          <h1 className="epdetail__title">
            <span className="num">{episode.type === 0 ? epNumber(episode.epNo) : label}</span>
            {episodeTitle(episode)}
          </h1>
          {sub && <p className="work__orig">{sub}</p>}
          <p className="work__meta">
            {[
              formatAir(episode.airAt, episode.airDate) || '放送日未知',
              episode.durationSec > 0 && formatDuration(episode.durationSec),
              !episode.aired && files.length === 0 && '未放送',
              watched ? '看过' : watchPct > 0 && progress && `剩 ${formatDuration(progress.durationSec - progress.positionSec)}`,
              active && '下载中',
            ]
              .filter(Boolean)
              .map((t) => (
                <span key={String(t)}>{t}</span>
              ))}
          </p>
          <div className="work__actions">
            {firstFile ? (
              <button
                type="button"
                className={`btn btn--lg ${watched ? 'btn--ghost' : 'btn--play'}`}
                style={!watched && watchPct > 0 ? ({ '--at': watchPct / 100 } as React.CSSProperties) : undefined}
                onClick={() => navigate(`/play/${firstFile.id}`)}
              >
                <Icon name="play" />
                {watched ? '重看' : watchPct > 0 ? '继续播放' : '播放'}
              </button>
            ) : (
              <button
                type="button"
                className="btn btn--primary btn--lg"
                disabled={!episode.aired || episode.releases.length === 0}
                onClick={() => setPickOpen(true)}
              >
                <Icon name="tasks" size={20} />
                下载
              </button>
            )}
            <button type="button" className="btn btn--ghost btn--lg" onClick={() => mark.mutate(!watched)} disabled={mark.isPending}>
              {watched ? '标为未看' : '标为已看'}
            </button>
            <button
              type="button"
              ref={moreRef}
              className="btn btn--ghost btn--lg btn--round"
              aria-label="更多操作"
              aria-haspopup="menu"
              aria-expanded={more}
              onClick={() => setMore((v) => !v)}
            >
              <Icon name="more" size={20} />
            </button>
            <AnimatePresence>
              {more && (
                <PortalMenu anchor={moreRef} onClose={() => setMore(false)} label="这一集的操作">
                  {progress && (
                    <button type="button" className="menu__item" role="menuitem" onClick={() => { setMore(false); reset.mutate() }}>
                      重置进度
                    </button>
                  )}
                  <button type="button" className="menu__item" role="menuitem" onClick={() => { setMore(false); setDialog('refresh') }}>
                    获取元数据…
                  </button>
                  <button type="button" className="menu__item" role="menuitem" onClick={() => { setMore(false); setDialog('images') }}>
                    编辑图片…
                  </button>
                </PortalMenu>
              )}
            </AnimatePresence>
          </div>
        </div>
      </header>

      <div className="epdetail__body">
        {episode.summary && <p className="epdetail__summary">{episode.summary}</p>}

        <div className="epdetail__files">
          <div className="epdetail__section">
            <div className="epdetail__sectionhead">
              <h2 className="section__title">文件</h2>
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
            {files.length === 0 && <p className="note">还没下载{episode.releases.length > 0 ? ` · 有 ${episode.releases.length} 个版本可选` : ''}</p>}
            {files.map((f) => (
              <FileCard key={f.id} f={f} onPlay={files.length > 1 ? () => navigate(`/play/${f.id}`) : undefined} />
            ))}
            {subtitles.length > 0 && (
              <p className="note">外挂字幕：{subtitles.map((s) => s.path.split('/').pop()).join('、')}</p>
            )}
          </div>

          {unfinished.length > 0 && (
            <section className="card">
              <h2 className="card__title">下载</h2>
              <ul className="epdetail__tasks">
                {unfinished.map((t) => (
                  <li key={t.id}>
                    <span className="chip">{TASK_STATUS[t.status]}</span>
                    <span>
                      {t.subgroup || '未知字幕组'} {t.resolution}
                    </span>
                    <span className="dim">
                      {t.downloader}
                      {t.status === 'downloading' ? ` · ${wholePercent(t.progress)}%` : ''} · {relativeTime(t.createdAt)}
                    </span>
                    {t.error && <span className="epdetail__err">{t.error}</span>}
                  </li>
                ))}
              </ul>
            </section>
          )}
        </div>
      </div>

      <MetadataDialogs target={{ scope: 'episode', work, episode }} dialog={dialog} onClose={() => setDialog(null)} />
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
