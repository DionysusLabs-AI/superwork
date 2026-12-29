// 小红书图文渲染：把 xhs/cards.html 的 8 张 1080×1440 卡片逐张截图，并检查文字溢出。
// 用法: node scripts/xhs_render.mjs
import { chromium } from 'playwright-core'
import fs from 'node:fs'
import path from 'node:path'
import { pathToFileURL } from 'node:url'

const XHS = path.resolve(process.cwd(), '../xhs')
const OUT = path.join(XHS, 'png')
const CHROME = 'C:/Program Files/Google/Chrome/Application/chrome.exe'
const NAMES = ['01-cover', '02-what', '03-workbench', '04-knowledge', '05-workflow', '06-plugins', '07-governance', '08-opensource']

fs.mkdirSync(OUT, { recursive: true })
for (const f of fs.readdirSync(OUT)) if (f.endsWith('.png')) fs.unlinkSync(path.join(OUT, f))

const browser = await chromium.launch({ executablePath: CHROME, headless: true, args: ['--no-sandbox', '--disable-gpu', '--hide-scrollbars', '--force-color-profile=srgb'] })
const ctx = await browser.newContext({ viewport: { width: 1080, height: 1440 }, deviceScaleFactor: 1 })
const page = await ctx.newPage()
const errors = []
page.on('pageerror', (e) => errors.push('pageerror: ' + e.message))
page.on('console', (m) => { if (m.type() === 'error') errors.push('console: ' + m.text()) })
page.on('requestfailed', (r) => errors.push('reqfail: ' + r.url()))

await page.goto(pathToFileURL(path.join(XHS, 'cards.html')).href, { waitUntil: 'networkidle' })
await page.evaluate(() => document.fonts.ready)
await page.waitForTimeout(600)

const cards = page.locator('section.card')
const n = await cards.count()
console.log('cards:', n)
const diag = []
for (let i = 0; i < n; i++) {
  const card = cards.nth(i)
  const info = await card.evaluate((el) => {
    const cr = el.getBoundingClientRect()
    const bad = []
    const textOverflow = []
    for (const node of el.querySelectorAll('*')) {
      if (node.closest('.peek') || node.closest('.view')) continue
      const r = node.getBoundingClientRect()
      if (r.height === 0) continue
      if (r.bottom > cr.bottom + 1 || r.right > cr.right + 1 || r.left < cr.left - 1) {
        bad.push((node.className || node.tagName) + ' bottom=' + Math.round(r.bottom - cr.top) + ' right=' + Math.round(r.right - cr.left))
      }
      if (node.children.length === 0 && node.scrollWidth > node.clientWidth + 2 && node.clientWidth > 0) {
        textOverflow.push((node.textContent || '').trim().slice(0, 24) + ' scrollW=' + node.scrollWidth + ' clientW=' + node.clientWidth)
      }
      if (node.scrollHeight > node.clientHeight + 4 && getComputedStyle(node).overflow === 'visible' && node.clientHeight > 0 && node.children.length === 0) {
        textOverflow.push((node.textContent || '').trim().slice(0, 24) + ' scrollH=' + node.scrollHeight + ' clientH=' + node.clientHeight)
      }
    }
    return { scrollH: el.scrollHeight, clientH: el.clientHeight, scrollW: el.scrollWidth, bad: bad.slice(0, 6), textOverflow: textOverflow.slice(0, 6) }
  })
  const file = path.join(OUT, (NAMES[i] || `card-${i + 1}`) + '.png')
  await card.screenshot({ path: file })
  diag.push({ name: NAMES[i], ...info })
  console.log(NAMES[i], JSON.stringify(info))
  // 重置滚动，避免影响下一张
  await page.evaluate(() => window.scrollTo(0, 0))
}
console.log('errors:', errors.length, errors.slice(0, 5))
fs.writeFileSync(path.join(OUT, 'render_report.json'), JSON.stringify({ errors, diag }, null, 2))
await browser.close()
