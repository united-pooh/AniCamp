import { useEffect, useMemo, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AnimatePresence, motion } from 'framer-motion'
import { NavLink, Outlet, useLocation } from 'react-router-dom'
import { api } from '../../api/client'
import type { AssistantConfig, AssistantForm, Settings } from '../../api/types'
import { ThumbTrail } from '../../components/ThumbTrail'
import { useToast } from '../../components/Toast'
import { useAuth } from '../../lib/auth'
import { EXIT, PAGE_RISE, SPRING } from '../../lib/motion'
import type { SettingsCtx } from './context'

/** 左侧分类与各分类管的字段；字段变了，分类旁边就亮「未保存」的点。转码设置和助手的模型单独存，另外判断。 */
export const SECTIONS: { key: string; label: string; fields: (keyof Settings)[] }[] = [
  { key: 'storage', label: '存储与下载', fields: ['archiveRoot', 'mediaDirs', 'downloaders'] },
  { key: 'sources', label: '数据源', fields: ['mikanDomain', 'pollMinutes', 'globalExcludes'] },
  { key: 'accounts', label: 'bgm 与 TMDB', fields: ['bgmToken', 'tmdbKey'] },
  { key: 'network', label: '网络与代理', fields: ['proxy'] },
  { key: 'playback', label: '播放', fields: ['autoSkip', 'fontDir', 'fallbackFont'] },
  { key: 'ffmpeg', label: 'FFmpeg', fields: ['ffmpegDir'] },
  { key: 'assistant', label: 'AI 模型', fields: [] },
  { key: 'mcp', label: 'MCP', fields: [] },
  { key: 'maintenance', label: '诊断与维护', fields: [] },
]

const modelForm = (c: AssistantConfig): AssistantForm => ({
  kind: c.kind || 'openai',
  baseUrl: c.baseUrl,
  model: c.model,
  apiKey: '',
})

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)

/** 服务端数据的可编辑副本：没改过就跟着服务端换，改过就保留用户手里的改动。 */
function useDraft<T>(data: T | undefined) {
  const [form, setForm] = useState<T | null>(null)
  const baseline = useRef<T | null>(null)
  useEffect(() => {
    if (!data) return
    setForm((f) => (f === null || (baseline.current && same(f, baseline.current)) ? data : f))
    baseline.current = data
  }, [data])
  const commit = (saved: T) => {
    baseline.current = saved
    setForm(saved)
  }
  return { form, setForm, commit }
}

