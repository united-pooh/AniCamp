import type { Episode, Lights, Release, Work } from '../api/types'

/** 一集现在的状态，和服务端 store/lights.go 一致 */
export type Cell = 's' | 'p' | 'r' | 'd' | 'a' | 'o' | 'w' | 'n' | 'f'

export const CELL_LABEL: Record<Cell, string> = {
  s: '看过',
  p: '看到一半',
  r: '能看',
  d: '下载中',
  a: '能下载',
  o: '别的字幕组有',
  w: '等字幕',
  n: '已放送',
  f: '未放送',
}

export const canPlay = (c: Cell) => c === 'r' || c === 'p'

export function countCells(cells: string): Partial<Record<Cell, number>> {
  const n: Partial<Record<Cell, number>> = {}
  for (const c of cells as Iterable<Cell>) n[c] = (n[c] ?? 0) + 1
  return n
}

/** 读屏和悬停用的一句话：「12 话：看过 5，能看 2，未放送 5」 */
export function describeCells(cells: string, total: number): string {
  const n = countCells(cells)
  const parts = (Object.keys(CELL_LABEL) as Cell[]).filter((c) => n[c]).map((c) => `${CELL_LABEL[c]} ${n[c]}`)
  return cells.length < total ? `共 ${total} 话` : `${total} 话：${parts.join('，')}`
}

const LOADING = ['waiting', 'downloading', 'paused']
export const isLoading = (r: Release) => LOADING.includes(r.taskStatus)

/** 合集可能按本季集数写，也可能按跨季的绝对集数写；没写范围就是全部正片 */
export const inPack = (p: Release, e: Pick<Episode, 'epNo' | 'sort'>) =>
  p.epTo <= p.epFrom || [e.epNo, e.sort].some((n) => n >= p.epFrom && n <= p.epTo)

/** 作品页手里有完整数据，自己算；规则和服务端相同 */
export function cellOf(e: Episode, packs: Release[], work: Pick<Work, 'subgroupPref' | 'releasesAt'>): Cell {
  if (e.progress?.finished) return 's'
  if (e.files.length > 0) return e.progress && e.progress.positionSec > 0 ? 'p' : 'r'
  const found = [...e.releases, ...(e.type === 0 ? packs.filter((p) => inPack(p, e)) : [])]
  if (found.some(isLoading)) return 'd'
  if (found.some((r) => !work.subgroupPref || r.subgroup === work.subgroupPref)) return 'a'
  if (found.length > 0) return 'o'
  if (!e.aired) return 'f'
  return work.releasesAt ? 'w' : 'n'
}

export const noLights: Lights = { total: 0, from: 0, cells: '', playFile: 0, playEp: 0 }
