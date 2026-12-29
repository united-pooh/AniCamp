import { useEffect } from 'react'
import { useMutation } from '@tanstack/react-query'
import { api } from '../../api/client'
import type { AssistantConfig, AssistantForm, ModelKind } from '../../api/types'
import { Select } from '../../components/Select'
import { useSettingsForm } from './context'

const KINDS: { value: ModelKind; label: string }[] = [
  { value: 'openai', label: 'OpenAI 兼容' },
  { value: 'anthropic', label: 'Anthropic' },
]
const EXAMPLE: Record<ModelKind, { url: string; model: string }> = {
  openai: { url: 'https://api.openai.com/v1', model: 'gpt-5' },
  anthropic: { url: 'https://api.anthropic.com', model: 'claude-opus-5-6' },
}

function origin(url: string) {
  try {
    return new URL(url.trim()).origin
  } catch {
    return ''
  }
}

function ModelCard({ form, saved, set }: { form: AssistantForm; saved: AssistantConfig; set: (patch: Partial<AssistantForm>) => void }) {
  const test = useMutation({ mutationFn: () => api.testAssistant(form) })
  const { reset } = test
  // 改过以后，上一次的测试结果就不算数了
  useEffect(() => reset(), [form.kind, form.baseUrl, form.model, form.apiKey, reset])
  // 换了网站，服务器不会把存着的 Key 发过去，要重新填
  const keyKept = saved.hasKey && origin(form.baseUrl) === origin(saved.baseUrl)
  const filled = !!form.baseUrl.trim() && !!form.model.trim()
  const failed = test.error?.message ?? test.data?.error

  return (
    <section className="card">
      <h2 className="card__title">助手用的模型</h2>
      <div className="formgrid formgrid--pair">
        <div className="field">
          <label className="field__label" htmlFor="model-kind">
            接口类型
          </label>
          <Select id="model-kind" value={form.kind} options={KINDS} onChange={(kind) => set({ kind })} />
        </div>
        <div className="field">
          <label className="field__label" htmlFor="model-url">
            地址
          </label>
          <input
            id="model-url"
            className="input"
            value={form.baseUrl}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => set({ baseUrl: e.target.value })}
            placeholder={EXAMPLE[form.kind].url}
          />
        </div>
        <div className="field">
          <label className="field__label" htmlFor="model-name">
            模型名
          </label>
          <input
            id="model-name"
            className="input"
            value={form.model}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => set({ model: e.target.value })}
            placeholder={EXAMPLE[form.kind].model}
          />
        </div>
        <div className="field">
          <label className="field__label" htmlFor="model-key">
            API Key
          </label>
          <input
            id="model-key"
            className="input"
            type="password"
            value={form.apiKey}
            autoComplete="new-password"
            onChange={(e) => set({ apiKey: e.target.value })}
            placeholder={keyKept ? '已设置' : ''}
          />
        </div>
      </div>
      <div className="settings__row settings__gap">
        <button type="button" className="btn btn--ghost btn--sm" onClick={() => test.mutate()} disabled={!filled || test.isPending}>
          {test.isPending ? '测试中…' : '测试'}
        </button>
        <span className="note modelcard__result" role="status">
          {failed ? `测试失败：${failed}` : test.data?.ok ? '连接正常' : ''}
        </span>
      </div>
    </section>
  )
}

export function AssistantPage() {
  const { assistant, setAssistant } = useSettingsForm()
  return assistant && <ModelCard form={assistant.form} saved={assistant.saved} set={setAssistant} />
}
