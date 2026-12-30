import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../../api/client'
import type { ConvertRule, Hwaccel, TranscodeTarget } from '../../api/types'
import { Select } from '../../components/Select'
import { useToast } from '../../components/Toast'
import { formatBytes } from '../../lib/format'
import { tierLabel } from '../../lib/playback'
import { useSettingsForm } from './context'

const SOURCES: { id: string; label: string }[] = [
  { id: 'av1', label: 'AV1' },
  { id: 'vp9', label: 'VP9 / VP8' },
  { id: 'hevc', label: 'HEVC（H.265）' },
  { id: 'h264', label: 'H.264' },
  { id: 'other', label: '其它' },
]

const TARGETS: { value: TranscodeTarget; label: string }[] = [
  { value: 'h264', label: 'H.264（兼容性最好）' },
  { value: 'hevc', label: 'HEVC（更省流量，转得慢）' },
]

const RULES: { value: ConvertRule; label: string }[] = [
  { value: 'auto', label: '放不了才转' },
  { value: 'always', label: '总是转' },
  { value: 'never', label: '从不转' },
]

const PRESETS: { value: string; label: string }[] = [
  { value: 'ultrafast', label: '极快（画面最差）' },
  { value: 'superfast', label: '很快' },
  { value: 'veryfast', label: '较快（推荐）' },
  { value: 'faster', label: '均衡' },
  { value: 'fast', label: '偏画质' },
  { value: 'medium', label: '画质优先（最慢）' },
]

const HWACCELS: { value: Hwaccel; label: string }[] = [
  { value: 'auto', label: '自动（有显卡就用）' },
  { value: 'off', label: '关闭（只用 CPU）' },
]

/** 一集按 24 分钟算，最多多大。 */
const perEpisode = (videoKbps: number, audioKbps: number) => formatBytes(((videoKbps + audioKbps) * 1000 * 24 * 60) / 8)

