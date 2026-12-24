import { api } from '../../api/client'
import { useToast } from '../../components/Toast'
import { relativeTime } from '../../lib/format'
import { useStickyMutation } from '../../lib/stickyMutation'
import { useDiagnostics, useSettingsForm } from './context'

export function AccountsPage() {
  const toast = useToast()
  const { form, saved, set } = useSettingsForm()
  const { data: diag } = useDiagnostics()
  const syncAccount = useStickyMutation('syncAccount', () => api.syncAccount(), {
    onSuccess: (r) =>
      toast.push(
        `bgm 用户 ${r.username}：${r.remote} 条收藏，采用 ${r.adopted} 条，导入在看 ${r.imported} 部，保留本地 ${r.kept} 条`,
        'success',
      ),
    onError: (e) => toast.push(e.message, 'error'),
  })

  return (
    <>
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
            disabled={!saved.bgmToken || syncAccount.isPending}
            onClick={() => syncAccount.mutate()}
          >
            {syncAccount.isPending ? '同步中…' : '从 bgm 拉取收藏'}
          </button>
          <span className="note">
            {diag?.account.bound
              ? `已绑定${diag.account.username ? ` · ${diag.account.username}` : ''}${diag.account.lastErr ? ` · 最近错误：${diag.account.lastErr}` : ''}`
              : '未绑定（保存 token 后可用）'}
            {syncAccount.data
              ? ` · 上次拉取 ${relativeTime(syncAccount.at)}：${syncAccount.data.remote} 条收藏，采用 ${syncAccount.data.adopted} 条，导入在看 ${syncAccount.data.imported} 部，保留本地 ${syncAccount.data.kept} 条`
              : ''}
            {syncAccount.error ? ` · 上次拉取失败：${syncAccount.error.message}` : ''}
          </span>
        </div>
      </section>

      <section className="card">
        <h2 className="card__title">TMDB</h2>
        <p className="card__desc">
          填了 API key 才有单集剧照与作品背景图；没填时，剧集封面用已下载文件的截帧，再没有就用作品海报。
        </p>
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
            placeholder="在 themoviedb.org 的 设置 → API 申请；留空则不用 TMDB"
          />
        </div>
      </section>
    </>
  )
}
