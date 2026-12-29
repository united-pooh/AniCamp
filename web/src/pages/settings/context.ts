import { useQuery } from '@tanstack/react-query'
import { useOutletContext } from 'react-router-dom'
import { api } from '../../api/client'
import type { AssistantConfig, AssistantForm, Settings, TranscodeConfig } from '../../api/types'

export type SettingsCtx = {
  form: Settings
  /** 服务端上次保存的版本（表单里没提交的改动不在这里） */
  saved: Settings
  set: (patch: Partial<Settings>) => void
  setDl: (patch: Partial<Settings['downloaders']>) => void
  /** 「FFmpeg」页的表单；没打开过那一页时是 null */
  transcode: TranscodeConfig | null
  setTranscode: (patch: Partial<TranscodeConfig>) => void
  /** 助手用的模型；不是管理员时是 null */
  assistant: { form: AssistantForm; saved: AssistantConfig } | null
  setAssistant: (patch: Partial<AssistantForm>) => void
}

export const useSettingsForm = () => useOutletContext<SettingsCtx>()

export function useDiagnostics() {
  return useQuery({
    queryKey: ['diagnostics'],
    queryFn: api.diagnostics,
    refetchInterval: (q) => (q.state.data?.catalog.running ? 3000 : 30000),
  })
}
