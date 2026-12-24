import { useEffect, useState } from 'react'
import { useLocation } from 'react-router-dom'

type PageEntry = {
  y: number
  rails: number[]
  /** 从这一页点进去的是哪张卡片；同一部番可能出现两次，所以记第几张 */
  zoom: { key: string; index: number } | null
  /** 这一页是后退 / 前进回来的，不是新打开的 */
  restored: boolean
  state: Map<string, unknown>
}

const entries = new Map<string, PageEntry>()

/** 每个历史条目一份记忆（以 location.key 区分），刷新页面后重新开始。 */
export function pageEntry(key: string): PageEntry {
  let entry = entries.get(key)
  if (!entry) {
    entry = { y: 0, rails: [], zoom: null, restored: false, state: new Map() }
    entries.set(key, entry)
  }
  return entry
}

const rails = () => [...document.querySelectorAll<HTMLElement>('.rail__track')]

export function saveScroll(key: string) {
  const entry = pageEntry(key)
  entry.y = window.scrollY
  entry.rails = rails().map((el) => el.scrollLeft)
}

export function restoreScroll(key: string) {
  const entry = pageEntry(key)
  rails().forEach((el, i) => el.scrollTo({ left: entry.rails[i] ?? 0, behavior: 'instant' }))
  window.scrollTo({ top: entry.y, behavior: 'instant' })
}

/** 这一页是后退 / 前进回来的（滚动位置和选项已经还原） */
export const usePageRestored = () => pageEntry(useLocation().key).restored

/** 用法同 useState；后退回到这一页时还原成离开前的值。 */
export function usePageState<T>(name: string, initial: T) {
  const { key } = useLocation()
  const [value, setValue] = useState<T>(() => {
    const { state } = pageEntry(key)
    return state.has(name) ? (state.get(name) as T) : initial
  })
  useEffect(() => {
    pageEntry(key).state.set(name, value)
  }, [key, name, value])
  return [value, setValue] as const
}
