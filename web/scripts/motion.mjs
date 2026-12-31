// 动效验证：真实浏览器里逐项断言动画确实发生、能打断、返回能还原（设计见
// docs/superpowers/specs/2026-12-24-web-motion-design.md §7）。
//
// 用法：node scripts/motion.mjs [baseUrl] [只跑名字里含这个词的用例]
// 需要：库里有放送表和几部收藏过的番（媒体库的筛选至少四项）；首页「在追」里至少有一部能看的番（先跑一遍 e2e.mjs 就有）。
import { chromium } from 'playwright-core'

const BASE = process.argv[2] ?? 'http://localhost:8099'
const ONLY = process.argv[3] ?? ''
const CHROME = process.env.CHROME_PATH ?? '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
const USER = process.env.ANICAMP_USER ?? 'pooh'
const PASS = process.env.ANICAMP_PASS ?? 'anicamp123'
const DESKTOP = { width: 1440, height: 900 }

const browser = await chromium.launch({ executablePath: CHROME, headless: true })

// 记下每次页面过渡：所有图层的名字、起止尺寸
function recordTransitions() {
  window.__views = []
  const native = Document.prototype.startViewTransition
  if (!native) return
  Document.prototype.startViewTransition = function (arg) {
    const view = { groups: [], done: false, at: performance.now() }
    window.__views.push(view)
    const t = native.call(this, arg)
    t.ready.then(
      () => {
        for (const a of document.getAnimations()) {
          const pseudo = a.effect?.pseudoElement ?? ''
          const m = /^::view-transition-group\((.+)\)$/.exec(pseudo)
          if (!m) continue
          const frames = a.effect.getKeyframes()
          const size = (f) => ({ w: Math.round(parseFloat(f?.width)), h: Math.round(parseFloat(f?.height)) })
          if (frames.some((f) => f.width)) {
            // 终点尺寸要把时间拨到结尾才读得到
            const now = a.currentTime
            a.currentTime = a.effect.getComputedTiming().endTime - 0.01
            const to = size(getComputedStyle(document.documentElement, pseudo))
            a.currentTime = now
            view.groups.push({ name: m[1], from: size(frames[0]), to })
          }
        }
      },
      () => (view.skipped = true),
    )
    t.finished.finally(() => (view.done = true))
    return t
  }
}

const problems = []
let storage
async function open(options = {}) {
  const ctx = await browser.newContext({ viewport: DESKTOP, storageState: storage, ...options })
  await ctx.addInitScript(recordTransitions)
  const page = await ctx.newPage()
  page.setDefaultTimeout(10_000)
  page.on('pageerror', (e) => problems.push(`pageerror: ${e.message}`))
  page.on('console', (m) => {
    if (m.type() === 'error' && !/Failed to load resource/.test(m.text())) problems.push(`console: ${m.text()}`)
  })
  return page
}

const assert = (ok, message) => {
  if (!ok) throw new Error(message)
}
const near = (a, b, tolerance = 2) => Math.abs(a - b) <= tolerance
const box = (page, selector) =>
  page.evaluate((s) => {
    const r = document.querySelector(s)?.getBoundingClientRect()
    return r ? { x: r.x, y: r.y, w: r.width, h: r.height } : null
  }, selector)
const views = (page) => page.evaluate(() => window.__views)
const zooms = (page) =>
  page.evaluate(() => window.__views.flatMap((v) => v.groups.filter((g) => g.name.startsWith('motion-view-'))))
const settled = async (page) => {
  await page.waitForTimeout(80)
  await page.waitForFunction(() => window.__views.every((v) => v.done))
}
const home = async (page) => {
  await page.goto(BASE, { waitUntil: 'load' })
  await page.waitForSelector('.week__grid .workcard')
}


/** 从现在起逐帧记下 selector 画出来的样子（等这一帧的脚本都跑完再读），约 0.9 秒；用 frames() 取回 */
const watch = (page, selector) =>
  page.evaluate((s) => {
    const began = performance.now()
    window.__frames = new Promise((resolve) => {
      const seen = []
      const look = () => {
        const ms = performance.now() - began
        const el = document.querySelector(s)
        if (el) {
          const r = el.getBoundingClientRect()
          const d = el.getAttribute('d')
          seen.push({ ms, x: r.x, y: r.y, w: r.width, h: r.height, d, opacity: Number(getComputedStyle(el).opacity) })
        }
        if (ms < 900) next()
        else resolve(seen)
      }
      const next = () => requestAnimationFrame(() => setTimeout(look))
      next()
    })
    return true
  }, selector)
const frames = (page) => page.evaluate(() => window.__frames)
/** 路径里有几块：底块、剩下的那滴、中间的丝 */
const pieces = (f) => (f.d ? f.d.split('Z').length - 1 : 0)

const cases = []
const test = (name, run) => cases.push([name, run])

// ---------- 按下反馈 ----------
test('按下：按钮略微缩小，松开恢复', async () => {
  const page = await open()
  await home(page)
  const btn = page.locator('.stage__actions .btn').first()
  await btn.hover()
  const scale = () => btn.evaluate((el) => new DOMMatrix(getComputedStyle(el).transform).a)
  await page.mouse.down()
  await page.waitForTimeout(250)
  const pressed = await scale()
  await page.mouse.move(700, 5)
  await page.mouse.up()
  await page.waitForTimeout(300)
  assert(near(pressed, 0.97, 0.005), `按下时缩放 ${pressed}`)
  assert(near(await scale(), 1, 0.005), '松开后没有恢复')
})

// ---------- 菜单与弹窗 ----------
const menuOrigin = (page) =>
  page.evaluate(() => {
    const el = [...document.querySelectorAll('.menu')].at(-1)
    const [ox, oy] = getComputedStyle(el).transformOrigin.split(' ').map(parseFloat)
    return { x: el.offsetLeft + ox, y: el.offsetTop + oy }
  })

