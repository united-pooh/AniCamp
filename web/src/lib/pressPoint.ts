type Point = { x: number; y: number }

let last: (Point & { at: number }) | null = null

document.addEventListener(
  'pointerdown',
  (e) => {
    last = { x: e.clientX, y: e.clientY, at: e.timeStamp }
  },
  { capture: true, passive: true },
)

/** 弹层该从哪里长出来：刚按下的位置；用键盘触发时取焦点元素的中心。 */
export function pressPoint(): Point {
  if (last && performance.now() - last.at < 1000) return { x: last.x, y: last.y }
  const r = document.activeElement?.getBoundingClientRect()
  if (r && r.width > 0 && document.activeElement !== document.body) {
    return { x: r.left + r.width / 2, y: r.top + r.height / 2 }
  }
  return { x: window.innerWidth / 2, y: window.innerHeight / 2 }
}
