import { NavLink, Outlet, useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import { useAuth } from '../lib/auth'
import { Icon } from './Icon'
import type { IconName } from './Icon'

const NAV: { to: string; label: string; icon: IconName; end?: boolean }[] = [
  { to: '/', label: '首页', icon: 'home', end: true },
  { to: '/library', label: '媒体库', icon: 'library' },
  { to: '/series', label: '系列', icon: 'series' },
  { to: '/tasks', label: '任务', icon: 'tasks' },
  { to: '/settings', label: '设置', icon: 'settings' },
]

export function AppShell() {
  const { user } = useAuth()
  const navigate = useNavigate()
  const { data: taskData } = useQuery({
    queryKey: ['tasks', 'active'],
    queryFn: () => api.tasks(),
    refetchInterval: 3000,
  })
  const activeCount = (taskData?.tasks ?? []).filter(
    (t) => t.status === 'downloading' || t.status === 'waiting',
  ).length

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
              <Icon name={item.icon} />
              <span>{item.label}</span>
              {item.to === '/tasks' && activeCount > 0 && (
                <span className="navitem__badge mono">{activeCount}</span>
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
      </aside>

      <main className="main">
        <Outlet />
      </main>

      <nav className="tabbar" aria-label="主导航（手机）">
        {NAV.map((item) => (
          <NavLink
            key={item.to}
            to={item.to}
            end={item.end}
            className={({ isActive }) => `tabitem ${isActive ? 'tabitem--active' : ''}`}
          >
            <Icon name={item.icon} size={20} />
            <span>{item.label}</span>
            {item.to === '/tasks' && activeCount > 0 && <span className="tabitem__dot" aria-hidden />}
          </NavLink>
        ))}
      </nav>
    </div>
  )
}
