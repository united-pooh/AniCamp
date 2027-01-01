export type IconName =
  | 'home'
  | 'library'
  | 'tasks'
  | 'logs'
  | 'settings'
  | 'play'
  | 'plus'
  | 'check'
  | 'search'
  | 'logout'
  | 'more'
  | 'refresh'
  | 'person'
  | 'series'
  | 'heart'
  | 'volume'
  | 'mute'
  | 'fullscreen'
  | 'fullscreen-exit'
  | 'trash'
  | 'arrow-up'
  | 'arrow-down'
  | 'chevron-down'
  | 'chevron-left'
  | 'chevron-right'
  | 'close'
  | 'pause'
  | 'back-10'
  | 'forward-10'
  | 'match-case'
  | 'whole-word'
  | 'regex'
  | 'chat-plus'
  | 'collapse-right'
  | 'stop'
  | 'translate'
  | 'text'
  | 'recap'
  | 'sparkle'
  | 'moon'
  | 'link'
  | 'alert'
  | 'database'

const PATHS: Record<IconName, string> = {
  home: 'M3 10.5 12 3l9 7.5M5.5 9.5V20a1 1 0 0 0 1 1h4v-6h3v6h4a1 1 0 0 0 1-1V9.5',
  library: 'M4 4h5v16H4zM9 4h5v16H9zM14.6 5.3l4.3-1.1 3.4 14.6-4.3 1.1z',
  tasks: 'M12 3v12m0 0 4.5-4.5M12 15l-4.5-4.5M4 20h16',
  logs: 'M4 5h16v14H4zM7.5 10l2.5 2-2.5 2M12.5 15h4',
  settings:
    'M10.1 5.2 10.4 2.5h3.2l.3 2.7 1.6.6 2-1.6 2.3 2.3-1.6 2 .6 1.6 2.7.3v3.2l-2.7.3-.6 1.6 1.6 2-2.3 2.3-2-1.6-1.6.6-.3 2.7h-3.2l-.3-2.7-1.6-.6-2 1.6-2.3-2.3 1.6-2-.6-1.6-2.7-.3v-3.2l2.7-.3.6-1.6-1.6-2 2.3-2.3 2 1.6zM15 12a3 3 0 1 1-6 0 3 3 0 0 1 6 0Z',
  play: 'M7 4.5v15l12-7.5-12-7.5Z',
  volume: 'M4 9v6h4l5 4V5L8 9H4ZM16.2 9.2a4 4 0 0 1 0 5.6M18.8 6.6a7.6 7.6 0 0 1 0 10.8',
  mute: 'M4 9v6h4l5 4V5L8 9H4Zm16 0-5 6m0-6 5 6',
  fullscreen: 'M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5',
  'fullscreen-exit': 'M9 4v5H4M15 4v5h5M9 20v-5H4M15 20v-5h5',
  plus: 'M12 5v14M5 12h14',
  trash: 'M4 7h16M9 7V4h6v3M6.5 7l.8 13h9.4l.8-13M10 11v5M14 11v5',
  'arrow-up': 'M12 20V5m0 0-6 6m6-6 6 6',
  'arrow-down': 'M12 4v15m0 0 6-6m-6 6-6-6',
  'chevron-down': 'M6.5 9.5 12 15l5.5-5.5',
  'chevron-left': 'M14.5 6 8.5 12l6 6',
  'chevron-right': 'M9.5 6l6 6-6 6',
  close: 'M6 6l12 12M18 6 6 18',
  pause: 'M7 5h3v14H7zM14 5h3v14h-3z',
  // 带「10」的环形箭头：后退 / 前进 10 秒
  'back-10':
    'M4 5v4.5h4.5M4.4 9.3A8.5 8.5 0 1 1 3.5 13M8.7 11.4l1.6-1v5.4M14.1 10.4a1.5 1.5 0 0 1 1.5 1.5v2.4a1.5 1.5 0 0 1-3 0v-2.4a1.5 1.5 0 0 1 1.5-1.5Z',
  'forward-10':
    'M20 5v4.5h-4.5M19.6 9.3A8.5 8.5 0 1 0 20.5 13M8.7 11.4l1.6-1v5.4M14.1 10.4a1.5 1.5 0 0 1 1.5 1.5v2.4a1.5 1.5 0 0 1-3 0v-2.4a1.5 1.5 0 0 1 1.5-1.5Z',
  // 搜索选项：Aa、ab 加方括号、.*
  'match-case': 'M2.5 18 7 6l4.5 12M4 14h6M21 11.5V18M21 14.75a3 3 0 1 1-6 0 3 3 0 0 1 6 0Z',
  'whole-word':
    'M9.75 8.25v5.5M9.75 11a2.75 2.75 0 1 1-5.5 0 2.75 2.75 0 0 1 5.5 0ZM14.25 4.5v9.25M19.75 11a2.75 2.75 0 1 1-5.5 0 2.75 2.75 0 0 1 5.5 0ZM3 16.5v3h18v-3',
  regex: 'M5.5 17.25h1.25v1.25H5.5zM15 5v10M10.7 7.5l8.6 5M19.3 7.5l-8.6 5',
  check: 'M4.5 12.5 10 18 19.5 6.5',
  search: 'M11 19a8 8 0 1 0 0-16 8 8 0 0 0 0 16Zm10 2-4.5-4.5',
  more: 'M5 12h.01M12 12h.01M19 12h.01',
  refresh: 'M20 11a8 8 0 0 0-14.3-4L4 9m0-5v5h5M4 13a8 8 0 0 0 14.3 4l1.7-2m0 5v-5h-5',
  person: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8Zm-7.5 9a7.5 7.5 0 0 1 15 0',
  series: 'M4 8h11v12H4zM8 8V4h12v12h-5',
  heart: 'M12 20.3 4.6 12.9a4.9 4.9 0 0 1 6.9-6.9l.5.5.5-.5a4.9 4.9 0 0 1 6.9 6.9z',
  'chat-plus': 'M4 5.5h16v11H11l-4.5 3.5v-3.5H4zM12 8.2v5.6M9.2 11h5.6',
  'collapse-right': 'M6 6l6 6-6 6M13 6l6 6-6 6',
  stop: 'M7.5 7.5h9v9h-9z',
  translate: 'M3 6h9M7.5 3.8V6M10.6 6c-.8 3.7-3.2 6.5-7 8.2M5 9c1.2 2.3 3 4 5.5 5.1M12.5 20.5l4-10 4 10M13.9 17h5.2',
  text: 'M4 6h16M4 12h16M4 18h10',
  recap: 'M4.3 14a8 8 0 1 0 1.7-7.4L4 8.7M4 4v4.7h4.7M12 8v4.2l3 1.8',
  sparkle: 'M11 4l1.9 5.1L18 11l-5.1 1.9L11 18l-1.9-5.1L4 11l5.1-1.9zM19 16v4M17 18h4',
  moon: 'M20 14.2A8.3 8.3 0 0 1 9.8 4 8.3 8.3 0 1 0 20 14.2Z',
  link: 'M10 14a4 4 0 0 0 5.7 0l3-3A4 4 0 0 0 13 5.3l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1',
  alert: 'M12 4 2.8 20h18.4zM12 10v4.5M12 17.2h.01',
  database: 'M5 6c0-1.7 3.1-3 7-3s7 1.3 7 3-3.1 3-7 3-7-1.3-7-3ZM5 6v12c0 1.7 3.1 3 7 3s7-1.3 7-3V6M5 12c0 1.7 3.1 3 7 3s7-1.3 7-3',
  logout: 'M15 4h3a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-3M10 17l5-5-5-5M15 12H3',
}

const SOLID = new Set<IconName>(['play', 'stop'])

/**
 * 图标只有三档：16 跟在文字旁边，20 是大按钮和只有图标的按钮，24 是导航和播放器。
 * 线条不跟着图标放大，三档画出来都是 1.5px 粗，放在一起才像同一套。
 */
export type IconSize = 16 | 20 | 24

const STROKE = 1.5
const SIDE: Record<IconSize, string> = { 16: 'var(--icon-sm)', 20: 'var(--icon)', 24: 'var(--icon-lg)' }

export function Icon({ name, size = 20, filled = SOLID.has(name) }: { name: IconName; size?: IconSize; filled?: boolean }) {
  return (
    <svg
      className="icon"
      style={{ width: SIDE[size], height: SIDE[size] }}
      viewBox="0 0 24 24"
      fill={filled ? 'currentColor' : 'none'}
      stroke="currentColor"
      strokeWidth={((name === 'more' ? 2 * STROKE : STROKE) * 24) / size}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <path d={PATHS[name]} />
    </svg>
  )
}
