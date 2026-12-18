import { createContext, useCallback, useContext, useMemo, useRef, useState } from 'react'
import { AnimatePresence, motion, useReducedMotion } from 'framer-motion'

export type ToastKind = 'info' | 'success' | 'error'
export type ToastAction = { label: string; onClick: () => void }
type Toast = { id: number; message: string; kind: ToastKind; action?: ToastAction }

const ToastCtx = createContext<{ push: (message: string, kind?: ToastKind, action?: ToastAction) => void }>({
  push: () => {},
})

export function useToast() {
  return useContext(ToastCtx)
}

export function ToastProvider({ children }: { children: React.ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([])
  const seq = useRef(0)
  const reduce = useReducedMotion()

  const dismiss = useCallback((id: number) => setToasts((prev) => prev.filter((t) => t.id !== id)), [])

  const push = useCallback(
    (message: string, kind: ToastKind = 'info', action?: ToastAction) => {
      const id = ++seq.current
      setToasts((prev) => [...prev.slice(-3), { id, message, kind, action }])
      // 带操作（撤销）的提示多留一会儿
      window.setTimeout(() => dismiss(id), action ? 8000 : 4200)
    },
    [dismiss],
  )

  const value = useMemo(() => ({ push }), [push])

  return (
    <ToastCtx.Provider value={value}>
      {children}
      {/* 下载状态等用 aria-live 播报（§7.4 无障碍） */}
      <div className="toasts" role="status" aria-live="polite">
        <AnimatePresence initial={false}>
          {toasts.map((t) => (
            <motion.div
              key={t.id}
              className={`toast toast--${t.kind}`}
              initial={reduce ? { opacity: 0 } : { opacity: 0, y: 16, scale: 0.96 }}
              animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={reduce ? { opacity: 0 } : { opacity: 0, y: 8, scale: 0.97 }}
              transition={{ type: 'spring', stiffness: 420, damping: 32 }}
            >
              <span className="toast__dot" aria-hidden />
              <span>{t.message}</span>
              {t.action && (
                <button
                  type="button"
                  className="toast__action"
                  onClick={() => {
                    t.action?.onClick()
                    dismiss(t.id)
                  }}
                >
                  {t.action.label}
                </button>
              )}
            </motion.div>
          ))}
        </AnimatePresence>
      </div>
    </ToastCtx.Provider>
  )
}
