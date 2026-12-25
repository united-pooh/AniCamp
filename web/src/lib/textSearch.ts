export type SearchOptions = {
  matchCase: boolean
  wholeWord: boolean
  regex: boolean
}

export const NO_OPTIONS: SearchOptions = { matchCase: false, wholeWord: false, regex: false }

/** 每条表达式都要命中；invalid 时什么都不该匹配。 */
export type Search = { patterns: RegExp[]; invalid: boolean }

const escapeRegex = (s: string) => s.replace(/[\\^$.*+?()[\]{}|/]/g, '\\$&')

// 正则自带的 \b 只认英文字母，中文标题要按 Unicode 的文字和数字判断边界
const wholeWordOf = (source: string) => `(?<![\\p{L}\\p{N}_])(?:${source})(?![\\p{L}\\p{N}_])`

export function compileSearch(input: string, { matchCase, wholeWord, regex }: SearchOptions): Search {
  if (!input.trim()) return { patterns: [], invalid: false }
  const flags = matchCase ? 'gu' : 'giu'
  const sources = regex ? [input] : input.trim().split(/\s+/).map(escapeRegex)
  try {
    const patterns = sources.map((source) => {
      const plain = new RegExp(source, flags) // 先单独检查：「a)(b」包一层括号后反而能编译
      return wholeWord ? new RegExp(wholeWordOf(source), flags) : plain
    })
    return { patterns, invalid: false }
  } catch {
    return { patterns: [], invalid: true }
  }
}

export function matchesFields({ patterns, invalid }: Search, fields: string[]): boolean {
  return !invalid && patterns.every((p) => fields.some((f) => f.search(p) >= 0))
}

/** 把文字切成命中和没命中的片段，用来高亮。 */
export function splitHits(text: string, { patterns }: Search): { text: string; hit: boolean }[] {
  const spans = patterns
    .flatMap((p) => [...text.matchAll(p)].map((m) => ({ from: m.index, to: m.index + m[0].length })))
    .filter((s) => s.to > s.from)
    .sort((a, b) => a.from - b.from)

  const parts: { text: string; hit: boolean }[] = []
  let at = 0
  for (const { from, to } of spans) {
    if (to <= at) continue
    if (from > at) parts.push({ text: text.slice(at, from), hit: false })
    const last = parts.at(-1)
    if (from < at && last) last.text += text.slice(at, to)
    else parts.push({ text: text.slice(Math.max(from, at), to), hit: true })
    at = to
  }
  if (at < text.length) parts.push({ text: text.slice(at), hit: false })
  return parts
}
