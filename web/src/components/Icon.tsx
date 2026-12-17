export type IconName =
  | 'home'
  | 'library'
  | 'series'
  | 'tasks'
  | 'settings'
  | 'play'
  | 'plus'
  | 'check'
  | 'search'
  | 'logout'

const PATHS: Record<IconName, string> = {
  home: 'M3 10.5 12 3l9 7.5M5.5 9.5V20a1 1 0 0 0 1 1h4v-6h3v6h4a1 1 0 0 0 1-1V9.5',
  library: 'M4 4h6v16H4zM14 4h6v16h-6z',
  series: 'M4 6h16M4 12h16M4 18h10',
  tasks: 'M12 3v12m0 0 4.5-4.5M12 15l-4.5-4.5M4 20h16',
  settings:
    'M12 15.5a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7Zm8-3.5a8 8 0 0 1-.1 1l2 1.6-2 3.4-2.3-.9a8 8 0 0 1-1.7 1l-.4 2.4h-4l-.4-2.4a8 8 0 0 1-1.7-1l-2.3.9-2-3.4 2-1.6a8 8 0 0 1 0-2l-2-1.6 2-3.4 2.3.9a8 8 0 0 1 1.7-1L10.6 1h4l.4 2.4a8 8 0 0 1 1.7 1l2.3-.9 2 3.4-2 1.6c.1.3.1.7.1 1Z',
  play: 'M7 4.5v15l12-7.5-12-7.5Z',
  plus: 'M12 5v14M5 12h14',
  check: 'M4.5 12.5 10 18 19.5 6.5',
  search: 'M11 19a8 8 0 1 0 0-16 8 8 0 0 0 0 16Zm10 2-4.5-4.5',
  logout: 'M15 4h3a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-3M10 17l5-5-5-5M15 12H3',
}

export function Icon({ name, size = 18 }: { name: IconName; size?: number }) {
  return (
    <svg
      className="icon"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.7"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <path d={PATHS[name]} />
    </svg>
  )
}
