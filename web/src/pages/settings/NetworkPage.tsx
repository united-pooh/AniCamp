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
        <p className="card__desc">
          配置后，所有数据源（蜜柑、自定义 RSS、bgm、TMDB、AniList、AniSkip、bangumi-data）一律走代理；连下载器永远直连。代理连不上时会直接报错，不会偷偷改成直连。
        </p>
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
              placeholder="留空不用代理；如 http://127.0.0.1:7890、socks5://127.0.0.1:7891"
            />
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
            用当前填写的代理（不用先保存）把每个数据源试一遍。
            {testProxy.error ? ` 上次测试失败：${testProxy.error.message} · ${relativeTime(testProxy.at)}` : ''}
            {testProxy.data ? ` 上次测试 ${relativeTime(testProxy.at)}。` : ''}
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
                  <td className="dim clamp-1">{r.ok ? `HTTP ${r.status}` : r.error}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
    </>
  )
}
