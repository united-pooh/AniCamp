import { test } from 'node:test'
import assert from 'node:assert/strict'

const { parsePgs, renderPgs, PgsTrack } = await import('../src/lib/pgs.ts')

const u16 = (n) => [n >> 8, n & 255]
const u24 = (n) => [n >> 16, (n >> 8) & 255, n & 255]
const u32 = (n) => [...u16(Math.floor(n / 65536)), ...u16(n % 65536)]
const segment = (at, type, body) => [0x50, 0x47, ...u32(Math.round(at * 90000)), ...u32(0), type, ...u16(body.length), ...body]
const EPOCH = 0x80
const composition = (at, objects, { state = EPOCH, palette = 0, size = [1920, 1080] } = {}) =>
  segment(at, 0x16, [...u16(size[0]), ...u16(size[1]), 0x10, 0, 0, state, 0, palette, objects.length, ...objects.flat()])
const place = (id, x, y, crop) => [...u16(id), 0, crop ? 0x80 : 0, ...u16(x), ...u16(y), ...(crop ?? []).flatMap(u16)]
const palette = (at, colors, id = 0) => segment(at, 0x14, [id, 0, ...colors.flat()])
const image = (at, id, w, h, rle) => segment(at, 0x15, [...u16(id), 0, 0xc0, ...u24(rle.length + 4), ...u16(w), ...u16(h), ...rle])
const end = (at) => segment(at, 0x80, [])
const parse = (...parts) => parsePgs(new Uint8Array(parts.flat()).buffer)

const WHITE = [1, 235, 128, 128, 255]
const RED = [2, 63, 240, 102, 128] // BT.709 的纯红，半透明
const rgba = (c) => [c & 255, (c >>> 8) & 255, (c >>> 16) & 255, c >>> 24]
const near = (got, want) => got.every((v, i) => Math.abs(v - want[i]) <= 2)

test('一条字幕：位置、颜色、透明度，到时间消失', () => {
  const rle = [1, 2, 0, 1, 0, 0, 2, 0, 0x81, 1, 1, 0, 0] // 白红空 / 红白白
  const [a, b, ...rest] = parse(
    composition(5, [place(0, 100, 900)]), palette(5, [WHITE, RED]), image(5, 0, 3, 2, rle), end(5),
    composition(8, [], { state: 0 }), end(8),
  )
  assert.equal(rest.length, 0)
  assert.deepEqual([a.at, a.width, a.height, b.at], [5, 1920, 1080, 8])
  const bmp = renderPgs(a)
  assert.deepEqual([bmp.x, bmp.y, bmp.width, bmp.height], [100, 900, 3, 2])
  assert.ok(near(rgba(bmp.pixels[0]), [255, 255, 255, 255]), rgba(bmp.pixels[0]))
  assert.ok(near(rgba(bmp.pixels[1]), [255, 0, 0, 128]), rgba(bmp.pixels[1]))
  assert.equal(bmp.pixels[2], 0)
  assert.deepEqual([3, 4, 5].map((i) => bmp.pixels[i]), [bmp.pixels[1], bmp.pixels[0], bmp.pixels[0]])
  assert.equal(renderPgs(b), null)
})

test('四种行程写法', () => {
  const rle = [0, 5, 0, 0x81, 1, 0, 0, 0, 0x40, 100, 0, 0xc0, 200, 1, 0, 0] // 5 空 + 1 白 / 100 空 + 200 白
  const [f] = parse(composition(0, [place(0, 0, 0)]), palette(0, [WHITE]), image(0, 0, 300, 2, rle), end(0))
  const { pixels } = renderPgs(f)
  const lit = (y, x) => pixels[y * 300 + x] !== 0
  assert.deepEqual([lit(0, 4), lit(0, 5), lit(0, 6)], [false, true, false])
  assert.deepEqual([lit(1, 99), lit(1, 100), lit(1, 299)], [false, true, true])
})

test('大图拆成几段', () => {
  const rle = [1, 1, 0, 0, 1, 1, 0, 0]
  const [f] = parse(
    composition(0, [place(7, 0, 0)]), palette(0, [WHITE]),
    segment(0, 0x15, [...u16(7), 0, 0x80, ...u24(rle.length + 4), ...u16(2), ...u16(2), ...rle.slice(0, 3)]),
    segment(0, 0x15, [...u16(7), 0, 0x40, ...rle.slice(3)]), end(0),
  )
  assert.ok(renderPgs(f).pixels.every(Boolean))
})