export function SettingsLayout() {
  const qc = useQueryClient()
  const toast = useToast()
  const { pathname } = useLocation()
  const { data } = useQuery({ queryKey: ['settings'], queryFn: api.settings })
  const { form, setForm, commit } = useDraft(data)
  // 读这一项要在服务器上跑一次 ffmpeg，打开「FFmpeg」页才读
  const { data: tc } = useQuery({ queryKey: ['transcode'], queryFn: api.transcode, enabled: pathname.endsWith('/ffmpeg') })
  const { form: tcForm, setForm: setTcForm, commit: commitTc } = useDraft(tc?.config)
  const { user } = useAuth()
  const { data: model } = useQuery({ queryKey: ['assistant'], queryFn: api.assistantConfig, enabled: user?.isAdmin ?? false })
  const savedModel = useMemo(() => model && modelForm(model), [model])
  const { form: mForm, setForm: setMForm, commit: commitModel } = useDraft(savedModel)

  const dirtyKeys = new Set(
    form && data ? SECTIONS.filter((s) => s.fields.some((k) => !same(form[k], data[k]))).map((s) => s.key) : [],
  )
  const formDirty = dirtyKeys.size > 0
  const tcDirty = Boolean(tc && tcForm && !same(tcForm, tc.config))
  if (tcDirty) dirtyKeys.add('ffmpeg')
  const modelDirty = Boolean(savedModel && mForm && !same(mForm, savedModel))
  if (modelDirty) dirtyKeys.add('assistant')
  const dirty = dirtyKeys.size > 0

  // 手机上分类排成一行，进来就让当前这一类露出来
  const navRef = useRef<HTMLElement>(null)
  const ready = Boolean(form && data)
  useEffect(() => {
    const nav = navRef.current
    const link = nav?.querySelector<HTMLElement>('.settings__link--active')
    if (nav && link) nav.scrollTo({ left: link.offsetLeft - (nav.clientWidth - link.offsetWidth) / 2, behavior: 'instant' })
  }, [pathname, ready])

  const [saved, setSaved] = useState(false)

  // 几组设置分开存：哪一组失败就停在哪一组，已经存好的不受影响
  const save = useMutation({
    mutationFn: async () => {
      if (tcDirty && tcForm) {
        const r = await api.putTranscode(tcForm)
        qc.setQueryData(['transcode'], r)
        commitTc(r.config)
        void qc.invalidateQueries({ queryKey: ['probe'] })
      }
      if (modelDirty && mForm) {
        const r = await api.saveAssistantConfig(mForm)
        qc.setQueryData(['assistant'], r)
        commitModel(modelForm(r))
      }
      if (formDirty && form) {
        const { missingFiles, ...r } = await api.putSettings(form)
        if (missingFiles) toast.push(`新目录里找不到 ${missingFiles} 个已下载的视频`, 'error')
        if (r.archiveRoot !== data?.archiveRoot) void qc.invalidateQueries()
        if (r.ffmpegDir !== data?.ffmpegDir) {
          void qc.invalidateQueries({ queryKey: ['transcode'] })
          void qc.invalidateQueries({ queryKey: ['probe'] })
        }
        qc.setQueryData(['settings'], r)
        commit(r)
        void qc.invalidateQueries({ queryKey: ['diagnostics'] })
      }
    },
    onSuccess: () => {
      setSaved(true)
      window.setTimeout(() => setSaved(false), 1600)
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const canSave = dirty && !save.isPending

  const doSave = () => {
    if (canSave) save.mutate()
  }
  const saveRef = useRef(doSave)
  saveRef.current = doSave

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault()
        saveRef.current()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  useEffect(() => {
    if (!dirty) return
    const warn = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [dirty])

  if (!form || !data) {
    return (
      <div className="page page--form">
        <div className="skeleton" style={{ height: 200 }} />
      </div>
    )
  }

  const ctx: SettingsCtx = {
    form,
    saved: data,
    set: (patch) => setForm((f) => (f ? { ...f, ...patch } : f)),
    setDl: (patch) => setForm((f) => (f ? { ...f, downloaders: { ...f.downloaders, ...patch } } : f)),
    transcode: tcForm,
    setTranscode: (patch) => setTcForm((f) => (f ? { ...f, ...patch } : f)),
    assistant: model && mForm ? { form: mForm, saved: model } : null,
    setAssistant: (patch) => setMForm((f) => (f ? { ...f, ...patch } : f)),
  }
  const discard = () => {
    setForm(data)
    if (tc) setTcForm(tc.config)
    if (savedModel) setMForm(savedModel)
  }
  const dirtyLabels = SECTIONS.filter((s) => dirtyKeys.has(s.key)).map((s) => s.label)

  return (
    <div className="page page--form">
      <header className="page__head">
        <div>
          <h1 className="page__title">设置</h1>
        </div>
      </header>

      <div className="settings">
        <nav className="settings__nav" aria-label="设置分类" ref={navRef}>
          {SECTIONS.map((s) => (
            <NavLink
              key={s.key}
              to={s.key}
              className={({ isActive }) => `settings__link ${isActive ? 'settings__link--active' : ''}`}
            >
              {({ isActive }) => (
                <>
                  {isActive && <span className="settings__thumb" data-thumb aria-hidden />}
                  {s.label}
                  {dirtyKeys.has(s.key) && <span className="settings__dot" role="img" aria-label="有未保存的改动" />}
                </>
              )}
            </NavLink>
          ))}
          <ThumbTrail jelly />
        </nav>
        <AnimatePresence initial={false} mode="popLayout">
          <motion.div
            key={pathname}
            className="settings__body settings__page"
            initial={{ opacity: 0, y: 8 }}
            animate={{ opacity: 1, y: 0 }}
            transition={PAGE_RISE}
          >
            <Outlet context={ctx} />
          </motion.div>
        </AnimatePresence>
      </div>

      <AnimatePresence>
        {(dirty || save.isPending || saved) && (
          <motion.div
            className="settings__save"
            role="region"
            aria-label="保存设置"
            initial={{ opacity: 0, y: 16 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: 16, transition: EXIT.menu }}
            transition={SPRING.menu}
          >
            <span className="settings__savenote" aria-live="polite">
              {dirty ? `未保存：${dirtyLabels.join('、')}` : '已保存'}
            </span>
            {dirty && (
              <>
                <button type="button" className="btn btn--subtle btn--sm" onClick={discard} disabled={save.isPending}>
                  放弃
                </button>
                <button type="button" className="btn btn--primary" onClick={doSave} disabled={!canSave}>
                  {save.isPending ? '保存中…' : '保存'}
                </button>
              </>
            )}
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  )
}
