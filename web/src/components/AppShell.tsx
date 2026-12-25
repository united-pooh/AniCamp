import { useEffect, useRef } from 'react'
import { NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { motion } from 'framer-motion'
import { api } from '../api/client'
import { useAuth } from '../lib/auth'
import { SPRING } from '../lib/motion'
import { Icon } from './Icon'
import type { IconName } from './Icon'
import { PageBoundary } from './PageBoundary'
import { useToast } from './Toast'

const NAV: { to: string; label: string; icon: IconName; end?: boolean }[] = [
  { to: '/', label: '首页', icon: 'home', end: true },
  { to: '/library', label: '媒体库', icon: 'library' },
  { to: '/tasks', label: '任务', icon: 'tasks' },
  { to: '/logs', label: '日志', icon: 'logs' },
  { to: '/settings', label: '设置', icon: 'settings' },
]

export function AppShell() {
  const { user } = useAuth()
  const navigate = useNavigate()
  const location = useLocation()
  const toast = useToast()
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
      {/* layoutScroll + position: fixed：底块的位移不把页面滚动量算进去 */}
      <motion.aside layoutScroll className="sidebar" aria-label="主导航">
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
                  {isActive && (
                    <motion.span layoutId="nav" layoutDependency={item.to} className="navitem__thumb" transition={SPRING.select} aria-hidden />
                  )}
                  <Icon name={item.icon} />
                  <span>{item.label}</span>
                  {item.to === '/tasks' && activeCount > 0 && (
                    <span className="navitem__badge mono">{activeCount}</span>
                  )}
                </>
              )}
            </NavLink>
          ))}
        </nav>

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
      </motion.aside>

      <main className="main">
        <PageBoundary resetKey={location.key}>
          <Outlet />
        </PageBoundary>
      </main>

      <motion.nav layoutScroll className="tabbar" aria-label="主导航（手机）">
        {NAV.map((item) => (
          <NavLink
            key={item.to}
            to={item.to}
            end={item.end}
            className={({ isActive }) => `tabitem ${isActive ? 'tabitem--active' : ''}`}
          >
            {({ isActive }) => (
              <>
                {isActive && (
                  <motion.span layoutId="tab" layoutDependency={item.to} className="tabitem__thumb" transition={SPRING.select} aria-hidden />
                )}
                <Icon name={item.icon} size={20} />
                <span>{item.label}</span>
                {item.to === '/tasks' && activeCount > 0 && <span className="tabitem__dot" aria-hidden />}
              </>
            )}
          </NavLink>
        ))}
      </motion.nav>
    </div>
  )
}
