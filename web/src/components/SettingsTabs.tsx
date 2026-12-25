import { NavLink } from 'react-router-dom'

const TABS = [
  { to: '/settings', label: '通用', end: true },
  { to: '/settings/ffmpeg', label: 'FFmpeg' },
]

/** 设置分页：通用 / FFmpeg。 */
export function SettingsTabs() {
  return (
    <nav className="pills settings__tabs" aria-label="设置分页">
      {TABS.map((t) => (
        <NavLink key={t.to} to={t.to} end={t.end} className={({ isActive }) => `pill ${isActive ? 'pill--active' : ''}`}>
          {t.label}
        </NavLink>
      ))}
    </nav>
  )
}
