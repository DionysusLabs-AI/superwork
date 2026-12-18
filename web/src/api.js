const TOKEN_KEY = 'sw_token'
const SESSION_KEY = 'sw_session'

export function getToken() { return localStorage.getItem(TOKEN_KEY) || '' }
export function setSession(s) {
  localStorage.setItem(SESSION_KEY, JSON.stringify(s))
  if (s?.access_token) localStorage.setItem(TOKEN_KEY, s.access_token)
}
export function getSession() {
  try { return JSON.parse(localStorage.getItem(SESSION_KEY) || 'null') } catch { return null }
}
export function clearSession() {
  localStorage.removeItem(TOKEN_KEY)
  localStorage.removeItem(SESSION_KEY)
}

export async function api(path, { method = 'GET', body, form, headers: extra } = {}) {
  const headers = { ...(extra || {}) }
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`
  let payload
  if (form) payload = body
  else if (body !== undefined) { headers['Content-Type'] = 'application/json'; payload = JSON.stringify(body) }
  const res = await fetch('/api/v1' + path, { method, headers, body: payload })
  if (res.status === 401 && !path.startsWith('/auth/login')) {
    clearSession()
    if (window.location.pathname !== '/login') window.location.href = '/login'
    throw new Error('登录已过期，请重新登录')
  }
  const text = await res.text()
  let data = null
  try { data = text ? JSON.parse(text) : null } catch { data = text }
  if (!res.ok) {
    const err = new Error(data?.error?.message || `请求失败 (${res.status})`)
    err.code = data?.error?.code
    err.details = data?.error?.details
    err.status = res.status
    throw err
  }
  return data
}

export const listOf = (d) => (Array.isArray(d) ? d : d?.items || [])

export function fmtTime(t) {
  if (!t) return '-'
  const d = new Date(t)
  if (isNaN(d.getTime())) return String(t)
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

export function fmtNum(n) {
  if (n === undefined || n === null) return '0'
  return Number(n).toLocaleString('zh-CN')
}

export function shortId(id) { return id ? String(id).slice(0, 8) : '-' }

export const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

export async function waitRun(runId, timeoutMs = 60000) {
  const start = Date.now()
  while (Date.now() - start < timeoutMs) {
    const run = await api(`/runs/${runId}`)
    if (['succeeded', 'failed', 'cancelled'].includes(run.status)) return run
    if (['waiting_approval', 'waiting_input'].includes(run.status)) return run
    await sleep(350)
  }
  return await api(`/runs/${runId}`)
}

export function parseJSONSafe(s, fallback = null) {
  try { return JSON.parse(s) } catch { return fallback }
}
