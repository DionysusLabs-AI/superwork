// UI visual smoke: uses system Chrome via playwright-core (no browser download).
// Usage: node scripts/ui_shots.mjs [baseUrl] [outDir]
import { chromium } from 'playwright-core'
import fs from 'node:fs'
import path from 'node:path'

const BASE = process.argv[2] || 'http://127.0.0.1:8080'
const OUT = process.argv[3] || path.resolve(process.cwd(), '../e2e/shots')
const CHROME_CANDIDATES = [
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
  'C:/Program Files (x86)/Google/Chrome/Application/chrome.exe',
  'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  'C:/Program Files/Microsoft/Edge/Application/msedge.exe',
]
const executablePath = CHROME_CANDIDATES.find((p) => fs.existsSync(p))
if (!executablePath) { console.error('no Chrome/Edge found'); process.exit(1) }
fs.mkdirSync(OUT, { recursive: true })

const browser = await chromium.launch({ executablePath, headless: true, args: ['--no-sandbox', '--disable-gpu', '--hide-scrollbars'] })
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1 })
const page = await ctx.newPage()
const errors = []
page.on('pageerror', (e) => errors.push(`pageerror: ${e.message}`))
page.on('console', (m) => { if (m.type() === 'error') errors.push(`console: ${m.text()}`) })

async function shot(name, fullPage = false) {
  await page.waitForTimeout(450)
  const file = path.join(OUT, name + '.png')
  await page.screenshot({ path: file, fullPage })
  console.log('shot', name)
}
async function goto(p) {
  await page.goto(BASE + p, { waitUntil: 'networkidle', timeout: 30000 }).catch(() => {})
  await page.waitForTimeout(600)
}
async function api(pathname, token) {
  const res = await fetch(BASE + '/api/v1' + pathname, { headers: { Authorization: 'Bearer ' + token } })
  return res.json()
}

// Login page
await goto('/login')
await shot('01-login')
// 忘记密码流程
const forgotLink = page.locator('.lv-card').getByRole('button', { name: /忘记密码/ }).first()
if (await forgotLink.count()) {
  await forgotLink.click(); await shot('01a-login-forgot')
  const backBtn = page.locator('.lv-back').first()
  if (await backBtn.count()) await backBtn.click()
}
// 登录（如输入框为空则填入默认管理员账号）
const emailInput = page.locator('#login-email')
if (await emailInput.count()) {
  if (!(await emailInput.inputValue())) await emailInput.fill('admin@superwork.local')
  const pwdInput = page.locator('#login-password')
  if (!(await pwdInput.inputValue())) await pwdInput.fill('Admin@12345')
}
await page.getByRole('button', { name: /登\s*录/ }).first().click()
await page.waitForURL((u) => !u.pathname.startsWith('/login'), { timeout: 15000 }).catch(() => {})
await page.waitForLoadState('networkidle').catch(() => {})
await shot('02-workbench', true)
const token = await page.evaluate(() => localStorage.getItem('sw_token'))
const me0 = await api('/auth/me', token)
const wasPro = !!me0?.capabilities?.pro_mode

// 试一轮工作台对话（点击推荐问题直接提问 → 助手回答），验证 agent 输入框与消息流
const exBtn = page.locator('.wk-suggest').first()
if (await exBtn.count()) {
  await exBtn.click()
  await page.waitForSelector('.wk-msg-meta', { timeout: 15000 }).catch(() => {})
  await page.waitForTimeout(700)
  await shot('02a-workbench-chat', true)
  await page.locator('.wk-iconbtn').first().click().catch(() => {})
  await page.waitForTimeout(600)
}

// 确保专业模式已开启（顶栏开关），截图专业模式入口
if (!wasPro) {
  const proToggle = page.locator('header .pro-toggle').first()
  if (await proToggle.count()) { await proToggle.click(); await page.waitForTimeout(900) }
}
await goto('/'); await shot('02b-workbench-pro')

const appsRes = await api('/apps', token)
const apps = appsRes.items || []
const stdApp = apps.find((a) => a.kind === 'standard') || apps[0]
const wfApp = apps.find((a) => a.kind === 'workflow') || apps[0]
const runsRes = await api('/runs?limit=5', token)
const runId = (runsRes.items || [])[0]?.id
const wfsRes = await api('/callables?kind=workflow', token)
const wfId = (wfsRes.items || [])[0]?.id
const agentsRes = await api('/callables?kind=agent', token)
const hasAgents = (agentsRes.items || []).length > 0

