import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { ConvertRule, TranscodeConfig, TranscodeTarget } from '../api/types'
import { SettingsTabs } from '../components/SettingsTabs'
import { useToast } from '../components/Toast'
import { formatBytes } from '../lib/format'

const SOURCES: { id: string; label: string; hint: string }[] = [
  { id: 'av1', label: 'AV1', hint: '旧设备和旧版 Safari 放不了，软解也费电' },
  { id: 'vp9', label: 'VP9 / VP8', hint: '多见于 WebM' },
  { id: 'hevc', label: 'HEVC（H.265）', hint: '能不能放取决于浏览器和显卡' },
  { id: 'h264', label: 'H.264', hint: '基本都能放；10bit 的除外' },
  { id: 'other', label: '其它', hint: 'MPEG-2、VC-1、WMV、RMVB 等' },
]

const RULES: { id: ConvertRule; label: string }[] = [
  { id: 'auto', label: '自动：浏览器放不了才转' },
  { id: 'always', label: '总是转换' },
  { id: 'never', label: '不转换，只直放' },
]

const PRESETS: { id: string; label: string }[] = [
  { id: 'ultrafast', label: '极快（最省 CPU，同码率下画面最差）' },
  { id: 'superfast', label: '很快' },
  { id: 'veryfast', label: '较快（推荐）' },
  { id: 'faster', label: '均衡' },
  { id: 'fast', label: '偏画质' },
  { id: 'medium', label: '画质优先（最吃 CPU）' },
]

/** 一集按 24 分钟算，最多多大。 */
const perEpisode = (videoKbps: number, audioKbps: number) => formatBytes(((videoKbps + audioKbps) * 1000 * 24 * 60) / 8)

