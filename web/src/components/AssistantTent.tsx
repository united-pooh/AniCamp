import { useEffect, useState } from 'react'
import type { Ref } from 'react'
import { AnimatePresence, motion } from 'framer-motion'
import { EXIT, SPRING } from '../lib/motion'
import { isPhone } from '../lib/screen'
import { AssistantFace } from './AssistantFace'

type Props = {
  ref: Ref<HTMLButtonElement>
  show: boolean
  busy: boolean
  /** 帐篷旁边冒出来的一句话：待确认、有新消息 */
  note: string | null
  onOpen: () => void
}

/** 滑动小于这个距离（像素）不算换了方向 */
const NUDGE = 12

/** 手机上没有页边可站，往下滑时先收起来，不挡右边的按钮；往上滑一点就回来 */
function useScrolledDown(on: boolean) {
  const [down, setDown] = useState(false)
  useEffect(() => {
    if (!on) return
    // iOS 滑过头时 scrollY 会是负的，弹回来不算往下滑
    const at = () => Math.max(0, window.scrollY)
    let last = at()
    const onScroll = () => {
      const y = at()
      if (Math.abs(y - last) < NUDGE) return
      setDown(y > last && isPhone())
      last = y
    }
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => {
      window.removeEventListener('scroll', onScroll)
      setDown(false)
    }
  }, [on])
  return down
}

/** 右下角的帐篷：助手的入口。面板开着时收起来，关掉再冒出来。 */
export function AssistantTent({ ref, show, busy, note, onOpen }: Props) {
  const down = useScrolledDown(show)
  return (
    <AnimatePresence initial={false}>
      {show && (!down || note) && (
        <motion.button
          ref={ref}
          type="button"
          className="tent"
          aria-label="助手"
          aria-haspopup="dialog"
          aria-keyshortcuts="Meta+J Control+J"
          data-tip={note ? undefined : '助手'}
          data-tip-align="end"
          onClick={onOpen}
          initial={{ opacity: 0, scale: 0.6 }}
          animate={{ opacity: 1, scale: 1 }}
          exit={{ opacity: 0, scale: 0.6, transition: EXIT.sheet }}
          transition={SPRING.sheet}
        >
          <AssistantFace size={52} busy={busy} />
          <span role="status">{note && <span className="tent__note">{note}</span>}</span>
        </motion.button>
      )}
    </AnimatePresence>
  )
}
