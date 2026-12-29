import { test } from 'node:test'
import assert from 'node:assert/strict'
import { describeGroup, dirOf, groupExtra, nameOf } from '../src/lib/extraFiles.ts'

const file = (path, more = {}) => ({
  path, sizeBytes: 1, workId: 1, workTitle: '某番', episodeId: 1, episode: '第 1 集', ready: true, ...more,
})

test('同一个目录、同一部番的归成一组', () => {
  const groups = groupExtra([
    file('某番/01.mkv'),
    file('某番/02.mkv', { episode: '第 2 集' }),
    file('某番/别的.mkv', { workId: 2, workTitle: '另一部' }),
    file('根目录.mkv', { workId: 0, workTitle: '', episode: '', ready: false }),
  ])
  assert.deepEqual(groups.map((g) => [g.dir, g.workId, g.files.length, g.ready]), [
    ['某番', 1, 2, true],
    ['某番', 2, 1, true],
    ['.', 0, 1, false],
  ])
})

test('一组里有认不出集数的，就不能一键加入', () => {
  const [g] = groupExtra([file('某番/01.mkv'), file('某番/谁知道.mkv', { episode: '', ready: false })])
  assert.equal(g.ready, false)
})

test('说得出这组是哪几集', () => {
  const eps = (n) => Array.from({ length: n }, (_, i) => file(`某番/${i}.mkv`, { episode: `第 ${i + 1} 集` }))
  assert.equal(describeGroup(groupExtra(eps(1))[0]), '第 1 集')
  assert.equal(describeGroup(groupExtra(eps(3))[0]), '第 1 集、第 2 集、第 3 集 · 3 个文件')
  assert.equal(describeGroup(groupExtra(eps(12))[0]), '第 1 集、第 2 集、第 3 集 等 · 12 个文件')
  assert.equal(describeGroup(groupExtra([...eps(10)].reverse())[0]), '第 1 集、第 2 集、第 3 集 等 · 10 个文件')
  assert.equal(describeGroup(groupExtra([file('a/谁知道.mkv', { episode: '' })])[0]), '谁知道.mkv')
})

test('目录和文件名', () => {
  assert.equal(dirOf('a/b/c.mkv'), 'a/b')
  assert.equal(dirOf('c.mkv'), '.')
  assert.equal(nameOf('a/b/c.mkv'), 'c.mkv')
})
