import { test } from 'node:test'
import assert from 'node:assert/strict'
import { GOO } from '../src/lib/motion.ts'
import { createDrip, createThumbRun, linkCells, mergeCells, neck, stepLinks } from '../src/lib/goo.ts'

const near = (a, b, tolerance = 0.5) => assert.ok(Math.abs(a - b) <= tolerance, `${a} 应接近 ${b}`)
const pill = (x) => ({ x, y: 2, w: 66, h: 34, r: 17 })

/** 按 60 帧走到停下，返回每一帧；超过 1 秒还没停就算失败 */
function play(run) {
  const frames = []
  for (let ms = 0; ms < 1000; ms += 1000 / 60) {
    const frame = run.step(1 / 60)
    frames.push({ ms: ms + 1000 / 60, ...frame })
    if (frame.done) return frames
  }
  assert.fail('1 秒还没停下')
}
const last = (frames) => frames[frames.length - 1]
const numbers = (d) => d.match(/-?\d+(\.\d+)?/g).map(Number)

/** 用射线法数路径里的方向，确认各块方向一致：方向相反的两块叠在一起会抠出洞 */
function clockwise(d) {
  return d
    .split('Z')
    .filter((s) => s.trim())
    .map((s) => {
      const n = numbers(s.replace(/A[^A-Z]*/g, (a) => 'L' + numbers(a).slice(-2).join(' ')))
      let area = 0
      for (let i = 0; i < n.length; i += 2) {
        const j = (i + 2) % n.length
        area += n[i] * n[j + 1] - n[j] * n[i + 1]
      }
      return area > 0
    })
}

test('丝：横着、竖着的方向都和圆角块一致，叠在一起不会抠出洞', () => {
  assert.deepEqual(clockwise(neck(pill(0), pill(120), 10, 8, 'x')), [true])
  assert.deepEqual(clockwise(neck(pill(120), pill(0), 10, 8, 'x')), [true])
  const bar = (y) => ({ x: 0, y, w: 200, h: 42, r: 10 })
  assert.deepEqual(clockwise(neck(bar(0), bar(80), 40, 8, 'y')), [true])
  assert.deepEqual(clockwise(neck(bar(80), bar(0), 40, 8, 'y')), [true])
})

test('丝：再细也不会左右交叉', () => {
  const bar = (y) => ({ x: 0, y, w: 200, h: 42, r: 10 })
  const d = neck(bar(0), bar(100), 2, 8, 'y')
  // 前半条是右边、后半条是左边，控制点都不能越过中线
  const xs = numbers(d).filter((_, i) => i % 2 === 0)
  const half = xs.length / 2
  assert.ok(xs.slice(0, half).every((x) => x >= 100), `右边越过中线：${xs.slice(0, half)}`)
  assert.ok(xs.slice(half).every((x) => x <= 100), `左边越过中线：${xs.slice(half)}`)
})

test('底块：远距离先拉丝、越拉越细、扯断，最后停在新位置', () => {
  const run = createThumbRun(pill(0), GOO.thumb)
  run.to(pill(370))
  const frames = play(run)
  const threads = frames.filter((f) => f.waist > 0)
  assert.ok(threads.length >= 3, `只有 ${threads.length} 帧有丝`)
  const gone = frames.findIndex((f, i) => i > 0 && f.waist === 0 && frames[i - 1].waist > 0)
  assert.ok(gone > 0 && gone < frames.length - 3, '没有在途中扯断')
  for (let i = 1; i < gone; i++) assert.ok(frames[i].waist <= frames[i - 1].waist + 0.01, '丝没有越拉越细')
  assert.deepEqual(last(frames).head, pill(370))
  assert.ok(last(frames).ms <= 450, `用了 ${last(frames).ms} 毫秒`)
})

test('底块：相邻的一格也有拉丝，按时停下', () => {
  const run = createThumbRun(pill(0), GOO.thumb)
  run.to(pill(74))
  const frames = play(run)
  assert.ok(frames.some((f) => f.waist > 0), '没有拉丝')
  assert.deepEqual(last(frames).head, pill(74))
  assert.ok(last(frames).ms <= 450, `用了 ${last(frames).ms} 毫秒`)
})

test('底块：到位时晃一下，幅度不超过几个像素', () => {
  const run = createThumbRun(pill(0), GOO.thumb)
  run.to(pill(370))
  const widths = play(run).map((f) => f.head.w)
  assert.ok(Math.min(...widths) < 65, '没有晃')
  assert.ok(Math.min(...widths) > 56 && Math.max(...widths) < 70, `晃得太大：${Math.min(...widths)}～${Math.max(...widths)}`)
})