export function FFmpegPage() {
  const qc = useQueryClient()
  const toast = useToast()
  const { form: settings, saved, set: setSettings, transcode: form, setTranscode: set } = useSettingsForm()
  const { data, error } = useQuery({ queryKey: ['transcode'], queryFn: api.transcode })

  const clearCache = useMutation({
    mutationFn: api.clearTranscodeCache,
    onSuccess: (r) => {
      if (r.freed <= 0) toast.push('刚播放过的片段还在用，过两分钟再试')
      else toast.push(`已清出 ${formatBytes(r.freed)}`, 'success')
      qc.setQueryData(['transcode'], (old: typeof data) => old && { ...old, cache: r.cache })
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  if (!data || !form) {
    return error ? <p className="dim">{error.message}</p> : <div className="skeleton" style={{ height: 200 }} />
  }

  const { ffmpeg, cache } = data
  const gpu = ffmpeg.hardware
  const onGpu = form.hwaccel === 'auto' && gpu.encoders[form.target]
  const gpuNote =
    form.hwaccel === 'off'
      ? '解码和编码都用 CPU。'
      : !gpu.device
        ? `现在用 CPU 转码：${gpu.reason}`
        : onGpu
          ? `显卡 ${gpu.device} 可用，转码更快、更省电；某个文件显卡转不了时自动改用 CPU。`
          : `显卡 ${gpu.device} 编不了 ${form.target === 'hevc' ? 'HEVC' : 'H.264'}，这个格式用 CPU 转。`
  const setQuality = (id: string, patch: { enabled?: boolean; videoKbps?: number }) => {
    const qualities = form.qualities.map((q) => (q.id === id ? { ...q, ...patch } : q))
    // 关掉的档位不能再当默认画质
    const gone = patch.enabled === false && form.defaultQuality === id
    set({ qualities, defaultQuality: gone ? 'auto' : form.defaultQuality })
  }

  return (
    <>
      <section className="card">
        <h2 className="card__title">FFmpeg 程序</h2>
        <div className="diag__tools">
          <span className={`chip ${ffmpeg.path ? 'chip--ok' : ''}`}>
            ffmpeg {ffmpeg.path ? ffmpeg.version || '可用' : '没找到'}
          </span>
          <span className={`chip ${ffmpeg.probe ? 'chip--ok' : ''}`}>ffprobe {ffmpeg.probe ? '可用' : '没找到'}</span>
          <span className={`chip ${ffmpeg.encoders.h264 ? 'chip--ok' : ''}`}>
            H.264 编码 {ffmpeg.encoders.h264 ? '可用' : '不可用'}
          </span>
          <span className={`chip ${ffmpeg.encoders.hevc ? 'chip--ok' : ''}`}>
            HEVC 编码 {ffmpeg.encoders.hevc ? '可用' : '不可用'}
          </span>
        </div>
        <p className="note settings__gap">
          {ffmpeg.path ? (
            <span className="mono">{ffmpeg.path}</span>
          ) : (
            '没找到 ffmpeg，只能播放原文件。装好后在下面填它所在的目录。'
          )}
        </p>
        <div className="field settings__gap">
          <label className="field__label" htmlFor="ffmpeg-dir">
            FFmpeg 路径
          </label>
          <input
            id="ffmpeg-dir"
            className="input"
            value={ffmpeg.envDir || settings.ffmpegDir}
            onChange={(e) => setSettings({ ffmpegDir: e.target.value })}
            placeholder="自动查找"
            disabled={Boolean(ffmpeg.envDir)}
            spellCheck={false}
          />
          <span className="field__hint">
            {ffmpeg.envDir
              ? '由环境变量 ANICAMP_FFMPEG_DIR 指定，不能在这里改'
              : '填 ffmpeg 和 ffprobe 所在的目录；用 Docker 要先把目录挂进容器'}
          </span>
          {ffmpeg.dirMissing && settings.ffmpegDir === saved.ffmpegDir && (
            <span className="note">
              <span className="probe__dot" aria-hidden /> 里面没有 ffmpeg{ffmpeg.path && '，现在用的是自动找到的'}
            </span>
          )}
        </div>
      </section>

      <section className="card">
        <h2 className="card__title">格式转换</h2>
        <div className="field">
          <label className="field__label" htmlFor="tc-target">
            转换成
          </label>
          <Select id="tc-target" value={form.target} onChange={(target) => set({ target })} options={TARGETS} />
        </div>
        <table className="probe tcrules" aria-label="各种来源格式的转换规则">
          <tbody>
            {SOURCES.map((s) => (
              <tr key={s.id}>
                <td>
                  <label htmlFor={`tc-rule-${s.id}`}>{s.label}</label>
                </td>
                <td>
                  <Select
                    id={`tc-rule-${s.id}`}
                    value={form.rules[s.id]}
                    onChange={(rule) => set({ rules: { ...form.rules, [s.id]: rule } })}
                    options={RULES}
                  />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>

      <section className="card">
        <h2 className="card__title">画质</h2>
        <div className="field">
          <label className="field__label" htmlFor="tc-default">
            默认画质
          </label>
          <Select
            id="tc-default"
            value={form.defaultQuality}
            onChange={(defaultQuality) => set({ defaultQuality })}
            options={[
              { value: 'auto', label: '自动' },
              { value: 'original', label: '原画' },
              ...form.qualities.filter((q) => q.enabled).map((q) => ({ value: q.id, label: tierLabel(q) })),
            ]}
          />
        </div>
        <table className="probe tcrules" aria-label="画质档位">
          <tbody>
            {form.qualities.map((q) => (
              <tr key={q.id}>
                <td>
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={q.enabled}
                      onChange={(e) => setQuality(q.id, { enabled: e.target.checked })}
                    />
                    {tierLabel(q)}
                  </label>
                  <span className="tcrules__hint">每集最多 {perEpisode(q.videoKbps, form.audioKbps)}</span>
                </td>
                <td>
                  <span className="tcrules__kbps">
                    <input
                      className="input"
                      type="number"
                      min={100}
                      max={200000}
                      step={100}
                      value={q.videoKbps}
                      disabled={!q.enabled}
                      onChange={(e) => setQuality(q.id, { videoKbps: Number(e.target.value) })}
                      aria-label={`${tierLabel(q)} 的码率上限（kbps）`}
                    />
                    kbps
                  </span>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>

      <section className="card">
        <h2 className="card__title">编码</h2>
        <div className="field">
          <label className="field__label" htmlFor="tc-hwaccel">
            硬件加速
          </label>
          <Select id="tc-hwaccel" value={form.hwaccel} onChange={(hwaccel) => set({ hwaccel })} options={HWACCELS} />
          <p className="note">{gpuNote}</p>
        </div>
        <div className="formgrid settings__gap">
          <div className="field">
            <label className="field__label" htmlFor="tc-preset">
              编码速度{onGpu ? '（CPU 转码时）' : ''}
            </label>
            <Select id="tc-preset" value={form.preset} onChange={(preset) => set({ preset })} options={PRESETS} />
          </div>
          <div className="field">
            <label className="field__label" htmlFor="tc-threads">
              CPU 线程数（0 为不限）
            </label>
            <input
              id="tc-threads"
              className="input"
              type="number"
              min={0}
              max={128}
              value={form.threads}
              onChange={(e) => set({ threads: Number(e.target.value) })}
            />
          </div>
          <div className="field">
            <label className="field__label" htmlFor="tc-audio">
              音频码率（kbps）
            </label>
            <input
              id="tc-audio"
              className="input"
              type="number"
              min={48}
              max={512}
              step={16}
              value={form.audioKbps}
              onChange={(e) => set({ audioKbps: Number(e.target.value) })}
            />
          </div>
        </div>
      </section>

      <section className="card">
        <h2 className="card__title">转码缓存</h2>
        <div className="field">
          <label className="field__label" htmlFor="tc-cache">
            缓存上限（GB）
          </label>
          <input
            id="tc-cache"
            className="input"
            type="number"
            min={1}
            value={form.cacheLimitGB}
            onChange={(e) => set({ cacheLimitGB: Number(e.target.value) })}
          />
        </div>
        <div className="settings__row settings__gap">
          <button
            type="button"
            className="btn btn--ghost btn--sm"
            onClick={() => clearCache.mutate()}
            disabled={clearCache.isPending || cache.entries === 0}
          >
            {clearCache.isPending ? '清空中…' : '清空转码缓存'}
          </button>
          <span className="note">{cache.bytes > 0 ? `现在占用 ${formatBytes(cache.bytes)}` : '现在是空的'}</span>
        </div>
      </section>

      <div className="settings__row">
        <button type="button" className="btn btn--ghost btn--sm" onClick={() => set(data.defaults)}>
          恢复默认值
        </button>
      </div>
    </>
  )
}