await goto('/apps'); await shot('03-apps', true)
// 新建应用弹窗：默认三种常用模式 + 折叠的高级模式
const newAppBtn = page.getByRole('button', { name: /新建应用/ }).first()
if (await newAppBtn.count()) {
  await newAppBtn.click(); await page.waitForTimeout(500); await shot('03a-apps-create-modal')
  const advToggle = page.locator('.adv-panel-toggle').first()
  if (await advToggle.count()) { await advToggle.click(); await page.waitForTimeout(400); await shot('03b-apps-create-advanced') }
  await page.keyboard.press('Escape')
}
if (stdApp) {
  await goto('/apps/' + stdApp.id); await shot('04-app-editor', true)
  // scroll content to bottom of settings
  await page.evaluate(() => { const el = document.querySelector('.content'); if (el) el.scrollTop = el.scrollHeight })
  await page.waitForTimeout(300); await shot('05-app-editor-bottom')
  await page.getByRole('button', { name: /^应用发布/ }).click(); await page.waitForTimeout(700); await shot('06-app-publish', true)
  await page.getByRole('button', { name: /^应用运营/ }).click(); await page.waitForTimeout(500); await shot('07-app-ops', true)
  await page.getByRole('button', { name: /^工作流管理/ }).click(); await page.waitForTimeout(500); await shot('08-app-workflows')
}
if (hasAgents) { await goto('/agents'); await shot('09-agents', true) }
await goto('/templates'); await shot('10-templates')
await goto('/knowledge'); await shot('11-knowledge', true)
// 知识库详情：文档列表 / 分块预览 / 召回测试
const knRows = page.locator('.kn-row')
let knRow = knRows.first()
for (let i = 0; i < await knRows.count(); i++) {
  const t = await knRows.nth(i).innerText().catch(() => '')
  if (/[1-9]\d*\s*文档/.test(t)) { knRow = knRows.nth(i); break }
}
if (await knRow.count()) {
  await knRow.click(); await page.waitForTimeout(900); await shot('11a-knowledge-detail', true)
  const docBtn = page.locator('.kn-doc-name').first()
  if (await docBtn.count()) {
    await docBtn.click(); await page.waitForTimeout(900); await shot('11b-knowledge-chunks')
    await page.getByRole('button', { name: '关闭' }).first().click().catch(() => {})
    await page.waitForTimeout(300)
  }
  await page.locator('.kn-detail-head').getByRole('button', { name: /召回测试/ }).click().catch(() => {})
  await page.waitForTimeout(600); await shot('11c-knowledge-recall', true)
  const knInput = page.locator('.kn-recall-card input.input').first()
  if (await knInput.count()) {
    await knInput.fill('报销流程是什么？')
    await page.getByRole('button', { name: /开始测试/ }).first().click().catch(() => {})
    await page.waitForTimeout(1200)
    await shot('11d-knowledge-recall-result', true)
  }
  await page.locator('.kn-back').first().click().catch(() => {}); await page.waitForTimeout(500)
}
await goto('/tools'); await shot('12-tools')
await goto('/models'); await shot('13-models')
await goto('/runs'); await shot('14-runs', true)
if (runId) { await goto('/runs/' + runId); await shot('15-run-detail', true) }
// 带产物的运行详情（优先）
let artifactRun = null
for (const r of (await api('/runs?limit=30', token)).items || []) {
  const arts = await api(`/runs/${r.id}/artifacts`, token).catch(() => null)
  if (arts && (arts.items || []).length > 0) { artifactRun = r; break }
}
if (artifactRun) { await goto('/runs/' + artifactRun.id); await shot('15b-run-detail-artifacts', true) }
await goto('/approvals'); await shot('16-approvals')
if (wfId) { await goto('/workflows/' + wfId); await shot('17-workflow-canvas', true) }
await goto('/eval'); await shot('18-eval')
await goto('/usage'); await shot('19-usage')
await goto('/billing'); await shot('20-billing')
await goto('/permissions'); await shot('21-permissions', true)
await goto('/safety'); await shot('22-safety')
await goto('/ops'); await shot('23-ops', true)
await goto('/code'); await shot('23b-code-sandbox', true)
await goto('/audit'); await shot('24-audit', true)
await goto('/drive'); await shot('25-drive')

// Interaction smoke: topbar popovers/modals
await page.getByRole('button', { name: /API 接入/ }).first().click(); await page.waitForTimeout(500); await shot('27-api-modal')
await page.getByRole('button', { name: '关闭' }).first().click().catch(() => {})
await page.getByRole('button', { name: /新手任务/ }).first().click(); await page.waitForTimeout(600); await shot('28-onboarding')
await page.getByRole('button', { name: '关闭' }).first().click().catch(() => {})

// Layout overflow check on key pages
const overflow = {}
for (const p of ['/', '/apps', '/billing', '/agents', '/ops', '/code', '/knowledge']) {
  await goto(p)
  overflow[p] = await page.evaluate(() => {
    const bad = []
    for (const el of document.querySelectorAll('.btn, .tab, .badge, .card-title, h1, .nav-item .label')) {
      const cs = getComputedStyle(el)
      if (cs.display === 'none' || cs.visibility === 'hidden') continue
      if (el.scrollWidth > el.clientWidth + 2 && el.clientWidth > 0) bad.push((el.textContent || '').trim().slice(0, 24) + ` (${el.scrollWidth}>${el.clientWidth})`)
    }
    return [...new Set(bad)].slice(0, 10)
  })
}

const report = { url: BASE, shots: fs.readdirSync(OUT).length, errors, overflow }
fs.writeFileSync(path.join(OUT, 'report.json'), JSON.stringify(report, null, 2))
console.log(JSON.stringify(report, null, 2))
await browser.close()