test('菜单：从指针处展开，关闭时有收起过程', async () => {
  const page = await open()
  await home(page)
  const card = page.locator('.week__grid .workcard').first()
  await card.scrollIntoViewIfNeeded()
  const b = await card.boundingBox()
  const at = { x: Math.round(b.x + 40), y: Math.round(b.y + 60) }
  await page.mouse.click(at.x, at.y, { button: 'right' })
  await page.waitForSelector('.menu')
  const origin = await menuOrigin(page)
  assert(near(origin.x, at.x) && near(origin.y, at.y), `展开原点 ${JSON.stringify(origin)}，指针 ${JSON.stringify(at)}`)
  await page.waitForTimeout(400)
  await page.keyboard.press('Escape')
  await page.waitForTimeout(40)
  const leaving = await page.evaluate(() => {
    const el = document.querySelector('.menu')
    return el && { shown: el.getBoundingClientRect().height / el.offsetHeight, events: getComputedStyle(el).pointerEvents }
  })
  assert(leaving && leaving.shown < 1, `关闭 40ms 后应正在缩回：${JSON.stringify(leaving)}`)
  assert(leaving.events === 'none', '收起中的菜单还能点到')
  await page.waitForTimeout(400)
  assert((await page.locator('.menu').count()) === 0, '菜单没有移除')
})

test('菜单：靠近右下角时整块留在屏幕里，原点仍在指针处', async () => {
  const page = await open()
  await home(page)
  const at = await page.evaluate(() => {
    const cards = [...document.querySelectorAll('.week__grid .workcard')]
    const right = cards.reduce((a, c) => (c.getBoundingClientRect().right > a.getBoundingClientRect().right ? c : a))
    window.scrollBy(0, right.getBoundingClientRect().bottom - window.innerHeight + 10)
    const r = right.getBoundingClientRect()
    return { x: Math.round(r.right - 12), y: Math.round(r.bottom - 70) }
  })
  await page.mouse.click(at.x, at.y, { button: 'right' })
  await page.waitForSelector('.menu')
  await page.waitForTimeout(400)
  const m = await box(page, '.menu')
  assert(m.x + m.w <= DESKTOP.width && m.y + m.h <= DESKTOP.height, `菜单越界 ${JSON.stringify(m)}`)
  const origin = await menuOrigin(page)
  assert(near(origin.x, at.x) && near(origin.y, at.y), `原点 ${JSON.stringify(origin)}，指针 ${JSON.stringify(at)}`)
})

test('菜单：收起途中再次右键，新菜单出现在新位置', async () => {
  const page = await open()
  await home(page)
  const card = page.locator('.week__grid .workcard').first()
  await card.scrollIntoViewIfNeeded()
  const b = await card.boundingBox()
  await page.mouse.click(b.x + 20, b.y + 20, { button: 'right' })
  await page.waitForSelector('.menu')
  await page.waitForTimeout(300)
  const first = await box(page, '.menu')
  await page.mouse.click(b.x + 5, b.y + 150, { button: 'right' })
  await page.waitForTimeout(30)
  const old = await box(page, '.menu')
  assert(near(old.x, first.x, 12) && near(old.y, first.y, 12), '旧菜单被挪走了')
  await page.waitForTimeout(400)
  assert((await page.locator('.menu').count()) === 1, '应只剩一个菜单')
  const origin = await menuOrigin(page)
  assert(near(origin.x, b.x + 5) && near(origin.y, b.y + 150), `新菜单原点 ${JSON.stringify(origin)}`)
})

test('弹窗：朝触发处放大，关闭时有收起过程', async () => {
  const page = await open()
  await home(page)
  const card = page.locator('.week__grid .workcard').first()
  await card.scrollIntoViewIfNeeded()
  const b = await card.boundingBox()
  await page.mouse.click(b.x + 20, b.y + 20, { button: 'right' })
  await page.waitForTimeout(600)
  const item = page.getByRole('menuitem', { name: '编辑图片…' })
  const at = await item.boundingBox()
  await item.click()
  await page.waitForSelector('.sheet__panel')
  const origin = await page.evaluate(() => {
    const el = document.querySelector('.sheet__panel')
    const [ox, oy] = getComputedStyle(el).transformOrigin.split(' ').map(parseFloat)
    return { x: el.offsetLeft + ox, y: el.offsetTop + oy }
  })
  assert(
    near(origin.x, at.x + at.width / 2, 3) && near(origin.y, at.y + at.height / 2, 3),
    `原点 ${JSON.stringify(origin)}，触发处 ${JSON.stringify(at)}`,
  )
  await page.waitForTimeout(600)
  await page.keyboard.press('Escape')
  await page.waitForTimeout(50)
  const opacity = await page.evaluate(() => {
    const el = document.querySelector('.sheet__panel')
    return el ? Number(getComputedStyle(el).opacity) : null
  })
  assert(opacity !== null && opacity < 1, `关闭 50ms 后应正在淡出：${opacity}`)
  await page.waitForTimeout(500)
  assert((await page.locator('.sheet').count()) === 0, '弹窗没有移除')
  assert((await page.evaluate(() => document.body.style.overflow)) !== 'hidden', '滚动锁没有解开')
})

// ---------- 选中与展开 ----------
/** 媒体库的筛选：有内容的才显示，至少要有四个才看得出滑动 */
const filters = async (page) => {
  await page.goto(`${BASE}/library`)
  const pills = page.locator('.library__filters .pill')
  await pills.nth(1).waitFor()
  await page.waitForTimeout(300)
  const last = (await pills.count()) - 1
  assert(last >= 3, '筛选不够四个，无法测试')
  return { pills, last }
}

test('胶囊：选中底块滑到新位置', async () => {
  const page = await open()
  const { pills, last } = await filters(page)
  await pills.nth(0).click()
  await page.waitForTimeout(600)
  const from = await pills.nth(0).boundingBox()
  const to = await pills.nth(last).boundingBox()
  await watch(page, '.library__filters .trail path')
  await pills.nth(last).click()
  const seen = (await frames(page)).filter((f) => f.d)
  const middle = seen.filter((f) => f.x + f.w > from.x + from.width + 20 && f.x + f.w < to.x + to.width - 20)
  assert(middle.length >= 2, `没有滑动过程，只有 ${seen.length} 帧`)
  assert(seen.some((f) => pieces(f) === 3 && f.w > from.width * 1.5), '没有拉出丝')
  assert(seen.some((f) => pieces(f) === 2), '丝没有扯断')
  assert(seen.at(-1).ms - seen[0].ms < 600, `拖了 ${Math.round(seen.at(-1).ms - seen[0].ms)} 毫秒`)
  assert(!(await page.locator('.library__filters .trail path').getAttribute('d')), '停下后拉丝层没有清空')
  const end = await box(page, '.library__filters .pill__thumb')
  assert(near(end.x, to.x) && near(end.w, to.width), `终点 ${JSON.stringify(end)}，应为 ${JSON.stringify(to)}`)
})

