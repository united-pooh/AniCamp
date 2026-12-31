import { test } from 'node:test'
import assert from 'node:assert/strict'

const jpeg = (n) => new Uint8Array(20).fill(n)
const base64 = (n) => `data:image/jpeg;base64,${Buffer.from(jpeg(n)).toString('base64')}`

/** 和服务端 media.Pack 一样的格式 */
function packOf(count) {
  const head = new TextEncoder().encode(JSON.stringify(Array.from({ length: count }, (_, i) => ({ k: `c${i}`, n: 20, t: 'image/jpeg' }))))
  const size = new Uint8Array(4)
  new DataView(size.buffer).setUint32(0, head.length, true)
  return Buffer.concat([size, head, ...Array.from({ length: count }, (_, i) => jpeg(i))])
}

/** 每份测试用一份新的模块：里面的图是全局存着的 */
let n = 0
const load = () => import(`../src/lib/coverPack.ts?${n++}`)

/** 手动决定网络什么时候到多少 */
function slowly() {
  let ctl
  const body = new ReadableStream({ start: (c) => void (ctl = c) })
  return { sent: Promise.resolve(new Response(body)), push: async (part) => (ctl.enqueue(new Uint8Array(part)), await tick()), end: async () => (ctl.close(), await tick()), fail: async () => (ctl.error(new Error('断了')), await tick()) }
}
const tick = () => new Promise((r) => setTimeout(r, 5))

// 老版本 Node 没有 toBase64，和浏览器补齐
Uint8Array.prototype.toBase64 ??= function () {
  return Buffer.from(this).toString('base64')
}

test('随便怎么切块，拆出来的图都对', async () => {
  const raw = packOf(40)
  for (const step of [1, 7, 333, raw.length]) {
    const m = await load()
    const body = new ReadableStream({
      start(c) {
        for (let i = 0; i < raw.length; i += step) c.enqueue(new Uint8Array(raw.subarray(i, i + step)))
        c.close()
      },
    })
    await m.unpack(Promise.resolve(new Response(body)))
    for (const i of [0, 1, 31, 32, 39]) assert.equal(m.packed(`c${i}`), base64(i), `每块 ${step} 字节时第 ${i} 张`)
    assert.equal(m.packed('别的'), undefined)
  }
})

test('打开首页时图先等包，包里没有的马上单独请求', async () => {
  const m = await load()
  const s = slowly()
  const raw = packOf(3)
  const done = m.unpack(s.sent)
  assert.equal(m.packed('c0'), '', '还不知道包里有什么')
  await s.push(raw.subarray(0, raw.length - 25)) // 头两张里只到了第一张
  assert.equal(m.packed('c0'), base64(0))
  assert.equal(m.packed('c2'), '')
  assert.equal(m.packed('别的'), undefined)
  await s.push(raw.subarray(raw.length - 25))
  await s.end()
  await done
  assert.equal(m.packed('c2'), base64(2))
})

test('中途断了，缺的那些改成单独请求', async () => {
  const m = await load()
  const s = slowly()
  const raw = packOf(3)
  const done = m.unpack(s.sent)
  await s.push(raw.subarray(0, raw.length - 25))
  await s.fail()
  await done
  assert.equal(m.packed('c0'), base64(0))
  assert.equal(m.packed('c2'), undefined)
})

test('第一屏的图到了就能画页面，不等屏幕外的；一直不来也不干等', async () => {
  const m = await load()
  assert.equal(m.firstScreen(), undefined, '没有包就不等')
  const s = slowly()
  const raw = packOf(60)
  void m.unpack(s.sent)
  let ready = false
  void m.firstScreen().then(() => (ready = true))
  await s.push(raw.subarray(0, raw.length - 40 * 20))
  assert.equal(ready, false, '才到 20 张')
  await s.push(raw.subarray(raw.length - 40 * 20, raw.length - 20 * 20))
  assert.equal(ready, true, '到了 40 张')

  const stuck = await load()
  void stuck.unpack(new Promise(() => {}))
  const from = performance.now()
  await stuck.firstScreen()
  assert.ok(performance.now() - from < 400)
})

test('服务端报错时不挡着页面', async () => {
  const m = await load()
  await m.unpack(Promise.resolve(new Response('{}', { status: 401 })))
  assert.equal(m.packed('c0'), undefined)
  assert.equal(m.firstScreen(), undefined)
})

test('坏掉的图从包里拿掉', async () => {
  const m = await load()
  await m.unpack(Promise.resolve(new Response(packOf(1))))
  m.dropPacked('c0')
  assert.equal(m.packed('c0'), undefined)
})