export function FFmpegSettingsPage() {
  const qc = useQueryClient()
  const toast = useToast()
  const { data, error } = useQuery({ queryKey: ['transcode'], queryFn: api.transcode })
  const [form, setForm] = useState<TranscodeConfig | null>(null)

  // 只跟着已保存的配置走：清缓存、刷新用量时不冲掉还没保存的修改
  const saved = data?.config
  useEffect(() => {
    if (saved) setForm(saved)
  }, [saved])

  const onError = (e: Error) => toast.push(e.message, 'error')
  const save = useMutation({
    mutationFn: api.putTranscode,
    onSuccess: (r) => {
      toast.push('FFmpeg 设置已保存，下次开始播放时生效', 'success')
      qc.setQueryData(['transcode'], r)
      void qc.invalidateQueries({ queryKey: ['probe'] })
    },
    onError,
  })
  const clearCache = useMutation({
    mutationFn: api.clearTranscodeCache,
    onSuccess: (r) => {
      if (r.freed <= 0) toast.push('没有可清的：刚播放过的会留着，过两分钟再试')
      else toast.push(`已清出 ${formatBytes(r.freed)}`, 'success')
      qc.setQueryData(['transcode'], (old: typeof data) => old && { ...old, cache: r.cache })
    },
    onError,
  })

  if (!data || !form) {
    return (
      <div className="page">
        <h1 className="page__title">设置</h1>
        <SettingsTabs />
        {error ? <p className="dim">{error.message}</p> : <div className="skeleton" style={{ height: 200 }} />}
      </div>
    )
  }

  const { ffmpeg, cache } = data
  const set = (patch: Partial<TranscodeConfig>) => setForm({ ...form, ...patch })
  const setQuality = (id: string, patch: { enabled?: boolean; videoKbps?: number }) => {
    const qualities = form.qualities.map((q) => (q.id === id ? { ...q, ...patch } : q))
    // 关掉的档位不能再当默认画质
    const gone = patch.enabled === false && form.defaultQuality === id
    set({ qualities, defaultQuality: gone ? 'original' : form.defaultQuality })
  }

  return (
    <div className="page">
      <header className="page__head">
        <div>
          <h1 className="page__title">设置</h1>
          <p className="page__sub">网络慢时降画质，浏览器放不了时转格式，都由服务器上的 FFmpeg 完成。</p>
        </div>
        <div className="settings__actions">
          <button type="button" className="btn btn--subtle" onClick={() => setForm(data.defaults)}>
            填回默认值
          </button>
          <button type="button" className="btn btn--primary" onClick={() => save.mutate(form)} disabled={save.isPending}>
            {save.isPending ? '保存中…' : '保存'}
          </button>
        </div>
      </header>

      <SettingsTabs />

      <div className="settings">
        <section className="card">
          <h2 className="card__title">FFmpeg 程序</h2>
          <p className="card__desc">
            直接调用编译好的 ffmpeg 与 ffprobe。查找顺序：环境变量 ANICAMP_FFMPEG_DIR 指定的目录、AniCamp 程序所在目录、系统 PATH。
          </p>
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
              '找不到 ffmpeg 时只能直放原文件，下面的设置都不起作用。把 ffmpeg 和 ffprobe 放到上述任一位置，再重启 AniCamp。'
            )}
          </p>
        </section>

        <section className="card">
          <h2 className="card__title">格式转换</h2>
          <p className="card__desc">
            边播边转，不改动归档里的原文件。原文件的编码已经和目标一样时（比如 MKV 里的 H.264），只换成 MP4 封装，不重新编码。
          </p>
          <div className="field">
            <label className="field__label" htmlFor="tc-target">
              转换成
            </label>
            <select
              id="tc-target"
              className="select"
              value={form.target}
              onChange={(e) => set({ target: e.target.value as TranscodeTarget })}
            >
              <option value="h264">MP4（H.264 + AAC）：所有浏览器都能放，推荐</option>
              <option value="hevc">MP4（HEVC + AAC）：同画质更省流量，转得慢很多</option>
            </select>
            <span className="field__hint">选 HEVC 时，解不了 HEVC 的浏览器会自动改用 H.264。</span>
          </div>
          <table className="probe tcrules" aria-label="各种来源格式的转换规则">
            <tbody>
              {SOURCES.map((s) => (
                <tr key={s.id}>
                  <td>
                    <label htmlFor={`tc-rule-${s.id}`}>{s.label}</label>
                    <span className="tcrules__hint">{s.hint}</span>
                  </td>
                  <td>
                    <select
                      id={`tc-rule-${s.id}`}
                      className="select"
                      value={form.rules[s.id]}
                      onChange={(e) => set({ rules: { ...form.rules, [s.id]: e.target.value as ConvertRule } })}
                    >
                      {RULES.map((r) => (
                        <option key={r.id} value={r.id}>
                          {r.label}
                        </option>
                      ))}
                    </select>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>

        <section className="card">
          <h2 className="card__title">画质</h2>
          <p className="card__desc">
            播放器「画质」菜单里能选的档位。码率是上限，画面简单时实际更低；不比原文件省流量的档位不会出现在菜单里。
          </p>
          <div className="field">
            <label className="field__label" htmlFor="tc-default">
              默认画质
            </label>
            <select
              id="tc-default"
              className="select"
              value={form.defaultQuality}
              onChange={(e) => set({ defaultQuality: e.target.value })}
            >
              <option value="original">原画</option>
              {form.qualities
                .filter((q) => q.enabled)
                .map((q) => (
                  <option key={q.id} value={q.id}>
                    {q.id}
                  </option>
                ))}
            </select>
            <span className="field__hint">在播放器里选过画质的设备，之后沿用那次的选择。</span>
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
                      {q.id}
                    </label>
                    <span className="tcrules__hint">一集最多约 {perEpisode(q.videoKbps, form.audioKbps)}</span>
                  </td>
                  <td>
                    <span className="tcrules__kbps">
                      <input
                        className="input"
                        type="number"
                        min={100}
                        max={50000}
                        step={100}
                        value={q.videoKbps}
                        disabled={!q.enabled}
                        onChange={(e) => setQuality(q.id, { videoKbps: Number(e.target.value) })}
                        aria-label={`${q.id} 码率上限（kbps）`}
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
          <p className="card__desc">播放时反复转圈、提示转码太慢，就把编码速度调快一档，或换更低的画质。</p>
          <div className="formgrid">
            <div className="field">
              <label className="field__label" htmlFor="tc-preset">
                编码速度
              </label>
              <select id="tc-preset" className="select" value={form.preset} onChange={(e) => set({ preset: e.target.value })}>
                {PRESETS.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.label}
                  </option>
                ))}
              </select>
            </div>
            <div className="field">
              <label className="field__label" htmlFor="tc-threads">
                CPU 线程数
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
              <span className="field__hint">0 表示用满；想给别的服务留余量就填小一点。</span>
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
              <span className="field__hint">720p 最多用 128，480p 及以下最多用 96。</span>
            </div>
          </div>
        </section>

        <section className="card">
          <h2 className="card__title">转码缓存</h2>
          <p className="card__desc">转过的片段留在数据目录里，重看和往回拖不用再转。超过上限时先删最久没看的。</p>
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
      </div>
    </div>
  )
}