test('侧栏：页面滚动过再切换，底块仍沿侧栏滑动', async () => {
  const page = await open()
  await home(page)
  await page.evaluate(() => window.scrollTo(0, 900))
  const from = await page.locator('.navitem').nth(0).boundingBox()
  const to = await page.locator('.navitem').nth(2).boundingBox()
  await page.locator('.navitem').nth(2).click()
  const ys = []
  for (let i = 0; i < 12; i++) {
    const thumb = await box(page, '.sidebar .trail path')
    if (thumb?.h) ys.push(Math.round(thumb.y))
    await page.waitForTimeout(30)
  }
  assert(ys.every((y) => y >= from.y - 6 && y <= to.y + 6), `底块跑出侧栏：${ys}`)
  assert(ys.some((y) => y > from.y + 2 && y < to.y - 2), `没有滑动过程：${ys}`)
  await page.waitForTimeout(500)
  assert(near((await box(page, '.navitem__thumb')).y, to.y), '没有停在新位置')
})

/** 导航的底块都是果冻：始终一整块，走的时候沿移动方向拉长 */
async function jelly(page, row, item, thumb, along, n = 3) {
  const rest = await box(page, thumb)
  await watch(page, `${row} .trail path`)
  await page.locator(item).nth(n).click()
  const seen = (await frames(page)).filter((f) => f.d)
  assert(seen.length >= 5, `没有过程，只有 ${seen.length} 帧`)
  assert(seen.every((f) => pieces(f) === 1), '还在拉丝')
  assert(seen.some((f) => f[along] > rest[along] + 4), `没有拉长：${seen.map((f) => Math.round(f[along]))}`)
  const end = await box(page, thumb)
  const to = await page.locator(item).nth(n).boundingBox()
  assert(near(end.x, to.x) && near(end.y, to.y), '没有停在点中的那一项')
}

test('侧栏：底块是一整块果冻，不拉丝', async () => {
  const page = await open()
  await home(page)
  await jelly(page, '.sidebar', '.navitem', '.navitem__thumb', 'h', 2)
})

test('手机标签栏：底块是一整块果冻，不拉丝', async () => {
  const page = await open({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true })
  await home(page)
  await jelly(page, '.tabbar', '.tabitem', '.tabitem__thumb', 'w', 2)
})

test('设置分类：底块是一整块果冻，不拉丝', async () => {
  const page = await open()
  await page.goto(`${BASE}/settings/storage`)
  await page.waitForSelector('.settings__link')
  await page.waitForTimeout(300)
  await jelly(page, '.settings__nav', '.settings__link', '.settings__thumb', 'h')
})

test('设置分类：底块滑动，内容淡入', async () => {
  const page = await open()
  await page.goto(`${BASE}/settings/storage`)
  await page.waitForSelector('.settings__link')
  await page.waitForTimeout(300)
  const from = await page.locator('.settings__link').nth(0).boundingBox()
  const to = await page.locator('.settings__link').nth(3).boundingBox()
  await watch(page, '.settings__nav .trail path')
  await page.locator('.settings__link').nth(3).click()
  const seen = (await frames(page)).filter((f) => f.d)
  const sliding = seen.filter((f) => f.y > from.y + 5 && f.y < to.y - 5)
  assert(sliding.length >= 3, `没有滑动过程：${seen.map((f) => Math.round(f.y))}`)
  assert(near((await box(page, '.settings__thumb')).y, to.y), '没有停在点中的那一项')
  await watch(page, '.settings__page')
  await page.locator('.settings__link').nth(1).click()
  const fading = (await frames(page)).map((f) => f.opacity)
  assert(fading.some((o) => o < 0.9) && fading.at(-1) === 1, '内容没有淡入')
  assert((await views(page)).length === 0, '分类切换不该触发整页过渡')
})

test('设置分类：页面滚动过再切换，底块仍在栏内滑动', async () => {
  const page = await open({ viewport: { width: 1440, height: 420 } })
  await page.goto(`${BASE}/settings/storage`)
  await page.waitForSelector('.settings__link')
  await page.evaluate(() => window.scrollTo(0, 300))
  await page.waitForTimeout(300)
  const offset = () =>
    page.evaluate(() => {
      const top = (s) => document.querySelector(s).getBoundingClientRect().top
      const moving = document.querySelector('.settings__nav .trail path')?.getAttribute('d')
      return Math.round(top(moving ? '.settings__nav .trail path' : '.settings__thumb') - top('.settings__nav'))
    })
  const from = await offset()
  await page.locator('.settings__link').nth(3).click()
  const ys = []
  for (let i = 0; i < 10; i++) {
    ys.push(await offset())
    await page.waitForTimeout(30)
  }
  await page.waitForTimeout(500)
  const to = await offset()
  assert(to > from + 60, `没有移到新分类：${from} → ${to}`)
  assert(ys.every((y) => y >= from - 6 && y <= to + 8), `底块跑出分类栏：${ys}，应在 ${from} 与 ${to} 之间`)
})

test('折叠栏：高度平滑撑开与收拢', async () => {
  const page = await open()
  await page.goto(`${BASE}/works/${await anyWork(page)}`)
  const trigger = page.locator('.accordion__trigger').nth(2)
  await trigger.scrollIntoViewIfNeeded()
  const height = () => page.locator('.accordion__item').nth(2).evaluate((el) => el.offsetHeight)
  const closed = await height()
  await trigger.click()
  await page.waitForTimeout(90)
  const mid = await height()
  await page.waitForTimeout(800)
  const full = await height()
  assert(full > closed + 40, '没有展开')
  assert(mid > closed + 2 && mid < full - 2, `展开 90ms 时高度 ${mid}，应在 ${closed} 与 ${full} 之间`)
  await trigger.click()
  await page.waitForTimeout(60)
  assert((await height()) > closed + 2, '收拢没有过程')
  await page.waitForTimeout(700)
  assert(near(await height(), closed, 1), '没有完全收拢')
})

// ---------- 粘黏 ----------
test('底块：连着点几个，不等上一次走完，停在最后点的那个', async () => {
  const page = await open()
  const { pills, last } = await filters(page)
  await pills.nth(0).click()
  await page.waitForTimeout(600)
  await watch(page, '.library__filters .trail path')
  for (const n of [last, 1, last - 1]) {
    await pills.nth(n).click()
    await page.waitForTimeout(70)
  }
  const seen = (await frames(page)).filter((f) => f.d)
  for (let i = 1; i < seen.length; i++) {
    const jump = Math.abs(seen[i].x + seen[i].w - seen[i - 1].x - seen[i - 1].w)
    assert(jump < 200, `底块跳了 ${Math.round(jump)}px`)
  }
  const to = await pills.nth(last - 1).boundingBox()
  const end = await box(page, '.library__filters .pill__thumb')
  assert(near(end.x, to.x) && near(end.w, to.width), '没有停在最后点的那个')
  const hidden = await page.locator('.library__filters .pill__thumb').evaluate((el) => getComputedStyle(el).visibility)
  assert(hidden === 'visible', '停下后底块没有露出来')
})

