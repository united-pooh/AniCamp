import { useMutation, useMutationState, useQueryClient } from '@tanstack/react-query'
import type { UseMutationOptions } from '@tanstack/react-query'

/**
 * 切走页面再回来也不丢的 mutation：运行状态和上次结果都留在 react-query 的缓存里，
 * 不跟着组件走。测试连接、拉取数据、校验这类「点一下跑一会儿，结果要留着看」的按钮用它。
 * 组件卸载时请求照常跑完，回来时按钮仍显示「进行中」或上次的结果。
 */
export function useStickyMutation<TData, TVars = void>(
  key: string,
  mutationFn: (vars: TVars) => Promise<TData>,
  options?: Pick<UseMutationOptions<TData, Error, TVars>, 'onSuccess' | 'onError'>,
) {
  const qc = useQueryClient()
  const mutationKey = ['sticky', key]
  const m = useMutation<TData, Error, TVars>({
    mutationKey,
    mutationFn,
    gcTime: Infinity,
    ...options,
    onSettled: () => {
      // 只留最新一次，缓存不会越点越多
      const cache = qc.getMutationCache()
      cache.findAll({ mutationKey }).slice(0, -1).forEach((old) => cache.remove(old))
    },
  })
  const states = useMutationState({
    filters: { mutationKey },
    select: (x) => x.state,
  })
  const last = states[states.length - 1]
  return {
    mutate: m.mutate,
    isPending: last?.status === 'pending',
    data: last?.status === 'success' ? (last.data as TData) : undefined,
    error: last?.status === 'error' ? (last.error as Error) : undefined,
    /** 上次点击的时间（ISO），没跑过为空 */
    at: last ? new Date(last.submittedAt).toISOString() : '',
  }
}
