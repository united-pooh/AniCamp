// 提交守卫：校验约定式提交 + gitmoji 的首行（docs/commit-convention.md）。
//
// 用法：
//   node scripts/check-commit.mjs <commit-msg 文件>   # 钩子调用，默认 .git/COMMIT_EDITMSG
//   node scripts/check-commit.mjs --message "✨ feat(web): 标题"
//
// 规则：
//   1. 首行 <emoji> <type>[(scope)][!]: <中文标题>
//   2. emoji 与 type 一一对应
//   3. scope 可选，小写 ASCII
//   4. 标题含中文字符，不以句号收尾，首行不超过 72 个字符
// 免检：Merge / Revert " / fixup! / squash! / amend!
import { readFileSync } from 'node:fs'

const TYPES = {
  '✨': 'feat',
  '🐛': 'fix',
  '📝': 'docs',
  '💄': 'style',
  '♻️': 'refactor',
  '♻': 'refactor',
  '⚡': 'perf',
  '✅': 'test',
  '📦': 'build',
  '👷': 'ci',
  '🔧': 'chore',
  '⏪': 'revert',
  '⏪️': 'revert',
}

const EXEMPT = /^(Merge |Revert "|fixup!|squash!|amend!)/

function readMessage(argv) {
  const flag = argv.indexOf('--message')
  if (flag !== -1) return argv[flag + 1] ?? ''
  const file = argv[0] ?? '.git/COMMIT_EDITMSG'
  return readFileSync(file, 'utf8')
}

function firstLine(raw) {
  const lines = raw
    .replace(/\r\n/g, '\n')
    .split('\n')
    .filter((l) => !l.startsWith('#'))
  while (lines.length && lines[lines.length - 1].trim() === '') lines.pop()
  return lines[0] ?? ''
}

function check(subject) {
  if (subject.trim() === '') return ['提交信息为空']
  if (EXEMPT.test(subject)) return []

  const problems = []
  const m = subject.match(/^(\S+) ([a-z]+)(?:\(([^()]*)\))?(!)?: (.+)$/)
  if (!m) {
    return [
      `首行不是「<emoji> <type>(<scope>): <中文标题>」：${subject}`,
      '示例：✨ feat(web): 我的追番页',
    ]
  }
  const [, emoji, type, scope, bang, title] = m

  if (!(emoji in TYPES)) {
    problems.push(`emoji「${emoji}」不在规范表里（docs/commit-convention.md 的 type ↔ gitmoji）`)
  } else if (TYPES[emoji] !== type) {
    problems.push(`emoji「${emoji}」应对应 ${TYPES[emoji]}，这里写的是 ${type}`)
  }
  if (!Object.values(TYPES).includes(type)) {
    problems.push(`type「${type}」不在规范里，可用：feat fix docs style refactor perf test build ci chore revert`)
  }
  if (scope !== undefined && !/^[a-z0-9-]+$/.test(scope)) {
    problems.push(`scope「${scope}」只能用小写 ASCII（字母、数字、连字符）`)
  }
  if (!/[一-龥]/.test(title)) {
    problems.push('标题必须是中文（要含中文字符）')
  }
  if (/[。.]$/.test(title)) {
    problems.push('标题末尾不要加句号')
  }
  const len = [...subject].length
  if (len > 72) {
    problems.push(`首行 ${len} 个字符，超过 72；把细节移到正文`)
  }
  void bang
  return problems
}

const subject = firstLine(readMessage(process.argv.slice(2)))
const problems = check(subject)

if (problems.length) {
  console.error('提交信息不符合 docs/commit-convention.md：')
  for (const p of problems) console.error(`  - ${p}`)
  console.error(`\n收到的首行：${subject}`)
  process.exit(1)
}
console.log(`提交信息通过：${subject}`)
