import { test } from 'node:test'
import assert from 'node:assert/strict'
import { episodeAsks, episodePageName, otherAsks, pageRef, seriesAsks, workAsks } from '../src/lib/ask.ts'

const ep = (epNo, more = {}) => ({ type: 0, epNo, aired: true, title: '标题', titleOrig: '題', summary: '简介', progress: null, ...more })
const work = (more = {}) => ({ titleCn: '某番', summary: '简介', sourceState: 'ok', seriesId: 1, ...more })
const labels = (asks) => asks.map((a) => a.label)

test('只认作品、剧集、系列页', () => {
  assert.deepEqual(pageRef('/works/36'), { kind: 'work', id: 36 })
  assert.deepEqual(pageRef('/episodes/7'), { kind: 'episode', id: 7 })
  assert.deepEqual(pageRef('/series/5'), { kind: 'series', id: 5 })
  for (const p of ['/', '/works', '/works/abc', '/people/3', '/settings/assistant']) assert.equal(pageRef(p), null)
})

test('作品页：缺什么才提什么', () => {
  assert.deepEqual(labels(workAsks({ work: work(), episodes: [ep(1), ep(2)] })), ['讲讲这部番'])
  assert.deepEqual(labels(workAsks({ work: work({ sourceState: 'pending', seriesId: 0 }), episodes: [ep(1, { summary: '' })] })), [
    '确认蜜柑对应',
    '补齐缺的资料',
    '讲讲这部番',
    '放进系列',
  ])
  // 还没放送的集缺标题很正常
  assert.deepEqual(labels(workAsks({ work: work(), episodes: [ep(1), ep(2, { aired: false, title: '', summary: '' })] })), ['讲讲这部番'])
  assert.deepEqual(labels(workAsks({ work: work({ summary: 'これは物語' }), episodes: [ep(1)] })), ['翻译成中文', '讲讲这部番'])
  assert.deepEqual(labels(workAsks({ work: work({ summary: '夏洛克・福尔摩斯ー' }), episodes: [ep(1)] })), ['讲讲这部番'])
})

test('前情回顾只讲到看过的最后一集', () => {
  const [recap] = workAsks({ work: work(), episodes: [ep(1, { progress: { finished: true } }), ep(2, { progress: { finished: true } }), ep(3, { progress: { finished: false } })] })
  assert.equal(recap.label, '前情回顾')
  assert.match(recap.ask, /第 2 集/)
})

test('剧集页：第一集没有前情，标题是日文就提翻译', () => {
  const detail = (episode, prev = null) => ({ work: work(), episode, prev })
  assert.deepEqual(labels(episodeAsks(detail(ep(1)))), ['讲讲这部番'])
  assert.deepEqual(labels(episodeAsks(detail(ep(2, { title: '' }), { id: 1 }))), ['前情回顾', '翻译成中文', '讲讲这部番'])
  assert.equal(episodePageName(detail(ep(12.5))), '某番 第 12.5 集')
  assert.equal(episodePageName(detail({ ...ep(1), type: 1 })), '某番 SP01')
})

test('系列只有一部时不问顺序；有下载失败才提', () => {
  assert.equal(labels(seriesAsks(1)).includes('按什么顺序看'), false)
  assert.equal(labels(seriesAsks(3))[0], '按什么顺序看')
  assert.equal(labels(otherAsks('/', 0)).includes('为什么下载失败'), false)
  assert.equal(labels(otherAsks('/tasks', 2))[0], '为什么下载失败')
  for (const p of ['/', '/library', '/tasks', '/logs', '/settings/mcp', '/pending', '/people/3']) assert.ok(otherAsks(p, 1).length >= 2 && otherAsks(p, 1).length <= 4)
})
