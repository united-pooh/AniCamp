import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api } from '../api/client'
import { useToast } from '../components/Toast'
import { useAuth } from '../lib/auth'

export function SetupPage() {
  const navigate = useNavigate()
  const toast = useToast()
  const { setUser } = useAuth()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [archiveRoot, setArchiveRoot] = useState('/data/archive')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    setBusy(true)
    try {
      const { user, demoSeeded } = await api.setup({ username, password, archiveRoot })
      setUser(user)
      if (demoSeeded) toast.push('正在预置演示下载，稍后首页会出现已下载的剧集', 'info')
      navigate('/', { replace: true })
    } catch (err) {
      setError(err instanceof Error ? err.message : '设置失败')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="auth">
      <div className="auth__card">
        <div className="auth__brand">
          <span className="brand__mark" aria-hidden />
          <span className="auth__title">欢迎来到 AniCamp</span>
        </div>
        <p className="auth__desc">
          创建管理员账号并指定归档根目录。归档路径在创建下载任务时就确定，之后文件不会被改名或搬移。
        </p>

        <form className="auth__form" onSubmit={submit}>
          <div className="field">
            <label className="field__label" htmlFor="username">
              管理员用户名
            </label>
            <input
              id="username"
              className="input"
              autoComplete="username"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              required
            />
          </div>
          <div className="field">
            <label className="field__label" htmlFor="password">
              密码（至少 6 位）
            </label>
            <input
              id="password"
              className="input"
              type="password"
              autoComplete="new-password"
              minLength={6}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              required
            />
          </div>
          <div className="field">
            <label className="field__label" htmlFor="archive">
              归档根目录
            </label>
            <input
              id="archive"
              className="input"
              value={archiveRoot}
              onChange={(e) => setArchiveRoot(e.target.value)}
              required
            />
            <span className="field__hint">服务端进程需要对它有写权限。</span>
          </div>
          {error && <p className="auth__error">{error}</p>}
          <button type="submit" className="btn btn--primary btn--lg" disabled={busy}>
            {busy ? '创建中…' : '开始使用'}
          </button>
        </form>
      </div>
    </div>
  )
}
