import { api } from '../../api/client'
import { useToast } from '../../components/Toast'
import { relativeTime } from '../../lib/format'
import { useStickyMutation } from '../../lib/stickyMutation'
import { useSettingsForm } from './context'

export function NetworkPage() {
  const toast = useToast()
  const { form, set } = useSettingsForm()
  const testProxy = useStickyMutation('testProxy', () => api.testProxy(form.proxy), {
    onError: (e) => toast.push(e.message, 'error'),
  })
  const probe = testProxy.data?.results ?? null

  return (
    <>
      <section className="card">
        <h2 className="card__title">网络与代理</h2>
        <div className="formgrid">
          <div className="field">
            <label className="field__label" htmlFor="proxy-url">
              代理地址
            </label>
            <input
              id="proxy-url"
              className="input"
              value={form.proxy.url}
              onChange={(e) => set({ proxy: { ...form.proxy, url: e.target.value } })}
              placeholder="http://127.0.0.1:7890"
            />
            <span className="field__hint">支持 HTTP 和 SOCKS5，下载器不走代理</span>
          </div>
          <div className="field">
            <label className="field__label" htmlFor="proxy-user">
              用户名（可选）
            </label>
            <input
              id="proxy-user"
              className="input"
              value={form.proxy.username}
              onChange={(e) => set({ proxy: { ...form.proxy, username: e.target.value } })}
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
              value={form.proxy.password}
              onChange={(e) => set({ proxy: { ...form.proxy, password: e.target.value } })}
            />
          </div>
        </div>
        <div className="settings__row" style={{ marginTop: 12 }}>
          <button type="button" className="btn btn--ghost btn--sm" onClick={() => testProxy.mutate()} disabled={testProxy.isPending}>
            {testProxy.isPending ? '测试中…' : '测试代理'}
          </button>
          <span className="note">
            {testProxy.error ? `测试失败：${testProxy.error.message} · ${relativeTime(testProxy.at)}` : ''}
            {testProxy.data ? `上次测试 ${relativeTime(testProxy.at)}` : ''}
          </span>
        </div>
        {probe && (
          <table className="probe" aria-label="数据源连通性">
            <tbody>
              {probe.map((r) => (
                <tr key={r.name}>
                  <td>
                    <span className={`probe__dot ${r.ok ? 'probe__dot--ok' : ''}`} aria-hidden />
                    {r.name}
                  </td>
                  <td className="mono">{r.ok ? `${r.ms} ms` : '不可达'}</td>
                  <td className="dim">
                    <span className="clamp-2" title={r.error || undefined}>
                      {r.ok ? `HTTP ${r.status}` : r.error}
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
    </>
  )
}