test('按钮菜单：从按钮里挤出、拉丝、扯断，收起时被吸回去', async () => {
  const page = await open()
  await page.goto(`${BASE}/works/${await anyWork(page)}`)
  const caret = page.locator('.statusbtn__caret')
  await caret.waitFor()
  await page.waitForTimeout(400)
  await watch(page, '.drip__thread path')
  await caret.click()
  const threads = (await frames(page)).filter((f) => f.d)
  assert(threads.length >= 3, `只有 ${threads.length} 帧有丝`)
  const b = await page.locator('.statusbtn').boundingBox()
  const m = await box(page, '.menu')
  assert(near(m.y - b.y - b.height, 8, 1) || near(b.y - m.y - m.h, 8, 1), '停住后没有留 8px 空隙')
  assert(!(await page.locator('.drip__thread path').first().getAttribute('d')), '停住后丝还在')
  await watch(page, '.drip__thread path')
  await page.keyboard.press('Escape')
  assert((await frames(page)).some((f) => f.d), '收起时没有重新粘上按钮')
  assert((await page.locator('.menu').count()) === 0, '菜单没有移除')
})

test('右键菜单：从指针处的一小滴摊开', async () => {
  const page = await open()
  await home(page)
  const card = page.locator('.week__grid .workcard').first()
  await card.scrollIntoViewIfNeeded()
  const b = await card.boundingBox()
  await watch(page, '.menu')
  await page.mouse.click(b.x + 40, b.y + 60, { button: 'right' })
  const seen = await frames(page)
  assert(seen[0].w < 40 && seen[0].h < 40, `一出现就有 ${Math.round(seen[0].w)}×${Math.round(seen[0].h)}`)
  assert(seen.every((f) => f.x <= b.x + 41 && f.x + f.w >= b.x + 39), '没有贴着指针')
  assert(near(seen.at(-1).w, await page.locator('.menu').evaluate((el) => el.offsetWidth), 1), '没有摊开到原来的大小')
})

test('下拉框：从框里挤出，能用键盘选，收起后藏好，再开位置仍准', async () => {
  const page = await open()
  await page.goto(`${BASE}/tasks`)
  const box1 = page.locator('.select').first()
  await box1.waitFor()
  await page.waitForTimeout(400)
  const before = await box1.innerText()
  await watch(page, '.drip__thread path')
  await box1.click()
  assert((await frames(page)).filter((f) => f.d).length >= 3, '没有拉丝')
  const popup = await box(page, '.select__popup')
  const trigger = await box1.boundingBox()
  assert(near(popup.y - trigger.y - trigger.height, 8, 1), `停住后空隙 ${popup.y - trigger.y - trigger.height}`)
  assert(await page.evaluate(() => document.querySelector('.select__popup').contains(document.activeElement)), '焦点不在选项里')
  await page.keyboard.press('ArrowDown')
  await page.keyboard.press('Enter')
  await page.waitForTimeout(500)
  assert(!(await page.locator('.select__popup').isVisible()), '收起后还看得见')
  assert(!(await page.locator('.drip__thread path').first().getAttribute('d')), '收起后丝没有清掉')
  assert((await box1.innerText()) !== before, '键盘没有选中')
  // 换个大小再打开：位置要重新量
  await page.setViewportSize({ width: 1100, height: 900 })
  await page.waitForTimeout(200)
  await box1.click()
  await page.waitForTimeout(700)
  const again = await box(page, '.select__popup')
  const moved = await box1.boundingBox()
  assert(near(again.y - moved.y - moved.height, 8, 1) && near(again.x, moved.x, 2), `再次打开位置不对 ${JSON.stringify(again)}`)
})

test('选集：相邻的融成一块，取消中间一集就断成两块', async () => {
  const page = await open()
  await page.goto(`${BASE}/works/${await batchWork(page)}`)
  await page.locator('.work__actions').getByRole('button', { name: '下载' }).click()
  await page.waitForSelector('.epick__cell')
  await page.getByRole('button', { name: '清空' }).click()
  await page.waitForTimeout(600)
  const blob = page.locator('.epick__blob path').first()
  assert(!(await blob.getAttribute('d')), '清空后还有底')
  const cells = page.locator('.epick__cell:not(.epick__cell--busy)')
  const filled = (x, y) =>
    blob.evaluate((el, [px, py]) => {
      const p = new DOMPoint(px, py).matrixTransform(el.getScreenCTM().inverse())
      return el.isPointInFill(p)
    }, [x, y])
  const [a, b, c] = await Promise.all([0, 1, 2].map((i) => cells.nth(i).boundingBox()))
  assert(near(a.y, c.y), '前三集不在同一行，无法测试')
  await cells.nth(0).click()
  await cells.nth(1).click()
  await watch(page, '.epick__blob path')
  await cells.nth(2).click()
  const steps = new Set((await frames(page)).map((f) => f.d))
  assert(steps.size >= 4, `融合没有过程，只有 ${steps.size} 种样子`)
  const seam = (l, r) => [(l.x + l.width + r.x) / 2, l.y + 2]
  assert((await filled(...seam(a, b))) && (await filled(...seam(b, c))), '相邻两格之间没有填满')
  await cells.nth(1).click()
  await page.waitForTimeout(600)
  assert(!(await filled(...seam(a, b))) && !(await filled(b.x + b.width / 2, b.y + b.height / 2)), '取消中间一集后没有断开')
  assert(await filled(a.x + a.width / 2, a.y + a.height / 2), '旁边的格子也没了')
})

test('粘黏：减弱动态效果时直接到位', async () => {
  const page = await open({ reducedMotion: 'reduce' })
  const { pills, last } = await filters(page)
  await pills.nth(0).click()
  await watch(page, '.library__filters .trail path')
  await pills.nth(last).click()
  assert((await frames(page)).every((f) => !f.d), '底块仍在拉丝')
  await home(page)
  const card = page.locator('.week__grid .workcard').first()
  await card.scrollIntoViewIfNeeded()
  const b = await card.boundingBox()
  await watch(page, '.menu')
  await page.mouse.click(b.x + 20, b.y + 20, { button: 'right' })
  const seen = await frames(page)
  assert(near(seen[0].w, seen.at(-1).w, 1), '菜单仍在摊开')
  await page.keyboard.press('Escape')
  await page.waitForTimeout(60)
  assert((await page.locator('.menu').count()) === 0, '菜单没有立刻收起')
})

