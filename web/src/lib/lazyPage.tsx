import { useEffect, useState } from 'react'
import type { ComponentType } from 'react'

const RELOADED = 'anicamp:reloaded'

/**
 * 按需加载的页面。preload 过的直接渲染，切换过去没有空白。
 * 不用 React.lazy：Suspense 露出过空白后，会故意再压 300 毫秒才换成内容。
 */
export function lazyPage(load: () => Promise<ComponentType>) {
  let ready: ComponentType | undefined
  const preload = async () => void (ready ??= await load())

  function Page() {
    const [View, setView] = useState(() => ready)
    useEffect(() => {
      if (!View) preload().then(() => setView(() => ready), reloadOnce)
    }, [View])
    return View ? <View /> : null
  }
  return { Page, preload }
}

/** 应用更新后，没刷新过的旧页面会找不到自己那版的文件：刷新一次换成新版。 */
function reloadOnce(err: unknown) {
  if (Date.now() - Number(sessionStorage.getItem(RELOADED)) < 10_000) throw err
  sessionStorage.setItem(RELOADED, String(Date.now()))
  window.location.reload()
}
