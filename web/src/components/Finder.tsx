import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { useNavigate } from 'react-router-dom'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { AnimatePresence, motion } from 'framer-motion'
import { api, personImageUrl } from '../api/client'
import type { SubjectBrief, Work } from '../api/types'
import { followRows } from '../lib/board'
import { COLLECTION_LABEL, epNumber, seasonLabel, subjectLine } from '../lib/format'
import { EXIT, SPRING } from '../lib/motion'
import { homeQuery, seriesListQuery, subjectSearchQuery } from '../lib/pageQueries'
import { SECTIONS } from '../pages/settings/SettingsLayout'
import { Icon } from './Icon'
import type { IconName } from './Icon'
import { Lights } from './Lights'
import { Poster } from './Poster'
import { useSubject } from './SubjectSheet'

type Item = {
  key: string
  group: string
  to: string
  title: string
  sub?: string
  icon?: IconName
  cover?: string
  round?: boolean
  work?: Work
  /** 库外的番：打开简介，不换页 */
  subject?: SubjectBrief
}

const PAGES: { title: string; to: string; icon: IconName }[] = [
  { title: '首页', to: '/', icon: 'home' },
  { title: '媒体库', to: '/library', icon: 'library' },
  { title: '下载', to: '/tasks', icon: 'tasks' },
  { title: '日志', to: '/logs', icon: 'logs' },
  ...SECTIONS.map((s) => ({ title: `设置 · ${s.label}`, to: `/settings/${s.key}`, icon: 'settings' as const })),
]

const workItem = (work: Work, group: string): Item => ({
  key: `work-${work.id}`,
  group,
  to: `/works/${work.id}`,
  title: work.titleCn,
  sub: [seasonLabel(work.season, work.year), work.collection && COLLECTION_LABEL[work.collection]].filter(Boolean).join(' · '),
  cover: work.coverUrl,
  work,
})

function useItems(keyword: string): { items: Item[]; busy: boolean; error?: Error } {
  const on = keyword !== ''
  const works = useQuery({
    queryKey: ['works', 'finder', keyword],
    queryFn: () => api.works({ q: keyword, limit: 9 }),
    placeholderData: keepPreviousData,
    enabled: on,
  })
  const people = useQuery({
    queryKey: ['people', 'search', keyword],
    queryFn: () => api.searchPeople(keyword),
    placeholderData: keepPreviousData,
    enabled: on,
  })
  const series = useQuery({ ...seriesListQuery(), enabled: on })
  const home = useQuery({ ...homeQuery(), enabled: !on })
  // 本地的一打字就有；bgm 等停下来再搜，免得每敲一个字发一次请求
  const [settled, setSettled] = useState('')
  useEffect(() => {
    const t = window.setTimeout(() => setSettled(keyword), 300)
    return () => window.clearTimeout(t)
  }, [keyword])
  const waiting = keyword.length > 1 && keyword !== settled
  const bgm = useQuery({ ...subjectSearchQuery(keyword), enabled: keyword.length > 1 && !waiting })

  const items = useMemo(() => {
    if (!on) {
      const rows = home.data ? followRows(home.data).slice(0, 6) : []
      return rows.map((r) => workItem(r.work, '在追'))
    }
    const needle = keyword.toLowerCase()
    const found = works.data?.works ?? []
    const out = found.slice(0, 8).map((w) => workItem(w, '番'))
    if (found.length > 8) {
      out.push({ key: 'all', group: '番', to: `/library?q=${encodeURIComponent(keyword)}`, title: '在媒体库里看全部', icon: 'library' })
    }
    for (const s of series.data?.series ?? []) {
      if (!s.name.toLowerCase().includes(needle) && !s.works.some((w) => w.titleCn.toLowerCase().includes(needle))) continue
      out.push({
        key: `series-${s.id}`,
        group: '系列',
        to: `/series/${s.id}`,
        title: s.name,
        sub: `${s.works.length} 部`,
        cover: s.works[0]?.coverUrl,
      })
    }
    for (const p of (people.data?.people ?? []).slice(0, 6)) {
      out.push({
        key: `person-${p.id}`,
        group: '人物',
        to: `/people/${p.id}`,
        title: p.name,
        sub: p.tags.join('、'),
        cover: personImageUrl(p.id),
        round: true,
      })
    }
    for (const p of PAGES) {
      if (p.title.toLowerCase().includes(needle)) out.push({ key: p.to, group: '页面', ...p })
    }
    const outside = (bgm.data?.subjects ?? []).filter((s) => !found.some((w) => w.id === s.workId))
    for (const s of outside.slice(0, 5)) {
      out.push({
        key: `subject-${s.bgmId}`,
        group: 'bgm 上的番',
        to: s.workId ? `/works/${s.workId}` : '',
        title: s.title,
        sub: s.workId ? '已在库' : subjectLine(s),
        cover: s.cover,
        subject: s.workId ? undefined : s,
      })
    }
    out.push({
      key: 'more',
      group: '没找到？',
      to: `/library?q=${encodeURIComponent(keyword)}&more=1`,
      title: `在 bgm 和蜜柑搜索「${keyword}」`,
      icon: 'search',
    })
    if (people.data && !people.data.imported) {
      out.push({
        key: 'import',
        group: '没找到？',
        to: '/settings/sources',
        title: people.data.importing ? '正在导入人物数据' : '还没导入人物数据，去导入',
        icon: 'person',
      })
    }
    return out
  }, [on, keyword, home.data, works.data, people.data, series.data, bgm.data])

  return {
    items,
    busy: on && (works.isFetching || people.isFetching || waiting || bgm.isFetching),
    error: (on ? (works.error ?? people.error ?? series.error ?? bgm.error) : null) ?? undefined,
  }
}

