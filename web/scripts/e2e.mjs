// 主流程冒烟（§5.1）：点未下载集 → 选字幕组 → 下发 → 卡片进入下载中 → 完成后变已下载。
//
// 用法：node scripts/e2e.mjs [baseUrl]
import { chromium } from 'playwright-core'

const BASE = process.argv[2] ?? 'http://localhost:8099'
const CHROME = process.env.CHROME_PATH ?? '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
const USER = process.env.ANICAMP_USER ?? 'pooh'
const PASS = process.env.ANICAMP_PASS ?? 'anicamp123'

const browser = await chromium.launch({ executablePath: CHROME, headless: true })
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
const page = await ctx.newPage()
const problems = []
page.on('pageerror', (e) => problems.push(`pageerror: ${e.message}`))

const step = (msg) => console.log(`• ${msg}`)

try {
  await page.goto(BASE, { waitUntil: 'networkidle' })
  if (page.url().includes('/login')) {
    await page.fill('#username', USER)
    await page.fill('#password', PASS)
    await page.click('button[type=submit]')
    await page.waitForURL(`${BASE}/`, { timeout: 15000 })
  }

  // 找一部有未下载正片的作品
  const workId = await page.evaluate(async () => {
    const res = await fetch('/api/v1/works?limit=60', { credentials: 'same-origin' })
    const data = await res.json()
    for (const w of data.works) {
      if (w.stat.downloadedMain > 0 && w.stat.downloadedMain < w.stat.totalMain) return w.id
    }
    return data.works[0]?.id ?? null
  })
  step(`作品 id=${workId}`)

  await page.goto(`${BASE}/works/${workId}`, { waitUntil: 'networkidle' })
  await page.waitForSelector('.work__title')

  const missing = page.locator('.epcard--missing .epcard__hit').first()
  if ((await missing.count()) === 0) throw new Error('没有未下载的剧集可测')
  await missing.click()
  await page.waitForSelector('.sheet__panel')
  step('字幕组弹层已打开')

  const prefChip = await page.locator('.chip--pref').count()
  step(`弹层内「上次使用」标记数：${prefChip}`)

  await page.click('.sheet__foot .btn--primary')
  await page.waitForSelector('.toast', { timeout: 10000 })
  const toastText = await page.locator('.toast').first().innerText()
  step(`Toast：${toastText.replace(/\s+/g, ' ')}`)

  // 等卡片进入下载中
  await page.waitForSelector('.epcard--downloading', { timeout: 15000 })
  step('卡片已进入「下载中」')

  // 等完成（假下载器约十几秒）
  await page.waitForFunction(
    () => document.querySelectorAll('.epcard--downloading').length === 0,
    null,
    { timeout: 60000 },
  )
  step('下载完成，卡片状态已更新')

  const after = await page.evaluate(async (id) => {
    const res = await fetch(`/api/v1/works/${id}`, { credentials: 'same-origin' })
    const d = await res.json()
    return {
      downloaded: d.work.stat.downloadedMain,
      total: d.work.stat.totalMain,
      pref: d.work.subgroupPref,
      files: d.episodes.reduce((n, e) => n + e.files.length, 0),
    }
  }, workId)
  step(`入库结果：已下载 ${after.downloaded}/${after.total} 话，索引文件 ${after.files} 个，偏好字幕组「${after.pref}」`)

  console.log(problems.length ? `\n前端报错：${problems.join(' | ')}` : '\n主流程通过，无前端报错')
} catch (err) {
  console.error(`\n✗ 失败：${err.message}`)
  if (problems.length) console.error(`前端报错：${problems.join(' | ')}`)
  process.exitCode = 1
} finally {
  await browser.close()
}
