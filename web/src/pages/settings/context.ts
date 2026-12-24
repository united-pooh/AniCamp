import { useQuery } from '@tanstack/react-query'
import { useOutletContext } from 'react-router-dom'
import { api } from '../../api/client'
import type { Settings } from '../../api/types'

export type SettingsCtx = {
  form: Settings
  /** 服务端上次保存的版本（表单里没提交的改动不在这里） */
  saved: Settings
  set: (patch: Partial<Settings>) => void
  setDl: (patch: Partial<Settings['downloaders']>) => void
}

export const useSettingsForm = () => useOutletContext<SettingsCtx>()

export function useDiagnostics() {
  return useQuery({
    queryKey: ['diagnostics'],
    queryFn: api.diagnostics,
    refetchInterval: (q) => (q.state.data?.catalog.running ? 3000 : 30000),
  })
}
