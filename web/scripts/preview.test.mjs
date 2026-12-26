import { test } from 'node:test'
import assert from 'node:assert/strict'
import { PreviewQueue } from '../src/lib/preview.ts'

/** 手动决定每张什么时候载完；asked 是请求的先后 */
function setup(count) {
  const asked = []
  const waiting = new Map()
  let changes = 0
  const queue = new PreviewQueue(
    count,
    (n) => {
      asked.push(n)
      return new Promise((resolve, reject) => waiting.set(n, { resolve, reject }))
    },
    () => changes++,
  )
  const settle = async (n, how) => {
    waiting.get(n)[how]()
    waiting.delete(n)
    await new Promise((r) => setTimeout(r))
  }
  return { queue, asked, waiting, changes: () => changes, finish: (n) => settle(n, 'resolve'), fail: (n) => settle(n, 'reject') }
}

test('先载指针指着的那张，出来以后再往两边铺', async () => {
  const s = setup(100)
  s.queue.point(50)
  assert.deepEqual(s.asked, [50])
  assert.equal(s.queue.status(50), 'loading')
  await s.finish(50)
  assert.equal(s.queue.status(50), 'ready')
  assert.equal(s.changes(), 1)
  assert.deepEqual(s.asked, [50, 51, 49])
  await s.finish(51)
  assert.deepEqual(s.asked, [50, 51, 49, 52])
  assert.equal(s.changes(), 1, '不是指针指着的，不用重画')
})

test('指针移走后马上载新位置的，不排在旧位置附近那些后面', async () => {
  const s = setup(100)
  s.queue.point(50)
  await s.finish(50)
  s.queue.point(10)
  assert.equal(s.asked.at(-1), 10)
  assert.equal(s.waiting.size, 3)
  s.queue.point(80) // 位置占满了，等一张载完
  assert.ok(!s.asked.includes(80))
  await s.finish(51)
  assert.equal(s.asked.at(-1), 80)
})

test('指针离开就不再载新的，载过的不重复载', async () => {
  const s = setup(100)
  s.queue.point(5)
  await s.finish(5)
  s.queue.point(null)
  const before = s.asked.length
  for (const n of [...s.waiting.keys()]) await s.finish(n)
  assert.equal(s.asked.length, before)
  s.queue.point(5)
  assert.equal(new Set(s.asked).size, s.asked.length)
})

test('不越界；载不出来的不重试，也不会去试附近的', async () => {
  const s = setup(2)
  s.queue.point(1)
  await s.fail(1)
  assert.equal(s.queue.status(1), 'failed')
  assert.equal(s.changes(), 1)
  s.queue.point(1)
  assert.deepEqual(s.asked, [1])
  s.queue.point(0)
  await s.finish(0)
  assert.deepEqual(s.asked, [1, 0])
})
