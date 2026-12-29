import { test } from 'node:test'
import assert from 'node:assert/strict'
import { applyUpdate, parseChatText } from '../src/lib/chat.ts'

test('增量更新只换变了的那几条，全部内容会顶掉原来的', () => {
  let chat = applyUpdate({ state: 'idle', items: [{ kind: 'note', text: '旧' }] }, { full: true, state: 'running', items: [{ i: 0, kind: 'user', text: '在吗' }] })
  assert.deepEqual(chat, { state: 'running', items: [{ kind: 'user', text: '在吗' }] })
  const before = chat
  chat = applyUpdate(chat, { full: false, state: 'running', items: [{ i: 1, kind: 'text', text: '在' }] })
  chat = applyUpdate(chat, { full: false, state: 'idle', items: [{ i: 1, kind: 'text', text: '在的' }] })
  assert.deepEqual(chat, { state: 'idle', items: [{ kind: 'user', text: '在吗' }, { kind: 'text', text: '在的' }] })
  assert.equal(before.items.length, 1)
  assert.deepEqual(applyUpdate(chat, { full: true, state: 'idle', items: [] }).items, [])
})

const plain = (blocks) =>
  blocks.map((b) => (b.kind === 'code' ? `code:${b.text}` : `${b.kind}${b.start ?? ''}:${b.lines.map((l) => l.map((s) => (s.style ? `<${s.style}>${s.text}</>` : s.text)).join('')).join('/')}`))

test('段落、列表、加粗、代码', () => {
  assert.deepEqual(plain(parseChatText('找到 **3 集**：\n第二行\n\n- 第 1 集 `原題`\n- 第 2 集\n\n1. 一\n\n2. 二\n### 小标题\n```\na **b**\n```')), [
    'text:找到 <bold>3 集</>：/第二行',
    'list:第 1 集 <code>原題</>/第 2 集',
    'list1:一/二',
    'text:<bold>小标题</>',
    'code:a **b**',
  ])
})

test('还没写完的标记和像标签的文字照原文显示', () => {
  assert.deepEqual(plain(parseChatText('**没写完')), ['text:**没写完'])
  assert.deepEqual(plain(parseChatText('<img src=x onerror=alert(1)>')), ['text:<img src=x onerror=alert(1)>'])
  assert.deepEqual(plain(parseChatText('2026 年 1.5 倍')), ['text:2026 年 1.5 倍'])
  assert.deepEqual(plain(parseChatText('```\n半截')), ['code:半截'])
  assert.deepEqual(parseChatText(''), [])
})

test('站内链接能点，别的地址照原文显示', () => {
  const line = (text) => parseChatText(text)[0].lines[0]
  assert.deepEqual(line('先看 [《某番》](/works/36)，再看 **[第 2 集](/episodes/7)**。'), [
    { text: '先看 ' },
    { text: '《某番》', to: '/works/36' },
    { text: '，再看 ' },
    { text: '第 2 集', to: '/episodes/7' },
    { text: '。' },
  ])
  for (const bad of ['[点我](https://example.com)', '[点我](//example.com/works/1)', '[点我](javascript:alert(1))', '[点我](/settings/1)', '[点我](/works/1/../../logout)']) {
    assert.ok(line(bad).every((s) => !s.to), bad)
    assert.equal(line(bad).map((s) => s.text).join(''), bad)
  }
  assert.deepEqual(line('库里没有 [魂环](/subjects/718694)')[1], { text: '魂环', to: '/subjects/718694' })
  assert.deepEqual(line('先看 [《某番》](/wor'), [{ text: '先看 《某番》' }])
  assert.deepEqual(line('字幕组 [LoliHouse]'), [{ text: '字幕组 [LoliHouse]' }])
})
