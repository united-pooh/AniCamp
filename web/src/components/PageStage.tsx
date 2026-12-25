import { useLayoutEffect, useState } from 'react'
import { flushSync } from 'react-dom'
import { useLocation, useNavigationType } from 'react-router-dom'
import type { Location } from 'react-router-dom'
import type { AnimationPlaybackControls } from 'framer-motion'
import { useQueryClient } from '@tanstack/react-query'
import { animateView, useReducedMotion } from 'framer-motion'
import { PAGE_FADE, PAGE_RISE, PAGE_WAIT, SPRING } from '../lib/motion'
import { pageEntry, restoreScroll, saveScroll } from '../lib/pageMemory'
import { preloadPage } from '../lib/pageQueries'
import { planZoom, ZOOM_TO } from '../lib/zoom'

// 滚动位置由这里恢复；浏览器自己恢复会早于新页面渲染
window.history.scrollRestoration = 'manual'

// Safari 触控板滑动返回自带动画，这时不再叠一层
let swipedBack = false
window.addEventListener('popstate', (e) => (swipedBack = e.hasUAVisualTransition), { capture: true })

const historyIndex = () => (window.history.state as { idx?: number } | null)?.idx ?? 0

/** 设置的各分类、播放页的上下集在同一个画面里切换，不走整页过渡 */
function screenOf(pathname: string) {
  const [, page] = pathname.split('/')
  return page === 'settings' || page === 'play' ? page : pathname
}

type Flight = { started: Promise<AnimationPlaybackControls>; landed: Promise<void> }
let flight: Flight | null = null

/** 页面过渡播完后兑现；过渡途中滚动页面会让落点跑掉，要滚动先等它。 */
export const pageSettled = () => flight?.landed ?? Promise.resolve()

/** 点到坐标下的真元素。快照要等下一两帧才撤掉，撤掉前只能取到 <html>。 */
function clickThrough(x: number, y: number, frames = 10) {
  const el = document.elementFromPoint(x, y)
  if (el === document.documentElement && frames > 0) {
    requestAnimationFrame(() => clickThrough(x, y, frames - 1))
    return
  }
  const hit = el?.closest<HTMLElement>('a, button, input, select, label')
  hit?.focus()
  hit?.click()
}

// 过渡途中画面是快照，点击只会落在 <html> 上：直接跳到结尾，再点一次
document.addEventListener('click', (e) => {
  if (!flight || e.target !== document.documentElement) return
  flight.started.then((animation) => animation.complete()).catch(() => {})
  void flight.landed.then(() => clickThrough(e.clientX, e.clientY))
})

function arriveAt(key: string) {
  if (pageEntry(key).restored) restoreScroll(key)
  else window.scrollTo({ top: 0, behavior: 'instant' })
}

type Props = { children: (location: Location) => React.ReactNode }

/**
 * 页面过渡：地址变了先不换页，取好数据、记住滚动位置，再在过渡里换上新页面。
 * children 拿到的 location 是「正在显示的那一页」。
 */
export function PageStage({ children }: Props) {
  const next = useLocation()
  const type = useNavigationType()
  const qc = useQueryClient()
  const reduce = useReducedMotion()
  const [shown, setShown] = useState({ location: next, index: historyIndex() })

  useLayoutEffect(() => {
    const from = shown.location
    if (next === from) return
    // 平滑滚动还没停就换页，剩下的位移会带到新页面上，先停住
    window.scrollTo({ top: window.scrollY, behavior: 'instant' })
    let superseded = false
    const index = historyIndex()
    const native = type === 'POP' && swipedBack
    const plain = type === 'REPLACE' || native || reduce || !document.startViewTransition

    const show = () => {
      saveScroll(from.key)
      pageEntry(next.key).restored = type === 'POP'
      setShown({ location: next, index })
    }

    if (plain || screenOf(from.pathname) === screenOf(next.pathname)) {
      show()
      // 赶在 React 换内容之前先滚好：吸顶的设置分类栏要按滚动后的位置算底块起点
      arriveAt(next.key)
      // 刚停住的滚动还会在下一帧补上最后一点位移，再摆正一次
      requestAnimationFrame(() => arriveAt(next.key))
      return
    }

    void Promise.race([preloadPage(qc, next.pathname), new Promise((r) => setTimeout(r, PAGE_WAIT))]).then(() => {
      if (superseded) return
      const direction = type === 'PUSH' ? 'push' : index < shown.index ? 'back' : 'forward'
      const zoom = planZoom(direction, from.key, next.key)
      let target: HTMLElement | undefined

      const view = animateView(
        () => {
          flushSync(show)
          target = zoom?.into()
          target?.setAttribute('data-zoom-to', '')
        },
        { interrupt: 'immediate', ...SPRING.zoom },
      )
      view.old({ opacity: 0 }, PAGE_FADE)
      view.new(
        zoom ? { opacity: 1 } : { opacity: 1, transform: ['translateY(8px)', 'translateY(0)'] },
        { opacity: PAGE_FADE, transform: PAGE_RISE },
      )
      if (zoom) view.add(zoom.from, ZOOM_TO).group(false).class('zoom')

      // 类型声明漏了参数：开始播放时会把动画控制器传进来
      const started = new Promise<AnimationPlaybackControls>((resolve, reject) =>
        view.then(resolve as () => void, reject),
      )
      const landed = started
        .then((animation) => animation.finished)
        .catch(() => {})
        .then(() => {
          target?.removeAttribute('data-zoom-to')
          if (flight === current) flight = null
        })
      const current: Flight = { started, landed }
      flight = current
    })
    return () => {
      superseded = true
    }
  }, [next, type, shown, qc, reduce])

  // 新页面已经在 DOM 里、还没画出来：先把滚动位置摆好
  const [first] = useState(shown.location)
  useLayoutEffect(() => {
    if (shown.location === first) return
    arriveAt(shown.location.key)
  }, [shown.location, first])

  return children(shown.location)
}
