// 本地预览校验：整页截图 + 控制台错误 + 横向溢出检查 + 交互（灯箱/复制）。
import { chromium } from 'playwright-core'
import fs from 'node:fs'
import path from 'node:path'

const URL_ = process.argv[2] || 'http://127.0.0.1:8765/'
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
  page.on('requestfailed', (r) => errors.push('reqfail: ' + r.url()))
  await page.goto(URL_, { waitUntil: 'networkidle' })
  // 逐段滚动触发入场动画
  const h = await page.evaluate(() => document.documentElement.scrollHeight)
  for (let y = 0; y < h; y += 600) { await page.evaluate((v) => window.scrollTo(0, v), y); await page.waitForTimeout(90) }
  await page.evaluate(() => window.scrollTo(0, 0))
  await page.waitForTimeout(900)
  await page.screenshot({ path: path.join(OUT, name + '-full.png'), fullPage: true })
  await page.screenshot({ path: path.join(OUT, name + '-hero.png') })
  const dims = await page.evaluate(() => ({
    scrollW: document.documentElement.scrollWidth,
    clientW: document.documentElement.clientWidth,
    height: document.documentElement.scrollHeight,
    hidden: [...document.querySelectorAll('.reveal')].filter((e) => !e.classList.contains('in')).length,
    imgs: [...document.images].filter((i) => !i.complete || i.naturalWidth === 0).map((i) => i.src),
  }))
  report[name] = { ...dims, errors }
  if (name === 'desktop') {
    // 灯箱交互
    await page.locator('.shot').first().click()
    await page.waitForTimeout(400)
    report.lightboxOpen = await page.evaluate(() => !document.getElementById('lightbox').hidden)
    await page.screenshot({ path: path.join(OUT, 'lightbox.png') })
    await page.keyboard.press('Escape')
    await page.waitForTimeout(300)
    report.lightboxClosed = await page.evaluate(() => document.getElementById('lightbox').hidden)
    // 复制按钮（无剪贴板权限时不报错即可）
    await page.locator('.copy-btn').click()
    await page.waitForTimeout(300)
    report.copyLabel = await page.locator('.copy-btn span').innerText()
  }
  await ctx.close()
}
await browser.close()
fs.writeFileSync(path.join(OUT, 'report.json'), JSON.stringify(report, null, 2))
console.log(JSON.stringify(report, null, 2))
