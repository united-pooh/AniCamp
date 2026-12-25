import { test } from 'node:test'
import assert from 'node:assert/strict'
import { compileSearch, matchesFields, splitHits } from '../src/lib/textSearch.ts'

const OFF = { matchCase: false, wholeWord: false, regex: false }
const NAME = '《葬送的芙莉莲》 - S01E10'
const FIELDS = [NAME, '葬送的芙莉莲', '黄金乡的马哈特', 'LoliHouse', '1080p']

const found = (input, options = {}, fields = FIELDS) => {
  const search = compileSearch(input, { ...OFF, ...options })
  assert.equal(search.invalid, false, input)
  return matchesFields(search, fields)
}

test('没输入内容时全部匹配', () => {
  for (const input of ['', '   ']) assert.equal(found(input), true)
  for (const input of ['', '   ']) assert.equal(found(input, { regex: true }), true)
})

test('默认不分大小写；打开后要一致', () => {
  assert.equal(found('lolihouse'), true)
  assert.equal(found('lolihouse', { matchCase: true }), false)
  assert.equal(found('LoliHouse', { matchCase: true }), true)
})

test('空格隔开的词要同时满足，可以落在不同的字段里', () => {
  assert.equal(found('芙莉莲 lolihouse'), true)
  assert.equal(found('芙莉莲  ANi'), false)
  assert.equal(found(' 马哈特 '), true)
})

test('不开正则时符号按原文搜', () => {
  assert.equal(found('S01E1.'), false)
  assert.equal(found('(', {}, ['某番 (2024)']), true)
})

test('全字匹配：前后不能紧挨着文字或数字，中文也一样', () => {
  assert.equal(found('S01E1'), true)
  assert.equal(found('S01E1', { wholeWord: true }), false)
  assert.equal(found('s01e10', { wholeWord: true }), true)
  assert.equal(found('葬送', { wholeWord: true }), false)
  assert.equal(found('葬送的芙莉莲', { wholeWord: true }), true)
  assert.equal(found('葬送的芙莉莲 1080p', { wholeWord: true }), true)
})

test('正则：整个输入是一条表达式，^ $ 指单个字段的开头和结尾', () => {
  assert.equal(found('S01E(09|10)$', { regex: true }), true)
  assert.equal(found('S01E0[1-3]$', { regex: true }), false)
  assert.equal(found('^loli', { regex: true }), true)
  assert.equal(found('^loli', { regex: true, matchCase: true }), false)
  assert.equal(found('芙莉莲 LoliHouse', { regex: true }), false)
  assert.equal(found('E\\d', { regex: true, wholeWord: true }), false)
  assert.equal(found('S01E1|E10', { regex: true, wholeWord: true }), false)
})

test('正则写错时报错并且什么都不匹配，包一层全字匹配也不能蒙混过去', () => {
  for (const input of ['S01E(', '[', 'a)(b'])
    for (const wholeWord of [false, true]) {
      const search = compileSearch(input, { ...OFF, regex: true, wholeWord })
      assert.equal(search.invalid, true, input)
      assert.equal(matchesFields(search, FIELDS), false, input)
    }
})

test('命中的片段切得出来，拼回去和原文一样', () => {
  const search = compileSearch('芙莉莲 e10', OFF)
  const parts = splitHits(NAME, search)
  assert.deepEqual(parts.filter((p) => p.hit).map((p) => p.text), ['芙莉莲', 'E10'])
  assert.equal(parts.map((p) => p.text).join(''), NAME)
})

test('多个词命中同一处时合并，不重复', () => {
  const search = compileSearch('S01 01E1', OFF)
  assert.deepEqual(splitHits('S01E10', search), [
    { text: 'S01E1', hit: true },
    { text: '0', hit: false },
  ])
})

test('能匹配空串的正则不会死循环，也不产生空的高亮', () => {
  const search = compileSearch('x*', { ...OFF, regex: true })
  assert.equal(matchesFields(search, FIELDS), true)
  assert.deepEqual(splitHits('abc', search), [{ text: 'abc', hit: false }])
  assert.deepEqual(splitHits('', search), [])
})
