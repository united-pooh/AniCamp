/**
 * 粘黏动效的计算：圆角块、两块之间的丝、三处各自的运动过程。只算数，不碰 React 和浏览器。
 * 手感数值在 motion.ts 的 GOO。
 *
 * 所有形状都按顺时针画：同一条路径里方向一致，重叠处才会并成一块，而不是抠出洞。
 */
export type Box = { x: number; y: number; w: number; h: number; r: number }
type Axis = 'x' | 'y'

/** k 是拉力，c 是阻力；c 越接近 2√k 越不回弹 */
export type Pull = { k: number; c: number }
export type Spring = { x: number; v: number }

const clamp = (v: number, lo = 0, hi = 1) => Math.min(hi, Math.max(lo, v))
const lerp = (a: number, b: number, t: number) => a + (b - a) * t
const n = (v: number) => Math.round(v * 100) / 100

function pull(s: Spring, to: number, p: Pull, dt: number) {
  s.v += (p.k * (to - s.x) - p.c * s.v) * dt
  s.x += s.v * dt
}

/** 一帧拆成几小步，掉帧时弹簧也不会算飞 */
function eachStep(dt: number, run: (h: number) => void) {
  const count = Math.max(1, Math.ceil(dt / 0.004))
  for (let i = 0; i < count; i++) run(dt / count)
}

export function roundRect({ x, y, w, h, r: radius }: Box): string {
  const r = clamp(radius, 0, Math.min(w, h) / 2)
  const arc = (ex: number, ey: number) => `A${n(r)} ${n(r)} 0 0 1 ${n(ex)} ${n(ey)}`
  return (
    `M${n(x + r)} ${n(y)}L${n(x + w - r)} ${n(y)}${arc(x + w, y + r)}` +
    `L${n(x + w)} ${n(y + h - r)}${arc(x + w - r, y + h)}` +
    `L${n(x + r)} ${n(y + h)}${arc(x, y + h - r)}L${n(x)} ${n(y + r)}${arc(x + r, y)}Z`
  )
}

/** 块在某条轴上的范围：lo～hi 是沿轴方向，side0～side1 是横过来的方向 */
const span = (b: Box, axis: Axis) =>
  axis === 'x'
    ? { lo: b.x, hi: b.x + b.w, side0: b.y, side1: b.y + b.h, r: Math.min(b.r, b.w / 2, b.h / 2) }
    : { lo: b.y, hi: b.y + b.h, side0: b.x, side1: b.x + b.w, r: Math.min(b.r, b.w / 2, b.h / 2) }

/**
 * 两块相对的两条边之间的一截丝：中间粗 waist，两头各向外张开 flare，和圆角相切。
 * 两块离得太近、不需要丝时返回空串。
 */
export function neck(one: Box, other: Box, waist: number, flare: number, axis: Axis): string {
  let a = span(one, axis)
  let b = span(other, axis)
  if (a.lo + a.hi > b.lo + b.hi) [a, b] = [b, a]
  const mid = (Math.max(a.side0, b.side0) + Math.min(a.side1, b.side1)) / 2

  // 从块的边上哪一点出发、朝哪个方向走；落在圆角上时沿圆弧的切线
  const leave = (s: typeof a, facing: 1 | -1, dir: 1 | -1) => {
    const edge = facing > 0 ? s.hi : s.lo
    const limit = dir > 0 ? s.side1 : s.side0
    const v = dir * Math.min(dir * (mid + dir * (waist / 2 + flare)), dir * limit)
    const sin = s.r ? clamp((dir * (v - limit) + s.r) / s.r) : 0
    const cos = Math.sqrt(1 - sin * sin)
    return { u: edge - facing * s.r * (1 - cos), v, tu: facing * sin, tv: -dir * cos }
  }
  const side = (dir: 1 | -1) => {
    const p = leave(a, 1, dir)
    const q = leave(b, -1, dir)
    const half = (q.u - p.u) / 2
    const m = { u: p.u + half, v: mid + (dir * waist) / 2 }
    // 控制点最多走到丝的边上，再远两侧就会交叉
    const reach = (from: typeof p) => {
      const room = Math.abs(from.v - m.v)
      return Math.min(0.55 * Math.max(half, room), from.tv ? room / Math.abs(from.tv) : Infinity)
    }
    return { p, q, m, half, hp: reach(p), hq: reach(q) }
  }

  const at = (u: number, v: number) => (axis === 'x' ? `${n(u)} ${n(v)}` : `${n(v)} ${n(u)}`)
  const first = side(axis === 'x' ? -1 : 1)
  const second = side(axis === 'x' ? 1 : -1)
  if (first.half < 0.25 || second.half < 0.25) return ''

  const out = ({ p, q, m, half, hp, hq }: ReturnType<typeof side>) =>
    `C${at(p.u + p.tu * hp, p.v + p.tv * hp)} ${at(m.u - half * 0.55, m.v)} ${at(m.u, m.v)}` +
    `C${at(m.u + half * 0.55, m.v)} ${at(q.u + q.tu * hq, q.v + q.tv * hq)} ${at(q.u, q.v)}`
  const back = ({ p, q, m, half, hp, hq }: ReturnType<typeof side>) =>
    `C${at(q.u + q.tu * hq, q.v + q.tv * hq)} ${at(m.u + half * 0.55, m.v)} ${at(m.u, m.v)}` +
    `C${at(m.u - half * 0.55, m.v)} ${at(p.u + p.tu * hp, p.v + p.tv * hp)} ${at(p.u, p.v)}`
  return `M${at(first.p.u, first.p.v)}${out(first)}L${at(second.q.u, second.q.v)}${back(second)}Z`
}

