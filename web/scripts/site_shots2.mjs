// 官网截图第二批：真实模型对话（带 CSV 附件与代码产物）+ 插件深页。
import { chromium } from 'playwright-core'
import fs from 'node:fs'
import path from 'node:path'

const BASE = 'http://127.0.0.1:8080'
const OUT = path.resolve(process.cwd(), '../site/assets/shots')
const CSV = path.resolve(process.cwd(), '../site/assets/demo/2025_regional_sales.csv')
const CHROME = ['C:/Program Files/Google/Chrome/Application/chrome.exe'].find((p) => fs.existsSync(p))
fs.mkdirSync(OUT, { recursive: true })

const browser = await chromium.launch({ executablePath: CHROME, headless: true, args: ['--no-sandbox', '--disable-gpu', '--hide-scrollbars'] })
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 })
const page = await ctx.newPage()
const errors = []
page.on('pageerror', (e) => errors.push('pageerror: ' + e.message))
page.on('console', (m) => { if (m.type() === 'error') errors.push('console: ' + m.text()) })

async function shot(name, fullPage = false) {
  await page.waitForTimeout(500)
  await page.screenshot({ path: path.join(OUT, name + '.png'), fullPage })
  console.log('shot', name)
}
async function goto(p, wait = 1200) {
  await page.goto(BASE + p, { waitUntil: 'networkidle', timeout: 30000 }).catch(() => {})
  await page.waitForTimeout(wait)
}

await goto('/login')
await page.locator('#login-email').fill('admin@superwork.local')
await page.locator('#login-password').fill('Admin@12345')
await page.getByRole('button', { name: /登\s*录/ }).first().click()
await page.waitForURL((u) => !u.pathname.startsWith('/login'), { timeout: 15000 }).catch(() => {})
await page.waitForLoadState('networkidle').catch(() => {})
await page.waitForTimeout(1000)
const pro = await page.evaluate(() => !!document.querySelector('header .pro-toggle.is-on, header .pro-toggle[aria-checked="true"]'))
if (!pro) { await page.locator('header .pro-toggle').first().click().catch(() => {}); await page.waitForTimeout(800) }

await goto('/')
// 新任务
await page.locator('.wk-new').first().click().catch(() => {})
await page.waitForTimeout(600)

// 上传 CSV
await page.locator('input[type=file]').first().setInputFiles(CSV)
await page.waitForTimeout(1800)

const prompt = '这是公司 2025 年四个区域的季度销售数据（见附件）。请用 Python 帮我完成：\n1. 按区域汇总全年销售额并排名；\n2. 计算各区域的季度环比增速；\n3. 画一张分组柱状图，对比四个区域在四个季度的销售额，保存为 PNG；\n4. 把区域汇总表和季度明细导出为 Excel 文件。\n最后用三句话总结结论。'
const ta = page.locator('.wk-composer textarea').first()
await ta.fill(prompt)
await page.waitForTimeout(300)
await page.locator('.wk-send').first().click()

console.log('waiting for real model reply...')
const t0 = Date.now()
await page.waitForSelector('.wk-msg-meta', { timeout: 300000 }).catch(() => console.log('no meta yet'))
// 等待运行完成（发送按钮不再转圈 / 运行链接出现）
for (let i = 0; i < 120; i++) {
  const done = await page.evaluate(() => {
    const spin = document.querySelector('.wk-send .send-spin')
    const meta = document.querySelectorAll('.wk-msg-meta').length
    return !spin && meta > 0
  })
  if (done) break
  await page.waitForTimeout(2000)
}
console.log('reply done in', Math.round((Date.now() - t0) / 1000), 's')
await page.waitForTimeout(2500)
await shot('03-workbench-data', true)
await shot('03b-workbench-data-view')

// 插件：招投标
await goto('/plugins/bidding', 2200)
let f = page.frames().find((x) => x.url().includes('plugin-ui/bidding'))
await shot('21-plugin-bidding')
if (f) {
  await f.locator('[data-open-project]').first().click().catch(() => {})
  await page.waitForTimeout(1300)
  await shot('21b-bidding-project')
  f = page.frames().find((x) => x.url().includes('plugin-ui/bidding'))
  await f.locator('[data-open-lot]').first().click().catch(() => {})
  await page.waitForTimeout(1800)
  await shot('21c-bidding-lot')
  f = page.frames().find((x) => x.url().includes('plugin-ui/bidding'))
  await f.locator('.pl-tab', { hasText: '清标评分' }).first().click().catch(() => {})
  await page.waitForTimeout(1500)
  await shot('21d-bidding-pricing')
}

// 插件：合同审查结果页（整页）
await goto('/plugins/contract-review', 2200)
f = page.frames().find((x) => x.url().includes('plugin-ui/contract-review'))
if (f) {
  await f.locator('.sc-history-row', { hasText: 'contract.pdf' }).first().click().catch(() => {})
  await page.waitForTimeout(2500)
  await shot('20b-contract-result', true)
  await shot('20c-contract-result-view')
}

console.log('errors:', errors.length, errors.slice(0, 6))
fs.writeFileSync(path.join(OUT, '_shot2_report.json'), JSON.stringify({ errors }, null, 2))
await browser.close()