test('底块：途中改去别处，从当前位置接着走，不跳回起点', () => {
  const run = createThumbRun(pill(0), GOO.thumb)
  run.to(pill(370))
  for (let i = 0; i < 6; i++) run.step(1 / 60)
  const before = run.step(1 / 60).head.x
  run.to(pill(148))
  const after = run.step(1 / 60).head.x
  assert.ok(Math.abs(after - before) < 40, `从 ${before} 跳到 ${after}`)
  assert.deepEqual(last(play(run)).head, pill(148))
})

test('底块：原地不动、或量到的尺寸是 0，都不会算出无效数值', () => {
  const hidden = { x: 0, y: 0, w: 0, h: 0, r: 0 }
  for (const box of [pill(0), hidden]) {
    const run = createThumbRun(box, GOO.thumb)
    run.to(box)
    for (const f of play(run)) assert.ok(!f.d.includes('NaN'), f.d)
  }
})

test('果冻底块：始终是一整块，走的时候拉长收窄，到位时弹一下', () => {
  const bar = (y) => ({ x: 14, y, w: 204, h: 42, r: 10 })
  for (const far of [44, 176]) {
    const run = createThumbRun(bar(0), GOO.thumb, true)
    run.to(bar(far))
    const seen = play(run)
    assert.ok(seen.every((f) => f.d.split('Z').length === 2), '不该有丝，也不该留下一滴')
    const moving = seen.filter((f) => f.head.y > 4 && f.head.y < far - 8)
    assert.ok(moving.some((f) => f.head.h > 45 && f.head.w < 203), `没有拉长：${moving.map((f) => Math.round(f.head.h))}`)
    assert.ok(seen.some((f) => f.head.h < 41 && f.head.w > 204), '到位时没有弹一下')
    assert.ok(seen.length / 60 <= 0.45, `拖了 ${seen.length} 帧`)
    assert.deepEqual(last(seen).head, bar(far))
  }
})

test('底块：第一帧就在旧位置上', () => {
  const run = createThumbRun(pill(300), GOO.thumb)
  run.to(pill(40))
  near(run.step(0).head.x, 300)
})

test('底块：宽窄不同的两格，停下时用新的宽度；竖排也能走', () => {
  const run = createThumbRun(pill(0), GOO.thumb)
  run.to({ ...pill(200), w: 120 })
  assert.equal(last(play(run)).head.w, 120)
  const bar = (y) => ({ x: 14, y, w: 204, h: 42, r: 10 })
  const nav = createThumbRun(bar(0), GOO.thumb)
  nav.to(bar(176))
  const frames = play(nav)
  assert.ok(frames.some((f) => f.waist > 0))
  assert.deepEqual(last(frames).head, bar(176))
})

const button = { x: 0, y: -48, w: 180, h: 42, r: 10 }
const panel = { w: 200, h: 160, r: 12 }

test('菜单：从按钮边缘挤出，拉丝、扯断，停在原来的位置', () => {
  const run = createDrip({ panel, anchor: button }, GOO.drip)
  const frames = play(run)
  near(frames[0].box.y, -6, 4)
  assert.ok(frames.filter((f) => f.thread).length >= 3, '没有丝')
  assert.equal(last(frames).thread, '')
  assert.deepEqual(last(frames).box, { x: 0, y: 0, ...panel })
  assert.ok(Math.max(...frames.map((f) => f.box.y)) > 2, '没有扯断后弹回的过程')
  assert.ok(last(frames).ms <= 400, `用了 ${last(frames).ms} 毫秒`)
})

test('菜单：向上展开时镜像', () => {
  const run = createDrip({ panel, anchor: { ...button, y: panel.h + 6 } }, GOO.drip)
  const frames = play(run)
  near(frames[0].box.y + frames[0].box.h, panel.h + 6, 4)
  assert.ok(frames.some((f) => f.thread))
  assert.deepEqual(last(frames).box, { x: 0, y: 0, ...panel })
})

test('菜单：收起时被按钮吸回去，比展开快；展开到一半也能收', () => {
  const run = createDrip({ panel, anchor: button }, GOO.drip)
  const opening = last(play(run)).ms
  run.close()
  const frames = play(run)
  assert.ok(last(frames).box.h < 4)
  near(last(frames).box.y, -6, 1)
  assert.ok(frames.some((f) => f.thread), '收起时没有重新粘上')
  assert.ok(last(frames).ms < opening && last(frames).ms <= 220, `收起用了 ${last(frames).ms} 毫秒`)

  const half = createDrip({ panel, anchor: button }, GOO.drip)
  for (let i = 0; i < 5; i++) half.step(1 / 60)
  half.close()
  for (let i = 0; i < 3; i++) half.step(1 / 60)
  half.open()
  assert.deepEqual(last(play(half)).box, { x: 0, y: 0, ...panel })
})