/** 有一批没下载的集、能打开批量下载的番 */
async function batchWork(page) {
  if (!page.url().startsWith(BASE)) await page.goto(BASE)
  const id = await page.evaluate(async () => {
    const d = await (await fetch('/api/v1/home')).json()
    for (const w of d.week.flatMap((x) => x.works)) {
      const { episodes } = await (await fetch(`/api/v1/works/${w.id}`)).json()
      if (episodes?.filter((e) => e.releases?.length && !e.files?.length).length >= 6) return w.id
    }
  })
  assert(id, '没有可以批量下载的番，无法测试')
  return id
}

// ---------- 页面过渡 ----------
async function anyWork(page) {
  if (!page.url().startsWith(BASE)) await page.goto(BASE)
  return page.evaluate(async () => {
    const d = await (await fetch('/api/v1/home')).json()
    return d.week.flatMap((x) => x.works)[0].id
  })
}

/** 把日历里第 n 张卡片滚到屏幕中间，返回它的位置 */
async function calendarCard(page, n = 0) {
  const card = page.locator('.week__grid .workcard').nth(n)
  await card.evaluate((el) => el.scrollIntoView({ block: 'center', behavior: 'instant' }))
  await page.waitForTimeout(250)
  return { card, media: await card.locator('.workcard__media').boundingBox() }
}

test('海报：飞进作品页，后退缩回原卡片并还原滚动与星期', async () => {
  const page = await open()
  await home(page)
  const day = 2
  await page.locator('.week .day__head').nth(day).click()
  await page.waitForTimeout(400)
  const { card, media } = await calendarCard(page, 3)
  const y = await page.evaluate(() => window.scrollY)
  await card.click({ position: { x: 60, y: 90 } })
  await page.waitForSelector('.work__title')
  await settled(page)
  const [go] = await zooms(page)
  const poster = await box(page, '.work__cover')
  assert(go, '没有海报飞行')
  assert(near(go.from.w, media.width, 14), `起点宽 ${go.from.w}，卡片宽 ${media.width}`)
  assert(near(go.to.w, poster.w), `终点宽 ${go.to.w}，落点宽 ${poster.w}`)
  assert((await page.evaluate(() => window.scrollY)) === 0, '作品页没有从顶部开始')

  await page.goBack()
  await page.waitForSelector('.week')
  await settled(page)
  const back = (await zooms(page)).at(-1)
  assert((await zooms(page)).length === 2, '后退没有海报飞行')
  assert(near(back.to.w, media.width), `缩回宽 ${back.to.w}，卡片宽 ${media.width}`)
  assert(near(await page.evaluate(() => window.scrollY), y, 1), '竖向位置没有还原')
  assert(
    (await page.locator('.week .day__head').nth(day).getAttribute('aria-selected')) === 'true',
    '选中的星期没有还原',
  )
})

test('海报：媒体库的筛选、搜索词在返回后还在', async () => {
  const page = await open()
  await page.goto(`${BASE}/library`)
  await page.waitForSelector('.library__grid .workcard')
  await page.locator('.library__filters .pill', { hasText: '在看' }).click()
  await page.waitForTimeout(500)
  await page.locator('.library__grid .workcard').first().click()
  await page.waitForSelector('.work__title')
  await settled(page)
  await page.goBack()
  await page.waitForSelector('.library__grid .workcard')
  await settled(page)
  assert((await page.locator('.library__filters .pill--active').innerText()).startsWith('在看'), '筛选没有还原')
  assert((await zooms(page)).length === 2, '后退没有缩回卡片')
})

test('海报：横排滚动过，返回后横向位置还原', async () => {
  const page = await open({ viewport: { width: 900, height: 900 } })
  const id = await playable(page)
  await page.goto(`${BASE}/works/${id}`)
  await page.locator('.accordion__trigger').first().click()
  await page.waitForSelector('.rail__track a.credit', { timeout: 20000 })
  await page.waitForTimeout(600)
  const track = page.locator('.rail__track').first()
  await track.evaluate((el) => {
    el.scrollIntoView({ block: 'center', behavior: 'instant' })
    el.scrollTo({ left: 320, behavior: 'instant' })
  })
  await page.waitForTimeout(300)
  const left = await track.evaluate((el) => el.scrollLeft)
  assert(left > 100, '横排没有滚动，无法测试')
  await page.evaluate(() => {
    const mid = window.innerWidth / 2
    const link = [...document.querySelectorAll('a.credit')].find((a) => {
      const r = a.getBoundingClientRect()
      return r.left < mid && r.right > mid
    })
    ;(link ?? document.querySelector('a.credit')).click()
  })
  await page.waitForSelector('.person')
  await settled(page)
  await page.goBack()
  await page.waitForSelector('.rail__track a.credit')
  await settled(page)
  const after = await track.evaluate((el) => el.scrollLeft)
  assert(near(after, left, 3), `横向位置 ${after}，原来 ${left}`)
  assert((await zooms(page)).length === 2, '头像没有往返飞行')
})

test('海报：同一部番出现两次，缩回当初点的那张', async () => {
  const page = await open()
  await home(page)
  const twice = await page.evaluate(() => {
    const keys = [...document.querySelectorAll('[data-zoom]')].map((e) => e.dataset.zoom)
    return keys.find((k, i) => keys.indexOf(k) !== i)
  })
  assert(twice, '首页没有重复出现的番，无法测试')
  // 两张同时在屏幕里才分得出缩回哪张
  await page.setViewportSize({ width: 1440, height: 2400 })
  await page.waitForTimeout(300)
  const second = page.locator(`[data-zoom="${twice}"]`).last()
  await second.scrollIntoViewIfNeeded()
  await page.waitForTimeout(300)
  const target = await second.boundingBox()
  await second.click()
  await page.waitForSelector('.work__title')
  await settled(page)
  await page.goBack()
  await page.waitForSelector('.week')
  const marked = await page.waitForFunction(() => {
    const el = document.querySelector('[data-zoom-to]')
    return el && el.getBoundingClientRect().toJSON()
  })
  const got = await marked.jsonValue()
  assert(near(got.x, target.x, 6) && near(got.y, target.y, 6), `缩回到 ${got.x},${got.y}，应为 ${target.x},${target.y}`)
})

