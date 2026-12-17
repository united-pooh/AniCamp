import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { User } from '../api/types'

export function useAuth() {
  const qc = useQueryClient()
  const { data, isLoading } = useQuery({
    queryKey: ['me'],
    queryFn: api.me,
    staleTime: 30_000,
  })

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
