import { test } from 'node:test'
import assert from 'node:assert/strict'
import { daysLeft, groupTrash } from '../src/lib/trash.ts'

const file = (id, more = {}) => ({
  id, workId: 1, workTitle: '某番', logicalName: `某番 S01E0${id}`, sizeBytes: 10, deletedAt: '2026-12-29T08:00:00Z', ...more,
})

test('同一部番同一天删的归成一条', () => {
  const groups = groupTrash([
    file(1),
    file(2, { deletedAt: '2026-12-29T07:00:00Z' }),
    file(3, { deletedAt: '2026-12-20T07:00:00Z' }),
    file(4, { workId: 2, workTitle: '另一部' }),
  ])
  assert.deepEqual(groups.map((g) => [g.title, g.ids, g.bytes]), [
    ['某番', [1, 2], 20],
    ['某番', [3], 10],
    ['另一部', [4], 10],
  ])
  assert.equal(groups[0].deletedAt, '2026-12-29T07:00:00Z') // 按最早到期的算
})

test('还有几天到期', () => {
  const now = Date.parse('2026-12-29T08:00:00Z')
  assert.equal(daysLeft('2026-12-29T08:00:00Z', 30, now), 30)
  assert.equal(daysLeft('2026-12-19T07:00:00Z', 30, now), 20)
  assert.equal(daysLeft('2026-10-01T00:00:00Z', 30, now), 1)
})