test('海报：离开前把落点滚出屏幕，返回只淡入淡出', async () => {
  const page = await open()
  await home(page)
  const { card } = await calendarCard(page)
  await card.click({ position: { x: 60, y: 90 } })
  await page.waitForSelector('.work__title')
  await settled(page)
  await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight))
  await page.waitForTimeout(150)
  await page.goBack()
  await page.waitForSelector('.week')
  await settled(page)
  assert((await views(page)).length === 2, '后退没有过渡')
  assert((await zooms(page)).length === 1, '落点不在屏幕里仍有海报飞行')
})

test('侧栏切换：只淡入淡出，新页面从顶部开始', async () => {
  const page = await open()
  await home(page)
  await page.evaluate(() => window.scrollTo(0, 800))
  await page.locator('.navitem', { hasText: '媒体库' }).click()
  await page.waitForSelector('.library__grid')
  await settled(page)
  assert((await views(page)).length === 1, '没有页面过渡')
  assert((await zooms(page)).length === 0, '侧栏切换不该有飞行')
  assert((await page.evaluate(() => window.scrollY)) === 0, '没有从顶部开始')
})

test('打断：过渡中立刻点别处，停在最后点的那页', async () => {
  const page = await open()
  await home(page)
  const { card } = await calendarCard(page)
  const nav = await page.locator('.navitem', { hasText: '下载' }).boundingBox()
  await card.click({ position: { x: 60, y: 90 } })
  await page.waitForTimeout(140)
  await page.mouse.click(nav.x + 40, nav.y + 15)
  await page.waitForFunction(() => document.querySelector('.page__title')?.textContent === '下载', null, { timeout: 1500 })
  await settled(page)
  assert(new URL(page.url()).pathname === '/tasks', `停在 ${page.url()}`)
})

test('接口慢：不等数据，先切到骨架', async () => {
  const page = await open()
  await home(page)
  await page.route('**/api/v1/works/*', async (route) => {
    await new Promise((r) => setTimeout(r, 1200))
    await route.continue()
  })
  const { card } = await calendarCard(page)
  await card.click({ position: { x: 60, y: 90 } })
  const t0 = Date.now()
  await page.waitForSelector('.week', { state: 'detached', timeout: 1000 })
  const took = Date.now() - t0
  assert(took < 400, `切换用了 ${took}ms`)
  await page.waitForSelector('.work__title', { timeout: 4000 })
})

/** 有已下载剧集的作品 */
async function playable(page) {
  if (!page.url().startsWith(BASE)) await page.goto(BASE)
  const id = await page.evaluate(async () => {
    const d = await (await fetch('/api/v1/works?limit=500')).json()
    return d.works.find((w) => w.stat.downloadedMain > 0)?.id
  })
  assert(id, '库里没有已下载的剧集，先跑一遍 e2e.mjs')
  return id
}

test('剧集卡：放大成播放画面，返回缩回卡片', async () => {
  const page = await open()
  await page.goto(`${BASE}/works/${await playable(page)}`)
  const hit = page.locator('.epcard:has(.epcard__play) .epcard__hit').first()
  await hit.evaluate((el) => el.scrollIntoView({ block: 'center', behavior: 'instant' }))
  await page.waitForTimeout(250)
  await hit.click({ position: { x: 40, y: 40 } })
  await page.waitForSelector('.player')
  await settled(page)
  const [go] = await zooms(page)
  assert(go && near(go.to.w, DESKTOP.width) && near(go.to.h, DESKTOP.height), `没有放大到全屏：${JSON.stringify(go)}`)
  await page.waitForSelector('.player__titles')
  await page.keyboard.press('Escape')
  await page.waitForSelector('.epcard')
  await settled(page)
  assert((await zooms(page)).length === 2, 'Esc 返回没有缩回卡片')
})

test('带 ?eps= 进作品页：过渡结束后才滚到那一集，返回后不再抢滚动', async () => {
  const page = await open()
  await home(page)
  await page.locator('.rows .row__link').first().click()
  await page.waitForSelector('.epcard--highlight')
  await settled(page)
  await page.waitForTimeout(900)
  assert((await page.evaluate(() => window.scrollY)) > 100, '没有滚到高亮的集')
  await page.evaluate(() => window.scrollTo({ top: 60, behavior: 'instant' }))
  await page.locator('.navitem', { hasText: '下载' }).click()
  await page.waitForFunction(() => document.querySelector('.page__title')?.textContent === '下载')
  await settled(page)
  await page.goBack()
  await page.waitForSelector('.work__title')
  await settled(page)
  await page.waitForTimeout(900)
  assert(near(await page.evaluate(() => window.scrollY), 60, 2), '返回后又被滚走了')
})

for (const reducedMotion of ['no-preference', 'reduce']) {
  test(`返回：平滑滚动没停就后退，首页位置不偏（${reducedMotion}）`, async () => {
    const page = await open({ reducedMotion })
    await home(page)
    // 滚到高亮那集的动作一开始就后退
    await page.evaluate(() => {
      const native = Element.prototype.scrollIntoView
      Element.prototype.scrollIntoView = function (...args) {
        native.apply(this, args)
        setTimeout(() => {
          window.__leftEarly = true
          history.back()
        }, 50)
      }
    })
    // 直接触发点击：Playwright 的 click 自己也会调用 scrollIntoView
    await page.evaluate(() => document.querySelector('.rows .row__link').click())
    await page.waitForFunction(() => window.__leftEarly, null, { timeout: 4000 })
    await page.waitForSelector('.week')
    await page.waitForTimeout(1000)
    assert((await page.evaluate(() => window.scrollY)) === 0, `首页偏了 ${await page.evaluate(() => window.scrollY)}px`)
  })
}

// ---------- 搜索与灯串 ----------
test('搜索：快捷键打开，方向键选，回车进页面，Esc 关掉', async () => {
  const page = await open()
  await home(page)
  const title = await page.locator('.rows .row__title .clamp-2').first().innerText()
  await page.keyboard.press('ControlOrMeta+k')
  await page.waitForSelector('.finder input')
  await page.keyboard.press('Escape')
  await page.waitForTimeout(500)
  assert((await page.locator('.finder').count()) === 0, 'Esc 没有关掉')
  await page.keyboard.press('/')
  await page.waitForSelector('.finder input')
  assert(await page.evaluate(() => document.activeElement?.matches('.finder input')), '焦点不在搜索框里')
  await page.keyboard.type(title)
  await page.waitForFunction((t) => document.querySelector('.finder [aria-selected="true"]')?.textContent.includes(t), title)
  const first = await page.locator('.finder [aria-selected="true"]').getAttribute('id')
  await page.keyboard.press('ArrowDown')
  assert((await page.locator('.finder [aria-selected="true"]').getAttribute('id')) !== first, '方向键没有移动')
  await page.keyboard.press('ArrowUp')
  await page.keyboard.press('Enter')
  await page.waitForSelector('.work__title')
  assert((await page.locator('.work__title').innerText()) === title, '没有进到选中的番')
  assert((await page.locator('.finder').count()) === 0 || (await page.waitForTimeout(500), await page.locator('.finder').count()) === 0, '进了页面还开着')
})

