import { useMutation } from '@tanstack/react-query'
import { api } from '../../api/client'
import { useToast } from '../../components/Toast'
import { relativeTime } from '../../lib/format'
import { useDiagnostics, useSettingsForm } from './context'
import { PeopleCard } from './PeopleCard'

export function SourcesPage() {
  const toast = useToast()
  const { form, set } = useSettingsForm()
  const { data: diag, refetch: refetchDiag } = useDiagnostics()
  const syncCatalog = useMutation({
    mutationFn: api.syncCatalog,
    onSuccess: (r) => {
      toast.push(r.started ? '开始同步放送表' : '已经在同步了')
      void refetchDiag()
    },
  })

  return (
    <>
      <section className="card">
        <h2 className="card__title">数据源</h2>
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
          </div>
          <div className="field">
            <label className="field__label" htmlFor="poll">
              更新检测间隔（分钟，最少 5）
            </label>
            <input
              id="poll"
              className="input"
              type="number"
              min={5}
              value={form.pollMinutes}
              onChange={(e) => set({ pollMinutes: Number(e.target.value) })}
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
        </div>
        <div className="settings__row" style={{ marginTop: 12 }}>
          <button
            type="button"
            className="btn btn--ghost btn--sm"
            onClick={() => syncCatalog.mutate()}
            disabled={diag?.catalog.running}
          >
            {diag?.catalog.running ? `同步中… ${diag.catalog.progress}` : '同步放送表'}
          </button>
          <span className="note">
            {diag?.catalog.lastAt && !diag.catalog.lastAt.startsWith('0001')
              ? `上次同步 ${relativeTime(diag.catalog.lastAt)} · ${diag.catalog.works} 部放送中`
              : '还没同步过'}
            {diag?.catalog.lastErr ? ` · ${diag.catalog.lastErr}` : ''}
          </span>
        </div>
      </section>
      <PeopleCard />
    </>
  )
}
