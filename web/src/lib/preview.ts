/** 指针附近的同时载几张；指针指着的那张另外留一个位置，不用排在它们后面 */
const PARALLEL = 2
/** 往两边各提前载多少张 */
const SPREAD = 30

/** 进度条预览图的载入顺序：先载指针指着的，再往两边铺开；指针离开后不再载新的。 */
export class PreviewQueue {
  private state = new Map<number, 'loading' | 'ready' | 'failed'>()
  private target: number | null = null
  private running = 0
  private anyReady = false
  private count: number
  private load: (n: number) => Promise<void>
  private onChange: () => void

  /** onChange：指针指着的那张有结果了 */
  constructor(count: number, load: (n: number) => Promise<void>, onChange: () => void) {
    this.count = count
    this.load = load
    this.onChange = onChange
  }

  status(n: number) {
    return this.state.get(n)
  }

  point(n: number | null) {
    this.target = n
    this.fill()
  }

  private fill() {
    const at = this.target
    if (at === null) return
    if (this.running <= PARALLEL) this.start(at)
    if (!this.anyReady) return // 第一张出来之前不抢着载别的；这个文件截不出图时也不会白试一圈
    for (let d = 1; d <= SPREAD; d++) {
      for (const n of [at + d, at - d]) if (this.running < PARALLEL) this.start(n)
    }
  }

  private start(n: number) {
    if (n < 0 || n >= this.count || this.state.has(n)) return
    this.state.set(n, 'loading')
    this.running++
    const done = (ok: boolean) => {
      this.state.set(n, ok ? 'ready' : 'failed')
      this.anyReady ||= ok
      this.running--
      if (n === this.target) this.onChange()
      this.fill()
    }
    this.load(n).then(
      () => done(true),
      () => done(false),
    )
  }
}
