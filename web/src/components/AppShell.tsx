import { useCallback, useEffect, useRef, useState } from 'react'
import { NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import { useAuth } from '../lib/auth'
import type { ChatState } from '../lib/chat'
import { Assistant } from './Assistant'
import { Icon } from './Icon'
import type { IconName } from './Icon'
import { PageBoundary } from './PageBoundary'
import { ThumbTrail } from './ThumbTrail'
import { useToast } from './Toast'

const NAV: { to: string; label: string; icon: IconName; end?: boolean }[] = [
  { to: '/', label: '首页', icon: 'home', end: true },
  { to: '/library', label: '媒体库', icon: 'library' },
  { to: '/tasks', label: '任务', icon: 'tasks' },
  { to: '/logs', label: '日志', icon: 'logs' },
  { to: '/settings', label: '设置', icon: 'settings' },
]

const OPEN_KEY = 'assistant.open'

/** 助手开没开：刷新、看完视频回来还是原样。没设置模型或不是管理员时没有助手。 */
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
  return { ready: isAdmin && !!data?.model, open, toggle, close, setState, side, tab, waiting: state === 'waiting' && !open }
}

export function AppShell() {
  const { user } = useAuth()
  const navigate = useNavigate()
  const location = useLocation()
  const toast = useToast()
  const assistant = useAssistant(user?.isAdmin ?? false)
  const { data: taskData } = useQuery({
    queryKey: ['tasks', 'active'],
    queryFn: () => api.tasks(),
    refetchInterval: 3000,
  })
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

  return (
    <div className="shell">
      <aside className="sidebar" aria-label="主导航">
        <div className="sidebar__brand">
          <span className="brand__mark" aria-hidden />
          <span className="brand__name">AniCamp</span>
        </div>

        <nav className="sidebar__nav">
          {NAV.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              end={item.end}
              className={({ isActive }) => `navitem ${isActive ? 'navitem--active' : ''}`}
            >
              {({ isActive }) => (
                <>
                  {isActive && <span className="navitem__thumb" data-thumb aria-hidden />}
                  <Icon name={item.icon} />
                  <span>{item.label}</span>
                  {item.to === '/tasks' && activeCount > 0 && (
                    <span className="navitem__badge mono">{activeCount}</span>
                  )}
                </>
              )}
            </NavLink>
          ))}
          <ThumbTrail jelly />
        </nav>

        {assistant.ready && (
          <button
            ref={assistant.side}
            type="button"
            className="navitem sidebar__assistant"
            aria-expanded={assistant.open}
            onClick={() => assistant.toggle(!assistant.open)}
          >
            <Icon name="chat" />
            <span>助手</span>
            {assistant.waiting && <span className="navitem__badge">待确认</span>}
          </button>
        )}

        <div className="sidebar__foot">
          <div className="userchip">
            <span className="userchip__avatar" aria-hidden>
              {user?.username.slice(0, 1).toUpperCase()}
            </span>
            <span className="userchip__name">{user?.username}</span>
          </div>
          <button
            type="button"
            className="icon-btn"
            aria-label="退出登录"
            data-tip="退出登录"
            data-tip-align="end"
            onClick={async () => {
              await api.logout()
              navigate('/login')
            }}
          >
            <Icon name="logout" />
          </button>
        </div>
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
                <Icon name={item.icon} size={20} />
                <span>{item.label}</span>
                {item.to === '/tasks' && activeCount > 0 && <span className="tabitem__dot" aria-hidden />}
              </>
            )}
          </NavLink>
        ))}
        {assistant.ready && (
          <button
            ref={assistant.tab}
            type="button"
            className="tabitem"
            aria-expanded={assistant.open}
            onClick={() => assistant.toggle(true)}
          >
            <Icon name="chat" size={20} />
            <span>助手</span>
            {assistant.waiting && <span className="tabitem__dot" aria-hidden />}
          </button>
        )}
        <ThumbTrail jelly />
      </nav>

      {assistant.ready && <Assistant open={assistant.open} onClose={assistant.close} onState={assistant.setState} />}
    </div>
  )
}
