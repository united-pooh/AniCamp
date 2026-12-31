import { useQuery } from '@tanstack/react-query'
import { api } from '../../api/client'
import type { FontState } from '../../api/types'
import { SKIP_NOTICE } from '../../lib/skip'
import { useSettingsForm } from './context'

/** 这个路径现在的情况；没填、改了还没保存时不显示。 */
function FontCount({ state, of }: { state: FontState | undefined; of: 'main' | 'backup' }) {
  if (!state) return null
  const { fonts, error } = state[of]
  if (state.scanning > 0) return <span className="note">正在扫描，已看过 {state.scanning - 1} 个文件…</span>
  if (error) {
    return (
      <span className="note">
        <span className="probe__dot" aria-hidden /> {error}
      </span>
    )
  }
  return <span className="note">{fonts > 0 ? `找到 ${fonts} 个字体文件` : '里面没有能用的字体'}</span>
}

export function PlaybackPage() {
  const { form, saved, set } = useSettingsForm()
  const { fontDir, fallbackFont } = saved
  const { data: fonts } = useQuery({
    queryKey: ['fonts', fontDir, fallbackFont],
    queryFn: api.fontState,
    enabled: Boolean(fontDir || fallbackFont),
    refetchInterval: (q) => (q.state.data?.scanning ? 1000 : false),
  })

  return (
    <>
      <section className="card">
        <h2 className="card__title">片头片尾</h2>
        <div className="field">
          <label className="check">
            <input type="checkbox" checked={form.autoSkip} onChange={(e) => set({ autoSkip: e.target.checked })} />
            自动跳过片头片尾
          </label>
          <span className="field__hint">跳过前先提示 {SKIP_NOTICE} 秒，可以选不跳过；跳过片尾后接着放下一集</span>
        </div>
      </section>

      <section className="card">
        <h2 className="card__title">字幕字体</h2>
        <div className="formgrid">
          <div className="field">
            <label className="field__label" htmlFor="font-dir">
              字体路径
            </label>
            <input
              id="font-dir"
              className="input"
              value={form.fontDir}
              onChange={(e) => set({ fontDir: e.target.value })}
              placeholder="/data/fonts"
              spellCheck={false}
            />
            <span className="field__hint">填目录，子目录也会找；用 Docker 要先把目录挂进容器</span>
            {fontDir && form.fontDir === fontDir && <FontCount state={fonts} of="main" />}
          </div>
          <div className="field">
            <label className="field__label" htmlFor="font-fallback">
              备用字体路径
            </label>
            <input
              id="font-fallback"
              className="input"
              value={form.fallbackFont}
              onChange={(e) => set({ fallbackFont: e.target.value })}
              placeholder="/data/fonts/备用.ttf"
              spellCheck={false}
            />
            <span className="field__hint">填目录或一个字体文件；上面没有的字体用它代替</span>
            {fallbackFont && form.fallbackFont === fallbackFont && <FontCount state={fonts} of="backup" />}
          </div>
        </div>
      </section>
    </>
  )
}