// ---------- 选中底块 ----------

export type ThumbMotion = {
  /** 底块还粘着时被拽住，走得慢 */
  stuck: Pull
  /** 扯断后，或路程过半，弹出去 */
  head: Pull
  /** 粘在原地的那一头 */
  held: Pull
  /** 扯断或到位以后，剩下的那滴追上来 */
  freed: Pull
  /** 拉到底块自身长度的几倍扯断；相邻两格离得近，拉不断 */
  snap: number
  /** 到位时晃一下 */
  squash: Pull & { kick: number }
  /** 只要果冻的底块：到位时弹得更明显；走得越快拉得越长，rate 是每 1 px/s 拉多少，most 是最多拉多少（px，两头各算一份） */
  jelly: Pull & { kick: number; rate: number; most: number }
  /** 很淡的底块移动时调亮 */
  lift: Pull
}

export type ThumbFrame = {
  d: string
  head: Box
  /** 丝中间有多粗，0 是已经扯断 */
  waist: number
  /** 0～1，要调亮多少 */
  lift: number
  /** 底块已经盖住新选项的文字 */
  covers: boolean
  done: boolean
}

/** jelly：不粘不拉丝，始终是一整块，只在走动时拉长、到位时弹一下 */
export function createThumbRun(start: Box, m: ThumbMotion, jelly = false) {
  let from = start
  let target = start
  let axis: Axis = 'x'
  let snap = 1
  let broken = false
  let landed = true
  const wobble = jelly ? m.jelly : m.squash
  const head: Spring = { x: start.x + start.w / 2, v: 0 }
  const tail: Spring = { ...head }
  const squash: Spring = { x: 0, v: 0 }
  const lift: Spring = { x: 0, v: 0 }

  const mid = (b: Box, a: Axis = axis) => (a === 'x' ? b.x + b.w / 2 : b.y + b.h / 2)
  const body = (): Box => {
    const goal = mid(target)
    const total = Math.abs(mid(from) - goal)
    const p = total ? clamp(1 - Math.abs(head.x - goal) / total) : 1
    const w = lerp(from.w, target.w, p)
    const h = lerp(from.h, target.h, p)
    const cross = axis === 'x' ? lerp(mid(from, 'y'), mid(target, 'y'), p) : lerp(mid(from, 'x'), mid(target, 'x'), p)
    const [cx, cy] = axis === 'x' ? [head.x, cross] : [cross, head.x]
    return { x: cx - w / 2, y: cy - h / 2, w, h, r: lerp(from.r, target.r, p) }
  }

  return {
    to(next: Box) {
      const resting = landed && head.x === mid(target)
      const now = resting ? target : body()
      const turned = Math.abs(mid(next, 'x') - mid(now, 'x')) >= Math.abs(mid(next, 'y') - mid(now, 'y')) ? 'x' : 'y'
      if (resting || turned !== axis) {
        axis = turned
        head.x = tail.x = mid(now)
        head.v = tail.v = 0
      }
      from = now
      target = next
      snap = clamp(Math.abs(mid(next) - head.x) * 1.2, 1, Math.max(1, (axis === 'x' ? now.w : now.h) * m.snap))
      broken = landed = false
    },

    step(dt: number): ThumbFrame {
      const goal = mid(target)
      const half = Math.abs(mid(from) - goal) / 2
      eachStep(dt, (h) => {
        pull(head, goal, jelly || broken || Math.abs(head.x - goal) < half ? m.head : m.stuck, h)
        if (!broken && Math.abs(head.x - tail.x) > snap) broken = true
        if (!landed && Math.abs(head.x - goal) < 8) {
          landed = true
          squash.v += clamp(Math.abs(head.v) * 0.35, wobble.kick / 3, wobble.kick)
        }
        if (jelly) tail.x = head.x
        else pull(tail, head.x, broken || landed ? m.freed : m.held, h)
        pull(squash, jelly && !landed ? -Math.min(Math.abs(head.v) * m.jelly.rate, m.jelly.most) : 0, wobble, h)
        pull(lift, landed ? 0 : 1, m.lift, h)
      })

      const plain = body()
      const stretch = Math.abs(head.x - tail.x)
      const along = axis === 'x' ? plain.w : plain.h
      const cross = axis === 'x' ? plain.h : plain.w
      const shrink = lerp(1, 0.4, clamp(stretch / snap))
      const drop = { along: Math.min(along, cross) * shrink, cross: cross * shrink }
      const hidden = stretch < Math.max(1, (along - drop.along) / 2)

      const settled =
        landed &&
        hidden &&
        Math.abs(head.x - goal) < 0.6 &&
        Math.abs(head.v) < 24 &&
        Math.abs(squash.x) < 0.2 &&
        Math.abs(squash.v) < 12 &&
        lift.x < 0.04
      if (settled) {
        head.x = tail.x = goal
        head.v = tail.v = squash.x = squash.v = lift.x = lift.v = 0
        return { d: roundRect(target), head: target, waist: 0, lift: 0, covers: true, done: true }
      }

      // 沿运动方向压扁一点，横过来鼓一点；squash 是负的时候反过来，拉长收窄
      const [dw, dh] = axis === 'x' ? [-2, 0.6] : [0.6, -2]
      const box: Box = {
        x: plain.x - (dw * squash.x) / 2,
        y: plain.y - (dh * squash.x) / 2,
        w: plain.w + dw * squash.x,
        h: plain.h + dh * squash.x,
        r: plain.r,
      }
      const center = axis === 'x' ? plain.y + plain.h / 2 : plain.x + plain.w / 2
      const [tw, th] = axis === 'x' ? [drop.along, drop.cross] : [drop.cross, drop.along]
      const [tx, ty] = axis === 'x' ? [tail.x, center] : [center, tail.x]
      const rest: Box = { x: tx - tw / 2, y: ty - th / 2, w: tw, h: th, r: Math.min(tw, th) / 2 }

      // 断开后追上来，快碰到时又融进去
      const gap = stretch - (along + drop.along) / 2
      const waist = broken
        ? drop.cross * 0.8 * clamp(1 - gap / 6)
        : Math.max(1.4, Math.min(cross, along * 2) * (1 - clamp(stretch / snap)) ** 1.15)
      const thread = hidden || waist <= 0 ? '' : neck(rest, box, Math.min(waist, drop.cross), 8, axis)
      return {
        d: roundRect(box) + (hidden ? '' : roundRect(rest) + thread),
        head: box,
        waist,
        lift: clamp(lift.x),
        covers: Math.abs(head.x - goal) < along * 0.4,
        done: false,
      }
    },
  }
}

