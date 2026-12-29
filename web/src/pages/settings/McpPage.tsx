import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../../api/client'
import { Select } from '../../components/Select'
import { useToast } from '../../components/Toast'
import { copyText } from '../../lib/copy'
import { relativeTime } from '../../lib/format'

type Access = 'read' | 'write'

const ACCESS: { value: Access; label: string }[] = [
  { value: 'read', label: '只读' },
  { value: 'write', label: '可修改' },
]

function CopyRow({ label, text }: { label: string; text: string }) {
  const toast = useToast()
  return (
    <div className="copyrow">
      <code className="mono copyrow__text">{text}</code>
      <button
        type="button"
        className="btn btn--ghost btn--sm"
        aria-label={`复制${label}`}
        onClick={() =>
          copyText(text).then(
            () => toast.push('已复制', 'success'),
            (e: Error) => toast.push(e.message, 'error'),
          )
        }
      >
        复制
      </button>
    </div>
  )
}

export function McpPage() {
  const toast = useToast()
  const qc = useQueryClient()
  const { data: tokens, error } = useQuery({ queryKey: ['mcpTokens'], queryFn: api.mcpTokens })
  const [name, setName] = useState('')
  const [access, setAccess] = useState<Access>('write')
  const [stopping, setStopping] = useState(0)
  const refresh = () => qc.invalidateQueries({ queryKey: ['mcpTokens'] })

  const create = useMutation({
    mutationFn: () => api.newMcpToken(name.trim(), access === 'write'),
    onSuccess: () => {
      setName('')
      void refresh()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const stop = useMutation({
    mutationFn: api.deleteMcpToken,
    onSuccess: (_, id) => {
      if (create.data?.info.id === id) create.reset()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
    onSettled: () => {
      setStopping(0)
      void refresh()
    },
  })

  return (
    <>
      <section className="card">
        <h2 className="card__title">服务器地址</h2>
        <CopyRow label="服务器地址" text={`${window.location.origin}/mcp`} />
      </section>

      <section className="card">
        <h2 className="card__title">访问令牌</h2>
        {error && <p className="note">{error.message}</p>}
        {tokens && tokens.tokens.length > 0 && (
          <ul className="tokens">
            {tokens.tokens.map((t) => (
              <li key={t.id} className="tokens__row">
                <span className="tokens__name">{t.name}</span>
                <span className="chip">{t.canWrite ? '可修改' : '只读'}</span>
                <span className="note mono">…{t.tail}</span>
                <span className="note">{t.lastUsedAt ? `${relativeTime(t.lastUsedAt)}用过` : '没用过'}</span>
                <span className="tokens__acts">
                  {stopping === t.id ? (
                    <>
                      <span className="note">停用后不能恢复</span>
                      <button type="button" className="btn btn--subtle btn--sm" onClick={() => setStopping(0)}>
                        取消
                      </button>
                      <button
                        type="button"
                        className="btn btn--danger btn--sm"
                        onClick={() => stop.mutate(t.id)}
                        disabled={stop.isPending}
                      >
                        确认停用
                      </button>
                    </>
                  ) : (
                    <button
                      type="button"
                      className="btn btn--subtle btn--sm"
                      aria-label={`停用 ${t.name}`}
                      onClick={() => setStopping(t.id)}
                    >
                      停用
                    </button>
                  )}
                </span>
              </li>
            ))}
          </ul>
        )}
        <form
          className="tokens__form"
          onSubmit={(e) => {
            e.preventDefault()
            create.mutate()
          }}
        >
          <div className="field">
            <label className="field__label" htmlFor="token-name">
              名字
            </label>
            <input
              id="token-name"
              className="input"
              value={name}
              maxLength={40}
              autoComplete="off"
              onChange={(e) => setName(e.target.value)}
              placeholder="paw"
            />
          </div>
          <div className="field">
            <label className="field__label" htmlFor="token-access">
              权限
            </label>
            <Select id="token-access" value={access} options={ACCESS} onChange={setAccess} />
          </div>
          <button type="submit" className="btn btn--ghost" disabled={!name.trim() || create.isPending}>
            新建令牌
          </button>
        </form>
        {create.data && (
          <div className="tokens__new" role="status">
            <CopyRow label="访问令牌" text={create.data.token} />
            <span className="field__hint">只显示这一次，请现在复制</span>
          </div>
        )}
      </section>
    </>
  )
}
