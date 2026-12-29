import { test } from 'node:test'
import assert from 'node:assert/strict'
import { BULK_FITS, addedSince, inStatus, sortTasks, groupByWork } from '../src/lib/taskList.ts'

const task = (id, status, progress = 0, createdAt = '2026-12-25T00:00:00Z') => ({ id, status, progress, createdAt })
const ALL = ['waiting', 'downloading', 'paused', 'failed', 'completed']
const statuses = (fits) => ALL.filter((s) => fits(task(1, s)))

test('状态：未完成包含失败，进行中包含暂停', () => {
  const pick = (filter) => statuses((t) => inStatus(t, filter))
  assert.deepEqual(pick('open'), ['waiting', 'downloading', 'paused', 'failed'])
  assert.deepEqual(pick('active'), ['waiting', 'downloading', 'paused'])
  assert.deepEqual(pick('failed'), ['failed'])
  assert.deepEqual(pick('done'), ['completed'])
})

test('批量操作只对得上状态的任务有效', () => {
  assert.deepEqual(statuses(BULK_FITS.pause), ['waiting', 'downloading'])
  assert.deepEqual(statuses(BULK_FITS.resume), ['paused'])
  assert.deepEqual(statuses(BULK_FITS.retry), ['failed'])
})

test('今天从本地零点算起，7 天和 30 天往前推', () => {
  const now = new Date(2026, 11, 25, 9, 0)
  const at = (...d) => task(1, 'waiting', 0, new Date(...d).toISOString())
  assert.equal(addedSince(at(2026, 11, 25, 0, 0), 'today', now), true)
  assert.equal(addedSince(at(2026, 11, 24, 23, 59), 'today', now), false)
  assert.equal(addedSince(at(2026, 11, 18, 9, 1), 'week', now), true)
  assert.equal(addedSince(at(2026, 11, 18, 8, 59), 'week', now), false)
  assert.equal(addedSince(at(2026, 10, 25, 9, 1), 'month', now), true)
  assert.equal(addedSince(at(2026, 10, 25, 8, 59), 'month', now), false)
  assert.equal(addedSince(at(2001, 0, 1), 'any', now), true)
})

test('排序：一批建的任务时间相同，按建的先后排；进度相同时新的在前', () => {
  const list = [task(2, 'downloading', 0.5), task(1, 'downloading', 0.9), task(4, 'waiting'), task(3, 'waiting')]
  const ids = (sort) => sortTasks(list, sort).map((t) => t.id)
  assert.deepEqual(ids('newest'), [4, 3, 2, 1])
  assert.deepEqual(ids('oldest'), [1, 2, 3, 4])
  assert.deepEqual(ids('progress-desc'), [1, 2, 4, 3])
  assert.deepEqual(ids('progress-asc'), [4, 3, 2, 1])
  assert.deepEqual(list.map((t) => t.id), [2, 1, 4, 3])
})

test('同一部番的任务收在一起，番的先后跟着最靠前的那个任务', () => {
  const list = [
    { id: 5, workId: 2 },
    { id: 4, workId: 1 },
    { id: 3, workId: 2 },
  ]
  assert.deepEqual(
    groupByWork(list).map((g) => g.map((t) => t.id)),
    [[5, 3], [4]],
  )
  assert.deepEqual(groupByWork([]), [])
})