// ---------- 菜单 ----------

export type DripMotion = {
  /** 摊开：横向先到，竖向跟上 */
  wide: Pull
  tall: Pull
  /** 离开按钮边缘的距离 */
  gap: Pull
  /** 粘着时往外坠多远、拉到多长扯断（px） */
  hang: number
  snap: number
  /** 收起 */
  back: Pull
  /** 指针处那一滴多大（px）、停多久再摊开（秒） */
  drop: number
  hold: number
}

export type DripFrame = {
  box: Box
  /** 和按钮之间的丝；没有就是空串 */
  thread: string
  /** 0～1，文字显出来多少 */
  ink: number
  done: boolean
}

/** 坐标以菜单停住后的左上角为原点。anchor 是按钮，point 是指针；两者给一个。 */
export function createDrip(
  { panel, anchor, point }: { panel: { w: number; h: number; r: number }; anchor?: Box; point?: { x: number; y: number } },
  m: DripMotion,
) {
  const above = !!anchor && anchor.y >= panel.h / 2
  const pivot = {
    x: clamp(anchor ? anchor.x + anchor.w / 2 : (point?.x ?? 0), 0, panel.w),
    y: clamp(point?.y ?? 0, 0, panel.h),
  }
  const rest = anchor ? (above ? anchor.y - panel.h : -(anchor.y + anchor.h)) : 0
  const bud = anchor ? clamp((anchor.w * 0.55) / panel.w, 0, 0.7) : m.drop / panel.w
  const wide: Spring = { x: anchor ? bud : bud / 2, v: 0 }
  const tall: Spring = { x: anchor ? 0 : m.drop / panel.h / 2, v: 0 }
  const gap: Spring = { x: 0, v: 0 }
  let closing = false
  let snapped = false
  let age = 0

  const frame = (done: boolean): DripFrame => {
    if (done && !closing) return { box: { x: 0, y: 0, ...panel }, thread: '', ink: 1, done }
    const w = Math.max(0, panel.w * wide.x)
    const h = Math.max(0, panel.h * tall.x)
    const round = Math.min(w, h) / 2
    const box: Box = {
      x: pivot.x * (1 - wide.x),
      y: !anchor ? pivot.y * (1 - tall.x) : above ? panel.h + rest - gap.x - h : gap.x - rest,
      w,
      h,
      r: lerp(round, Math.min(panel.r, round), clamp(Math.min(wide.x, tall.x))),
    }
    let thread = ''
    if (anchor && !snapped && gap.x > 0) {
      // 各往里收 1px，盖住两边的边框线
      const inner = (b: Box) => ({ ...b, y: b.y + 1, h: Math.max(0, b.h - 2) })
      const waist = Math.min(anchor.w, w) * 0.72 * (1 - clamp(gap.x / m.snap)) ** 1.3 * clamp(h / 12)
      thread = waist > 0.5 ? neck(inner(anchor), inner(box), waist, 2 + gap.x * 1.2, 'y') : ''
    }
    return { box, thread, ink: clamp((Math.min(wide.x, tall.x) - 0.55) / 0.4), done }
  }

  return {
    /** 收起途中又打开 */
    open() {
      closing = snapped = false
    },
    close() {
      closing = true
      snapped = false
    },

    step(dt: number): DripFrame {
      eachStep(dt, (h) => {
        age += h
        if (closing) {
          pull(wide, anchor ? bud : 0, m.back, h)
          pull(tall, 0, m.back, h)
          pull(gap, 0, m.back, h)
          return
        }
        const drop = !anchor && age < m.hold
        pull(wide, drop ? m.drop / panel.w : 1, m.wide, h)
        pull(tall, drop ? m.drop / panel.h : 1, m.tall, h)
        if (gap.x > m.snap) snapped = true
        if (anchor) pull(gap, snapped ? rest : m.hang, m.gap, h)
      })
      if (closing) return frame(panel.h * tall.x < 2)
      const still = (s: Spring, to: number, px: number) => Math.abs(s.x - to) * px < 0.6 && Math.abs(s.v) * px < 24
      return frame(still(wide, 1, panel.w) && still(tall, 1, panel.h) && (!anchor || (snapped && still(gap, rest, 1))))
    },
  }
}

