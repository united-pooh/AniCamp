import { useSettingsForm } from './context'

export function PlaybackPage() {
  const { form, set } = useSettingsForm()

  return (
    <>
      <section className="card">
        <h2 className="card__title">播放</h2>
        <label className="check">
          <input type="checkbox" checked={form.autoSkip} onChange={(e) => set({ autoSkip: e.target.checked })} />
          自动跳过片头片尾
        </label>
      </section>
    </>
  )
}
