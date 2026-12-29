// 插件市场页本地/线上校验：整页截图 + 控制台错误 + 横向溢出 + 搜索/分类/详情/复制交互。
import { chromium } from 'playwright-core'
import fs from 'node:fs'
import path from 'node:path'

const URL_ = process.argv[2] || 'http://127.0.0.1:8791/'
const OUT = path.resolve(process.cwd(), '../site/.preview')
const CHROME = 'C:/Program Files/Google/Chrome/Application/chrome.exe'
fs.mkdirSync(OUT, { recursive: true })

const browser = await chromium.launch({ executablePath: CHROME, headless: true, args: ['--no-sandbox', '--disable-gpu'] })
const report = {}

for (const [name, vp] of [['desktop', { width: 1440, height: 900 }], ['mobile', { width: 390, height: 844 }]]) {
  const ctx = await browser.newContext({ viewport: vp, deviceScaleFactor: 1 })
  const page = await ctx.newPage()
  const errors = []
  page.on('pageerror', (e) => errors.push('pageerror: ' + e.message))
  page.on('console', (m) => { if (m.type() === 'error') errors.push('console: ' + m.text()) })
  await page.goto(URL_, { waitUntil: 'networkidle' })
  await page.waitForSelector('.mk-card', { timeout: 8000 }).catch(() => {})
  await page.waitForTimeout(500)
  await page.screenshot({ path: path.join(OUT, `market-${name}-full.png`), fullPage: true })
  const dims = await page.evaluate(() => ({
    scrollW: document.documentElement.scrollWidth,
    clientW: document.documentElement.clientWidth,
    height: document.documentElement.scrollHeight,
    cards: document.querySelectorAll('.mk-card').length,
    pubkey: (document.getElementById('mk-pubkey') || {}).textContent || '',
    stats: (document.getElementById('mk-stats') || {}).innerText || '',
    perms: [...document.querySelectorAll('.mk-card .mk-perms')].map((e) => e.scrollWidth <= e.clientWidth + 1),
    imgs: [...document.images].filter((i) => !i.complete || i.naturalWidth === 0).map((i) => i.src),
  }))
  report[name] = { ...dims, errors }
  if (name === 'desktop') {
    // 搜索
    await page.fill('#mk-q', '招投标')
    await page.waitForTimeout(250)
    report.searchCards = await page.locator('.mk-card').count()
    report.searchCount = await page.locator('#mk-count').innerText()
    await page.fill('#mk-q', 'zzz-no-such')
    await page.waitForTimeout(250)
    report.noMatchVisible = await page.locator('#mk-state').isVisible()
    await page.locator('[data-reset]').click()
    await page.waitForTimeout(250)
    report.afterResetCards = await page.locator('.mk-card').count()
    // 分类
    await page.locator('.mk-cat-btn', { hasText: '业务场景' }).click()
    await page.waitForTimeout(200)
    report.catCards = await page.locator('.mk-card').count()
    await page.locator('.mk-cat-btn', { hasText: '全部' }).click()
    // 详情弹层
    await page.locator('[data-detail]').first().click()
    await page.waitForTimeout(400)
    report.dialogOpen = await page.evaluate(() => document.getElementById('mk-dialog').open)
    report.dialogSha = await page.locator('.mk-d-sha').innerText()
    await page.screenshot({ path: path.join(OUT, 'market-dialog.png') })
    await page.keyboard.press('Escape')
    await page.waitForTimeout(250)
    report.dialogClosed = await page.evaluate(() => !document.getElementById('mk-dialog').open)
    // 复制公钥
    await page.locator('#mk-copy-pub').click()
    await page.waitForTimeout(250)
    report.copyToast = await page.locator('#mk-toast').innerText()
    report.downloadHref = await page.locator('.mk-card .mk-btn-primary').first().getAttribute('href')
  }
  await ctx.close()
}
await browser.close()
fs.writeFileSync(path.join(OUT, 'market-report.json'), JSON.stringify(report, null, 2))
console.log(JSON.stringify(report, null, 2))