// ---------- 选集格子 ----------

export type MergeMotion = { cell: Pull; link: Pull }
/** 挨着的两格 */
export type Link = { cells: [number, number]; axis: Axis }
/** 四格围住的中缝：左上格的序号，和四条边上的连接（上、下、左、右） */
export type Seam = { cell: number; far: number; links: [number, number, number, number] }
export type MergeState = { cells: Spring[]; links: Spring[] }

/** 哪些格子挨着：同一行的左右、同一列的上下，以及四格围住的中缝 */
export function linkCells(cells: Box[]): { links: Link[]; seams: Seam[] } {
  const wrap = cells.findIndex((c) => c.y > cells[0].y + 1)
  const cols = wrap < 0 ? cells.length : wrap
  const links: Link[] = []
  const across = new Map<number, number>()
  const down = new Map<number, number>()
  cells.forEach((_, i) => {
    if ((i + 1) % cols !== 0 && i + 1 < cells.length) across.set(i, links.push({ cells: [i, i + 1], axis: 'x' }) - 1)
    if (i + cols < cells.length) down.set(i, links.push({ cells: [i, i + cols], axis: 'y' }) - 1)
  })
  const seams: Seam[] = []
  cells.forEach((_, i) => {
    const edges = [across.get(i), across.get(i + cols), down.get(i), down.get(i + 1)]
    if (across.has(i) && edges.every((e) => e !== undefined)) {
      seams.push({ cell: i, far: i + cols + 1, links: edges as Seam['links'] })
    }
  })
  return { links, seams }
}

