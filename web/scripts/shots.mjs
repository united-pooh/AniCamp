// 截图验证脚本：起一个无头 Chrome，走一遍主要页面并把截图落到 /tmp/anicamp-shots。
//
// 用法：node scripts/shots.mjs [baseUrl] [outDir]
// 依赖：playwright-core（不下载浏览器，直接用本机 Chrome）。
import { chromium } from 'playwright-core'
import { mkdirSync } from 'node:fs'

const BASE = process.argv[2] ?? 'http://localhost:8099'
const OUT = process.argv[3] ?? '/tmp/anicamp-shots'
const CHROME = process.env.CHROME_PATH ?? '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
const USER = process.env.ANICAMP_USER ?? 'pooh'
const PASS = process.env.ANICAMP_PASS ?? 'anicamp123'

mkdirSync(OUT, { recursive: true })

const browser = await chromium.launch({
  executablePath: CHROME,
  headless: true,
  args: ['--force-color-profile=srgb', '--font-render-hinting=none'],
})

const errors = []

async function shot(page, name) {
  await page.waitForTimeout(500)
  // 等图片真正加载完再截，否则会把「还没画出来」误判成「图裂了」
  await page.evaluate(async () => {
    const pending = Array.from(document.images).filter((i) => !i.complete)
    await Promise.race([
      Promise.all(
        pending.map(
          (i) =>
            new Promise((resolve) => {
              i.addEventListener('load', resolve, { once: true })
              i.addEventListener('error', resolve, { once: true })
            }),
        ),
      ),
      new Promise((resolve) => setTimeout(resolve, 8000)),
    ])
  })
  await page.waitForTimeout(300)
  await page.screenshot({ path: `${OUT}/${name}.png` })
  console.log(`✓ ${name}.png`)
}

async function desktop() {
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1 })
  const page = await ctx.newPage()
  page.on('pageerror', (e) => errors.push(`pageerror: ${e.message}`))
  page.on('console', (m) => {
    if (m.type() === 'error') errors.push(`console: ${m.text()}`)
  })

  await page.goto(BASE, { waitUntil: 'networkidle' })
  await shot(page, '01-login')

  // 登录
  if (page.url().includes('/login')) {
    await page.fill('#username', USER)
    await page.fill('#password', PASS)
    await page.click('button[type=submit]')
    await page.waitForURL(`${BASE}/`, { timeout: 15000 })
  }
  await page.waitForSelector('.week', { timeout: 15000 })
  await shot(page, '02-home-board')

  await page.evaluate(() => document.querySelector('.week')?.scrollIntoView({ behavior: 'instant' }))
  await shot(page, '03-home-calendar')

  await page.evaluate(() => window.scrollTo({ top: 0, behavior: 'instant' }))

  // 找一部有已下载内容的作品
  const workId = await page.evaluate(async () => {
    const res = await fetch('/api/v1/tasks', { credentials: 'same-origin' })
    const data = await res.json()
    const t = data.tasks.find((x) => !x.isCollection && x.status === 'completed')
    return t ? t.workId : null
  })

  if (workId) {
    await page.goto(`${BASE}/works/${workId}`, { waitUntil: 'networkidle' })
    await page.waitForSelector('.work__title')
    await shot(page, '04-work-hero')

    await page.evaluate(() => window.scrollTo({ top: 620, behavior: 'instant' }))
    await shot(page, '05-work-episodes')

    // 打开字幕组弹层：点一张未下载的卡片
    const missing = page.locator('.epcard--missing .epcard__hit').first()
    if (await missing.count()) {
      await missing.click()
      await page.waitForSelector('.sheet__panel')
      await shot(page, '06-subgroup-sheet')
      await page.keyboard.press('Escape')
      await page.waitForTimeout(400)
    }

    await page.evaluate(() => window.scrollTo({ top: 1400, behavior: 'instant' }))
    await shot(page, '07-work-series-details')
  }

  // 搜索：番、系列、人物一起出
  await page.goto(BASE, { waitUntil: 'networkidle' })
  const title = await page.locator('.workcard__title').first().innerText()
  await page.keyboard.press('ControlOrMeta+k')
  await page.fill('.finder input', title)
  await page.waitForTimeout(800)
  await shot(page, '08-search')
  const seriesId = await page.evaluate(async () => {
    const { series } = await (await fetch('/api/v1/series')).json()
    return series.find((s) => s.works.length > 1)?.id ?? series[0]?.id
  })
  if (seriesId) {
    await page.goto(`${BASE}/series/${seriesId}`, { waitUntil: 'networkidle' })
    await page.waitForSelector('.work__title')
    await shot(page, '09-series-detail')
  }

  await page.goto(`${BASE}/tasks`, { waitUntil: 'networkidle' })
  await shot(page, '10-tasks')

  await page.goto(`${BASE}/library`, { waitUntil: 'networkidle' })
  await shot(page, '11-library')

  await page.goto(`${BASE}/settings`, { waitUntil: 'networkidle' })
  await shot(page, '12-settings')
  await page.goto(`${BASE}/settings/ffmpeg`, { waitUntil: 'networkidle' })
  await shot(page, '15-settings-ffmpeg')

  await page.goto(`${BASE}/pending`, { waitUntil: 'networkidle' })
  await shot(page, '14-pending')

  // 播放页：任意一个已入库的正片
  const fileId = await page.evaluate(async () => {
    const res = await fetch('/api/v1/tasks', { credentials: 'same-origin' })
    const data = await res.json()
    for (const t of data.tasks.filter((x) => x.status === 'completed')) {
      const w = await (await fetch(`/api/v1/works/${t.workId}`, { credentials: 'same-origin' })).json()
      for (const e of w.episodes) if (e.files.length) return e.files[0].id
    }
    return null
  })
  if (fileId) {
    // 播放页的视频流一直在传输，等不到 networkidle
    await page.goto(`${BASE}/play/${fileId}`, { waitUntil: 'domcontentloaded' })
    await page.waitForSelector('.player__video')
    await page.waitForTimeout(1500)
    await shot(page, '13-player')
  }

  await ctx.close()
}

async function mobile() {
  const ctx = await browser.newContext({
    viewport: { width: 390, height: 844 },
    deviceScaleFactor: 2,
    isMobile: true,
    hasTouch: true,
  })
  const page = await ctx.newPage()
  await page.goto(BASE, { waitUntil: 'networkidle' })
  if (page.url().includes('/login')) {
    await page.fill('#username', USER)
    await page.fill('#password', PASS)
    await page.click('button[type=submit]')
    await page.waitForURL(`${BASE}/`, { timeout: 15000 })
  }
  await page.waitForSelector('.week')
  await shot(page, '20-mobile-home')

  const workId = await page.evaluate(async () => {
    const res = await fetch('/api/v1/tasks', { credentials: 'same-origin' })
    const data = await res.json()
    const t = data.tasks.find((x) => !x.isCollection && x.status === 'completed')
    return t ? t.workId : null
  })
  if (workId) {
    await page.goto(`${BASE}/works/${workId}`, { waitUntil: 'networkidle' })
    await page.waitForSelector('.work__title')
    await shot(page, '21-mobile-work')
    await page.evaluate(() => window.scrollTo({ top: 560, behavior: 'instant' }))
    await shot(page, '22-mobile-episodes')
  }
  await ctx.close()
}

try {
  await desktop()
  await mobile()
} finally {
  await browser.close()
}

if (errors.length) {
  console.log('\n前端报错：')
  for (const e of [...new Set(errors)].slice(0, 20)) console.log(' -', e)
} else {
  console.log('\n没有捕获到前端报错')
}
