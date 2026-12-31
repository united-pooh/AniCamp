import { queryOptions } from '@tanstack/react-query'
import type { QueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import { play } from '../pages/play'
import { firstScreen, loadPack } from './coverPack'

// 切换前预取的数据，页面挂载时 1 秒内不重复请求
const staleTime = 1000

export const meQuery = () => queryOptions({ queryKey: ['me'], queryFn: api.me, staleTime: 30_000 })
export const homeQuery = () =>
  queryOptions({
    queryKey: ['home'],
    queryFn: async () => {
      const home = await api.home()
      await firstScreen()
      return home
    },
    staleTime,
  })
export const workQuery = (id: number) =>
  queryOptions({ queryKey: ['work', id], queryFn: () => api.work(id), staleTime })
export const episodeQuery = (id: number) =>
  queryOptions({ queryKey: ['episode', id], queryFn: () => api.episode(id), staleTime })
export const seriesListQuery = () => queryOptions({ queryKey: ['series'], queryFn: api.series, staleTime })
export const seriesQuery = (id: number) =>
  queryOptions({ queryKey: ['series', id], queryFn: () => api.seriesDetail(id), staleTime })
// 本地先给旧的、后台在更新时，过一会儿再取一次
const untilFresh = (q: { state: { data?: { refreshing: boolean } } }) => (q.state.data?.refreshing ? 1500 : false)
export const creditsQuery = (workId: number) =>
  queryOptions({ queryKey: ['credits', workId], queryFn: () => api.credits(workId), staleTime, refetchInterval: untilFresh })
export const personQuery = (id: number) =>
  queryOptions({ queryKey: ['person', id], queryFn: () => api.person(id), staleTime, refetchInterval: untilFresh })
export const fileQuery = (id: number) =>
  queryOptions({ queryKey: ['file', id], queryFn: () => api.fileInfo(id), staleTime })

export const probeQuery = (id: number) =>
  queryOptions({ queryKey: ['probe', id], queryFn: () => api.probe(id), staleTime, retry: false })

/** 特效字幕的原文和字体清单。内封的要读一遍全片，取到就一直用；原文可能有几十 MB，不用了早点放掉。 */
export const assQuery = (id: number, track: string) =>
  queryOptions({
    queryKey: ['ass', id, track],
    queryFn: () => api.ass(id, track),
    staleTime: Infinity,
    gcTime: 60_000,
    retry: false,
  })

/** 取好目标页面首屏要用的数据和脚本，切过去就有内容。失败交给页面自己处理。 */
export async function preloadPage(qc: QueryClient, pathname: string): Promise<void> {
  const [, page, rawId] = pathname.split('/')
  const id = Number(rawId)
  try {
    if (page === '') {
      await qc.ensureQueryData(homeQuery())
      await loadPack()
    }
    else if (!(id > 0)) return
    else if (page === 'works') await qc.ensureQueryData(workQuery(id))
    else if (page === 'episodes') await qc.ensureQueryData(episodeQuery(id))
    else if (page === 'series') await qc.ensureQueryData(seriesQuery(id))
    else if (page === 'people') await qc.ensureQueryData(personQuery(id))
    else if (page === 'play') {
      void qc.prefetchQuery(probeQuery(id)) // 大文件在慢盘上要探一会儿，不等它
      await Promise.all([play.preload(), qc.ensureQueryData(fileQuery(id))])
    }
  } catch {
    /* 页面会用同一个查询重试并显示错误 */
  }
}

/** 在 bgm 上按名字搜，库里没有的也能搜到 */
export const subjectSearchQuery = (q: string) =>
  queryOptions({
    queryKey: ['subject', 'search', q],
    queryFn: () => api.searchSubjects(q),
    staleTime: 5 * 60_000,
    retry: false,
  })
