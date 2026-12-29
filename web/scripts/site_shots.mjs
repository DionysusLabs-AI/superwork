// 官网截图：用系统 Chrome（playwright-core）截取当前运行中的 SuperWork 控制台真实界面。
// 用法: node scripts/site_shots.mjs [baseUrl] [outDir]
import { chromium } from 'playwright-core'
import fs from 'node:fs'
import path from 'node:path'

const BASE = process.argv[2] || 'http://127.0.0.1:8080'
const OUT = process.argv[3] || path.resolve(process.cwd(), '../site/assets/shots')
const CHROME = [
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
  'C:/Program Files (x86)/Google/Chrome/Application/chrome.exe',
  'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
].find((p) => fs.existsSync(p))
if (!CHROME) { console.error('no Chrome found'); process.exit(1) }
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

// 1. 登录页
await goto('/login')
await shot('01-login')

// 2. 登录
await page.locator('#login-email').fill('admin@superwork.local')
await page.locator('#login-password').fill('Admin@12345')
await page.getByRole('button', { name: /登\s*录/ }).first().click()
await page.waitForURL((u) => !u.pathname.startsWith('/login'), { timeout: 15000 }).catch(() => {})
await page.waitForLoadState('networkidle').catch(() => {})
await page.waitForTimeout(800)

// 打开专业模式（若未开启）
const pro = await page.evaluate(() => !!document.querySelector('header .pro-toggle.is-on, header .pro-toggle[aria-checked="true"]'))
if (!pro) {
  const t = page.locator('header .pro-toggle').first()
  if (await t.count()) { await t.click().catch(() => {}); await page.waitForTimeout(1000) }
}
await goto('/')
await shot('02-workbench-home')

// 工作台会话：数据分析
const openTask = async (text) => {
  const el = page.locator('.wk-task-main', { hasText: text }).first()
  if (await el.count()) {
    await el.click()
    await page.waitForTimeout(1500)
    return true
  }
  return false
}
for (const [text, name] of [
  ['分析这份销售数据', '03-workbench-data'],
  ['报销流程是什么', '04-workbench-rag'],
  ['帮我梳理一份合同审查清单', '05-workbench-contract'],
]) {
  await goto('/')
  if (await openTask(text)) await shot(name, true)
  else console.log('task not found:', text)
}

// 应用开发 / 模板 / 智能体 / 工具 / 模型
await goto('/apps'); await shot('06-apps', true)
await goto('/templates'); await shot('07-templates')
await goto('/agents'); await shot('08-agents', true)
await goto('/models'); await shot('09-models')
await goto('/plugins'); await shot('10-plugins-admin')

// 知识库
await goto('/knowledge'); await shot('11-knowledge', true)
const knRow = page.locator('.kn-row', { hasText: '制度知识库' }).first()
if (await knRow.count()) {
  await knRow.click(); await page.waitForTimeout(1000); await shot('12-knowledge-detail', true)
  await page.locator('.kn-detail-head').getByRole('button', { name: /召回测试/ }).click().catch(() => {})
  await page.waitForTimeout(700); await shot('13-knowledge-recall', true)
  const inp = page.locator('.kn-recall-card input.input').first()
  if (await inp.count()) {
    await inp.fill('报销流程是什么？')
    await page.getByRole('button', { name: /开始测试/ }).first().click().catch(() => {})
    await page.waitForTimeout(1500); await shot('14-knowledge-recall-result', true)
  }
}

// 工作流画布
await goto('/workflows/390d0513-c78d-43db-8901-642c81959414', 1600); await shot('15-workflow-bidding', true)
await goto('/workflows/df857a91-9516-4457-b0d3-f9c296467fe3', 1600); await shot('16-workflow-law', true)

// 运行详情与产物
await goto('/runs'); await shot('17-runs', true)
await goto('/runs/86761989-18c2-4647-abdb-272ba4e20040', 1500); await shot('18-run-dashboard', true)
await goto('/runs/9cee727e-67dc-4f40-89d3-b8c627d1be70', 1500); await shot('19-run-docx', true)

// 业务插件
await goto('/plugins/contract-review', 2800); await shot('20-plugin-contract')
await goto('/plugins/bidding', 2800); await shot('21-plugin-bidding')

// 治理页面
await goto('/approvals'); await shot('22-approvals', true)
await goto('/audit'); await shot('23-audit', true)
await goto('/permissions'); await shot('24-permissions', true)
await goto('/usage'); await shot('25-usage')
await goto('/safety'); await shot('26-safety')
await goto('/ops'); await shot('27-ops', true)
await goto('/code'); await shot('28-code-sandbox', true)
await goto('/drive'); await shot('29-drive')
await goto('/eval'); await shot('30-eval')

fs.writeFileSync(path.join(OUT, '_shot_report.json'), JSON.stringify({ shots: fs.readdirSync(OUT).filter((f) => f.endsWith('.png')).length, errors }, null, 2))
console.log('errors:', errors.length, errors.slice(0, 10))
await browser.close()