test('搜索：库里没有的从 bgm 找，先看简介，关掉回到原来那页', async () => {
  const page = await open()
  const outside = { bgmId: 999999, workId: 0, title: '库外的番', titleOrig: 'Outside', cover: '', date: '2026-12-27', score: 7.4, format: 'TV', episodes: 18, summary: '一段简介' }
  await page.route('**/api/v1/subjects?q=*', (route) => route.fulfill({ json: { subjects: [outside] } }))
  await page.route('**/api/v1/subjects/999999', (route) => route.fulfill({ json: outside }))
  await home(page)
  const at = page.url()
  await page.keyboard.press('ControlOrMeta+k')
  await page.waitForSelector('.finder input')
  await page.keyboard.type('库里没有这个')
  // 库里什么都没有时，bgm 的结果晚一点到
  await page.waitForFunction(() => document.querySelector('.finder [aria-selected="true"]')?.textContent.includes('在 bgm 和蜜柑搜索'))
  await page.waitForSelector('.finder__item:has-text("库外的番")')
  await page.locator('.finder__item', { hasText: '库外的番' }).click()
  await page.waitForSelector('.subject__summary:not(.skeleton)')
  await page.waitForTimeout(500)
  assert((await page.locator('.finder').count()) === 0, '搜索没有收起来')
  assert(await page.evaluate(() => !!document.activeElement?.closest('.sheet')), '焦点不在简介里')
  await page.keyboard.press('Escape')
  await page.waitForSelector('.sheet', { state: 'detached' })
  assert(page.url() === at, `离开了原来那页：${page.url()}`)
  assert(await page.evaluate(() => document.body.style.overflow === ''), '关掉以后页面滚不动了')
})

/** 打开一部番，正片换成 change 给的样子 */
async function workWith(page, change) {
  const id = await anyWork(page)
  await page.route(`**/api/v1/works/${id}`, async (route) => {
    const response = await route.fetch()
    const json = await response.json()
    await route.fulfill({ response, json: { ...json, episodes: change(json.episodes.filter((e) => e.type === 0)) } })
  })
  await page.goto(`${BASE}/works/${id}`)
  await page.waitForSelector('.epmap .cell')
  await page.waitForTimeout(500)
  return page.locator('.epmap .cell')
}

test('灯串：能看的点了就播放，没下载的选字幕组，没放送的点不了', async () => {
  const page = await open()
  const cells = await workWith(page, (main) => {
    const plain = { ...main[0], files: [], releases: [], progress: null, aired: true }
    return [
      { ...plain, id: 900001, epNo: 1, files: [{ id: 990001 }] },
      { ...plain, id: 900002, epNo: 2 },
      { ...plain, id: 900003, epNo: 3, aired: false },
    ]
  })
  assert((await cells.count()) === 3, `${await cells.count()} 格，正片 3 集`)
  assert(await cells.nth(2).isDisabled(), '没放送的还能点')
  await cells.nth(1).click()
  await page.waitForSelector('.sheet')
  await page.keyboard.press('Escape')
  await page.waitForSelector('.sheet', { state: 'detached' })
  await cells.nth(0).click()
  await page.waitForURL(/\/play\/990001$/)
})

test('灯串：两百集以上写不下集数，点哪格就滚到哪集', async () => {
  const page = await open({ viewport: { width: 1440, height: 520 } })
  const cells = await workWith(page, (main) =>
    Array.from({ length: 201 }, (_, i) => ({ ...main[0], id: 900001 + i, epNo: i + 1, files: [{ id: 990001 + i }] })),
  )
  await cells.last().click()
  await page.waitForSelector('.epcard--highlight')
  await page.waitForTimeout(900)
  const at = await box(page, '#ep-900201')
  assert(at && at.y >= 0 && at.y + at.h <= 520, `那一集不在屏幕里：${JSON.stringify(at)}`)
})

const withModel = (page) =>
  page.route('**/api/v1/assistant/config', (route) => route.fulfill({ json: { kind: 'openai', baseUrl: 'http://127.0.0.1:1', model: 'demo', hasKey: false } }))
const chatEvent = (items) => ({ contentType: 'text/event-stream', body: `data: ${JSON.stringify({ full: true, state: 'idle', items })}\n\n` })

test('助手：点建议就带着这一页发出去，回答里的链接能点', async () => {
  const page = await open()
  let items = []
  const sent = []
  await withModel(page)
  await page.route('**/api/v1/assistant/stream', (route) => route.fulfill(chatEvent(items)))
  await page.route('**/api/v1/assistant/messages', async (route) => {
    sent.push(route.request().postDataJSON())
    items = [{ i: 0, kind: 'user', text: sent.at(-1).text, page: '某番' }, { i: 1, kind: 'text', text: '看 [这一部](/works/999999)，不看 [那个](https://example.com)，库外有 [这个](/subjects/999999)' }]
    await route.fulfill({ json: { ok: true } })
  })
  await home(page)
  const { card } = await calendarCard(page)
  await card.click({ position: { x: 60, y: 90 } })
  await page.waitForURL(/\/works\/\d+/)
  const id = Number(page.url().split('/').pop())
  const width = () => page.evaluate(() => document.querySelector('.main > *').getBoundingClientRect().right)
  await page.keyboard.press('Control+j')
  await page.locator('.asks__item').last().click()
  await page.waitForSelector('.assistant__answer a')
  assert(sent[0].page?.kind === 'work' && sent[0].page.id === id, `带的是 ${JSON.stringify(sent[0].page)}，开着的是 ${id}`)
  assert((await page.locator('.assistant__answer a').count()) === 1, '站外的地址变成了链接')
  assert((await page.locator('.assistant__answer .assistant__link').innerText()) === '这个', '库外的番点不开')
  assert(await page.evaluate(() => document.activeElement?.className === 'askbox__input'), '发完以后不能接着打字')
  await page.waitForTimeout(500)
  const panel = await box(page, '.assistant')
  assert((await width()) <= panel.x + 1, '面板盖住了页面')
  await page.keyboard.press('Control+j')
  await page.waitForSelector('.assistant', { state: 'detached' })
})

