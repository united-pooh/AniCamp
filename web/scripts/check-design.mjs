// 设计系统守卫：检查 src/styles 下（tokens.css 除外）有没有绕过 token 的裸值。
//
// 用法：node scripts/check-design.mjs
// 规则：
//   1. 不允许裸 rgba()（渐变里的色标除外）
//   2. 不允许裸 #hex 颜色（渐变里的色标除外）
//   3. border-radius 不允许写死 px（50% 圆形除外）
//   4. 不允许写死 ms 时长（prefers-reduced-motion 的 0.01ms 除外）
//   5. 不允许写死 blur(Npx)
//   6. 不允许写死应用级 z-index（≥5）；0–3 留给组件内部叠放
//   7. padding / margin / gap / inset 等间距不允许写死 px，只用 --space-*（0 和 1px 的线除外）
//   8. 字号只用 --text-*，行高只用 --lead-* 或 1，字重只有 400 和 600，不调字距
//   9. TSX 里不写行内的间距、字号、圆角；图标只有 16 / 20 / 24（类型里也限了）
//
// 目的：让「间距 / 字号 / 圆角 / 透明度 / 动效 / 层级」只有 tokens.css 一个来源，
// 别的 agent 改界面时不会各写一套。
import { globSync, readFileSync, readdirSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const DIR = fileURLToPath(new URL('../src/styles/', import.meta.url))
const files = readdirSync(DIR).filter((f) => f.endsWith('.css') && f !== 'tokens.css')

const problems = []

function insideGradient(text, idx) {
  const start = Math.max(text.lastIndexOf(';', idx), text.lastIndexOf('{', idx))
  return /gradient\(/.test(text.slice(start, idx))
}

function lineOf(text, idx) {
  return text.slice(0, idx).split('\n').length
}

for (const file of files) {
  const raw = readFileSync(join(DIR, file), 'utf8')
  const text = raw.replace(/\/\*[\s\S]*?\*\//g, (m) => m.replace(/[^\n]/g, ' '))

  const scan = (re, message, { allowInGradient = false, skip } = {}) => {
    re.lastIndex = 0
    let m
    while ((m = re.exec(text))) {
      if (skip && skip(m)) continue
      if (allowInGradient && insideGradient(text, m.index)) continue
      problems.push(`${file}:${lineOf(text, m.index)}  ${message}  →  ${m[0].trim()}`)
    }
  }

  scan(/rgba\([^)]*\)/g, '裸 rgba()，改用 --tint-* / --glass / --scrim 等 token', {
    allowInGradient: true,
  })
  scan(/#[0-9a-fA-F]{3,8}\b/g, '裸 #hex 颜色，改用 token', { allowInGradient: true })
  scan(/border-radius:\s*(?!50%|var\()[^;]*\d+px/g, '写死的圆角，改用 --radius-*')
  scan(/\b\d{2,4}ms\b/g, '写死的时长，改用 --dur-*', { skip: (m) => m[0] === '01ms' })
  scan(/blur\(\d+px\)/g, '写死的模糊半径，改用 --blur-*')
  scan(/z-index:\s*\d+/g, '写死的应用级层级，改用 --z-*', {
    skip: (m) => Number(m[0].replace(/\D+/g, '')) < 5,
  })
  scan(
    /(?<![\w-])(?:(?:scroll-)?(?:padding|margin)(?:-[a-z]+)*|(?:row-|column-)?gap|inset(?:-[a-z]+)*|top|right|bottom|left):[^;{}]*?(?<![\d.])(?!1px)\d*\.?\d+px[^;{}]*/g,
    '写死的间距，改用 --space-*',
  )
  scan(/(?<![\w-])font-size:(?!\s*(?:var\(--text-|inherit))[^;]+/g, '写死的字号，改用 --text-*')
  scan(/(?<![\w-])line-height:(?!\s*(?:var\(--lead-|1;))[^;]+;/g, '写死的行高，改用 --lead-*')
  scan(/(?<![\w-])font-weight:(?!\s*(?:400|600|inherit))[^;]+/g, '字重只有 400 和 600')
  scan(/(?<![\w-])letter-spacing:[^;]+/g, '不调字距')
}

const SRC = fileURLToPath(new URL('../src/', import.meta.url))
const pages = globSync('**/*.tsx', { cwd: SRC }).map((f) => join(SRC, f))
for (const path of pages) {
  const text = readFileSync(path, 'utf8')
  const scan = (re, message) => {
    for (const m of text.matchAll(re)) problems.push(`${relative(SRC, path)}:${lineOf(text, m.index)}  ${message}  →  ${m[0].trim()}`)
  }
  scan(/style=\{\{[^}]*\b(?:margin|padding|gap|fontSize|borderRadius)\w*:[^}]*\}/g, '行内的间距或字号，写进样式文件')
  scan(/<Icon\b[^>]*\bsize=\{(?!16\}|20\}|24\})[^}]*\}/g, '图标只有 16 / 20 / 24')
}

if (problems.length) {
  console.error(`✗ 设计系统检查未通过（${problems.length} 处）：\n`)
  for (const p of problems) console.error('  ' + p)
  console.error('\n取值一律来自 src/styles/tokens.css；渐变里的色标允许自定义。')
  process.exit(1)
}
console.log(`✓ 设计系统检查通过（${files.length} 个样式文件、${pages.length} 个组件，裸值 0 处）`)
