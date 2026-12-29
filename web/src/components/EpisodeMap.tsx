import type { Episode } from '../api/types'
import { epNumber, episodeTitle } from '../lib/format'
import { CELL_LABEL, describeCells } from '../lib/lights'
import type { Cell } from '../lib/lights'

/** 格子里写得下集数的上限，再多就只留颜色 */
const NUMBERED = 200

type Props = {
  episodes: Episode[]
  cells: Cell[]
  onPick: (index: number) => void
}

/** 整部番的灯串：一集一格，点哪格就跳到哪集。下面的列表里有同样的集，所以键盘不在这里逐格停。 */
export function EpisodeMap({ episodes, cells, onPick }: Props) {
  const numbered = episodes.length <= NUMBERED
  return (
    <div
      className={`epmap ${numbered ? '' : 'epmap--mini'}`}
      role="group"
      aria-label={describeCells(cells.join(''), cells.length)}
      onClick={(e) => {
        const at = (e.target as Element).closest<HTMLElement>('[data-at]')?.dataset.at
        if (at) onPick(Number(at))
      }}
    >
      {episodes.map((e, i) => (
        <button
          key={e.id}
          type="button"
          tabIndex={-1}
          data-at={i}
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
