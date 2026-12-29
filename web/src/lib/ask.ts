import type { Episode, EpisodeDetail, WorkDetail } from '../api/types'
import type { IconName } from '../components/Icon'
import { epLabel, epNumber } from './format.ts'

/** 提问时开着的页面；服务器按类型和编号自己去查名字 */
export type PageRef = { kind: 'work' | 'episode' | 'series'; id: number }
/** 点一下就发出去的话：label 是按钮上的字，ask 是真正发的 */
export type Ask = { icon: IconName; label: string; ask: string }

const KINDS: Record<string, PageRef['kind']> = { works: 'work', episodes: 'episode', series: 'series' }

export function pageRef(pathname: string): PageRef | null {
  const [, page, id] = pathname.split('/')
  return KINDS[page] && Number(id) > 0 ? { kind: KINDS[page], id: Number(id) } : null
}

const MOST = 4
/** 有假名就是还没翻译；中点和长音符中文标题里也用，不算 */
const japanese = (s: string) => /[ぁ-ゖァ-ヺ]/.test(s)
const untranslated = (e: Episode) => (!e.title && !!e.titleOrig) || japanese(e.title) || japanese(e.summary)

export function workAsks({ work, episodes }: WorkDetail): Ask[] {
  const aired = episodes.filter((e) => e.type === 0 && e.aired)
  const seen = Math.max(0, ...aired.filter((e) => e.progress?.finished).map((e) => e.epNo))
  const out: Ask[] = []
  if (work.sourceState === 'pending') {
    out.push({ icon: 'link', label: '确认蜜柑对应', ask: '这部番对应蜜柑上的哪一部？拿得准就直接对上。' })
  }
  if (seen > 0) {
    out.push({ icon: 'recap', label: '前情回顾', ask: `我看到第 ${epNumber(seen)} 集了，回顾一下前面讲了什么，后面的不要提。` })
  }
  if (!work.summary || aired.some((e) => !e.title || !e.summary)) {
    out.push({ icon: 'sparkle', label: '补齐缺的资料', ask: '把这部番缺的标题和简介补齐，找不到中文的就从日文翻译。' })
  } else if (japanese(work.summary) || aired.some(untranslated)) {
    out.push({ icon: 'translate', label: '翻译成中文', ask: '把这部番还是日文的标题和简介翻成中文。' })
  }
  out.push({ icon: 'text', label: '讲讲这部番', ask: '介绍一下这部番，不要剧透。' })
  if (!work.seriesId) out.push({ icon: 'series', label: '放进系列', ask: '这部番该归到哪个系列？有合适的就放进去。' })
  return out.slice(0, MOST)
}

export function episodeAsks({ episode, prev }: EpisodeDetail): Ask[] {
  const out: Ask[] = []
  if (prev) out.push({ icon: 'recap', label: '前情回顾', ask: '回顾一下这一集之前讲了什么，这一集和后面的不要提。' })
  if (untranslated(episode)) {
    out.push({ icon: 'translate', label: '翻译成中文', ask: '把这一集的标题和简介翻成中文。' })
  } else if (!episode.title || !episode.summary) {
    out.push({ icon: 'sparkle', label: '补齐缺的资料', ask: '把这一集缺的标题和简介补齐。' })
  }
  out.push({ icon: 'text', label: '讲讲这部番', ask: '介绍一下这部番，不要剧透。' })
  return out
}

export function seriesAsks(works: number): Ask[] {
  const out: Ask[] = [
    { icon: 'search', label: '找漏掉的作品', ask: '媒体库里还有没有属于这个系列、却没放进来的番？' },
    { icon: 'sparkle', label: '补齐缺的资料', ask: '把这个系列里每部番缺的标题和简介补齐。' },
  ]
  if (works > 1) out.unshift({ icon: 'series', label: '按什么顺序看', ask: '这个系列该按什么顺序看？哪些可以跳过？' })
  return out
}

/** 不是某部番的页面：首页、媒体库、下载、日志、设置 */
export function otherAsks(pathname: string, failed: number): Ask[] {
  const page = pathname.split('/')[1]
  const why: Ask[] = failed > 0 ? [{ icon: 'alert', label: '为什么下载失败', ask: '下载失败的是哪几个？各是什么原因？' }] : []
  const tonight: Ask = { icon: 'moon', label: '今晚看什么', ask: '我在追的番里，今晚看哪几集合适？' }
  const gaps: Ask = { icon: 'sparkle', label: '哪些番缺资料', ask: '哪些番缺标题或简介？先列出来，不要改。' }
  const pending: Ask = { icon: 'link', label: '确认蜜柑对应', ask: '把待确认的蜜柑番剧核对一遍，拿得准的列出来给我确认。' }
  const changes: Ask = { icon: 'recap', label: '最近改了什么', ask: '最近改过哪些东西？' }
  const files: Ask = { icon: 'search', label: '找丢失的文件', ask: '检查一下有没有丢失的文件。' }
  switch (page) {
    case 'tasks':
      return [...why, files, tonight]
    case 'logs':
      return [changes, ...why, gaps]
    case 'settings':
      return [
        { icon: 'refresh', label: '看看连接是否正常', ask: '各个数据源和下载器现在都连得上吗？' },
        files,
        { icon: 'database', label: '备份数据库', ask: '备份一下数据库。' },
      ]
    case 'pending':
      return [pending, gaps]
    default:
      return [tonight, ...why, gaps, changes].slice(0, MOST)
  }
}

export const episodePageName = ({ work, episode: e }: EpisodeDetail) =>
  `${work.titleCn} ${e.type === 0 ? `第 ${epNumber(e.epNo)} 集` : epLabel(e.type, e.epNo)}`
