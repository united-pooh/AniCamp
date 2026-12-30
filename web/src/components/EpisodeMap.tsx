import type { Episode } from '../api/types'
import { epNumber, episodeTitle } from '../lib/format'
import { CELL_LABEL, describeCells } from '../lib/lights'
import type { Cell } from '../lib/lights'

/** 格子里写得下集数的上限，再多就只留颜色 */
const NUMBERED = 200

type Props = {
  episodes: Episode[]
  cells: Cell[]
  onOpen: (episode: Episode) => void
  onJump: (index: number) => void
}

/**
 * 整部番的灯串：一集一格，点了和点那一集的剧照一样，能看就播放，没下载就选字幕组。
 * 小格写不下集数，容易点错，只滚到那一集。下面的列表里有同样的集，所以键盘不在这里逐格停。
 */
export function EpisodeMap({ episodes, cells, onOpen, onJump }: Props) {
  const numbered = episodes.length <= NUMBERED
  return (
    <div
      className={`epmap ${numbered ? '' : 'epmap--mini'}`}
      role="group"
      aria-label={describeCells(cells.join(''), cells.length)}
      onClick={(e) => {
        const at = (e.target as Element).closest<HTMLElement>('[data-at]')?.dataset.at
        if (!at) return
        if (numbered) onOpen(episodes[Number(at)])
        else onJump(Number(at))
      }}
    >
      {episodes.map((e, i) => (
        <button
          key={e.id}
          type="button"
          tabIndex={-1}
          data-at={i}
          disabled={numbered && cells[i] === 'f'}
          className={`cell cell--${cells[i]}`}
          title={`第 ${epNumber(e.epNo)} 话${e.title ? ` ${episodeTitle(e)}` : ''} · ${CELL_LABEL[cells[i]]}`}
          style={
            cells[i] === 'p' && e.progress?.durationSec
              ? ({ '--at': e.progress.positionSec / e.progress.durationSec } as React.CSSProperties)
              : undefined
          }
        >
          {numbered && <span className="num">{epNumber(e.epNo)}</span>}
        </button>
      ))}
    </div>
  )
}
