import { useSettingsForm } from './context'

export function PlaybackPage() {
  const { form, set } = useSettingsForm()

  return (
    <>
      <section className="card">
        <h2 className="card__title">播放</h2>
        <p className="card__desc">播放到片头 / 片尾区间时会浮出跳过按钮；打开后直接跳过。</p>
        <label className="check">
          <input type="checkbox" checked={form.autoSkip} onChange={(e) => set({ autoSkip: e.target.checked })} />
          自动跳过片头片尾
        </label>
      </section>
    </>
  )
}
