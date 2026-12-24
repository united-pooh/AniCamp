import { api } from '../../api/client'
import { useToast } from '../../components/Toast'
import { relativeTime } from '../../lib/format'
import { useStickyMutation } from '../../lib/stickyMutation'
import { useSettingsForm } from './context'

/** 测试某个下载器：结果留在按钮旁边，切走再回来还在。 */
function TestDownloader({ name, label, subtle }: { name: string; label: string; subtle?: boolean }) {
  const toast = useToast()
  const t = useStickyMutation(
    `testDownloader:${name}`,
    () => api.testDownloader(name),
    {
      onSuccess: (r) => toast.push(r.ok ? `${name} 连接正常` : `${name} 连接失败：${r.error}`, r.ok ? 'success' : 'error'),
      onError: (e) => toast.push(e.message, 'error'),
    },
  )
  const result = t.data ? (t.data.ok ? '连接正常' : `连接失败：${t.data.error}`) : t.error ? `测试出错：${t.error.message}` : ''
  const ok = t.data?.ok === true
  return (
    <>
      <button
        type="button"
        className={`btn ${subtle ? 'btn--subtle' : 'btn--ghost'} btn--sm`}
        onClick={() => t.mutate()}
        disabled={t.isPending}
      >
        {t.isPending ? '测试中…' : label}
      </button>
      {result && (
        <span className="note">
          <span className={`probe__dot ${ok ? 'probe__dot--ok' : ''}`} aria-hidden /> {result} · {relativeTime(t.at)}
        </span>
      )}
    </>
  )
}

export function StoragePage() {
  const { form, set, setDl } = useSettingsForm()

  return (
    <>
      <section className="card">
        <h2 className="card__title">归档</h2>
        <p className="card__desc">
          归档路径在创建下载任务时就确定：&lt;归档根&gt;/&lt;系列&gt;/&lt;作品&gt;。文件不会被改名或搬移。
        </p>
        <div className="field">
          <label className="field__label" htmlFor="archive-root">
            归档根目录
          </label>
          <input
            id="archive-root"
            className="input"
            value={form.archiveRoot}
            onChange={(e) => set({ archiveRoot: e.target.value })}
            placeholder="/data/archive"
          />
          <span className="field__hint">服务端进程需要对这个目录有写权限。</span>
        </div>
      </section>

      <section className="card">
        <h2 className="card__title">下载器</h2>
        <p className="card__desc">
          首期支持 qBittorrent WebUI 与 aria2 JSON-RPC；演示下载器（fake）始终可用，会把一段演示视频真实落盘，便于没有下载器时走通流程。
          连下载器永远直连，种子链接交给下载器自己下载（下载器的代理在它自己的设置里配）。
        </p>

        <div className="field" style={{ marginBottom: 16 }}>
          <label className="field__label" htmlFor="dl-active">
            下发到
          </label>
          <select
            id="dl-active"
            className="select"
            value={form.downloaders.active}
            onChange={(e) => setDl({ active: e.target.value })}
          >
            {form.available.map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </select>
        </div>

        <div className="formgrid">
          <div className="field">
            <label className="field__label" htmlFor="qb-url">
              qBittorrent WebUI 地址
            </label>
            <input
              id="qb-url"
              className="input"
              value={form.downloaders.qbittorrent.url}
              onChange={(e) => setDl({ qbittorrent: { ...form.downloaders.qbittorrent, url: e.target.value } })}
              placeholder="http://127.0.0.1:8080"
            />
          </div>
          <div className="field">
            <label className="field__label" htmlFor="qb-user">
              用户名
            </label>
            <input
              id="qb-user"
              className="input"
              value={form.downloaders.qbittorrent.username}
              onChange={(e) =>
                setDl({ qbittorrent: { ...form.downloaders.qbittorrent, username: e.target.value } })
              }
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
              value={form.downloaders.qbittorrent.password}
              onChange={(e) =>
                setDl({ qbittorrent: { ...form.downloaders.qbittorrent, password: e.target.value } })
              }
            />
          </div>
        </div>

        <div className="settings__row" style={{ marginTop: 12 }}>
          <TestDownloader name="qbittorrent" label="测试 qBittorrent" />
        </div>

        <div className="formgrid" style={{ marginTop: 18 }}>
          <div className="field">
            <label className="field__label" htmlFor="aria-url">
              aria2 JSON-RPC 地址
            </label>
            <input
              id="aria-url"
              className="input"
              value={form.downloaders.aria2.url}
              onChange={(e) => setDl({ aria2: { ...form.downloaders.aria2, url: e.target.value } })}
              placeholder="http://127.0.0.1:6800/jsonrpc"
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
              value={form.downloaders.aria2.secret}
              onChange={(e) => setDl({ aria2: { ...form.downloaders.aria2, secret: e.target.value } })}
            />
          </div>
        </div>
        <div className="settings__row" style={{ marginTop: 12 }}>
          <TestDownloader name="aria2" label="测试 aria2" />
          <TestDownloader name="fake" label="测试演示下载器" subtle />
        </div>
      </section>
    </>
  )
}
