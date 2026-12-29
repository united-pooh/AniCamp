// 追番主流程冒烟（§5.1 / §8.3）：
// 放送表里挑一部有蜜柑对应的番 → 设为在看 → 等蜜柑拉到字幕组 → 点未下载集 → 选字幕组下发 →
// 下载中 → 完成后变已下载 → 首页「在追」亮起播放键。
//
// 用法：node scripts/e2e.mjs [baseUrl]
// 需要：服务端能连上 bgm 与蜜柑（或在设置里配好代理），下载器用演示下载器（fake）。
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
const api = (path, init) =>
  page.evaluate(
    async ([p, i]) => {
      const res = await fetch(`/api/v1${p}`, { credentials: 'same-origin', ...i })
      return res.json()
    },
    [path, init],
  )

try {
  await page.goto(BASE, { waitUntil: 'networkidle' })
  if (page.url().includes('/login')) {
    await page.fill('#username', USER)
    await page.fill('#password', PASS)
    await page.click('button[type=submit]')
    await page.waitForURL(`${BASE}/`, { timeout: 15000 })
  }
  await page.waitForSelector('.week')
  step('首页：在追 + 放送表已加载')

  // 放送表里挑一部：有蜜柑 ID、已播出至少 1 集、还有未下载正片
  const home = await api('/home')
  const works = home.week.flatMap((d) => d.works)
  const pick = works.find((w) => w.mikanId > 0 && w.stat.latestAiredEp >= 1 && w.stat.downloadedMain < w.stat.airedMain)
  if (!pick) throw new Error('放送表里没有可测的番（bgm 同步还没完成？）')
  step(`作品：${pick.titleCn}（id=${pick.id}，蜜柑 #${pick.mikanId}）`)

  await page.goto(`${BASE}/works/${pick.id}`, { waitUntil: 'networkidle' })
  await page.waitForSelector('.work__title')
  if (pick.collection !== 'doing') {
    await page.click('.statusbtn > .btn:first-child')
    step('已设为在看')
  }

  // 等蜜柑拉到发布（蜜柑较慢）
  const t0 = Date.now()
  let releases = 0
  while (Date.now() - t0 < 120000) {
    const d = await api(`/works/${pick.id}`)
    releases = d.episodes.reduce((n, e) => n + e.releases.length, 0)
    if (releases > 0 && !d.refreshing) break
    await page.waitForTimeout(3000)
  }
  if (releases === 0) throw new Error('两分钟内没从蜜柑拉到发布（网络 / 代理？）')
  step(`从蜜柑拉到 ${releases} 条发布，用时 ${Math.round((Date.now() - t0) / 1000)} 秒`)

  await page.reload({ waitUntil: 'networkidle' })
  const missing = page.locator('.epcard--missing .epcard__hit').first()
  if ((await missing.count()) === 0) throw new Error('没有未下载的剧集可测')
  await missing.click()
  await page.waitForSelector('.sheet__panel')
  const options = await page.locator('.sheet .rel').count()
  step(`字幕组弹层已打开：${options} 个版本`)
  if (options === 0) throw new Error('这一集没有字幕组发布，换一部再测')

  await page.click('.sheet__foot .btn--primary')
  await page.waitForSelector('.toast', { timeout: 10000 })
  step(`Toast：${(await page.locator('.toast').first().innerText()).replace(/\s+/g, ' ')}`)

  await page.waitForSelector('.epcard--downloading', { timeout: 30000 })
  step('卡片已进入「下载中」')
  await page.waitForFunction(() => document.querySelectorAll('.epcard--downloading').length === 0, null, {
    timeout: 90000,
  })
  step('下载完成，卡片状态已更新')

  const after = await api(`/works/${pick.id}`)
  step(
    `入库：已下载 ${after.work.stat.downloadedMain} 话，偏好字幕组「${after.work.subgroupPref}」，` +
      `索引文件 ${after.episodes.reduce((n, e) => n + e.files.length, 0)} 个`,
  )

  await page.goto(BASE, { waitUntil: 'networkidle' })
  const lit = page.locator('.rows .row', { hasText: pick.titleCn }).locator('.playbtn')
  await lit.waitFor({ timeout: 10000 }).catch(() => {
    throw new Error('下载完成的集没有在首页「在追」里亮起播放键')
  })
  step(`首页「在追」里这部番能直接播：第 ${(await lit.innerText()).trim()} 话`)

  console.log(problems.length ? `\n前端报错：${problems.join(' | ')}` : '\n主流程通过，无前端报错')
} catch (err) {
  console.error(`\n✗ 失败：${err.message}`)
  if (problems.length) console.error(`前端报错：${problems.join(' | ')}`)
  process.exitCode = 1
} finally {
  await browser.close()
}
