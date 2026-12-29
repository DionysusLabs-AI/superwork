(function () {
  const key = window.SW_PLUGIN_KEY || 'plugin'
  let token = ''
  try { token = localStorage.getItem('sw_token') || '' } catch (e) { /* ignore */ }
  const tokenListeners = []

  window.addEventListener('message', (ev) => {
    if (ev.origin !== window.location.origin || !ev.data) return
    if (ev.data.type === 'sw:auth' && ev.data.token) {
      token = ev.data.token
      tokenListeners.forEach((fn) => { try { fn(token) } catch (e) { /* ignore */ } })
    }
  })

  function ready() {
    try {
      if (window.parent && window.parent !== window) {
        window.parent.postMessage({ type: 'sw:plugin:ready', plugin: key }, window.location.origin)
      }
    } catch (e) { /* ignore */ }
  }

  async function api(path, opts) {
    opts = opts || {}
    const headers = Object.assign({}, opts.headers || {})
    if (token) headers.Authorization = 'Bearer ' + token
    let body
    if (opts.form) body = opts.body
    else if (opts.json !== undefined) { headers['Content-Type'] = 'application/json'; body = JSON.stringify(opts.json) }
    else if (opts.body !== undefined) body = opts.body
    const res = await fetch('/api/v1/plugins/' + key + '/api' + path, { method: opts.method || 'GET', headers, body })
    if (!res.ok) {
      let msg = '请求失败 (' + res.status + ')'
      try { const j = await res.json(); msg = (j && j.error && j.error.message) || msg } catch (e) { /* ignore */ }
      throw new Error(msg)
    }
    return res
  }
  api.json = async (path, opts) => (await api(path, opts)).json()
  api.blob = async (path, opts) => (await api(path, opts)).blob()

  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]))
  }

  function fmtTime(t) {
    if (!t) return '-'
    const d = new Date(t)
    if (isNaN(d.getTime())) return String(t)
    const p = (n) => String(n).padStart(2, '0')
    return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes())
  }

  let toastTimer = null
  function toast(msg, kind) {
    let el = document.querySelector('.toast')
    if (!el) { el = document.createElement('div'); document.body.appendChild(el) }
    el.className = 'toast' + (kind === 'error' ? ' error' : '')
    el.textContent = msg
    clearTimeout(toastTimer)
    toastTimer = setTimeout(() => { if (el && el.parentNode) el.parentNode.removeChild(el) }, 2600)
  }

  function download(blob, name) {
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = name
    document.body.appendChild(a)
    a.click()
    a.remove()
    setTimeout(() => URL.revokeObjectURL(url), 2000)
  }

  async function downloadFrom(path, fallbackName) {
    const res = await api(path)
    const blob = await res.blob()
    let name = fallbackName || 'download.bin'
    const cd = res.headers.get('Content-Disposition') || ''
    const m = /filename\*=UTF-8''([^;]+)/i.exec(cd)
    if (m) { try { name = decodeURIComponent(m[1]) } catch (e) { /* ignore */ } }
    download(blob, name)
  }

  // ---------- 与主控制台一致的自定义下拉（自动增强全部原生 select） ----------
  let openSel = null
  function closeSelect() {
    if (!openSel) return
    try { openSel.close() } catch (e) { /* ignore */ }
    openSel = null
  }
  document.addEventListener('mousedown', (ev) => {
    if (openSel && !openSel.contains(ev.target)) closeSelect()
  }, true)
  window.addEventListener('resize', closeSelect)
  window.addEventListener('scroll', (ev) => {
    if (openSel && openSel.menu && !openSel.menu.contains(ev.target)) closeSelect()
  }, true)

  function enhanceSelect(el) {
    if (!el || el.tagName !== 'SELECT' || el.dataset.swEnhanced === '1') return
    el.dataset.swEnhanced = '1'
    const compact = !!el.closest('.rv-filter, .pl-inline-select')
    const wrap = document.createElement('div')
    wrap.className = 'sw-select-root' + (compact ? ' sw-select-compact' : '')
    const btn = document.createElement('button')
    btn.type = 'button'
    btn.className = 'input sw-select'
    btn.disabled = !!el.disabled
    const label = document.createElement('span')
    label.className = 'sw-select-label ellipsis'
    const trail = document.createElement('span')
    trail.className = 'sw-select-trail'
    trail.innerHTML = '<svg class="sw-select-caret" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M6 9l6 6 6-6"/></svg>'
    btn.appendChild(label)
    btn.appendChild(trail)
    wrap.appendChild(btn)
    el.style.display = 'none'
    el.parentNode.insertBefore(wrap, el.nextSibling)

    const updateLabel = () => {
      const opts = Array.from(el.options)
      const cur = opts.find((o) => o.value === el.value) || opts[el.selectedIndex]
      label.textContent = cur ? cur.textContent : ''
      label.classList.toggle('placeholder', !cur)
    }
    el.addEventListener('change', updateLabel)
    updateLabel()

    const widget = {
      menu: null,
      btn: btn,
      contains: (t) => wrap.contains(t) || (widget.menu && widget.menu.contains(t)),
      close: () => {
        if (widget.menu && widget.menu.parentNode) widget.menu.parentNode.removeChild(widget.menu)
        widget.menu = null
        btn.classList.remove('open')
        wrap.classList.remove('open')
      },
    }
    const checkSvg = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12l5 5L20 7"/></svg>'
    btn.addEventListener('click', (ev) => {
      ev.preventDefault()
      ev.stopPropagation()
      if (el.disabled) return
      if (openSel === widget) { closeSelect(); return }
      closeSelect()
      const rect = btn.getBoundingClientRect()
      const menu = document.createElement('div')
      menu.className = 'sw-select-menu'
      menu.setAttribute('role', 'listbox')
      const list = document.createElement('div')
      list.className = 'sw-select-list'
      const opts = Array.from(el.options)
      opts.forEach((o) => {
        const item = document.createElement('div')
        item.className = 'sw-select-opt' + (o.value === el.value ? ' selected' : '')
        item.setAttribute('role', 'option')
        const span = document.createElement('span')
        span.textContent = o.textContent
        item.appendChild(span)
        if (o.value === el.value) item.insertAdjacentHTML('beforeend', checkSvg)
        item.addEventListener('mouseenter', () => {
          list.querySelectorAll('.hi').forEach((n) => n.classList.remove('hi'))
          item.classList.add('hi')
        })
        item.addEventListener('mousedown', (me) => {
          me.preventDefault()
          me.stopPropagation()
          const changed = el.value !== o.value
          el.value = o.value
          updateLabel()
          closeSelect()
          if (changed) el.dispatchEvent(new Event('change', { bubbles: true }))
        })
        list.appendChild(item)
      })
      menu.appendChild(list)
      document.body.appendChild(menu)
      // 定位：下方空间不足且上方更宽裕时向上展开，并夹在视口内
      const mw = Math.max(rect.width, Math.min(menu.getBoundingClientRect().width, 360))
      menu.style.minWidth = Math.min(rect.width, window.innerWidth - 16) + 'px'
      let left = Math.max(8, Math.min(rect.left, window.innerWidth - mw - 8))
      const below = window.innerHeight - rect.bottom
      const up = below < 240 && rect.top > below
      menu.style.left = left + 'px'
      if (up) {
        menu.style.top = 'auto'
        menu.style.bottom = (window.innerHeight - rect.top + 5) + 'px'
      } else {
        menu.style.bottom = 'auto'
        menu.style.top = (rect.bottom + 5) + 'px'
      }
      widget.menu = menu
      openSel = widget
      btn.classList.add('open')
      wrap.classList.add('open')
    })
  }

  function enhanceAll() {
    const root = document.getElementById('app') || document.body
    root.querySelectorAll('select').forEach(enhanceSelect)
    if (openSel && !openSel.btn.isConnected) closeSelect()
  }
  const mo = new MutationObserver(() => enhanceAll())
  mo.observe(document.body, { childList: true, subtree: true })
  enhanceAll()

  window.SW = {
    key, api, esc, fmtTime, toast, download, downloadFrom, ready,
    getToken: () => token,
    onToken: (fn) => tokenListeners.push(fn),
    refreshSelects: enhanceAll,
  }
  ready()
  window.addEventListener('load', ready)
})()
