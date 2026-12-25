/** 逐帧调用 draw（参数是过了几秒），返回 false 就停；返回的函数用来提前停下。 */
export function eachFrame(draw: (dt: number) => boolean): () => void {
  let id = 0
  let last = performance.now()
  const tick = (now: number) => {
    // 换页时主线程会忙一阵，间隔太长就按三帧算，免得中间的过程整段跳过
    const dt = Math.min(Math.max(now - last, 0) / 1000, 1 / 20)
    last = now
    if (draw(dt)) id = requestAnimationFrame(tick)
  }
  id = requestAnimationFrame(tick)
  return () => cancelAnimationFrame(id)
}