/** 走一步；全部停下时返回 true。dt 给 Infinity 就直接到位 */
export function stepLinks(state: MergeState, links: Link[], on: (cell: number) => boolean, dt: number, m: MergeMotion): boolean {
  let still = true
  const move = (s: Spring, to: number, p: Pull) => {
    if (s.x === to && s.v === 0) return
    if (dt !== Infinity) {
      eachStep(dt, (h) => pull(s, to, p, h))
      if (Math.abs(s.x - to) >= 0.01 || Math.abs(s.v) >= 0.3) {
        still = false
        return
      }
    }
    s.x = to
    s.v = 0
  }
  state.cells.forEach((s, i) => move(s, on(i) ? 1 : 0, m.cell))
  links.forEach((l, i) => move(state.links[i], l.cells.every(on) ? 1 : 0, m.link))
  return still
}

/** 选中的格子连同它们之间的部分，并成一条路径 */
export function mergeCells(cells: Box[], { links, seams }: { links: Link[]; seams: Seam[] }, state: MergeState): string {
  const grown = cells.map((c, i): Box => {
    const s = Math.max(0, state.cells[i].x)
    return { x: c.x + (c.w * (1 - s)) / 2, y: c.y + (c.h * (1 - s)) / 2, w: c.w * s, h: c.h * s, r: c.r }
  })
  let d = ''
  grown.forEach((b, i) => {
    if (state.cells[i].x > 0.02) d += roundRect(b)
  })
  links.forEach((l, i) => {
    const amount = clamp(state.links[i].x)
    if (amount < 0.1) return
    const [a, b] = l.cells.map((c) => grown[c])
    const full = l.axis === 'x' ? Math.min(a.h, b.h) : Math.min(a.w, b.w)
    d += neck(a, b, full * amount, 6 * (1 - amount), l.axis)
  })
  // 中缝要等旁边的连接快填平了才补，早了会冒出一个小方块
  for (const seam of seams) {
    const [top, bottom, left, right] = seam.links.map((l) => clamp(state.links[l].x))
    const near = cells[seam.cell]
    const far = cells[seam.far]
    // 连接没到满宽时两侧各缺一条，补的时候要从缺口外沿算起
    const dx = (link: number) => (near.w * (1 - link)) / 2
    const dy = (link: number) => (near.h * (1 - link)) / 2
    const [x0, y0, x1, y1] = [near.x + near.w, near.y + near.h, far.x, far.y]
    if (Math.min(top, bottom, left, right) > 0.9) {
      const [l, t, r, b] = [x0 - dx(left), y0 - dy(top), x1 + dx(right), y1 + dy(bottom)]
      d += `M${n(l)} ${n(t)}L${n(r)} ${n(t)}L${n(r)} ${n(b)}L${n(l)} ${n(b)}Z`
      continue
    }
    const corner = (x: number, y: number, w: number, h: number, one: number, other: number) => {
      const amount = clamp((Math.min(one, other) - 0.9) / 0.1)
      return hollow(x, y, w * amount, h * amount)
    }
    const [w, h] = [x1 - x0, y1 - y0]
    d += corner(x0 - dx(left), y0 - dy(top), w, h, top, left)
    d += corner(x1 + dx(right), y0 - dy(top), -w, h, top, right)
    d += corner(x0 - dx(left), y1 + dy(bottom), w, -h, bottom, left)
    d += corner(x1 + dx(right), y1 + dy(bottom), -w, -h, bottom, right)
  }
  return d
}

/** 凹角处的内弧：从角上 (x, y) 朝 w、h 的方向填一点，免得拐角是尖的 */
function hollow(x: number, y: number, w: number, h: number): string {
  if (!w || !h) return ''
  const along = `${n(x + w)} ${n(y)}`
  const down = `${n(x)} ${n(y + h)}`
  const [from, to] = w * h > 0 ? [along, down] : [down, along]
  return `M${n(x)} ${n(y)}L${from}A${n(Math.abs(w))} ${n(Math.abs(h))} 0 0 0 ${to}Z`
}
