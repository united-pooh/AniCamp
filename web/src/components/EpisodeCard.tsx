import { useEffect, useRef, useState } from 'react'
import type { Episode, FileItem, Work } from '../api/types'
import { epLabel, episodeSubtitle, episodeTitle, formatAir, pct } from '../lib/format'
import { wideArt } from '../lib/art'
import { Poster } from './Poster'

type Props = {
  work: Work
  episode: Episode
  onPlay: (file: FileItem) => void
  onPick: (episode: Episode) => void
  onMark: (episode: Episode, finished: boolean) => void
  onReset: (episode: Episode) => void
  onVersions?: (episode: Episode) => void
  /** 网格里用的紧凑模式 */
  compact?: boolean
  /** 从首页「我的追番」点进来时高亮对应的集 */
  highlight?: boolean
}

/** 剧集卡片：五种状态（§7.2）——未下载 / 下载中 / 已下载 / 已看 / 看到一半，外加多版本徽标。 */
export function EpisodeCard({
  work,
  episode,
  onPlay,
  onPick,
  onMark,
  onReset,
  onVersions,
  compact = false,
  highlight = false,
}: Props) {
  const [menuOpen, setMenuOpen] = useState(false)
  const menuRef = useRef<HTMLDivElement>(null)

  const hasFile = episode.files.length > 0
  const versions = episode.files.length
  const progress = episode.progress
  const watched = Boolean(progress?.finished)
  const watchPct = progress ? pct(progress.positionSec, progress.durationSec) : 0

  const activeTask = episode.releases.find(
    (r) => r.taskStatus === 'downloading' || r.taskStatus === 'waiting',
  )
  const failedTask = episode.releases.find((r) => r.taskStatus === 'failed')
  const downloading = Boolean(activeTask)
  const downloadPct = activeTask ? Math.round(activeTask.taskPct * 100) : 0

  const locked = !episode.aired && !hasFile
  const art = wideArt(work.bannerUrl, work.coverUrl)

  useEffect(() => {
    if (!menuOpen) return
    const onDocClick = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) setMenuOpen(false)
    }
    document.addEventListener('mousedown', onDocClick)
    return () => document.removeEventListener('mousedown', onDocClick)
  }, [menuOpen])

  const state = locked
    ? 'locked'
    : downloading
      ? 'downloading'
      : hasFile
        ? watched
          ? 'watched'
          : watchPct > 0
            ? 'watching'
            : 'downloaded'
        : failedTask
          ? 'failed'
          : 'missing'

  const primary = () => {
    if (locked) return
    if (hasFile) onPlay(episode.files[0])
    else onPick(episode)
  }

  const label = epLabel(episode.type, episode.epNo)
  const title = episodeTitle(episode)
  const subtitle = episodeSubtitle(episode)
  const air = formatAir(episode.airAt, episode.airDate)

  return (
    <article
      className={`epcard epcard--${state} ${compact ? 'epcard--compact' : ''} ${highlight ? 'epcard--highlight' : ''}`}
      id={`ep-${episode.id}`}
    >
      <div className="epcard__media">
        <button
          type="button"
          className="epcard__hit"
          onClick={primary}
          disabled={locked}
          aria-label={`${label} ${title}，${
            locked ? '尚未放送' : hasFile ? '播放' : '选择字幕组下载'
          }`}
        >
          <Poster
            src={episode.coverUrl || undefined}
            fallbackSrc={art.src}
            fallbackBackdrop={art.backdrop}
            title={work.titleCn}
            accent={work.accentColor}
            ratio="wide"
            focus={Math.round(episode.sort * 13)}
          >
            <span className="epcard__num" aria-hidden>
              {label}
            </span>
          </Poster>

          {state === 'missing' && <span className="badge badge--ghost">未下载</span>}
          {state === 'locked' && <span className="badge badge--ghost">未放送</span>}
          {state === 'failed' && <span className="badge badge--danger">下载失败</span>}
          {downloading && <span className="badge badge--accent">{downloadPct}%</span>}
          {watched && (
            <span className="badge badge--check" aria-label="已看">
              ✓
            </span>
          )}
          {versions > 1 && <span className="badge badge--count">×{versions}</span>}

          {(downloading || watchPct > 0) && (
            <span className="epcard__bar" aria-hidden>
              <span
                className={`epcard__fill ${downloading ? 'epcard__fill--dl' : ''}`}
                style={{ width: `${downloading ? downloadPct : watchPct}%` }}
              />
            </span>
          )}
        </button>

        {!locked && (
          <div className="epcard__menu" ref={menuRef}>
            <button
              type="button"
              className="icon-btn icon-btn--floating"
              aria-label="更多操作"
              aria-expanded={menuOpen}
              onClick={() => setMenuOpen((v) => !v)}
            >
              ⋯
            </button>
            {menuOpen && (
              <div className="menu" role="menu">
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false)
                    onPick(episode)
                  }}
                >
                  选择字幕组下载
                </button>
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false)
                    onMark(episode, true)
                  }}
                >
                  标记为已看
                </button>
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false)
                    onMark(episode, false)
                  }}
                >
                  标记为未看
                </button>
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false)
                    onReset(episode)
                  }}
                >
                  重置进度
                </button>
                {hasFile && onVersions && (
                  <button
                    type="button"
                    role="menuitem"
                    onClick={() => {
                      setMenuOpen(false)
                      onVersions(episode)
                    }}
                  >
                    管理版本…
                  </button>
                )}
              </div>
            )}
          </div>
        )}
      </div>

      <div className="epcard__meta">
        <div className="epcard__line">
          <span className="epcard__label mono">{label}</span>
          <span className="epcard__title clamp-2">{title}</span>
        </div>
        {subtitle && <div className="epcard__orig clamp-1">{subtitle}</div>}
        <div className="epcard__sub dim">
          {air || '放送日未知'}
          {versions > 1 && ` · ${versions} 个版本`}
          {watchPct > 0 && !watched && ` · 已看 ${Math.round(watchPct)}%`}
        </div>
        {!compact && episode.summary && <p className="epcard__summary clamp-2">{episode.summary}</p>}
      </div>
    </article>
  )
}
