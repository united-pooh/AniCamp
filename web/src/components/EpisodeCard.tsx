import { useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { AnimatePresence } from 'framer-motion'
import type { Episode, FileItem, Work } from '../api/types'
import { epLabel, epNumber, episodeTitle, formatAir, formatDuration, pct, wholePercent } from '../lib/format'
import { isLoading } from '../lib/lights'
import type { Cell } from '../lib/lights'
import { useLoadedImage } from '../lib/useLoadedImage'
import { Icon } from './Icon'
import { MetadataDialogs } from './MetadataDialogs'
import type { MetadataAction } from './MetadataDialogs'
import { Poster } from './Poster'
import { MenuGap, PortalMenu } from './PortalMenu'

type Props = {
  work: Work
  episode: Episode
  onPlay: (file: FileItem) => void
  onPick: (episode: Episode) => void
  onMark: (episode: Episode, finished: boolean) => void
  onReset: (episode: Episode) => void
  onVersions?: (episode: Episode) => void
  cell: Cell
  /** 从首页「我的追番」点进来时高亮对应的集 */
  highlight?: boolean
}

const STATE: Record<Cell, string> = {
  s: 'watched',
  p: 'watching',
  r: 'ready',
  d: 'downloading',
  a: 'missing',
  o: 'missing',
  w: 'waiting',
  n: 'waiting',
  f: 'locked',
}

/** 剧集卡：左边的图点了就播（或挑字幕组），亮着灯色播放键的是现在能看的。 */
export function EpisodeCard({ work, episode, cell, onPlay, onPick, onMark, onReset, onVersions, highlight = false }: Props) {
  const [menuAt, setMenuAt] = useState<{ x: number; y: number } | null>(null) // 右键：贴着指针
  const [menuOpen, setMenuOpen] = useState(false) // 点「⋯」：贴着按钮
  const [dialog, setDialog] = useState<MetadataAction | null>(null)
  const moreRef = useRef<HTMLButtonElement>(null)
  const cover = useLoadedImage(episode.coverUrl)

  const { progress, files, releases } = episode
  const hasFile = files.length > 0
  const task = releases.find(isLoading)
  const failed = cell !== 'd' && !hasFile && releases.some((r) => r.taskStatus === 'failed')
  const locked = cell === 'f'
  const left = progress && !progress.finished ? progress.durationSec - progress.positionSec : 0
  const groups = new Set(releases.map((r) => r.subgroup)).size

  const label = epLabel(episode.type, episode.epNo)
  const title = episodeTitle(episode)
  const air = formatAir(episode.airAt, episode.airDate)
  const number = episode.type === 0 ? epNumber(episode.epNo) : label

  const note = failed
    ? '下载失败'
    : {
        s: '看过',
        p: `剩 ${formatDuration(left)}`,
        r: '能看',
        d: task ? `下载中 ${wholePercent(task.taskPct)}%` : '下载中',
        a: groups > 0 ? `${groups} 个字幕组` : '只有合集',
        o: '别的字幕组有',
        w: '等字幕',
        n: '',
        f: '放送',
      }[cell]

  const primary = () => {
    if (hasFile) onPlay(files[0])
    else onPick(episode)
  }

  return (
    <article
      className={`epcard epcard--${failed ? 'failed' : STATE[cell]} ${highlight ? 'epcard--highlight' : ''}`}
      id={`ep-${episode.id}`}
      onContextMenu={(e) => {
        e.preventDefault()
        setMenuOpen(false)
        setMenuAt({ x: e.clientX, y: e.clientY })
      }}
    >
      <button
        type="button"
        className="epcard__hit"
        onClick={primary}
        disabled={locked}
        data-zoom={`ep-${episode.id}`}
        aria-label={`${label} ${title}，${locked ? '尚未放送' : hasFile ? '播放' : '选择字幕组下载'}`}
      >
        <Poster
          src={cover || undefined}
          title={work.titleCn}
          accent={work.accentColor}
          ratio="wide"
          blank={<span className="epcard__plate num">{number}</span>}
        >
          {hasFile && (
            <span className="epcard__play">
              <Icon name="play" size={14} />
            </span>
          )}
          {files.length > 1 && <span className="badge badge--count">×{files.length}</span>}
          {(cell === 'd' || cell === 'p') && (
            <span className="epcard__bar" aria-hidden>
              <span
                className={`epcard__fill ${cell === 'd' ? 'epcard__fill--dl' : ''}`}
                style={{ width: `${cell === 'd' ? (task?.taskPct ?? 0) * 100 : pct(progress!.positionSec, progress!.durationSec)}%` }}
              />
            </span>
          )}
        </Poster>
      </button>

      <Link className="epcard__meta" to={`/episodes/${episode.id}`} aria-label={`${label} ${title}，查看剧集详情`}>
        <span className="epcard__title">
          {cover && <span className="epcard__num num">{number}</span>}
          <span className="clamp-2">{title}</span>
        </span>
        <span className="epcard__sub clamp-1">
          {[locked ? '' : note, air && (locked ? `${air} ${note}` : air)].filter(Boolean).join(' · ') || '放送日未知'}
        </span>
      </Link>

      <div className="epcard__side">
        {(cell === 'a' || cell === 'o' || failed) && (
          <button type="button" className="icon-btn epcard__get" aria-label={`下载 ${label}`} onClick={() => onPick(episode)}>
            <Icon name="tasks" size={19} />
          </button>
        )}
        <button
          type="button"
          ref={moreRef}
          className="icon-btn epcard__more"
          aria-label="更多操作"
          aria-haspopup="menu"
          aria-expanded={menuOpen}
          onClick={() => setMenuOpen((v) => !v)}
        >
          <Icon name="more" size={18} />
        </button>
      </div>

      <AnimatePresence>
        {(menuOpen || menuAt) && (
          <PortalMenu
            key={menuAt ? `${menuAt.x},${menuAt.y}` : 'more'}
            label={`${label} 的菜单`}
            onClose={() => {
              setMenuOpen(false)
              setMenuAt(null)
            }}
            anchor={menuAt ? undefined : moreRef}
            at={menuAt ?? undefined}
          >
            {(() => {
              const close = () => {
                setMenuOpen(false)
                setMenuAt(null)
              }
              return (
                <>
                  <Link role="menuitem" to={`/episodes/${episode.id}`} onClick={close}>
                    剧集详情
                  </Link>
                  {!locked && (
                    <>
                      <button
                        type="button"
                        role="menuitem"
                        onClick={() => {
                          close()
                          onPick(episode)
                        }}
                      >
                        选择字幕组下载
                      </button>
                      <button
                        type="button"
                        role="menuitem"
                        onClick={() => {
                          close()
                          onMark(episode, true)
                        }}
                      >
                        标记为已看
                      </button>
                      <button
                        type="button"
                        role="menuitem"
                        onClick={() => {
                          close()
                          onMark(episode, false)
                        }}
                      >
                        标记为未看
                      </button>
                      <button
                        type="button"
                        role="menuitem"
                        onClick={() => {
                          close()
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
                            close()
                            onVersions(episode)
                          }}
                        >
                          管理版本…
                        </button>
                      )}
                    </>
                  )}
                  <MenuGap />
                  <button
                    type="button"
                    role="menuitem"
                    onClick={() => {
                      close()
                      setDialog('refresh')
                    }}
                  >
                    获取元数据…
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    onClick={() => {
                      close()
                      setDialog('images')
                    }}
                  >
                    编辑图片…
                  </button>
                </>
              )
            })()}
          </PortalMenu>
        )}
      </AnimatePresence>
      <MetadataDialogs target={{ scope: 'episode', work, episode }} dialog={dialog} onClose={() => setDialog(null)} />
    </article>
  )
}
