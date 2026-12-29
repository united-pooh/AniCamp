import { useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { motion } from 'framer-motion'
import { api } from '../api/client'
import type { Downloaders, ProbeResult, Proxy, Settings, SetupStep } from '../api/types'
import { Pills } from '../components/Pills'
import { Logo } from '../components/Logo'
import { useAuth } from '../lib/auth'
import { PAGE_RISE } from '../lib/motion'

const STEPS = [
  { key: '', title: '创建管理员账号' },
  { key: 'proxy', title: '网络代理' },
  { key: 'downloader', title: '下载器' },
] as const

export function SetupPage() {
  const { setupStep } = useAuth()
  const { data: settings, error } = useQuery({ queryKey: ['settings'], queryFn: api.settings, enabled: setupStep !== '' })
  const index = STEPS.findIndex((s) => s.key === setupStep)

  return (
    <div className="auth">
      <motion.div
        key={setupStep}
        className="auth__card"
        initial={index > 0 ? { opacity: 0, y: 8 } : false}
        animate={{ opacity: 1, y: 0 }}
        transition={PAGE_RISE}
      >
        <div className="auth__brand">
          <Logo size={34} />
          <h1 className="auth__title">{STEPS[index].title}</h1>
          <span className="auth__step mono" aria-label={`第 ${index + 1} 步，共 ${STEPS.length} 步`}>
            {index + 1} / {STEPS.length}
          </span>
        </div>
        {setupStep === '' && <AccountStep />}
        {setupStep === 'proxy' && settings && <ProxyStep settings={settings} />}
        {setupStep === 'downloader' && settings && <DownloaderStep settings={settings} />}
        {setupStep !== '' && error && <p className="auth__error">{error.message}</p>}
      </motion.div>
    </div>
  )
}

function AccountStep() {
  const { setUser } = useAuth()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [again, setAgain] = useState('')
  const [archiveRoot, setArchiveRoot] = useState('/data/archive')
  const create = useMutation({
    mutationFn: () => api.setup({ username, password, archiveRoot }),
    onSuccess: ({ user, setupStep }) => setUser(user, setupStep),
  })
  // 还在输的时候不提示，离开输入框或提交时才比
  const [checked, setChecked] = useState(false)
  const mismatch = checked && again !== '' && again !== password

  const submit = (e: React.FormEvent) => {
    e.preventDefault()
    setChecked(true)
    if (again === password) create.mutate()
  }

  return (
    <form className="auth__form" onSubmit={submit}>
      <div className="field">
        <label className="field__label" htmlFor="username">
          用户名
        </label>
        <input
          id="username"
          className="input"
          autoComplete="username"
          autoFocus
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
        <label className="field__label" htmlFor="password-again">
          再输一次密码
        </label>
        <input
          id="password-again"
          className="input"
          type="password"
          autoComplete="new-password"
          value={again}
          onChange={(e) => setAgain(e.target.value)}
          onBlur={() => setChecked(true)}
          aria-invalid={mismatch}
          required
        />
        {mismatch && (
          <span className="auth__error" role="alert">
            两次输入的密码不一样
          </span>
        )}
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
      </div>
      {create.error && (
        <p className="auth__error" role="alert">
          {create.error.message}
        </p>
      )}
      <div className="auth__foot">
        <button type="submit" className="btn btn--primary" disabled={create.isPending}>
          {create.isPending ? '创建中…' : '下一步'}
        </button>
      </div>
    </form>
  )
}

type Outcome = { ok: boolean; error?: string }

/** 测当前填的内容。内容一改，之前的结果就不算数，也不用等还没返回的那次。 */
function useCheck<V, R extends Outcome>(value: V, run: (value: V) => Promise<R>) {
  const key = JSON.stringify(value)
  const [last, setLast] = useState<{ key: string; result?: R; error?: string } | null>(null)
  const start = async () => {
    setLast({ key })
    const settle = (done: { result?: R; error?: string }) => setLast((cur) => (cur?.key === key ? { key, ...done } : cur))
    try {
      settle({ result: await run(value) })
    } catch (e) {
      settle({ error: e instanceof Error ? e.message : '测试失败' })
    }
  }
  const current = last?.key === key ? last : null
  const done = Boolean(current?.result || current?.error)
  return {
    start,
    result: current?.result,
    pending: current !== null && !done,
    passed: current?.result?.ok === true,
    failed: done && !current?.result?.ok,
    error: current?.error ?? current?.result?.error,
  }
}

/** 保存这一步填的内容（跳过时不保存），再进入下一步。 */
function useAdvance(step: SetupStep, patch: Partial<Settings>, settings: Settings) {
  const qc = useQueryClient()
  const { user, setUser } = useAuth()
  return useMutation({
    mutationFn: async (skipped: boolean) => {
      // 保存接口是整份覆盖，其余字段照原样带上
      if (!skipped) qc.setQueryData(['settings'], await api.putSettings({ ...settings, ...patch }))
      return api.setupNext(step, skipped)
    },
    onSuccess: ({ setupStep }) => {
      if (!setupStep) void qc.invalidateQueries({ queryKey: ['home'] })
      setUser(user, setupStep)
    },
  })
}

type StepFormProps = {
  check: Omit<ReturnType<typeof useCheck<unknown, Outcome>>, 'result'>
  advance: ReturnType<typeof useAdvance>
  filled: boolean
  /** 测试通过后主按钮的文字 */
  next: string
  children: React.ReactNode
}

/** 第 2、3 步共用：没测先测，通过了再保存；没通过也可以坚持用填的内容。 */
function StepForm({ check, advance, filled, next, children }: StepFormProps) {
  const force = check.failed && filled
  const error = advance.error?.message ?? (force ? check.error : undefined)
  const submit = (e: React.FormEvent) => {
    e.preventDefault()
    if (check.passed) advance.mutate(false)
    else if (!check.pending) void check.start()
  }
  return (
    <form className="auth__form" onSubmit={submit}>
      {children}
      <div role="status">{error && <p className="auth__error">{error}</p>}</div>
      <div className="auth__foot">
        <button
          type="button"
          className="btn btn--subtle"
          disabled={advance.isPending}
          onClick={() => advance.mutate(!force)}
        >
          {force ? '仍要继续' : '跳过'}
        </button>
        <button type="submit" className="btn btn--primary" disabled={check.pending || advance.isPending}>
          {advance.isPending ? '保存中…' : check.pending ? '测试中…' : check.passed ? next : '测试'}
        </button>
      </div>
    </form>
  )
}

function ProxyStep({ settings }: { settings: Settings }) {
  const [proxy, setProxy] = useState<Proxy>(settings.proxy)
  const [rows, setRows] = useState<ProbeResult[]>([])
  const check = useCheck(proxy, async (p) => {
    const { results } = await api.testProxy(p, true)
    const required = results.filter((r) => r.required)
    setRows(required)
    const bad = required.find((r) => !r.ok)
    return { ok: !bad, error: bad && `${bad.name}：${bad.error}` }
  })
  const advance = useAdvance('proxy', { proxy }, settings)

  // 一打开先测一次：不填代理也能连上的话，直接下一步就行
  const started = useRef(false)
  useEffect(() => {
    if (started.current) return
    started.current = true
    void check.start()
  })

  const stale = !check.result && !check.pending
  return (
    <StepForm check={check} advance={advance} filled={proxy.url.trim() !== ''} next="下一步">
      <ul className={`auth__probe ${stale ? 'auth__probe--stale' : ''}`} role="status" aria-label="连接测试">
        {(rows.length > 0 ? rows.map((r) => r.name) : ['bgm.tv', '蜜柑计划']).map((name, i) => {
          const r = check.pending ? undefined : rows[i]
          return (
            <li key={name}>
              <span className={`probe__dot ${r ? (r.ok ? 'probe__dot--ok' : '') : 'probe__dot--wait'}`} aria-hidden />
              {name}
              <span className={r?.ok ? 'mono' : undefined}>{r ? (r.ok ? `${r.ms} ms` : '连不上') : check.pending ? '测试中…' : '—'}</span>
            </li>
          )
        })}
      </ul>
      <div className="field">
        <label className="field__label" htmlFor="proxy-url">
          代理地址
        </label>
        <input
          id="proxy-url"
          className="input"
          inputMode="url"
          autoComplete="off"
          autoFocus
          value={proxy.url}
          onChange={(e) => setProxy({ ...proxy, url: e.target.value })}
          placeholder="http://127.0.0.1:7890"
        />
      </div>
      <div className="auth__pair">
        <div className="field">
          <label className="field__label" htmlFor="proxy-user">
            用户名（可选）
          </label>
          <input
            id="proxy-user"
            className="input"
            autoComplete="off"
            value={proxy.username}
            onChange={(e) => setProxy({ ...proxy, username: e.target.value })}
          />
        </div>
        <div className="field">
          <label className="field__label" htmlFor="proxy-pass">
            密码（可选）
          </label>
          <input
            id="proxy-pass"
            className="input"
            type="password"
            autoComplete="off"
            value={proxy.password}
            onChange={(e) => setProxy({ ...proxy, password: e.target.value })}
          />
        </div>
      </div>
    </StepForm>
  )
}

type DownloaderName = 'qbittorrent' | 'aria2'

function DownloaderStep({ settings }: { settings: Settings }) {
  const [form, setForm] = useState<Downloaders>({
    ...settings.downloaders,
    active: settings.downloaders.active === 'aria2' ? 'aria2' : 'qbittorrent',
  })
  const active = form.active as DownloaderName
  const { qbittorrent: qb, aria2 } = form
  const setQb = (patch: Partial<Downloaders['qbittorrent']>) => setForm({ ...form, qbittorrent: { ...qb, ...patch } })
  const setAria2 = (patch: Partial<Downloaders['aria2']>) => setForm({ ...form, aria2: { ...aria2, ...patch } })
  const check = useCheck(form, (f) => api.testDownloader(f.active, f))
  const advance = useAdvance('downloader', { downloaders: form }, settings)

  return (
    <StepForm check={check} advance={advance} filled={form[active].url.trim() !== ''} next="开始使用">
      <Pills<DownloaderName>
        label="下载器"
        items={[
          { key: 'qbittorrent', label: 'qBittorrent' },
          { key: 'aria2', label: 'aria2' },
        ]}
        value={active}
        onChange={(name) => setForm({ ...form, active: name })}
      />
      {active === 'qbittorrent' ? (
        <>
          <div className="field">
            <label className="field__label" htmlFor="qb-url">
              WebUI 地址
            </label>
            <input
              id="qb-url"
              className="input"
              inputMode="url"
              autoComplete="off"
              autoFocus
              value={qb.url}
              onChange={(e) => setQb({ url: e.target.value })}
              placeholder="http://127.0.0.1:8080"
              required
            />
          </div>
          <div className="auth__pair">
            <div className="field">
              <label className="field__label" htmlFor="qb-user">
                用户名
              </label>
              <input
                id="qb-user"
                className="input"
                autoComplete="off"
                value={qb.username}
                onChange={(e) => setQb({ username: e.target.value })}
              />
            </div>
            <div className="field">
              <label className="field__label" htmlFor="qb-pass">
                密码
              </label>
              <input
                id="qb-pass"
                className="input"
                type="password"
                autoComplete="off"
                value={qb.password}
                onChange={(e) => setQb({ password: e.target.value })}
              />
            </div>
          </div>
        </>
      ) : (
        <>
          <div className="field">
            <label className="field__label" htmlFor="aria-url">
              JSON-RPC 地址
            </label>
            <input
              id="aria-url"
              className="input"
              inputMode="url"
              autoComplete="off"
              autoFocus
              value={aria2.url}
              onChange={(e) => setAria2({ url: e.target.value })}
              placeholder="http://127.0.0.1:6800/jsonrpc"
              required
            />
          </div>
          <div className="field">
            <label className="field__label" htmlFor="aria-secret">
              RPC 密钥（可选）
            </label>
            <input
              id="aria-secret"
              className="input"
              type="password"
              autoComplete="off"
              value={aria2.secret}
              onChange={(e) => setAria2({ secret: e.target.value })}
            />
          </div>
        </>
      )}
      <div className="note">
        <p>下载器里的归档目录也要是 {settings.archiveRoot}</p>
        <p>跳过后只有演示下载，不会真的下载</p>
      </div>
    </StepForm>
  )
}
