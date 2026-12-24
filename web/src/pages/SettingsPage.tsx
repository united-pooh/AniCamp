import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, backupUrl } from '../api/client'
import type { ProbeResult, Settings } from '../api/types'
import { SettingsTabs } from '../components/SettingsTabs'
import { useToast } from '../components/Toast'
import { formatBytes, relativeTime } from '../lib/format'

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

  const [probe, setProbe] = useState<ProbeResult[] | null>(null)
  const testProxy = useMutation({
    mutationFn: () => api.testProxy(form?.proxy),
    onSuccess: (r) => setProbe(r.results),
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const { data: diag, refetch: refetchDiag } = useQuery({
    queryKey: ['diagnostics'],
    queryFn: api.diagnostics,
    refetchInterval: (q) => (q.state.data?.catalog.running ? 3000 : 30000),
  })
  const syncCatalog = useMutation({
    mutationFn: api.syncCatalog,
    onSuccess: (r) => {
      toast.push(r.started ? '开始同步 bgm 当季放送表' : '已经在同步了')
      void refetchDiag()
    },
  })
  const syncAccount = useMutation({
    mutationFn: api.syncAccount,
    onSuccess: (r) =>
      toast.push(
        `bgm 用户 ${r.username}：${r.remote} 条收藏，采用 ${r.adopted} 条，导入在看 ${r.imported} 部，保留本地 ${r.kept} 条`,
        'success',
      ),
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const verify = useMutation({ mutationFn: api.verifyLibrary, onError: (e: Error) => toast.push(e.message, 'error') })
  const { data: backups, refetch: refetchBackups } = useQuery({ queryKey: ['backups'], queryFn: api.backups })
  const backup = useMutation({
    mutationFn: api.backup,
    onSuccess: (r) => {
      toast.push(`已备份 ${r.name}（${formatBytes(r.size)}）`, 'success')
      void refetchBackups()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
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
          <p className="page__sub">归档、下载器、数据源、网络与代理、播放与维护。</p>
        </div>
        <button type="button" className="btn btn--primary" onClick={() => save.mutate(form)} disabled={save.isPending}>
          {save.isPending ? '保存中…' : '保存'}
        </button>
      </header>

      <SettingsTabs />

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
              测试演示下载器
            </button>
          </div>
        </section>

        <section className="card">
          <h2 className="card__title">数据源</h2>
          <p className="card__desc">
            元数据以 bgm.tv 为主，bangumi-data 补中文名与外部 ID，AniList 补精确放送时刻；字幕组发布来自蜜柑计划和挂在作品上的自定义 RSS。
          </p>
          <div className="formgrid">
            <div className="field">
              <label className="field__label" htmlFor="mikan-domain">
                蜜柑镜像域名
              </label>
              <input
                id="mikan-domain"
                className="input"
                value={form.mikanDomain}
                onChange={(e) => set({ mikanDomain: e.target.value })}
                placeholder="mikanani.me"
              />
              <span className="field__hint">只填域名，例如 mikanani.me 或 mikanime.tv。</span>
            </div>
            <div className="field">
              <label className="field__label" htmlFor="poll">
                更新检测间隔（分钟）
              </label>
              <input
                id="poll"
                className="input"
                type="number"
                min={5}
                value={form.pollMinutes}
                onChange={(e) => set({ pollMinutes: Number(e.target.value) })}
              />
              <span className="field__hint">后台按这个间隔查「在看」的番；最少 5 分钟。</span>
            </div>
            <div className="field">
              <label className="field__label" htmlFor="tmdb-key">
                TMDB API key（可选）
              </label>
              <input
                id="tmdb-key"
                className="input"
                type="password"
                value={form.tmdbKey}
                onChange={(e) => set({ tmdbKey: e.target.value })}
                placeholder="填了才有单集剧照与背景图"
              />
            </div>
          </div>
          <div className="field" style={{ marginTop: 14 }}>
            <label className="field__label" htmlFor="excludes">
              全局排除词
            </label>
            <textarea
              id="excludes"
              className="input textarea"
              rows={3}
              value={form.globalExcludes.join('\n')}
              onChange={(e) => set({ globalExcludes: e.target.value.split('\n') })}
              placeholder={'每行一个，支持正则，例如：\n合集\n720p'}
            />
            <span className="field__hint">命中的发布不会出现在字幕组列表里；作品页还可以单独加排除词。</span>
          </div>
          <div className="settings__row" style={{ marginTop: 12 }}>
            <button
              type="button"
              className="btn btn--ghost btn--sm"
              onClick={() => syncCatalog.mutate()}
              disabled={diag?.catalog.running}
            >
              {diag?.catalog.running ? `同步中… ${diag.catalog.progress}` : '立即同步 bgm 放送表'}
            </button>
            <span className="note">
              {diag?.catalog.lastAt && !diag.catalog.lastAt.startsWith('0001')
                ? `上次同步 ${relativeTime(diag.catalog.lastAt)} · ${diag.catalog.works} 部放送中`
                : '启动时会自动同步，之后每 12 小时一次'}
              {diag?.catalog.lastErr ? ` · ${diag.catalog.lastErr}` : ''}
            </span>
          </div>
        </section>

        <section className="card">
          <h2 className="card__title">bgm 账号</h2>
          <p className="card__desc">
            可选绑定个人 token：本地改收藏状态、标记看过时同步到 bgm；拉取时只补本地还没有状态的作品，本地为准。清空 token 即解绑。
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
              placeholder="在 next.bgm.tv/demo/access-token 生成；留空则不绑定"
            />
          </div>
          <div className="settings__row" style={{ marginTop: 12 }}>
            <button
              type="button"
              className="btn btn--ghost btn--sm"
              disabled={!data?.bgmToken || syncAccount.isPending}
              onClick={() => syncAccount.mutate()}
            >
              {syncAccount.isPending ? '同步中…' : '从 bgm 拉取收藏'}
            </button>
            <span className="note">
              {diag?.account.bound
                ? `已绑定${diag.account.username ? ` · ${diag.account.username}` : ''}${diag.account.lastErr ? ` · 最近错误：${diag.account.lastErr}` : ''}`
                : '未绑定（保存 token 后可用）'}
            </span>
          </div>
        </section>

        <section className="card" id="network">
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
            <span className="note">用当前填写的代理（不用先保存）把每个数据源试一遍。</span>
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

        <section className="card">
          <h2 className="card__title">播放</h2>
          <p className="card__desc">播放到片头 / 片尾区间时会浮出跳过按钮；打开后直接跳过。</p>
          <label className="check">
            <input type="checkbox" checked={form.autoSkip} onChange={(e) => set({ autoSkip: e.target.checked })} />
            自动跳过片头片尾
          </label>
        </section>

        <section className="card">
          <h2 className="card__title">诊断</h2>
          <p className="card__desc">各数据源最近一次访问结果，以及本机转码 / 截帧 / 指纹检测工具。</p>
          {diag && (
            <>
              <div className="diag__tools">
                <span className={`chip ${diag.tools.ffmpeg ? 'chip--ok' : ''}`}>ffmpeg {diag.tools.ffmpeg ? '可用' : '缺失'}</span>
                <span className={`chip ${diag.tools.ffprobe ? 'chip--ok' : ''}`}>ffprobe {diag.tools.ffprobe ? '可用' : '缺失'}</span>
                <span className={`chip ${diag.tools.fpcalc ? 'chip--ok' : ''}`}>
                  fpcalc {diag.tools.fpcalc ? '可用' : '缺失（指纹检测不可用）'}
                </span>
              </div>
              <table className="probe" aria-label="数据源状态">
                <tbody>
                  {diag.sources.length === 0 && (
                    <tr>
                      <td className="dim">还没有访问过任何数据源</td>
                    </tr>
                  )}
                  {diag.sources.map((s) => (
                    <tr key={s.name}>
                      <td>
                        <span className={`probe__dot ${s.ok ? 'probe__dot--ok' : ''}`} aria-hidden />
                        {s.name}
                        {s.viaProxy ? '（经代理）' : ''}
                      </td>
                      <td className="dim">{relativeTime(s.checkedAt)}</td>
                      <td className="dim clamp-1">{s.ok ? '正常' : s.error}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </>
          )}
        </section>

        <section className="card">
          <h2 className="card__title">维护</h2>
          <p className="card__desc">
            一致性校验：逐个核对索引里登记的文件是否还在磁盘上，并重写各作品目录的 manifest。备份：数据库快照 + 各作品目录里的 manifest 即完整。
          </p>
          <div className="settings__row">
            <button type="button" className="btn btn--ghost btn--sm" onClick={() => verify.mutate()} disabled={verify.isPending}>
              {verify.isPending ? '校验中…' : '一致性校验'}
            </button>
            {verify.data && (
              <span className="note">
                核对 {verify.data.checked} 个文件，重写 {verify.data.manifests} 份 manifest，
                {verify.data.missing.length === 0 ? '没有失链' : `${verify.data.missing.length} 个文件已不在磁盘上`}
              </span>
            )}
          </div>
          {verify.data && verify.data.missing.length > 0 && (
            <ul className="diag__missing">
              {verify.data.missing.slice(0, 20).map((m) => (
                <li key={m.fileId}>
                  {m.workTitle} · {m.logicalName}
                  <span className="mono dim"> {m.path}</span>
                </li>
              ))}
            </ul>
          )}
          <div className="settings__row" style={{ marginTop: 14 }}>
            <button type="button" className="btn btn--ghost btn--sm" onClick={() => backup.mutate()} disabled={backup.isPending}>
              {backup.isPending ? '备份中…' : '备份数据库'}
            </button>
            <span className="note">备份放在 {backups?.dir ?? '数据目录/backups'}；恢复时停掉服务端，用备份文件替换 anicamp.db。</span>
          </div>
          {backups && backups.backups.length > 0 && (
            <ul className="diag__missing">
              {backups.backups.slice(0, 5).map((b) => (
                <li key={b.name}>
                  <a href={backupUrl(b.name)} download>
                    {b.name}
                  </a>
                  <span className="dim"> · {formatBytes(b.size)} · {relativeTime(b.modTime)}</span>
                </li>
              ))}
            </ul>
          )}
        </section>

        <section className="card">
          <h2 className="card__title">清空下载与进度</h2>
          <p className="card__desc">删除全部下载任务、文件索引与观看进度；磁盘上登记过的文件也会删除。作品资料和收藏状态保留。</p>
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
              清空下载与进度
            </button>
          )}
        </section>
      </div>
    </div>
  )
}
