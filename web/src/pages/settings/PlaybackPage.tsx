import { SKIP_NOTICE } from '../../lib/skip'
import { useSettingsForm } from './context'

export function PlaybackPage() {
  const { form, set } = useSettingsForm()

  return (
    <>
      <section className="card">
        <h2 className="card__title">播放</h2>
        <div className="field">
          <label className="check">
            <input type="checkbox" checked={form.autoSkip} onChange={(e) => set({ autoSkip: e.target.checked })} />
            自动跳过片头片尾
          </label>
          <span className="field__hint">跳过前先提示 {SKIP_NOTICE} 秒，可以选不跳过；跳过片尾后接着放下一集</span>
        </div>
      </section>
    </>
  )
}
