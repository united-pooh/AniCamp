import { test } from 'node:test'
import assert from 'node:assert/strict'
import { followRows } from '../src/lib/board.ts'
import { cellOf, describeCells } from '../src/lib/lights.ts'
import { formatWhen } from '../src/lib/format.ts'

const work = (id, cells = '', nextAirAt = '') => ({ id, stat: { nextAirAt }, lights: { cells } })
const card = (id, extra = {}) => ({ workId: id, work: work(id), downloading: 0, isNew: false, ...extra })
const board = (b) => ({ continue: [], ready: [], updates: [], waiting: [], ...b })

test('一部番只出现一行，按能不能马上看排', () => {
  const rows = followRows({
    board: board({
      continue: [card(1)],
      ready: [card(2), card(1)],
      updates: [card(3), card(4, { downloading: 1 }), card(1, { isNew: true })],
      waiting: [card(5), card(3)],
    }),
    doing: [work(8, 'ss'), work(7, 'ssf'), work(6, 'ssff', '2026-12-30T00:00:00Z'), work(9, 'sf', '2026-12-29T00:00:00Z'), work(1)],
  })
  assert.deepEqual(
    rows.map((r) => [r.work.id, r.kind]),
    [[1, 'play'], [2, 'play'], [4, 'loading'], [3, 'get'], [5, 'wait'], [9, 'soon'], [6, 'soon'], [7, 'soon'], [8, 'done']],
  )
  assert.equal(rows[0].play.work.id, 1)
  assert.equal(rows[0].isNew, true, '能看的番有新发布，也要标出来')
  assert.ok(rows[0].updates)
})

test('作品页自己算的状态和服务端规则一致', () => {
  const pref = { subgroupPref: '喵萌', releasesAt: '2026-12-01T00:00:00Z' }
  const ep = (o = {}) => ({ type: 0, epNo: 3, sort: 15, aired: true, files: [], releases: [], progress: null, ...o })
  const rel = (subgroup, taskStatus = '') => ({ subgroup, taskStatus, epFrom: 0, epTo: 0 })
  const cases = [
    ['s', ep({ progress: { finished: true } })],
    ['p', ep({ files: [1], progress: { positionSec: 9 } })],
    ['r', ep({ files: [1] })],
    ['d', ep({ releases: [rel('喵萌', 'paused')] })],
    ['a', ep({ releases: [rel('喵萌')] })],
    ['o', ep({ releases: [rel('桜都')] })],
    ['w', ep()],
    ['f', ep({ aired: false })],
  ]
  for (const [want, e] of cases) assert.equal(cellOf(e, [], pref), want)
  assert.equal(cellOf(ep(), [], { subgroupPref: '', releasesAt: '' }), 'n')
  const pack = { ...rel('喵萌'), epFrom: 13, epTo: 24 }
  assert.equal(cellOf(ep(), [pack], pref), 'a', '合集按跨季集数写')
  assert.equal(cellOf(ep({ sort: 30 }), [pack], pref), 'w')
  assert.equal(cellOf(ep({ type: 1, aired: false }), [pack], pref), 'f', '合集只管正片')
})

test('状态读成一句话', () => {
  assert.equal(describeCells('ssrf', 4), '4 话：看过 2，能看 1，未放送 1')
  assert.equal(describeCells('ssrf', 300), '共 300 话')
})

test('放送时刻：近的说今天、明天、星期，远的说日期', () => {
  const now = new Date(2026, 11, 29, 20, 0)
  const at = (d, h) => formatWhen(new Date(2026, 11, d, h, 30).toISOString(), now)
  assert.equal(at(29, 23), '今天 23:30')
  assert.equal(at(30, 1), '明天 01:30')
  assert.equal(at(31, 23), '周四 23:30')
  assert.equal(at(29 + 8, 23), '1月6日 23:30')
})