test('右键菜单：从指针处的一小滴摊开', () => {
  const run = createDrip({ panel, point: { x: 0, y: 0 } }, GOO.drip)
  const frames = play(run)
  const drop = frames[1].box
  assert.ok(drop.w < 40 && drop.h < 40, `一开始就有 ${drop.w}×${drop.h}`)
  assert.ok(frames.every((f) => f.box.x <= 0.01 && f.box.x + f.box.w >= 0), '没有贴着指针')
  assert.ok(frames.every((f) => !f.thread))
  assert.deepEqual(last(frames).box, { x: 0, y: 0, ...panel })
  assert.ok(last(frames).ms <= 400)
})

const cells = Array.from({ length: 10 }, (_, i) => ({ x: (i % 4) * 58, y: Math.floor(i / 4) * 52, w: 52, h: 46, r: 8 }))

const has = (links, a, b) => links.findIndex((l) => l.cells.includes(a) && l.cells.includes(b))

test('选集：左右、上下相邻的才连，行尾和下一行开头不连', () => {
  const { links, seams } = linkCells(cells)
  assert.ok(has(links, 0, 1) >= 0 && has(links, 0, 4) >= 0)
  assert.ok(has(links, 3, 4) < 0 && has(links, 0, 5) < 0 && has(links, 0, 2) < 0)
  assert.deepEqual(seams.map((s) => [s.cell, s.far]), [[0, 5], [1, 6], [2, 7], [4, 9]], '四格围住的中缝')
  assert.deepEqual(linkCells([]), { links: [], seams: [] })
  assert.deepEqual(linkCells(cells.slice(0, 1)), { links: [], seams: [] })
})

test('选集：四格快融满时，中间的缝整个补上，不留一圈细框', () => {
  const joints = linkCells(cells)
  const on = new Set([0, 1, 4, 5])
  const state = { cells: cells.map((_, i) => ({ x: on.has(i) ? 1 : 0, v: 0 })), links: joints.links.map((l) => ({ x: l.cells.every((c) => on.has(c)) ? 0.94 : 0, v: 0 })) }
  const seam = mergeCells(cells, joints, state).match(/M(\S+) (\S+)L(\S+) \2L\3 (\S+)L\1 \4Z/)
  assert.ok(seam, '没有补上')
  const [x0, y0, x1, y1] = seam.slice(1).map(Number)
  // 连接只有九成多宽，两侧各缺一条；补的方块要盖到缺口外沿
  const [gapX, gapY] = [(cells[0].w * 0.06) / 2, (cells[0].h * 0.06) / 2]
  assert.ok(x0 <= 52 - gapX + 0.05 && x1 >= 58 + gapX - 0.05 && y0 <= 46 - gapY + 0.05 && y1 >= 52 + gapY - 0.05, `补小了 ${seam[0]}`)
})

test('选集：选中的格子慢慢融上，取消的从中间扯开，最后都停下', () => {
  const joints = linkCells(cells)
  const state = { cells: cells.map(() => ({ x: 0, v: 0 })), links: joints.links.map(() => ({ x: 0, v: 0 })) }
  const draw = () => mergeCells(cells, joints, state)
  const settle = (on) => {
    let frames = 0
    while (!stepLinks(state, joints.links, (i) => on.has(i), 1 / 60, GOO.merge)) {
      assert.ok(++frames < 40, '停不下来')
      assert.ok(clockwise(draw()).every(Boolean), '方向不一致会抠出洞')
      assert.ok(!draw().includes('NaN'))
    }
    return frames
  }
  const link = (a, b) => state.links[has(joints.links, a, b)].x

  assert.ok(settle(new Set([0, 1, 2])) >= 5, '没有过程')
  assert.equal(link(0, 1), 1)
  settle(new Set([0, 1, 4, 5]))
  // 四格都选中：中缝的方块 (52,46)–(58,52) 填满
  assert.ok(draw().includes('M52 46L58 46L58 52L52 52Z'), '中缝没有补上')
  settle(new Set([0, 1, 4]))
  assert.ok(draw().includes('M52 46L58 46A6 6 0 0 0 52 52Z'), '凹角没有内弧')
  settle(new Set([0, 2]))
  assert.equal(link(0, 1), 0)
  assert.equal(state.cells[1].x, 0)
  assert.equal(state.cells[0].x, 1)
  settle(new Set())
  assert.equal(draw(), '')
  assert.ok(stepLinks(state, joints.links, () => true, Infinity, GOO.merge), '直接到位时应当场停下')
  assert.ok(state.cells.every((s) => s.x === 1))
})