test('只改调色板的淡出：图沿用，前一刻的颜色不受影响', () => {
  const [a, b] = parse(
    composition(1, [place(0, 0, 0)]), palette(1, [WHITE]), image(1, 0, 1, 1, [1, 0, 0]), end(1),
    composition(2, [place(0, 0, 0)], { state: 0 }), palette(2, [[1, 235, 128, 128, 64]]), end(2),
  )
  assert.equal(rgba(renderPgs(a).pixels[0])[3], 255)
  assert.equal(rgba(renderPgs(b).pixels[0])[3], 64)
})

test('HDR 片的字幕按 PQ 换算，白字不发灰；混进来的 SDR 字幕照旧', () => {
  const show = (colors) => {
    const [f] = parse(composition(0, [place(0, 0, 0)]), palette(0, colors), image(0, 0, 2, 1, [1, 2, 0, 0]), end(0))
    return [renderPgs(f), renderPgs(f, true)].map((b) => [...b.pixels].map(rgba))
  }
  // 《天气之子》4K 碟的白字和描边
  const [sdr, hdr] = show([[1, 152, 128, 128, 255], [2, 16, 128, 128, 255]])
  assert.ok(near(sdr[0], [158, 158, 158, 255]), sdr[0])
  assert.deepEqual(hdr, [[255, 255, 255, 255], [0, 0, 0, 255]])
  const [a, b] = show([[1, 235, 128, 128, 255], [2, 126, 128, 128, 255]])
  assert.deepEqual(a, b)
  // 50 尼特的灰：50/203 换成 sRGB 是 136
  assert.ok(near(show([[1, 112, 128, 128, 255], [2, 16, 128, 128, 255]])[1][0], [136, 136, 136, 255]))
})

test('一刻有两张图、裁掉一部分、伸出画面', () => {
  const [f] = parse(
    composition(0, [place(0, 10, 10, [1, 0, 1, 1]), place(1, 1919, 12)]), palette(0, [WHITE]),
    image(0, 0, 3, 1, [0, 1, 1, 0, 1, 0, 0]), image(0, 1, 2, 1, [1, 1, 0, 0]), end(0),
  )
  const bmp = renderPgs(f)
  assert.deepEqual([bmp.x, bmp.y, bmp.width, bmp.height], [10, 10, 1910, 3])
  assert.notEqual(bmp.pixels[0], 0)
  assert.equal(bmp.pixels[1], 0)
  assert.notEqual(bmp.pixels[2 * 1910 + 1909], 0)
})

test('从半中间开始、数据不全也不出错', () => {
  const [f] = parse(composition(0, [place(3, 0, 0)], { state: 0 }), end(0))
  assert.equal(renderPgs(f), null)
  const whole = [composition(5, [place(0, 0, 0)]), palette(5, [WHITE]), image(5, 0, 2, 1, [1, 1, 0, 0]), end(5)].flat()
  for (let n = 0; n < whole.length; n++) parse(whole.slice(0, n)).forEach(renderPgs)
  assert.deepEqual(parse([1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14]), [])
})

test('跟着播放位置取字幕：段内查找、提前取下一段、换位置不等、失败隔一会儿再试', async (t) => {
  t.mock.timers.enable({ apis: ['Date'] })
  const asked = []
  let fail = false
  let loads = 0
  const errors = []
  const frame = (at) => ({ at, width: 1, height: 1, items: [] })
  const track = new PgsTrack(
    (at, signal) => {
      asked.push([at, signal])
      const start = Math.floor(at / 300) * 300
      return fail ? Promise.reject(new Error('坏了')) : Promise.resolve({ start, end: start + 300, frames: [frame(start + 10), frame(start + 20)] })
    },
    () => loads++,
    (e) => errors.push(e.message),
  )
  const settle = () => new Promise((r) => setImmediate(r))

  assert.equal(track.frameAt(15), null)
  track.frameAt(15)
  assert.equal(asked.length, 1, '同一段不重复取')
  await settle()
  assert.equal(loads, 1)
  assert.equal(track.frameAt(5), null)
  assert.equal(track.frameAt(10).at, 10)
  assert.equal(track.frameAt(299, 299.5).at, 20)
  assert.equal(asked.length, 1, '片尾之后不取')
  track.frameAt(250, 1000)
  assert.equal(asked[1][0], 300, '快到段尾先取下一段')

  track.seek()
  assert.ok(asked[1][1].aborted)
  track.frameAt(700)
  assert.equal(asked[2][0], 700)
  await settle()
  assert.equal(track.frameAt(700).at, 620)

  fail = true
  track.frameAt(2000)
  await settle()
  track.frameAt(2000)
  assert.deepEqual([errors, asked.length], [['坏了'], 4], '刚失败过先不试')
  fail = false
  t.mock.timers.tick(5001)
  track.frameAt(2000)
  await settle()
  assert.equal(track.frameAt(2015).at, 1820)
})
