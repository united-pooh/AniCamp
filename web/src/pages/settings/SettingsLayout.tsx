import { useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AnimatePresence, motion } from 'framer-motion'
import { NavLink, Outlet, useLocation } from 'react-router-dom'
import { api } from '../../api/client'
import type { Settings } from '../../api/types'
import { useToast } from '../../components/Toast'
import { PAGE_RISE, SPRING } from '../../lib/motion'
import type { SettingsCtx } from './context'

/** 左侧分类与各分类管的字段；字段变了，分类旁边就亮「未保存」的点。 */
export const SECTIONS: { key: string; label: string; fields: (keyof Settings)[] }[] = [
  { key: 'storage', label: '存储与下载', fields: ['archiveRoot', 'downloaders'] },
  { key: 'sources', label: '数据源', fields: ['mikanDomain', 'pollMinutes', 'globalExcludes'] },
  { key: 'accounts', label: 'bgm 与 TMDB', fields: ['bgmToken', 'tmdbKey'] },
  { key: 'network', label: '网络与代理', fields: ['proxy'] },
  { key: 'playback', label: '播放', fields: ['autoSkip'] },
  { key: 'maintenance', label: '诊断与维护', fields: [] },
]

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)

export function SettingsLayout() {
  const qc = useQueryClient()
  const toast = useToast()
  const { pathname } = useLocation()
  const { data } = useQuery({ queryKey: ['settings'], queryFn: api.settings })
  const [form, setForm] = useState<Settings | null>(null)
  const baseline = useRef<Settings | null>(null)

  // 服务端数据变了：表单没改过就跟着换；改过就保留用户手里的改动
  useEffect(() => {
    if (!data) return
    setForm((f) => (f === null || (baseline.current && same(f, baseline.current)) ? data : f))
    baseline.current = data
  }, [data])

  const save = useMutation({
    mutationFn: (s: Settings) => api.putSettings(s),
    onSuccess: (r) => {
      baseline.current = r
      qc.setQueryData(['settings'], r)
      setForm(r)
      void qc.invalidateQueries({ queryKey: ['diagnostics'] })
      toast.push('设置已保存', 'success')
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  const dirtyKeys = new Set(
    form && data ? SECTIONS.filter((s) => s.fields.some((k) => !same(form[k], data[k]))).map((s) => s.key) : [],
  )
  const dirty = dirtyKeys.size > 0
  const canSave = dirty && !save.isPending

  const doSave = () => {
    if (form && canSave) save.mutate(form)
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
      <div className="page">
        <div className="skeleton" style={{ height: 200 }} />
      </div>
    )
  }

  const ctx: SettingsCtx = {
    form,
    saved: data,
    set: (patch) => setForm((f) => (f ? { ...f, ...patch } : f)),
    setDl: (patch) => setForm((f) => (f ? { ...f, downloaders: { ...f.downloaders, ...patch } } : f)),
  }
  const dirtyLabels = SECTIONS.filter((s) => dirtyKeys.has(s.key)).map((s) => s.label)

  return (
    <div className="page">
      <header className="page__head">
        <div>
          <h1 className="page__title">设置</h1>
          <p className="page__sub">各分类的改动先留在页面上，点右下角「保存」一起提交。</p>
        </div>
      </header>

      <div className="settings">
        <nav className="settings__nav" aria-label="设置分类">
          {SECTIONS.map((s) => (
            <NavLink
              key={s.key}
              to={s.key}
              className={({ isActive }) => `settings__link ${isActive ? 'settings__link--active' : ''}`}
            >
              {({ isActive }) => (
                <>
                  {isActive && (
                    <motion.span layoutId="settings" layoutDependency={s.key} className="settings__thumb" transition={SPRING.select} aria-hidden />
                  )}
                  {s.label}
                  {dirtyKeys.has(s.key) && <span className="settings__dot" role="img" aria-label="有未保存的改动" />}
                </>
              )}
            </NavLink>
          ))}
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

      <div className="settings__save" role="region" aria-label="保存设置">
        <span className="settings__savenote" aria-live="polite">
          {dirty ? `未保存：${dirtyLabels.join('、')}` : '所有改动已保存'}
        </span>
        {dirty && (
          <button type="button" className="btn btn--subtle btn--sm" onClick={() => setForm(data)} disabled={save.isPending}>
            放弃
          </button>
        )}
        <button type="button" className="btn btn--primary" onClick={doSave} disabled={!canSave}>
          {save.isPending ? '保存中…' : '保存'}
        </button>
      </div>
    </div>
  )
}
