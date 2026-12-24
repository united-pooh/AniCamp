import { useMutation } from '@tanstack/react-query'
import { api } from '../../api/client'
import { useToast } from '../../components/Toast'
import { relativeTime } from '../../lib/format'
import { useDiagnostics, useSettingsForm } from './context'

export function SourcesPage() {
  const toast = useToast()
  const { form, set } = useSettingsForm()
  const { data: diag, refetch: refetchDiag } = useDiagnostics()
  const syncCatalog = useMutation({
    mutationFn: api.syncCatalog,
    onSuccess: (r) => {
      toast.push(r.started ? '开始同步 bgm 当季放送表' : '已经在同步了')
      void refetchDiag()
    },
  })

  return (
    <>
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
    </>
  )
}
