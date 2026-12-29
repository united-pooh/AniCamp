import type { ExtraFile } from '../api/types'

export type ExtraGroup = { dir: string; workId: number; workTitle: string; files: ExtraFile[]; ready: boolean }

export const dirOf = (path: string) => (path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '.')
export const nameOf = (path: string) => path.slice(path.lastIndexOf('/') + 1)

/** 同一个目录、同一部番的归成一组：一季十几个视频只点一次。 */
export function groupExtra(files: ExtraFile[]): ExtraGroup[] {
  const groups = new Map<string, ExtraGroup>()
  for (const f of files) {
    const dir = dirOf(f.path)
    const key = `${f.workId} ${dir}`
    const g = groups.get(key)
    if (g) {
      g.files.push(f)
      g.ready &&= f.ready
    } else {
      groups.set(key, { dir, workId: f.workId, workTitle: f.workTitle, files: [f], ready: f.ready })
    }
  }
  return [...groups.values()]
}

/** 「第 1 集、第 2 集、第 3 集 等 12 个文件」 */
export function describeGroup(g: ExtraGroup): string {
  const names = [...new Set(g.files.map((f) => f.episode).filter(Boolean))]
  if (names.length === 0) return g.files.length === 1 ? nameOf(g.files[0].path) : `${g.files.length} 个文件`
  names.sort((a, b) => a.localeCompare(b, 'zh-CN', { numeric: true }))
  const shown = names.slice(0, 3).join('、')
  return g.files.length > 1 ? `${shown}${names.length > 3 ? ' 等' : ''} · ${g.files.length} 个文件` : shown
}