test('助手：电脑上帐篷站在页边，滚到哪里都不压内容', async () => {
  for (const width of [900, 1440]) {
    const page = await open({ viewport: { width, height: 800 } })
    await home(page)
    const tent = await box(page, '.tent')
    const covered = await page.evaluate(async (left) => {
      const rights = [...document.querySelectorAll('.main a, .main button')].filter((e) => !e.closest('.stage, .rail')).map((e) => e.getBoundingClientRect().right)
      return Math.max(...rights) - left
    }, tent.x)
    assert(covered <= 1, `${width} 宽时有按钮伸进帐篷 ${Math.round(covered)}px`)
  }
})

test('助手：手机上往下滑收起帐篷，往上滑回来', async () => {
  const page = await open({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true })
  await home(page)
  await page.waitForSelector('.tent')
  await page.evaluate(() => window.scrollBy({ top: 400, behavior: 'instant' }))
  await page.waitForSelector('.tent', { state: 'detached' })
  await page.evaluate(() => window.scrollBy({ top: -40, behavior: 'instant' }))
  await page.waitForSelector('.tent')
})

test('助手：没接模型时入口还在，点进去能直接去填', async () => {
  const page = await open()
  await page.route('**/api/v1/assistant/config', (route) => route.fulfill({ json: { kind: '', baseUrl: '', model: '', hasKey: false } }))
  await home(page)
  await page.click('.tent')
  await page.click('.assistant__blank .btn')
  await page.waitForSelector('#model-url')
})

test('助手：还没连上就发消息，等连上了再送出去', async () => {
  const page = await open()
  const order = []
  await page.route('**/api/v1/assistant/stream', async (route) => {
    await new Promise((r) => setTimeout(r, 800))
    order.push('连上')
    await route.fulfill({ contentType: 'text/event-stream', body: 'data: {"full":true,"state":"idle","from":0,"items":[]}\n\n' })
  })
  await page.route('**/api/v1/assistant/messages', async (route) => {
    order.push('发送')
    await route.fulfill({ json: { ok: true } })
  })
  await withModel(page)
  await home(page)
  await page.click('.tent')
  await page.fill('.askbox__input', '你好')
  await page.keyboard.press('Enter')
  await page.waitForFunction(() => document.querySelector('.askbox__input').value === '')
  assert(order[0] === '连上' && order[1] === '发送', `先后不对：${order}`)
})

// ---------- 倾斜 ----------
const tilt = (page) =>
  page.evaluate(() => {
    const el = document.querySelector('.week__grid .workcard .workcard__tilt')
    const m = new DOMMatrix(getComputedStyle(el).transform)
    const deg = (r) => (Math.asin(Math.max(-1, Math.min(1, r))) * 180) / Math.PI
    const scale = Math.hypot(m.m11, m.m12, m.m13) || 1
    const glare = el.querySelector('.glare')
    return { x: deg(m.m23 / scale), y: deg(-m.m13 / scale), glare: glare ? Number(getComputedStyle(glare).opacity) : 0 }
  })

test('倾斜：跟随鼠标、不超过 8 度、带反光，移开回正', async () => {
  const page = await open()
  await home(page)
  const { media } = await calendarCard(page)
  await page.mouse.move(media.x + media.width / 2, media.y + media.height / 2)
  await page.mouse.move(media.x + media.width - 8, media.y + 8, { steps: 6 })
  await page.waitForTimeout(700)
  const t = await tilt(page)
  const max = Math.max(Math.abs(t.x), Math.abs(t.y))
  assert(max > 4 && max <= 8.3, `倾斜 ${JSON.stringify(t)}`)
  assert(t.glare > 0.05, `没有反光 ${t.glare}`)
  await page.mouse.move(700, 4)
  await page.waitForTimeout(800)
  const rest = await tilt(page)
  assert(near(rest.x, 0, 0.1) && near(rest.y, 0, 0.1), `没有回正 ${JSON.stringify(rest)}`)
})

test('倾斜：触屏上不启用', async () => {
  const page = await open({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true })
  await home(page)
  assert((await page.locator('.workcard__tilt .glare').count()) === 0, '触屏上仍有倾斜')
})

// ---------- 减弱动态效果 ----------
test('减弱动态效果：没有页面过渡、倾斜和位移', async () => {
  const page = await open({ reducedMotion: 'reduce' })
  await home(page)
  assert((await page.locator('.workcard__tilt .glare').count()) === 0, '仍有倾斜')
  const { card } = await calendarCard(page)
  await card.click({ position: { x: 60, y: 90 } })
  await page.waitForSelector('.work__title')
  assert((await views(page)).length === 0, '仍触发了页面过渡')
  assert((await page.evaluate(() => window.scrollY)) === 0, '没有从顶部开始')
  const trigger = page.locator('.accordion__trigger').nth(2)
  await trigger.scrollIntoViewIfNeeded()
  const item = page.locator('.accordion__item').nth(2)
  await trigger.click()
  await page.waitForTimeout(60)
  const early = await item.evaluate((el) => el.offsetHeight)
  await page.waitForTimeout(500)
  assert(near(early, await item.evaluate((el) => el.offsetHeight), 1), '折叠栏仍在动')
})

// ---------- 执行 ----------
const login = await open()
await login.goto(BASE, { waitUntil: 'load' })
await login.waitForSelector('#username, .week')
if (await login.locator('#username').count()) {
  await login.fill('#username', USER)
  await login.fill('#password', PASS)
  await login.click('button[type=submit]')
  await login.waitForSelector('.week', { timeout: 15000 })
}
storage = await login.context().storageState()
await login.context().close()

const queue = cases.filter(([name]) => name.includes(ONLY))
let failed = 0
async function worker() {
  for (let next = queue.shift(); next; next = queue.shift()) {
    const [name, run] = next
    try {
      await run()
      console.log(`✓ ${name}`)
    } catch (e) {
      failed++
      console.log(`✗ ${name}\n    ${String(e.message).split('\n')[0]}`)
    }
  }
}
await Promise.all([worker(), worker(), worker()])
await browser.close()

for (const p of new Set(problems)) console.log(`前端报错：${p}`)
console.log(failed || problems.length ? `\n${failed} 项未通过` : '\n全部通过，无前端报错')
process.exitCode = failed || problems.length ? 1 : 0
