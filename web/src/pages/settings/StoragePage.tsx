import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../../api/client'
import { Select } from '../../components/Select'
import { useToast } from '../../components/Toast'
import { relativeTime } from '../../lib/format'
import { useStickyMutation } from '../../lib/stickyMutation'
import { useSettingsForm } from './context'

/** 测试某个下载器：结果留在按钮旁边，切走再回来还在。 */
function TestDownloader({ name, label, subtle }: { name: string; label: string; subtle?: boolean }) {
  const toast = useToast()
  const { form } = useSettingsForm()
  const t = useStickyMutation(
    `testDownloader:${name}`,
    () => api.testDownloader(name, form.downloaders),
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

/** 归档目录被判成没挂上：盘其实在、只是里面被清空过时，由用户确认接着用。 */
function ArchiveOffline({ reason }: { reason: string }) {
  const toast = useToast()
  const qc = useQueryClient()
  const confirm = useMutation({
    mutationFn: api.confirmArchive,
    onSuccess: () => qc.invalidateQueries(),
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  return (
    <div className="settings__row" style={{ marginTop: 12 }}>
      <span className="note">
        <span className="probe__dot" aria-hidden /> {reason}
      </span>
      <button type="button" className="btn btn--ghost btn--sm" onClick={() => confirm.mutate()} disabled={confirm.isPending}>
        盘已经挂好，就用这个目录
      </button>
    </div>
  )
}

export function StoragePage() {
  const { form, saved, set, setDl } = useSettingsForm()

  return (
    <>
      <section className="card">
        <h2 className="card__title">归档</h2>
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
        </div>
        {saved.archiveError && <ArchiveOffline reason={saved.archiveError} />}
        <div className="field" style={{ marginTop: 14 }}>
          <label className="field__label" htmlFor="media-dirs">
            其他视频目录
          </label>
          <textarea
            id="media-dirs"
            className="input textarea"
            rows={2}
            value={form.mediaDirs.join('\n')}
            onChange={(e) => set({ mediaDirs: e.target.value.split('\n') })}
            placeholder="/data/old-anime"
            spellCheck={false}
          />
          <span className="field__hint">每行一个，只读取，不改动里面的文件；用 Docker 要先把目录挂进容器</span>
        </div>
      </section>

      <section className="card">
        <h2 className="card__title">下载器</h2>

        <div className="field" style={{ marginBottom: 16 }}>
          <label className="field__label" htmlFor="dl-active">
            用哪个下载器
          </label>
          <Select
            id="dl-active"
            value={form.downloaders.active}
            onChange={(active) => setDl({ active })}
            options={form.available.map((n) => ({ value: n, label: n === 'fake' ? '演示（不会真的下载）' : n }))}
          />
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
