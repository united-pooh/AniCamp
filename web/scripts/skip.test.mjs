import { test } from 'node:test'
import assert from 'node:assert/strict'
import { SKIP_NOTICE, endsFile, skipPrompt } from '../src/lib/skip.ts'

const op = { fileId: 1, kind: 'op', startSec: 60, endSec: 150, source: 'fingerprint' }
const ed = { fileId: 1, kind: 'ed', startSec: 1320, endSec: 1410, source: 'fingerprint' }
const both = [op, ed]
const yes = () => true
const no = () => false

test('放进片头才开始提示，提示完正好到该跳的位置', () => {
  assert.equal(skipPrompt(null, both, 59.9, yes), null)
  const p = skipPrompt(null, both, 60.1, yes)
  assert.equal(p.seg, op)
  assert.equal(p.until, 60.1 + SKIP_NOTICE)
})

test('同一段里接着数，不重新开始', () => {
  const p = skipPrompt(null, both, 60, yes)
  assert.equal(skipPrompt(p, both, 64, yes), p)
  assert.equal(skipPrompt(p, both, 60, yes), p, '暂停时位置不动，倒计时也不动')
})

test('从上次的位置继续、正好在片头中间：从那里开始数', () => {
  assert.equal(skipPrompt(null, both, 100, yes).until, 100 + SKIP_NOTICE)
})

test('不倒计时的时候只给按钮，之后也不会自己开始数', () => {
  const p = skipPrompt(null, both, 100, no)
  assert.deepEqual(p, { seg: op, until: null })
  assert.equal(skipPrompt(p, both, 101, yes), p)
})

test('片头、片尾分开决定', () => {
  const onlyEd = (kind) => kind === 'ed'
  assert.equal(skipPrompt(null, both, 60, onlyEd).until, null)
  assert.equal(skipPrompt(null, both, 1320, onlyEd).until, 1320 + SKIP_NOTICE)
})

test('剩下的不够提示完就不倒计时', () => {
  assert.equal(skipPrompt(null, both, 150 - SKIP_NOTICE, yes).until, null)
  assert.notEqual(skipPrompt(null, both, 150 - SKIP_NOTICE - 2, yes).until, null)
})

test('跳到结尾、落点差一点，也不算又进了这一段', () => {
  assert.equal(skipPrompt(null, both, 149.9, yes), null)
  assert.equal(skipPrompt(null, both, 150, yes), null)
})

test('放出去再倒回片头之前重放，会再提示一次', () => {
  const p = skipPrompt(null, both, 60, yes)
  const out = skipPrompt(p, both, 50, yes)
  assert.equal(out, null)
  assert.equal(skipPrompt(out, both, 60.2, yes).until, 60.2 + SKIP_NOTICE)
})

test('途中改了区间：换成新的结尾，倒计时照旧', () => {
  const p = skipPrompt(null, both, 60, yes)
  const marked = { ...op, startSec: 58, endSec: 148, source: 'manual' }
  assert.deepEqual(skipPrompt(p, [marked, ed], 62, yes), { seg: marked, until: p.until })
})

test('片尾后面还有没有内容', () => {
  assert.equal(endsFile(ed, 1440), false)
  assert.equal(endsFile(ed, 1410.5), true)
  assert.equal(endsFile(ed, 1409), true, '区间比片长还长一点')
  assert.equal(endsFile(ed, 0), false, '还不知道片长')
})
