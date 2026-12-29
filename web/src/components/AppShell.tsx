import { useCallback, useEffect, useRef, useState } from 'react'
import { Link, NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import { AnimatePresence } from 'framer-motion'
import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import { useAuth } from '../lib/auth'
import type { ChatState } from '../lib/chat'
import { Assistant } from './Assistant'
import { Finder } from './Finder'
import { Icon } from './Icon'
import type { IconName } from './Icon'
import { Logo } from './Logo'
import { PageBoundary } from './PageBoundary'
import { PortalMenu } from './PortalMenu'
import { Sheet } from './Sheet'
import { ThumbTrail } from './ThumbTrail'
import { useToast } from './Toast'

type NavLinkItem = { to: string; label: string; icon: IconName; end?: boolean }

const NAV: NavLinkItem[] = [
  { to: '/', label: '首页', icon: 'home', end: true },
  { to: '/library', label: '媒体库', icon: 'library' },
  { to: '/tasks', label: '下载', icon: 'tasks' },
]
// 不常去的放在侧栏底部，手机上收进「更多」
const MORE: NavLinkItem[] = [
  { to: '/logs', label: '日志', icon: 'logs' },
  { to: '/settings', label: '设置', icon: 'settings' },
]

const OPEN_KEY = 'assistant.open'

/** 助手开没开：刷新、看完视频回来还是原样。只有管理员有助手；⌘J / Ctrl+J 随时开关。 */
function useAssistant(isAdmin: boolean) {
  const { data } = useQuery({ queryKey: ['assistant'], queryFn: api.assistantConfig, enabled: isAdmin })
  const [open, setOpen] = useState(() => sessionStorage.getItem(OPEN_KEY) === '1')
  const [state, setState] = useState<ChatState>('idle')
  const toggle = useCallback((next: boolean) => {
    setOpen(next)
    sessionStorage.setItem(OPEN_KEY, next ? '1' : '')
  }, [])
  const side = useRef<HTMLButtonElement>(null)
  const tab = useRef<HTMLButtonElement>(null)
  // 关掉后焦点回到入口；侧栏和标签栏同一时间只显示一个，没显示的那个接不到焦点
  const close = useCallback(() => {
    toggle(false)
    side.current?.focus({ preventScroll: true })
    tab.current?.focus({ preventScroll: true })
  }, [toggle])
  useEffect(() => {
    if (!isAdmin) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key.toLowerCase() !== 'j' || !(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey) return
      e.preventDefault()
      if (open) close()
      else toggle(true)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [isAdmin, open, close, toggle])
  return { ready: isAdmin, configured: data && !!data.model, open: isAdmin && open, toggle, close, setState, side, tab, waiting: state === 'waiting' && !open }
}

/** ⌘K / Ctrl+K 随时能开；/ 只在没有输入框占着焦点时开 */
function useFinder() {
  const [open, setOpen] = useState(false)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key.toLowerCase() === 'k' && (e.metaKey || e.ctrlKey)) {
        e.preventDefault()
        setOpen((v) => !v)
      } else if (e.key === '/' && !e.metaKey && !e.ctrlKey && !e.altKey) {
        const at = document.activeElement as HTMLElement | null
        if (at?.matches('input, textarea, select') || at?.isContentEditable || document.querySelector('.sheet')) return
        e.preventDefault()
        setOpen(true)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
  const show = useCallback(() => setOpen(true), [])
  const hide = useCallback(() => setOpen(false), [])
  return { open, show, hide }
}

function NavItem({ item, badge }: { item: NavLinkItem; badge?: number }) {
  return (
    <NavLink to={item.to} end={item.end} className={({ isActive }) => `navitem ${isActive ? 'navitem--active' : ''}`}>
      {({ isActive }) => (
        <>
          {isActive && <span className="navitem__thumb" data-thumb aria-hidden />}
          <Icon name={item.icon} size={22} />
          <span>{item.label}</span>
          {!!badge && <span className="navitem__badge num">{badge}</span>}
        </>
      )}
    </NavLink>
  )
}

function UserMenu({ name }: { name: string }) {
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const button = useRef<HTMLButtonElement>(null)
  return (
    <>
      <button
        ref={button}
        type="button"
        className="avatar"
        aria-label={`${name} 的菜单`}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        {name.slice(0, 1).toUpperCase()}
      </button>
      <AnimatePresence>
        {open && (
          <PortalMenu label={`${name} 的菜单`} anchor={button} onClose={() => setOpen(false)}>
            <p className="menu__label">{name}</p>
            <button
              type="button"
              role="menuitem"
              onClick={async () => {
                await api.logout()
                navigate('/login')
              }}
            >
              退出登录
            </button>
          </PortalMenu>
        )}
      </AnimatePresence>
    </>
  )
}

export function AppShell() {
  const { user } = useAuth()
  const navigate = useNavigate()
  const location = useLocation()
  const toast = useToast()
  const assistant = useAssistant(user?.isAdmin ?? false)
  const finder = useFinder()
  const [more, setMore] = useState(false)
  const { data: taskData } = useQuery({
    queryKey: ['tasks', 'active'],
    queryFn: () => api.tasks(),
    refetchInterval: 3000,
  })
  const failedCount = (taskData?.tasks ?? []).filter((t) => t.status === 'failed').length
  const activeCount = (taskData?.tasks ?? []).filter(
    (t) => t.status === 'downloading' || t.status === 'waiting',
  ).length

  // 下发时不等结果，所以之后失败了要在这里告诉用户
  const knownFailed = useRef<Set<number> | null>(null)
  useEffect(() => {
    if (!taskData) return
    const failed = taskData.tasks.filter((t) => t.status === 'failed')
    const fresh = knownFailed.current ? failed.filter((t) => !knownFailed.current!.has(t.id)) : []
    knownFailed.current = new Set(failed.map((t) => t.id))
    if (fresh.length === 0) return
    const text = fresh.length === 1 ? `${fresh[0].logicalName} 下载失败` : `${fresh.length} 个任务下载失败`
    toast.push(text, 'error', { label: '查看', onClick: () => navigate('/tasks') })
  }, [taskData, toast, navigate])

  const inMore = MORE.some((m) => location.pathname.startsWith(m.to))

  return (
    <div className={`shell ${assistant.open ? 'shell--chat' : ''}`}>
      <aside className="sidebar" aria-label="主导航">
        <Link className="sidebar__brand" to="/" aria-label="AniCamp">
          <Logo size={38} />
        </Link>

        <nav className="sidebar__nav">
          {NAV.map((item) => (
            <NavItem key={item.to} item={item} badge={item.to === '/tasks' ? activeCount : 0} />
          ))}
          <button type="button" className="navitem" aria-keyshortcuts="Meta+K Control+K /" onClick={finder.show}>
            <Icon name="search" size={22} />
            <span>搜索</span>
          </button>
          <span className="sidebar__gap" />
          {assistant.ready && (
            <button
              ref={assistant.side}
              type="button"
              className="navitem sidebar__assistant"
              aria-expanded={assistant.open}
              aria-keyshortcuts="Meta+J Control+J"
              onClick={() => assistant.toggle(!assistant.open)}
            >
              <Icon name="chat" size={22} />
              <span>助手</span>
              {assistant.waiting && <span className="navitem__badge navitem__badge--dot" role="status" aria-label="待确认" />}
            </button>
          )}
          {MORE.map((item) => (
            <NavItem key={item.to} item={item} />
          ))}
          <ThumbTrail jelly />
        </nav>

        <UserMenu name={user?.username ?? ''} />
      </aside>

      <main className="main">
        <PageBoundary resetKey={location.key}>
          <Outlet />
        </PageBoundary>
      </main>

      <nav className="tabbar" aria-label="主导航（手机）">
        {NAV.map((item) => (
          <NavLink
            key={item.to}
            to={item.to}
            end={item.end}
            className={({ isActive }) => `tabitem ${isActive ? 'tabitem--active' : ''}`}
          >
            {({ isActive }) => (
              <>
                {isActive && <span className="tabitem__thumb" data-thumb aria-hidden />}
                <Icon name={item.icon} size={22} />
                <span>{item.label}</span>
                {item.to === '/tasks' && activeCount > 0 && <span className="tabitem__dot" aria-hidden />}
              </>
            )}
          </NavLink>
        ))}
        <button type="button" className="tabitem" onClick={finder.show}>
          <Icon name="search" size={22} />
          <span>搜索</span>
        </button>
        <button
          ref={assistant.tab}
          type="button"
          className={`tabitem ${inMore ? 'tabitem--active' : ''}`}
          aria-haspopup="dialog"
          onClick={() => setMore(true)}
        >
          {inMore && <span className="tabitem__thumb" data-thumb aria-hidden />}
          <Icon name="more" size={22} />
          <span>更多</span>
          {assistant.waiting && <span className="tabitem__dot" aria-hidden />}
        </button>
        <ThumbTrail jelly />
      </nav>

      <Sheet open={more} onClose={() => setMore(false)} title={user?.username ?? '更多'} centered={false}>
        <div className="morelist">
          {assistant.ready && (
            <button
              type="button"
              onClick={() => {
                setMore(false)
                assistant.toggle(true)
              }}
            >
              <Icon name="chat" size={20} />
              助手
              {assistant.waiting && <span className="morelist__note">待确认</span>}
            </button>
          )}
          {MORE.map((item) => (
            <Link key={item.to} to={item.to} onClick={() => setMore(false)}>
              <Icon name={item.icon} size={20} />
              {item.label}
            </Link>
          ))}
          <button
            type="button"
            onClick={async () => {
              await api.logout()
              navigate('/login')
            }}
          >
            <Icon name="logout" size={20} />
            退出登录
          </button>
        </div>
      </Sheet>

      <Finder open={finder.open} onClose={finder.hide} />
      {assistant.ready && (
        <Assistant
          open={assistant.open}
          configured={assistant.configured}
          failedTasks={failedCount}
          onClose={assistant.close}
          onState={assistant.setState}
        />
      )}
    </div>
  )
}
