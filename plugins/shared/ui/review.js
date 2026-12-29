(function () {
  const { api, esc, fmtTime, toast, downloadFrom } = window.SW

  const RISK_META = {
    high: { label: '高风险', cls: 'high' },
    medium: { label: '中风险', cls: 'medium' },
    low: { label: '低风险', cls: 'low' },
    none: { label: '无风险', cls: 'none' },
  }
  const STATUS_LABEL = { queued: '排队中', running: '审查中', waiting_approval: '待审批', waiting_input: '待补充', succeeded: '已完成', failed: '失败', cancelled: '已取消' }
  const DISPO_LABEL = { pending: '待处理', accepted: '已采纳', modified: '已修改', rejected: '已驳回' }
  const SPIN_ICON = '<span class="sc-running-spin"><svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M20 11a8 8 0 1 0-2.3 5.7"/><path d="M20 4v7h-7"/></svg></span>'

  // ---------- text normalization & evidence locating ----------
  const PUNCT_CHARS = '，。；：、！？“”‘’（）()【】[]《》〈〉「」『』—…·～,.;:!?"\'\\-_/|`~*#@%^&+='
  const IGNORABLE_CHARS = new Set([...Array.from(' \t\r\n\u3000\u00a0\ufeff'), ...Array.from(PUNCT_CHARS)])

  function normalizeText(s) {
    return Array.from(String(s || '').toLowerCase()).filter((ch) => !IGNORABLE_CHARS.has(ch)).join('')
  }
  function normalizeWithMap(text) {
    const src = Array.from(String(text || ''))
    const chars = []
    const map = []
    for (let i = 0; i < src.length; i++) {
      const ch = src[i].toLowerCase()
      if (IGNORABLE_CHARS.has(ch)) continue
      chars.push(ch)
      map.push(i)
    }
    return { norm: chars.join(''), map, src }
  }
  function longestCommonSpan(text, quote, minLen) {
    minLen = minLen || 8
    const d = normalizeWithMap(text)
    const q = normalizeWithMap(quote).norm
    if (!d.norm || !q) return null
    const exact = d.norm.indexOf(q)
    if (exact >= 0) {
      return { start: d.map[exact], end: d.map[exact + q.length - 1] + 1, length: q.length, quality: 'exact' }
    }
    let lo = 0
    let hi = Math.min(q.length, 1500)
    let best = { length: 0, pos: -1 }
    const tryLen = (len) => {
      if (len <= 0) return false
      const step = Math.max(1, Math.floor(len / 5))
      for (let i = 0; i + len <= q.length; i += step) {
        const pos = d.norm.indexOf(q.slice(i, i + len))
        if (pos >= 0) { best = { length: len, pos }; return true }
      }
      return false
    }
    while (lo < hi) {
      const mid = Math.ceil((lo + hi) / 2)
      if (tryLen(mid)) lo = mid
      else hi = mid - 1
    }
    if (best.length < minLen) return null
    const s = d.map[best.pos]
    const e = d.map[best.pos + best.length - 1] + 1
    return { start: s, end: e, length: best.length, quality: 'fuzzy' }
  }
  function matchInBlocks(blocks, quote) {
    const q = normalizeWithMap(quote).norm
    if (!q) return null
    let normAll = ''
    const ranges = []
    for (const b of blocks || []) {
      const nb = normalizeWithMap(b.text).norm
      if (!nb) continue
      const bbox = b.bbox || []
      ranges.push({ from: normAll.length, to: normAll.length + nb.length, bbox })
      normAll += nb
    }
    const idx = normAll.indexOf(q)
    if (idx < 0) return null
    const endIdx = idx + q.length - 1
    const bboxes = ranges
      .filter((r) => r.to > idx && r.from <= endIdx && r.bbox.length === 4 && r.bbox[2] > r.bbox[0] && r.bbox[3] > r.bbox[1])
      .map((r) => r.bbox)
    return { bboxes }
  }
  function findHighlight(pages, quote) {
    const q = normalizeWithMap(quote).norm
    if (q.length < 2) return null
    for (const pg of pages || []) {
      const m = matchInBlocks(pg.blocks, quote)
      if (m && m.bboxes.length > 0) return { page: pg.page, bboxes: m.bboxes, hasBBox: true }
      if (normalizeText(pg.text).includes(q)) return { page: pg.page, bboxes: [], hasBBox: false }
    }
    let best = null
    for (const pg of pages || []) {
      const target = pg.text || (pg.blocks || []).map((b) => b.text).join('\n')
      const span = longestCommonSpan(target, quote, 8)
      if (span && (!best || span.length > best.length)) best = { page: pg.page, length: span.length }
    }
    if (best) {
      const pg = (pages || []).find((p) => p.page === best.page)
      const m = matchInBlocks(pg && pg.blocks, quote)
      if (m && m.bboxes.length > 0) return { page: best.page, bboxes: m.bboxes, hasBBox: true, approximate: true }
      return { page: best.page, bboxes: [], hasBBox: false, approximate: true }
    }
    return null
  }
  function highlightHTML(text, quote) {
    const t = String(text || '')
    const src = Array.from(t)
    const d = normalizeWithMap(t)
    const nq = normalizeWithMap(quote).norm
    if (!nq) return esc(t)
    let s = -1
    let e = -1
    const pos = d.norm.indexOf(nq)
    if (pos >= 0) { s = d.map[pos]; e = d.map[pos + nq.length - 1] + 1 }
    else {
      const span = longestCommonSpan(t, quote, 6)
      if (span) { s = span.start; e = span.end }
    }
    if (s < 0) return esc(t)
    return esc(src.slice(0, s).join('')) + '<mark class="sc-mark">' + esc(src.slice(s, e).join('')) + '</mark>' + esc(src.slice(e).join(''))
  }

  // ---------- shared review workspace ----------
  function openReviewView(container, opts) {
    opts = opts || {}
    let destroyed = false
    let pollTimer = null
    let pageUrls = {}
    const state = {
      data: null,
      items: [],
      notes: {},
      activeDim: 'all',
      riskFilter: 'all',
      dispoFilter: 'all',
      activeKey: '',
      pageNum: 1,
      pageImg: '',
      imgLoading: false,
      highlight: null,
      error: '',
      exporting: false,
      savedAt: {},
    }

    function cleanup() {
      destroyed = true
      if (pollTimer) clearTimeout(pollTimer)
      Object.keys(pageUrls).forEach((k) => { try { URL.revokeObjectURL(pageUrls[k]) } catch (e) { /* ignore */ } })
      pageUrls = {}
    }
    function revokeImages() {
      Object.keys(pageUrls).forEach((k) => { try { URL.revokeObjectURL(pageUrls[k]) } catch (e) { /* ignore */ } })
      pageUrls = {}
      state.pageImg = ''
    }

    function doc() { return (state.data && state.data.document) || {} }
    function review() { return (state.data && state.data.review) || {} }
    function pages() { return (doc().pages) || [] }
    function isPdf() {
      const d = doc()
      const ps = pages()
      return String(d.mime || '').toLowerCase().includes('pdf') || !!(ps[0] && ps[0].width > 0 && ps[0].height > 0)
    }
    function dimsDef() {
      const rv = review()
      if (Array.isArray(rv.dimensions) && rv.dimensions.length) return rv.dimensions
      const seen = {}
      const out = []
      state.items.forEach((it) => {
        const k = it.dimension || 'other'
        if (!seen[k]) { seen[k] = true; out.push({ key: k, label: it.dimension_label || k }) }
      })
      return out
    }
    function activeItem() { return state.items.find((it) => String(it.id) === state.activeKey) || null }

    function selectItem(id) {
      const it = state.items.find((x) => String(x.id) === String(id))
      if (!it) return
      state.activeKey = String(it.id)
      const quote = it.source_text || ''
      const h = findHighlight(pages(), quote)
      state.highlight = h
      if (h && h.page) state.pageNum = h.page
      state.pageImg = pageUrls[state.pageNum] || ''
      render()
      ensurePageImage()
      setTimeout(scrollViewer, 60)
    }

    function scrollViewer() {
      const el = container.querySelector('.sc-viewer-body')
      if (!el) return
      const hl = el.querySelector('.sc-hl')
      if (!hl) { el.scrollTop = 0; return }
      const r = hl.getBoundingClientRect()
      const er = el.getBoundingClientRect()
      el.scrollTop = Math.max(0, el.scrollTop + (r.top - er.top) - el.clientHeight / 2 + r.height / 2)
    }

    async function ensurePageImage() {
      if (!isPdf()) return
      const d = doc()
      const pg = state.pageNum
      if (!d.id) return
      if (pageUrls[pg]) {
        if (state.pageImg !== pageUrls[pg]) { state.pageImg = pageUrls[pg]; render() }
        return
      }
      if (state.imgLoading === pg) return
      state.imgLoading = pg
      const token = window.SW.getToken()
      try {
        const res = await fetch('/api/v1/plugins/' + window.SW.key + '/api/documents/' + d.id + '/page-image?page=' + pg, { headers: token ? { Authorization: 'Bearer ' + token } : {} })
        if (!res.ok) throw new Error('page image ' + res.status)
        const blob = await res.blob()
        if (destroyed) return
        pageUrls[pg] = URL.createObjectURL(blob)
        if (state.pageNum === pg) state.pageImg = pageUrls[pg]
      } catch (e) {
        if (state.pageNum === pg) state.pageImg = ''
      } finally {
        if (state.imgLoading === pg) state.imgLoading = false
        if (!destroyed) {
          render()
          if (state.pageNum !== pg) ensurePageImage()
        }
      }
    }

    function loadPage(n) {
      const ps = pages()
      if (!ps.length) return
      const max = ps.reduce((m, p) => Math.max(m, Number(p.page) || 1), ps.length)
      const next = Math.min(max, Math.max(1, n))
      if (next === state.pageNum) return
      state.pageNum = next
      state.pageImg = pageUrls[next] || ''
      const it = activeItem()
      state.highlight = it ? findHighlight(ps, it.source_text || '') : null
      render()
      ensurePageImage()
    }

    async function saveDisposition(itemId, disposition) {
      const it = state.items.find((x) => String(x.id) === String(itemId))
      if (!it) return
      const note = state.notes[itemId] !== undefined ? state.notes[itemId] : (it.disposition_note || '')
      try {
        const r = await api.json('/reviews/' + review().id + '/items/' + itemId, { method: 'PATCH', json: { disposition: disposition, note: note } })
        if (r && r.item) {
          const idx = state.items.findIndex((x) => String(x.id) === String(itemId))
          if (idx >= 0) state.items[idx] = r.item
          state.savedAt[itemId] = Date.now()
          toast('已保存处置：' + (DISPO_LABEL[disposition] || disposition))
          render()
        }
      } catch (e) {
        toast(e.message || '保存处置失败', 'error')
      }
    }

    async function exportReport() {
      if (state.exporting) return
      state.exporting = true
      render()
      try {
        const name = ((doc().filename || review().filename || '审查') + '').replace(/\.[^.]+$/, '') + '-审查报告.docx'
        await downloadFrom('/reviews/' + review().id + '/report', name)
        toast('报告已导出')
      } catch (e) {
        toast(e.message || '导出失败', 'error')
      } finally {
        state.exporting = false
        if (!destroyed) render()
      }
    }

    function pickInitial() {
      const items = state.items
      const high = items.find((it) => it.risk === 'high')
      const first = high || items[0]
      if (first) {
        state.activeKey = String(first.id)
        state.highlight = findHighlight(pages(), first.source_text || '')
        if (state.highlight && state.highlight.page) state.pageNum = state.highlight.page
        state.pageImg = pageUrls[state.pageNum] || ''
      }
    }

    async function load() {
      try {
        const data = await api.json('/reviews/' + opts.reviewId)
        if (destroyed) return
        state.data = data
        state.items = data.items || []
        const st = (data.review && data.review.status) || ''
        if (st === 'running' || st === 'queued') {
          render()
          pollTimer = setTimeout(load, 2000)
          return
        }
        if (st === 'failed') { render(); return }
        if (!state.activeKey) pickInitial()
        render()
        ensurePageImage()
        setTimeout(scrollViewer, 120)
      } catch (e) {
        if (destroyed) return
        state.error = e.message || '加载失败'
        render()
      }
    }

    // ---------- rendering ----------
    function renderRunning(rv) {
      const status = rv.status || 'running'
      container.innerHTML = '<div class="rv-wrap"><div class="sc-start"><div class="card sc-form-card sc-running-card"><div class="sc-running">' + SPIN_ICON +
        '<div style="min-width:0"><div class="sc-running-title">' +
        (status === 'queued' ? '排队中…' : '正在审查' + (rv.filename ? '《' + esc(rv.filename) + '》' : '') + '…') +
        '</div><div class="small muted" style="margin-top:4px">任务在插件后台执行，页面会自动刷新结果，也可以离开稍后从历史记录中打开。</div></div></div>' +
        (opts.onBack ? '<div class="row" style="gap:8px;margin-top:16px"><button class="btn" data-act="back">返回</button></div>' : '') +
        '</div></div></div>'
      bindBasics()
    }

    function renderFailed(rv) {
      container.innerHTML = '<div class="rv-wrap"><div class="card"><div class="rv-loading" style="color:#b42318;flex-direction:column">' +
        '<div class="fw600" style="font-size:15px;color:#b42318">审查失败</div><div class="small muted">' + esc(rv.error || '未知错误') + '</div>' +
        '</div>' + (opts.onBack ? '<div class="row" style="justify-content:center"><button class="btn" data-act="back">返回</button></div>' : '') + '</div></div>'
      bindBasics()
    }

    function filteredItems() {
      return state.items.filter((it) => {
        const risk = RISK_META[it.risk] ? it.risk : 'none'
        if (state.activeDim !== 'all' && it.dimension !== state.activeDim) return false
        if (state.riskFilter !== 'all' && risk !== state.riskFilter) return false
        if (state.dispoFilter !== 'all' && (it.disposition || 'pending') !== state.dispoFilter) return false
        return true
      })
    }

    function setRiskFilter(v) {
      if (v === 'reset' || v === 'all') state.riskFilter = 'all'
      else state.riskFilter = state.riskFilter === v ? 'all' : v
      render()
    }

    function renderSummary(text) {
      const raw = String(text || '')
      if (!raw.trim()) return '审查完成'
      // 轻量 Markdown：去标题符号、粗体转 <strong>；换行由 .sc-summary 的 pre-wrap 保留
      return esc(raw)
        .replace(/^#{1,6}\s+/gm, '')
        .replace(/\*\*([^*\n]+)\*\*/g, '<strong>$1</strong>')
    }

    function renderOverview() {
      const rv = review()
      const stats = { high: 0, medium: 0, low: 0, none: 0 }
      state.items.forEach((it) => { const k = RISK_META[it.risk] ? it.risk : 'none'; stats[k]++ })
      const dimErrors = (Array.isArray(rv.dimensions) ? rv.dimensions : []).filter((d) => d.error)
      const title = (opts.titlePrefix || '审查报告')
      let extra = ''
      if (rv.contract_type) extra += '<span class="badge info">' + esc((opts.contractTypeLabel && opts.contractTypeLabel(rv.contract_type)) || rv.contract_type) + '</span>'
      if (rv.stance) extra += '<span class="badge">' + esc((opts.stanceLabel && opts.stanceLabel(rv.stance)) || rv.stance) + '</span>'
      if (rv.bidder_name) extra += '<span class="badge info">投标人：' + esc(rv.bidder_name) + '</span>'
      if (rv.doc_type) extra += '<span class="badge">' + (rv.doc_type === 'bid' ? '投标文件' : '招标文件') + '</span>'
      const riskLine = '<div class="rv-risk-line">' +
        ['high', 'medium', 'low', 'none'].map((k) =>
          '<span class="rv-risk-item ' + k + '">' + RISK_META[k].label + ' <b>' + stats[k] + '</b></span>').join('') +
        '</div>'
      return '<div class="rv-actionbar">' +
          (opts.onBack ? '<button type="button" class="btn" data-act="back">返回</button>' : '<span></span>') +
          '<button type="button" class="btn btn-primary" data-act="export"' + (state.exporting ? ' disabled' : '') + '>' + (state.exporting ? '生成中…' : '导出 Word 报告') + '</button>' +
        '</div>' +
        '<div class="card sc-overview">' +
          '<div class="sc-overview-left">' +
            '<div class="row" style="gap:8px;flex-wrap:wrap"><span class="sc-overview-title">' + esc(title) + '</span>' +
              '<span class="small muted">' + esc(doc().filename || rv.filename || '') + '</span>' + extra +
              '<span class="badge ' + (rv.status === 'succeeded' ? 'ok' : rv.status === 'failed' ? 'danger' : 'warn') + '">' + esc(STATUS_LABEL[rv.status] || rv.status) + '</span></div>' +
            riskLine +
            '<div class="sc-summary">' + renderSummary(rv.summary) + '</div>' +
            (dimErrors.length ? '<div class="small" style="color:var(--warning);margin-top:6px">部分维度失败：' + esc(dimErrors.map((d) => d.label).join('、')) + '</div>' : '') +
          '</div>' +
        '</div>'
    }

    function renderItemsPanel() {
      const dims = dimsDef()
      const counts = {}
      const riskCounts = { high: 0, medium: 0, low: 0, none: 0 }
      state.items.forEach((it) => {
        const k = it.dimension || 'other'
        counts[k] = (counts[k] || 0) + 1
        const rk = RISK_META[it.risk] ? it.risk : 'none'
        riskCounts[rk]++
      })
      const list = filteredItems()
      const riskChips = ['all', 'high', 'medium', 'low', 'none'].map((k) =>
        '<button type="button" class="rv-risk-chip ' + (k === 'all' ? 'all' : k) + (state.riskFilter === k ? ' active' : '') + '" data-risk="' + k + '">' +
          (k === 'all' ? '全部风险' : RISK_META[k].label) + ' <i>' + (k === 'all' ? state.items.length : riskCounts[k]) + '</i></button>').join('')
      const tabs = ['<button type="button" class="sc-dim-tab ' + (state.activeDim === 'all' ? 'active' : '') + '" data-dim="all">全部 <i>' + state.items.length + '</i></button>']
        .concat(dims.map((d) => {
          const cnt = counts[d.key] !== undefined ? counts[d.key] : (d.count || 0)
          return '<button type="button" class="sc-dim-tab ' + (state.activeDim === d.key ? 'active' : '') + '" data-dim="' + esc(d.key) + '">' + esc(d.label || d.key) + ' <i>' + cnt + '</i></button>'
        }))
      const cards = list.map((it) => {
        const rm = RISK_META[it.risk] || RISK_META.none
        const active = String(it.id) === state.activeKey
        const laws = Array.isArray(it.laws) ? it.laws : []
        const dispo = it.disposition || 'pending'
        const note = state.notes[it.id] !== undefined ? state.notes[it.id] : (it.disposition_note || '')
        return '<div class="sc-item risk-' + rm.cls + (active ? ' active' : '') + '" data-item="' + esc(it.id) + '">' +
          '<div class="sc-item-head">' +
            '<span class="sc-risk-badge ' + rm.cls + '">' + rm.label + '</span>' +
            '<span class="sc-item-dim">' + esc(it.dimension_label || it.dimension || '') + '</span>' +
            (it.clause_no ? '<span class="sc-clause-no">' + esc(it.clause_no) + '</span>' : '') +
            '<span class="sc-item-title">' + esc(it.item || '审查项') + '</span>' +
          '</div>' +
          (it.source_text ? '<div class="sc-quote"><span>“' + esc(it.source_text) + '”</span></div>' : '') +
          (it.detail ? '<div class="sc-detail"><span class="k">问题说明</span>' + esc(it.detail) + '</div>' : '') +
          (laws.length ? '<div class="sc-laws"><span class="k">依据</span>' + laws.map((l) => '<span class="sc-law-chip">' + esc(typeof l === 'string' ? l : [l.name, l.article].filter(Boolean).join(' ')) + '</span>').join('') + '</div>' : '') +
          (it.suggestion ? '<div class="sc-detail"><span class="k">修改建议</span>' + esc(it.suggestion) + '</div>' : '') +
          (it.revised_text ? '<div class="sc-revised"><span class="k">建议条款文本</span>' + esc(it.revised_text) + '</div>' : '') +
          '<div class="rv-dispo">' +
            '<button type="button" class="rv-dispo-btn ' + (dispo === 'accepted' ? 'on accepted' : '') + '" data-dispo="accepted" data-item-id="' + esc(it.id) + '">采纳</button>' +
            '<button type="button" class="rv-dispo-btn ' + (dispo === 'modified' ? 'on modified' : '') + '" data-dispo="modified" data-item-id="' + esc(it.id) + '">修改后采纳</button>' +
            '<button type="button" class="rv-dispo-btn ' + (dispo === 'rejected' ? 'on rejected' : '') + '" data-dispo="rejected" data-item-id="' + esc(it.id) + '">驳回</button>' +
            '<input class="rv-note" data-note-id="' + esc(it.id) + '" placeholder="处置备注（可选）" value="' + esc(note) + '">' +
            '<span class="rv-dispo-tag ' + dispo + '">' + (DISPO_LABEL[dispo] || dispo) + '</span>' +
          '</div>' +
        '</div>'
      }).join('')
      const filtered = state.activeDim !== 'all' || state.riskFilter !== 'all' || state.dispoFilter !== 'all'
      return '<section class="card sc-panel">' +
        '<div class="sc-panel-head">' +
          '<div class="sc-panel-title-row"><div class="sc-panel-title" style="margin:0">逐项审查结果 <span class="count">' + list.length + (filtered ? ' / ' + state.items.length : '') + '</span></div>' +
            '<div class="rv-filter"><span class="small muted">处置</span><select data-role="dispo-filter">' +
              ['all', 'pending', 'accepted', 'modified', 'rejected'].map((v) => '<option value="' + v + '"' + (state.dispoFilter === v ? ' selected' : '') + '>' + (v === 'all' ? '全部' : DISPO_LABEL[v]) + '</option>').join('') +
            '</select></div></div>' +
          '<div class="rv-risk-row" role="group" aria-label="按风险等级筛选">' + riskChips + '</div>' +
          '<div class="sc-dim-tabs" style="margin-top:8px">' + tabs.join('') + '</div>' +
        '</div>' +
        '<div class="sc-items">' + (list.length ? cards : '<div class="empty">' + (state.items.length === 0 ? '本次审查未发现需要列出的问题' : '当前筛选条件下没有条目') + '</div>') + '</div>' +
      '</section>'
    }

    function renderViewerPanel() {
      const d = doc()
      const ps = pages()
      const it = activeItem()
      const cur = ps.find((p) => Number(p.page) === Number(state.pageNum)) || ps[0] || null
      const pageW = cur ? Number(cur.width) || 0 : 0
      const pageH = cur ? Number(cur.height) || 0 : 0
      const showImage = isPdf() && pageW > 0 && pageH > 0
      const maxPage = ps.reduce((m, p) => Math.max(m, Number(p.page) || 1), ps.length)
      let body = ''
      if (!d.id) body = '<div class="empty">没有可查看的原文</div>'
      else if (!ps.length) body = '<div class="empty">加载原文…</div>'
      else if (showImage) {
        body = '<div class="sc-page-wrap">' + (state.imgLoading || !state.pageImg ? '<div class="sc-page-loading">页面渲染中…</div>' : '') +
          (state.pageImg ? '<div class="sc-page-inner"><img class="sc-page-img" src="' + esc(state.pageImg) + '" alt="第 ' + esc(state.pageNum) + ' 页">' +
            (state.highlight && Number(state.highlight.page) === Number(state.pageNum) && state.highlight.hasBBox
              ? (state.highlight.bboxes || []).map((bb) => '<div class="sc-hl" style="left:' + (bb[0] / pageW * 100) + '%;top:' + (bb[1] / pageH * 100) + '%;width:' + ((bb[2] - bb[0]) / pageW * 100) + '%;height:' + ((bb[3] - bb[1]) / pageH * 100) + '%"></div>').join('')
              : '') +
            '</div>' : '') + '</div>'
      } else if (cur) {
        const quote = it ? (it.source_text || '') : ''
        const matched = state.highlight && Number(state.highlight.page) === Number(state.pageNum) && quote
        const html = '<div class="sc-text-page">' +
          (matched && !state.highlight.hasBBox ? '<div class="sc-locate-tip" style="margin:0 0 10px">已定位到本页（该文档格式不支持坐标高亮，已用文字标注）</div>' : '') +
          '<pre>' + (matched ? highlightHTML(cur.text || '', quote) : esc(cur.text || '')) + '</pre></div>'
        body = html
      }
      let tip = ''
      if (it && !state.highlight) {
        tip = (it.anchor_quality === 'none' || !it.source_text) ? '该条目属于缺失性 / 整体性问题，没有可直接定位的原文条款' : '未能在原文中匹配到摘录，请核对原文表述'
      }
      return '<section class="card sc-viewer">' +
        '<div class="sc-viewer-head">' +
          '<div class="row" style="gap:8px;min-width:0"><span class="fw600 ellipsis" style="max-width:340px">' + esc(d.filename || '原文') + '</span>' +
            (ps.length ? '<span class="small muted">第 ' + esc(state.pageNum) + ' / ' + esc(maxPage) + ' 页</span>' : '') + '</div>' +
          '<div class="row" style="gap:6px">' +
            (maxPage > 1 ? '<button type="button" class="btn btn-sm" data-act="prev"' + (state.pageNum <= 1 ? ' disabled' : '') + '>上一页</button><button type="button" class="btn btn-sm" data-act="next"' + (state.pageNum >= maxPage ? ' disabled' : '') + '>下一页</button>' : '') +
            (state.highlight ? '<span class="badge ' + (state.highlight.approximate ? 'warn' : 'ok') + '">' + (state.highlight.approximate ? '近似定位 · ' : '已定位到') + '第 ' + esc(state.highlight.page) + ' 页</span>' : '') +
          '</div>' +
        '</div>' +
        (tip ? '<div class="sc-locate-tip">' + esc(tip) + '</div>' : '') +
        '<div class="sc-viewer-body">' + body + '</div>' +
      '</section>'
    }

    function render() {
      if (destroyed) return
      if (state.error && !state.data) {
        container.innerHTML = '<div class="card"><div class="rv-loading" style="color:#b42318">' + esc(state.error) + '</div>' +
          (opts.onBack ? '<div class="row" style="justify-content:center"><button class="btn" data-act="back">返回</button></div>' : '') + '</div>'
        bindBasics()
        return
      }
      if (!state.data) { container.innerHTML = '<div class="card"><div class="rv-loading">' + SPIN_ICON + '<span>加载审查结果…</span></div></div>'; return }
      const rv = review()
      if (rv.status === 'running' || rv.status === 'queued') { renderRunning(rv); return }
      if (rv.status === 'failed') { renderFailed(rv); return }
      container.innerHTML = '<div class="rv-wrap">' + renderOverview() + '<div class="sc-result-grid">' + renderItemsPanel() + renderViewerPanel() + '</div></div>'
      bindBasics()
      if (window.SW.refreshSelects) window.SW.refreshSelects()
    }

    function bindBasics() {
      const back = container.querySelector('[data-act="back"]')
      if (back) back.onclick = () => { if (opts.onBack) opts.onBack() }
      const exp = container.querySelector('[data-act="export"]')
      if (exp) exp.onclick = exportReport
      container.querySelectorAll('[data-dim]').forEach((b) => {
        b.onclick = () => {
          state.activeDim = b.getAttribute('data-dim')
          render()
        }
      })
      container.querySelectorAll('[data-risk]').forEach((b) => {
        b.onclick = (ev) => {
          ev.preventDefault()
          ev.stopPropagation()
          setRiskFilter(b.getAttribute('data-risk'))
        }
      })
      const filter = container.querySelector('[data-role="dispo-filter"]')
      if (filter) filter.onchange = () => { state.dispoFilter = filter.value; render() }
      container.querySelectorAll('[data-item]').forEach((el) => {
        el.onclick = (ev) => {
          if (ev.target && (ev.target.closest('.rv-dispo') || ev.target.closest('button') || ev.target.closest('input'))) return
          selectItem(el.getAttribute('data-item'))
        }
      })
      container.querySelectorAll('[data-dispo]').forEach((b) => {
        b.onclick = (ev) => {
          ev.stopPropagation()
          saveDisposition(b.getAttribute('data-item-id'), b.getAttribute('data-dispo'))
        }
      })
      container.querySelectorAll('[data-note-id]').forEach((inp) => {
        inp.onclick = (ev) => ev.stopPropagation()
        inp.oninput = () => { state.notes[inp.getAttribute('data-note-id')] = inp.value }
      })
      const prev = container.querySelector('[data-act="prev"]')
      if (prev) prev.onclick = () => loadPage(state.pageNum - 1)
      const next = container.querySelector('[data-act="next"]')
      if (next) next.onclick = () => loadPage(state.pageNum + 1)
    }

    container.innerHTML = '<div class="card"><div class="rv-loading">' + SPIN_ICON + '<span>加载审查结果…</span></div></div>'
    load()
    return {
      destroy: cleanup,
      refresh: load,
    }
  }

  window.SW.openReviewView = openReviewView
})()
