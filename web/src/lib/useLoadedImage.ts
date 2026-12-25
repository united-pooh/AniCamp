import { useEffect, useState } from 'react'

/** 换图时先在后台载好再换上去，这期间继续给旧的，画面不会空一下。 */
export function useLoadedImage(url: string): string {
  const [shown, setShown] = useState(url)
  useEffect(() => {
    if (url === shown) return
    let stale = false
    const swap = () => {
      if (!stale) setShown(url)
    }
    const next = new Image()
    next.src = url
    next.decode().then(swap, swap) // 载不出来也换过去，由 <Poster> 退回作品图
    return () => {
      stale = true
    }
  }, [url, shown])
  return shown
}
