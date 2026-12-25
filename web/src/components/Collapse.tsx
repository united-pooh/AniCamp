import { AnimatePresence, motion, useReducedMotion } from 'framer-motion'
import { SPRING } from '../lib/motion'

/** 平滑撑开 / 收拢的折叠内容；收拢后卸载。首次渲染就展开的不播放。 */
export function Collapse({ open, children }: { open: boolean; children: React.ReactNode }) {
  const reduce = useReducedMotion()
  return (
    <AnimatePresence initial={false}>
      {open && (
        <motion.div
          initial={{ height: 0, opacity: 0, overflow: 'hidden' }}
          animate={{ height: 'auto', opacity: 1, transitionEnd: { overflow: 'visible' } }}
          exit={{ height: 0, opacity: 0, overflow: 'hidden' }}
          transition={reduce ? { duration: 0 } : SPRING.collapse}
        >
          {children}
        </motion.div>
      )}
    </AnimatePresence>
  )
}
