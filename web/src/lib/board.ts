import type { BoardCard, HomePayload, Work } from '../api/types'
import { countCells } from './lights.ts'

/** 这部番现在能做什么；按能不能马上看排 */
export type RowKind = 'play' | 'loading' | 'get' | 'wait' | 'soon' | 'done'

export type FollowRow = {
  work: Work
  kind: RowKind
  /** 接着看的，或下好没看的第一集 */
  play?: BoardCard
  updates?: BoardCard
  waiting?: BoardCard
  isNew: boolean
}

const ORDER: RowKind[] = ['play', 'loading', 'get', 'wait', 'soon', 'done']

function kindOf(work: Work, play?: BoardCard, updates?: BoardCard, waiting?: BoardCard): RowKind {
  if (play) return 'play'
  if (updates) return updates.downloading > 0 ? 'loading' : 'get'
  if (waiting) return 'wait'
  return work.stat.nextAirAt || countCells(work.lights.cells).f ? 'soon' : 'done'
}

/** 服务端按「继续观看 / 待看 / 有更新 / 等字幕」分四组，这里合成一部番一行。 */
export function followRows({ board, doing }: Pick<HomePayload, 'board' | 'doing'>): FollowRow[] {
  const by = (cards: BoardCard[]) => new Map(cards.map((c) => [c.workId, c]))
  const [cont, ready, updates, waiting] = [board.continue, board.ready, board.updates, board.waiting].map(by)
  // Map 按放进去的先后排，所以同一类里保持服务端给的顺序
  const works = new Map<number, Work>()
  for (const c of [...board.continue, ...board.ready, ...board.updates, ...board.waiting]) works.set(c.workId, c.work)
  for (const w of doing) if (!works.has(w.id)) works.set(w.id, w)

  const rows = [...works.values()].map((work): FollowRow => {
    const play = cont.get(work.id) ?? ready.get(work.id)
    const u = updates.get(work.id)
    const w = waiting.get(work.id)
    return {
      work,
      kind: kindOf(work, play, u, w),
      play,
      updates: u,
      waiting: w,
      isNew: [play, u, w].some((c) => c?.isNew),
    }
  })
  const air = (r: FollowRow) => r.work.stat.nextAirAt || '9'
  return rows.sort(
    (a, b) =>
      ORDER.indexOf(a.kind) - ORDER.indexOf(b.kind) || (a.kind === 'soon' ? air(a).localeCompare(air(b)) : 0),
  )
}
