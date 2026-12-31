import { test } from 'node:test'
import assert from 'node:assert/strict'
import { wholePercent } from '../src/lib/format.ts'

test('下载进度：没下完不显示 100%', () => {
  assert.equal(wholePercent(0), 0)
  assert.equal(wholePercent(0.5), 50)
  assert.equal(wholePercent(0.996), 99)
  assert.equal(wholePercent(0.99999), 99)
  assert.equal(wholePercent(1), 100)
})
