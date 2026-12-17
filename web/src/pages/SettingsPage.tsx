import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { Settings } from '../api/types'
import { useToast } from '../components/Toast'

export function SettingsPage() {
  const qc = useQueryClient()
  const toast = useToast()
  const { data } = useQuery({ queryKey: ['settings'], queryFn: api.settings })
  const [form, setForm] = useState<Settings | null>(null)
  const [confirmReset, setConfirmReset] = useState(false)

  useEffect(() => {
    if (data) setForm(data)
  }, [data])

  const save = useMutation({
    mutationFn: (s: Settings) => api.putSettings(s),
    onSuccess: () => {
      toast.push('设置已保存', 'success')
      qc.invalidateQueries({ queryKey: ['settings'] })
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  const test = useMutation({
    mutationFn: (name: string) => api.testDownloader(name),
    onSuccess: (r, name) =>
      toast.push(r.ok ? `${name} 连接正常` : `${name} 连接失败：${r.error}`, r.ok ? 'success' : 'error'),
  })

  const resetLib = useMutation({
    mutationFn: api.resetLibrary,
    onSuccess: (r) => {
      toast.push(`已清理 ${r.removedTasks} 个任务及其索引`, 'success')
      setConfirmReset(false)
      qc.invalidateQueries()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  if (!form) {
    return (
      <div className="page">
        <div className="skeleton" style={{ height: 200 }} />
      </div>
    )
  }

  const set = (patch: Partial<Settings>) => setForm((f) => (f ? { ...f, ...patch } : f))
  const setDl = (patch: Partial<Settings['downloaders']>) =>
    setForm((f) => (f ? { ...f, downloaders: { ...f.downloaders, ...patch } } : f))

  return (
    <div className="page">
      <header className="page__head">
        <div>
          <h1 className="page__title">设置</h1>
          <p className="page__sub">归档、下载器、数据源与演示数据。</p>
        </div>
        <button type="button" className="btn btn--primary" onClick={() => save.mutate(form)} disabled={save.isPending}>
          {save.isPending ? '保存中…' : '保存'}
        </button>
      </header>

      <div className="settings">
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
            首期支持 qBittorrent WebUI 与 aria2 JSON-RPC；演示用的假下载器始终可用（真实落盘，便于无实例时走通流程）。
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
            <button type="button" className="btn btn--ghost btn--sm" onClick={() => test.mutate('qbittorrent')}>
              测试 qBittorrent
            </button>
            <span className="note">本机未联调验证过 qB / aria2 适配器，首次接入请先测连接。</span>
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
            <button type="button" className="btn btn--ghost btn--sm" onClick={() => test.mutate('aria2')}>
              测试 aria2
            </button>
            <button type="button" className="btn btn--subtle btn--sm" onClick={() => test.mutate('fake')}>
              测试假下载器
            </button>
          </div>
        </section>

        <section className="card">
          <h2 className="card__title">数据源</h2>
          <p className="card__desc">
            元数据主源是 bgm.tv；切片一的演示数据来自 AniList 种子。绑定个人 token 后可同步收藏与进度（后续切片）。
          </p>
          <div className="field">
            <label className="field__label" htmlFor="bgm-token">
              bgm.tv 个人 token（可选）
            </label>
            <input
              id="bgm-token"
              className="input"
              type="password"
              value={form.bgmToken}
              onChange={(e) => set({ bgmToken: e.target.value })}
              placeholder="留空则不绑定"
            />
          </div>
        </section>

        <section className="card">
          <h2 className="card__title">演示数据</h2>
          <p className="card__desc">
            首次设置时会自动预置几集已下载内容（假下载器真实落盘），用于展示卡片状态。清理会删除全部任务、文件索引与进度。
          </p>
          {confirmReset ? (
            <div className="settings__row">
              <span className="dim">确认清理全部任务、索引与进度？磁盘上登记过的文件也会被删除。</span>
              <div style={{ display: 'flex', gap: 8 }}>
                <button type="button" className="btn btn--subtle btn--sm" onClick={() => setConfirmReset(false)}>
                  取消
                </button>
                <button
                  type="button"
                  className="btn btn--danger btn--sm"
                  onClick={() => resetLib.mutate()}
                  disabled={resetLib.isPending}
                >
                  确认清理
                </button>
              </div>
            </div>
          ) : (
            <button type="button" className="btn btn--danger btn--sm" onClick={() => setConfirmReset(true)}>
              清理演示数据
            </button>
          )}
        </section>
      </div>
    </div>
  )
}
