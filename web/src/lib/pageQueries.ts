import { queryOptions } from '@tanstack/react-query'
import type { QueryClient } from '@tanstack/react-query'
import { api } from '../api/client'

// 切换前预取的数据，页面挂载时 1 秒内不重复请求
const staleTime = 1000

export const homeQuery = () => queryOptions({ queryKey: ['home'], queryFn: api.home, staleTime })
export const workQuery = (id: number) =>
  queryOptions({ queryKey: ['work', id], queryFn: () => api.work(id), staleTime })
export const episodeQuery = (id: number) =>
  queryOptions({ queryKey: ['episode', id], queryFn: () => api.episode(id), staleTime })
export const seriesListQuery = () => queryOptions({ queryKey: ['series'], queryFn: api.series, staleTime })
export const seriesQuery = (id: number) =>
  queryOptions({ queryKey: ['series', id], queryFn: () => api.seriesDetail(id), staleTime })
export const fileQuery = (id: number) =>
  queryOptions({ queryKey: ['file', id], queryFn: () => api.fileInfo(id), staleTime })

/** 取好目标页面首屏要用的数据，切过去就有内容。失败交给页面自己处理。 */
export async function preloadPage(qc: QueryClient, pathname: string): Promise<void> {
  const [, page, rawId] = pathname.split('/')
  const id = Number(rawId)
  try {
    if (page === '') await qc.ensureQueryData(homeQuery())
    else if (page === 'series' && !rawId) await qc.ensureQueryData(seriesListQuery())
    else if (!(id > 0)) return
    else if (page === 'works') await qc.ensureQueryData(workQuery(id))
    else if (page === 'episodes') await qc.ensureQueryData(episodeQuery(id))
    else if (page === 'series') await qc.ensureQueryData(seriesQuery(id))
    else if (page === 'play') await qc.ensureQueryData(fileQuery(id))
  } catch {
    /* 页面会用同一个查询重试并显示错误 */
  }
}