/** 哪个页面都能按 ⌘K 或 / 打开：番、系列、人物、页面和设置一起找，能看的直接播；库里没有的从 bgm 找。 */
export function Finder({ open, onClose }: { open: boolean; onClose: () => void }) {
  const openSubject = useSubject()
  // 等搜索收完再打开简介：两层同时在，会抢焦点和滚动锁
  const next = useRef<SubjectBrief | null>(null)
  const afterClose = () => {
    if (next.current) openSubject(next.current)
    next.current = null
  }
  return createPortal(
    <AnimatePresence onExitComplete={afterClose}>
      {open && <Panel onClose={onClose} onSubject={(s) => (next.current = s)} />}
    </AnimatePresence>,
    document.body,
  )
}

function Panel({ onClose, onSubject }: { onClose: () => void; onSubject: (s: SubjectBrief) => void }) {
  const navigate = useNavigate()
  const id = useId()
  const input = useRef<HTMLInputElement>(null)
  const list = useRef<HTMLDivElement>(null)
  const [q, setQ] = useState('')
  const [keyword, setKeyword] = useState('')
  const [composing, setComposing] = useState(false)
  const [active, setActive] = useState('') // 记的是哪一项，不是第几项：后到的结果会插到前面
  const { items, busy, error } = useItems(keyword)
  const current = items.length ? Math.max(0, items.findIndex((i) => i.key === active)) : -1

  useEffect(() => {
    if (composing) return // 拼音还没选字
    const next = q.trim()
    const t = window.setTimeout(() => {
      setKeyword(next)
      setActive('')
    }, next ? 180 : 0)
    return () => window.clearTimeout(t)
  }, [q, composing])

  useEffect(() => {
    const before = document.activeElement as HTMLElement | null
    const overflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    input.current?.focus()
    return () => {
      document.body.style.overflow = overflow
      before?.focus({ preventScroll: true })
    }
  }, [])

  const go = (to: string) => {
    onClose()
    navigate(to)
  }
  const open = (item: Item | undefined, play: boolean) => {
    if (!item) return
    if (item.subject) {
      onSubject(item.subject)
      onClose()
      return
    }
    const file = item.work?.lights.playFile
    go(play && file ? `/play/${file}` : item.to)
  }

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.nativeEvent.isComposing || e.keyCode === 229) return
    if (e.key === 'Escape') {
      e.stopPropagation()
      onClose()
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (items.length === 0) return
      const next = (current + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length
      setActive(items[next].key)
      list.current?.querySelector(`#${CSS.escape(`${id}-${next}`)}`)?.scrollIntoView({ block: 'nearest' })
    } else if (e.key === 'Enter') {
      e.preventDefault()
      open(items[current], e.metaKey || e.ctrlKey)
    } else if (e.key === 'Tab') {
      e.preventDefault() // 焦点一直在输入框里，用上下键选
    }
  }

  return (
    <div className="finder" role="dialog" aria-modal="true" aria-label="搜索" onKeyDown={onKeyDown}>
      <motion.div
        className="finder__backdrop"
        initial={{ opacity: 0 }}
        animate={{ opacity: 1 }}
        exit={{ opacity: 0 }}
        transition={EXIT.sheet}
        onClick={onClose}
      />
      <motion.div
        className="finder__panel"
        initial={{ opacity: 0, y: -14, scale: 0.98 }}
        animate={{ opacity: 1, y: 0, scale: 1 }}
        exit={{ opacity: 0, y: -8, transition: EXIT.menu }}
        transition={SPRING.menu}
      >
        <div className="finder__bar">
          <Icon name="search" size={20} />
          <input
            ref={input}
            className="finder__input"
            type="text"
            role="combobox"
            aria-label="搜索番、系列、人物和设置"
            aria-expanded="true"
            aria-controls={`${id}-list`}
            aria-activedescendant={items.length ? `${id}-${current}` : undefined}
            placeholder="番、声优、系列、设置"
            autoComplete="off"
            enterKeyHint="go"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            onCompositionStart={() => setComposing(true)}
            onCompositionEnd={() => setComposing(false)}
          />
          {busy && <span className="finder__busy" aria-hidden />}
          <button type="button" className="icon-btn" aria-label="关闭" onClick={onClose}>
            <Icon name="close" />
          </button>
        </div>
        <div className="finder__list" id={`${id}-list`} role="listbox" aria-label="结果" ref={list}>
          {items.map((item, i) => (
            <div key={item.key} role="presentation">
              {item.group !== items[i - 1]?.group && (
                <p className="finder__group" role="presentation">
                  {item.group}
                </p>
              )}
              <div
                id={`${id}-${i}`}
                role="option"
                aria-selected={i === current}
                className="finder__item"
                onPointerMove={() => i !== current && setActive(item.key)}
                onClick={() => open(item, false)}
              >
                {item.icon ? (
                  <span className="finder__icon">
                    <Icon name={item.icon} />
                  </span>
                ) : (
                  <Poster
                    src={item.cover}
                    title={item.title}
                    accent={item.work?.accentColor}
                    className={`finder__cover ${item.round ? 'finder__cover--round' : ''}`}
                  />
                )}
                <span className="finder__text">
                  <span className="finder__title clamp-1">{item.title}</span>
                  {item.sub && <span className="finder__sub clamp-1">{item.sub}</span>}
                </span>
                {item.work && <Lights lights={item.work.lights} className="finder__lights" />}
                {!!item.work?.lights.playFile && (
                  <button
                    type="button"
                    tabIndex={-1}
                    className="playbtn"
                    aria-label={`播放第 ${epNumber(item.work.lights.playEp)} 话`}
                    onClick={(e) => {
                      e.stopPropagation()
                      open(item, true)
                    }}
                  >
                    <Icon name="play" size={16} />
                    <span className="num">{epNumber(item.work.lights.playEp)}</span>
                  </button>
                )}
              </div>
            </div>
          ))}
          {error && <p className="finder__error">{error.message}</p>}
        </div>
      </motion.div>
    </div>
  )
}
