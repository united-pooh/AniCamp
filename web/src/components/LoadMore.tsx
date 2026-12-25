import { useEffect, useRef } from 'react'

/** 放在列表末尾：快滚到底时叫 onReach 再多给一批。 */
export function LoadMore({ onReach }: { onReach: () => void }) {
  const ref = useRef<HTMLDivElement>(null)
  const reach = useRef(onReach)
  useEffect(() => {
    reach.current = onReach
  })
  useEffect(() => {
    const watcher = new IntersectionObserver((entries) => entries.some((e) => e.isIntersecting) && reach.current(), {
      rootMargin: '800px',
    })
    watcher.observe(ref.current!)
    return () => watcher.disconnect()
  }, [])
  return <div ref={ref} aria-hidden />
}
