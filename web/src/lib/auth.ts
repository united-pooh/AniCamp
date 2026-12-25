import { useQuery, useQueryClient } from '@tanstack/react-query'
import type { User } from '../api/types'
import { meQuery } from './pageQueries'

export function useAuth() {
  const qc = useQueryClient()
  const { data, isLoading } = useQuery(meQuery())

  const setUser = (user: User | null) => {
    qc.setQueryData(['me'], { setupRequired: false, user })
  }

  const refresh = () => qc.invalidateQueries({ queryKey: ['me'] })

  return {
    isLoading,
    setupRequired: data?.setupRequired ?? false,
    user: data?.user ?? null,
    setUser,
    refresh,
  }
}
