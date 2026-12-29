(function () {
  const { api, esc, fmtTime, toast } = window.SW
  const app = document.getElementById('app')

  const STATUS_LABEL = { queued: '排队中', running: '审查中', succeeded: '已完成', failed: '失败' }
  const state = {
    view: 'projects', // projects | project | lot | review
    projects: [],
    project: null,
    lots: [],
    lot: null,
    docs: [],
    reviews: [],
    quotes: [],
    pricingRuns: [],
    pricingLatest: null,
    lotTab: 'docs',
    forms: { pName: '', pCode: '', pDesc: '', lName: '', lCode: '', lMax: '', docType: 'tender', bidder: '', quoteName: '', quotePrice: '', quoteNotes: '', fullScore: '100' },
    selectedFile: null,
    uploading: false,
    busy: '',
    error: '',
    modal: '',
    modalError: '',
    pricingResult: null,
  }
  let viewer = null

  function msg(err, text) {
    return err ? '<div class="small" style="color:#b42318;margin:8px 0">' + esc(err) + '</div>' : ''
  }

  function riskChips(stats) {
    if (!stats) return ''
    return '<span class="sc-history-risks"><i class="high">高 ' + (stats.high || 0) + '</i><i class="medium">中 ' + (stats.medium || 0) + '</i><i class="low">低 ' + (stats.low || 0) + '</i></span>'
  }

  function statusBadge(st) {
    return '<span class="badge ' + (st === 'succeeded' ? 'ok' : st === 'failed' ? 'danger' : 'warn') + '">' + esc(STATUS_LABEL[st] || st) + '</span>'
  }

  function crumbs(parts) {
    return '<div class="pl-crumb">' + parts.map((p, i) => (i ? '<span> / </span>' : '') + (p.id ? '<button type="button" class="pl-link" data-nav="' + esc(p.id) + '" data-kind="' + esc(p.kind) + '">' + esc(p.label) + '</button>' : '<span>' + esc(p.label) + '</span>')).join('') + '</div>'
  }

  function bindNav() {
    app.querySelectorAll('[data-nav]').forEach((b) => {
      b.onclick = () => {
        const k = b.getAttribute('data-kind'); const id = b.getAttribute('data-nav')
        if (k === 'projects') loadProjects()
        else if (k === 'project') openProject(id)
        else if (k === 'lot') openLot(id)
      }
    })
  }

  // ---------- projects ----------
  async function loadProjects() {
    destroyViewer()
    state.view = 'projects'
    state.error = ''
    state.modal = ''
    try {
      const r = await api.json('/projects')
      state.projects = (r && r.items) || []
    } catch (e) { state.error = e.message; state.projects = [] }
    renderProjects()
  }

  function modalHTML() {
    if (!state.modal) return ''
    const isProject = state.modal === 'project'
    const title = isProject ? '新建项目' : '新建标段'
    const busyKey = isProject ? 'project' : 'lot'
    const busy = state.busy === busyKey
    const body = isProject
      ? '<div class="field"><label>项目名称</label><input class="input" id="pName" placeholder="如：XX 校区建设工程" value="' + esc(state.forms.pName) + '"></div>' +
        '<div class="field"><label>项目编号（可选）</label><input class="input" id="pCode" placeholder="如：ZB-2026-001" value="' + esc(state.forms.pCode) + '"></div>' +
        '<div class="field"><label>项目说明（可选）</label><textarea class="input" id="pDesc" rows="3" placeholder="项目背景、范围等（可选）">' + esc(state.forms.pDesc) + '</textarea></div>'
      : '<div class="field"><label>标段名称</label><input class="input" id="lName" placeholder="如：一标段 施工" value="' + esc(state.forms.lName) + '"></div>' +
        '<div class="field"><label>标段编号（可选）</label><input class="input" id="lCode" placeholder="如：LOT-1" value="' + esc(state.forms.lCode) + '"></div>' +
        '<div class="field"><label>最高限价（元，可选）</label><input class="input" id="lMax" type="number" min="0" placeholder="0 表示不设限价" value="' + esc(state.forms.lMax) + '"></div>'
    return '<div class="bd-modal-backdrop" id="bdModalBackdrop" role="dialog" aria-modal="true" aria-label="' + title + '">' +
      '<div class="bd-modal">' +
        '<div class="bd-modal-head"><div class="fw600" style="font-size:15px">' + title + '</div>' +
          '<button type="button" class="btn btn-sm btn-ghost" id="modalCloseBtn" aria-label="关闭">✕</button></div>' +
        '<div class="bd-modal-body">' + body +
          (state.modalError ? '<div class="small" style="color:#b42318;margin-top:4px">' + esc(state.modalError) + '</div>' : '') + '</div>' +
        '<div class="bd-modal-foot"><button type="button" class="btn" id="modalCancelBtn">取消</button>' +
          '<button type="button" class="btn btn-primary" id="modalSubmitBtn"' + (busy ? ' disabled' : '') + '>' + (busy ? '<span class="btn-spin"></span>提交中…' : (isProject ? '创建项目' : '创建标段')) + '</button></div>' +
      '</div></div>'
  }

  function rerenderView() {
    if (state.view === 'projects') renderProjects()
    else if (state.view === 'project') renderProject()
  }

  function openModal(kind) {
    state.modal = kind
    state.modalError = ''
    if (kind === 'project') { state.forms.pName = ''; state.forms.pCode = ''; state.forms.pDesc = '' }
    else { state.forms.lName = ''; state.forms.lCode = ''; state.forms.lMax = '' }
    rerenderView()
    setTimeout(() => { const el = document.getElementById(kind === 'project' ? 'pName' : 'lName'); if (el) el.focus() }, 30)
  }

  function closeModal() {
    if (!state.modal) return
    state.modal = ''
    state.modalError = ''
    rerenderView()
  }

  function bindModal(submitFn) {
    if (!state.modal) return
    const backdrop = document.getElementById('bdModalBackdrop')
    if (backdrop) backdrop.onmousedown = (ev) => { if (ev.target === backdrop) closeModal() }
    const close = document.getElementById('modalCloseBtn'); if (close) close.onclick = closeModal
    const cancel = document.getElementById('modalCancelBtn'); if (cancel) cancel.onclick = closeModal
    const submit = document.getElementById('modalSubmitBtn'); if (submit) submit.onclick = submitFn
    const bindInput = (id, key) => {
      const el = document.getElementById(id)
      if (el) el.oninput = () => { state.forms[key] = el.value; if (state.modalError) state.modalError = '' }
    }
    if (state.modal === 'project') { bindInput('pName', 'pName'); bindInput('pCode', 'pCode'); bindInput('pDesc', 'pDesc') }
    else { bindInput('lName', 'lName'); bindInput('lCode', 'lCode'); bindInput('lMax', 'lMax') }
  }

  async function submitProject() {
    if (!state.forms.pName.trim()) { state.modalError = '请输入项目名称'; rerenderView(); return }
    state.busy = 'project'
    state.modalError = ''
    rerenderView()
    try {
      await api.json('/projects', { method: 'POST', json: { name: state.forms.pName.trim(), code: state.forms.pCode.trim(), description: state.forms.pDesc.trim() } })
      state.busy = ''
      state.modal = ''
      toast('项目已创建')
      await loadProjects()
    } catch (e) { state.busy = ''; state.modalError = e.message; rerenderView() }
  }

  async function submitLot() {
    if (!state.forms.lName.trim()) { state.modalError = '请输入标段名称'; rerenderView(); return }
    state.busy = 'lot'
    state.modalError = ''
    rerenderView()
    try {
      await api.json('/projects/' + state.project.id + '/lots', { method: 'POST', json: { name: state.forms.lName.trim(), code: state.forms.lCode.trim(), max_price: Number(state.forms.lMax) || 0 } })
      state.busy = ''
      state.modal = ''
      toast('标段已创建')
      await openProject(state.project.id)
    } catch (e) { state.busy = ''; state.modalError = e.message; rerenderView() }
  }

  function renderProjects() {
    app.innerHTML = '<div class="pl-page">' +
      '<div class="pl-head"><div><h1>招投标审核</h1><p>按项目 / 标段管理招标与投标文件，逐项审查合规性与响应性，清标评分由代码确定性复算。</p></div>' +
        '<button type="button" class="btn btn-primary" id="newProjectBtn">+ 新建项目</button></div>' +
      '<div class="card" style="padding:6px 10px">' +
        '<div class="row-between" style="padding:10px 8px 8px"><div class="fw600">项目列表 <span class="count small muted">' + state.projects.length + '</span></div>' +
          '<button type="button" class="btn btn-sm" id="refreshProjects">刷新</button></div>' +
        (state.projects.length ? state.projects.map((p) =>
          '<div class="pl-list-item" data-open-project="' + esc(p.id) + '">' +
            '<span class="pl-avatar">' + esc((p.name || '项').slice(0, 1)) + '</span>' +
            '<span style="min-width:0;flex:1"><span class="fw600 ellipsis" style="display:block">' + esc(p.name) + '</span>' +
            '<span class="small muted ellipsis" style="display:block">' + (p.code ? esc(p.code) + ' · ' : '') + (p.description || '暂无说明') + '</span></span>' +
            '<span class="badge">' + (p.lot_count || 0) + ' 个标段</span><span class="small muted">' + fmtTime(p.created_at) + '</span>' +
          '</div>').join('') : '<div class="empty">还没有项目，点击右上角「新建项目」创建第一个项目。</div>') +
      '</div></div>' + modalHTML()
    bindProjects()
    bindModal(submitProject)
    if (window.SW.refreshSelects) window.SW.refreshSelects()
  }

  function bindProjects() {
    bindNav()
    const newBtn = document.getElementById('newProjectBtn')
    if (newBtn) newBtn.onclick = () => openModal('project')
    const rf = document.getElementById('refreshProjects')
    if (rf) rf.onclick = loadProjects
    app.querySelectorAll('[data-open-project]').forEach((el) => { el.onclick = () => openProject(el.getAttribute('data-open-project')) })
  }

  // ---------- project detail ----------
  async function openProject(id) {
    destroyViewer()
    state.view = 'project'
    state.error = ''
    state.modal = ''
    state.modalError = ''
    try {
      const r = await api.json('/projects/' + id)
      state.project = r.project
      state.lots = r.lots || []
    } catch (e) { toast(e.message, 'error'); return loadProjects() }
    renderProject()
  }

  function renderProject() {
    const p = state.project
    const lots = state.lots
    app.innerHTML = '<div class="pl-page">' +
      '<div class="pl-head"><div>' + crumbs([{ label: '项目列表', id: 'projects', kind: 'projects' }, { label: p.name }]) +
        '<h1 style="margin-top:6px">' + esc(p.name) + '</h1><p>' + esc(p.code || '') + (p.description ? ' · ' + esc(p.description) : '') + '</p></div>' +
        '<button type="button" class="btn btn-primary" id="newLotBtn">+ 新建标段</button></div>' +
      '<div class="card" style="padding:6px 10px">' +
        '<div class="row-between" style="padding:10px 8px 8px"><div class="fw600">标段列表 <span class="count small muted">' + lots.length + '</span></div>' +
          '<button type="button" class="btn btn-sm" id="refreshProjectBtn">刷新</button></div>' +
        (lots.length ? lots.map((l) =>
          '<div class="pl-list-item" data-open-lot="' + esc(l.id) + '">' +
            '<span class="pl-avatar">' + esc((l.name || '标').slice(0, 1)) + '</span>' +
            '<span style="min-width:0;flex:1"><span class="fw600 ellipsis" style="display:block">' + esc(l.name) + '</span>' +
            '<span class="small muted">' + (l.code ? esc(l.code) + ' · ' : '') + (Number(l.max_price) > 0 ? '最高限价 ' + Number(l.max_price).toLocaleString('zh-CN') + ' 元 · ' : '') + '文件 ' + (l.doc_count || 0) + ' · 审查 ' + (l.review_count || 0) + ' · 报价 ' + (l.quote_count || 0) + '</span></span>' +
            '<span class="btn btn-sm btn-primary">进入标段</span>' +
          '</div>').join('') : '<div class="empty">还没有标段，点击右上角「新建标段」创建第一个标段。</div>') +
      '</div></div>' + modalHTML()
    bindNav()
    const newBtn = document.getElementById('newLotBtn')
    if (newBtn) newBtn.onclick = () => openModal('lot')
    const rf = document.getElementById('refreshProjectBtn')
    if (rf) rf.onclick = () => openProject(p.id)
    app.querySelectorAll('[data-open-lot]').forEach((el) => { el.onclick = () => openLot(el.getAttribute('data-open-lot')) })
    bindModal(submitLot)
    if (window.SW.refreshSelects) window.SW.refreshSelects()
  }

  // ---------- lot workspace ----------
  async function openLot(id) {
    destroyViewer()
    state.view = 'lot'
    state.error = ''
    state.modal = ''
    state.modalError = ''
    state.selectedFile = null
    state.pricingResult = null
    try {
      const d = await api.json('/lots/' + id)
      state.lot = d.lot
      state.docs = d.documents || []
      state.reviews = d.reviews || []
      const [q, pr] = await Promise.all([api.json('/lots/' + id + '/quotes'), api.json('/lots/' + id + '/pricing')])
      state.quotes = (q && q.items) || []
      state.pricingRuns = (pr && pr.items) || []
      state.pricingLatest = state.pricingRuns[0] || null
    } catch (e) { toast(e.message, 'error'); return loadProjects() }
    renderLot()
  }

  function docTypeLabel(t) { return t === 'bid' ? '投标文件' : '招标文件' }

  function renderDocsTab() {
    const l = state.lot
    const bidderField = state.forms.docType === 'bid'
      ? '<div class="field"><label>投标人名称</label><input class="input" id="bidderName" placeholder="如：XX 建设有限公司" value="' + esc(state.forms.bidder) + '"></div>'
      : ''
    const docs = state.docs.length ? state.docs.map((d) =>
      '<tr><td><span class="badge ' + (d.doc_type === 'bid' ? 'warn' : 'info') + '">' + docTypeLabel(d.doc_type) + '</span></td>' +
      '<td>' + esc(d.bidder_name || '—') + '</td><td>' + esc(d.filename) + '</td><td class="small muted">' + (d.page_count || 0) + ' 页 · ' + Math.max(1, Math.round((d.size || 0) / 1024)) + ' KB</td>' +
      '<td><button type="button" class="btn btn-sm btn-primary" data-review-doc="' + esc(d.id) + '"' + (state.busy === 'review-' + d.id ? ' disabled' : '') + '>' + (state.busy === 'review-' + d.id ? '<span class="btn-spin"></span>提交中…' : '发起审查') + '</button></td></tr>').join('')
      : '<tr><td colspan="5"><div class="empty">还没有上传文件。先上传招标文件或投标文件，再发起审查。</div></td></tr>'
    const reviews = state.reviews.length ? state.reviews.map((r) =>
      '<div class="sc-history-row" data-open-review="' + esc(r.id) + '" role="button" tabindex="0">' +
        '<span class="sc-history-ico">' + (r.doc_type === 'bid' ? '📑' : '📘') + '</span>' +
        '<span class="sc-history-main"><span class="sc-history-name ellipsis">' + (r.bidder_name ? esc(r.bidder_name) + ' · ' : '') + esc(r.filename || '未命名文件') + '</span>' +
        '<span class="sc-history-meta">' + docTypeLabel(r.doc_type) + ' · ' + fmtTime(r.created_at) + (r.error ? ' · ' + esc(r.error) : '') + '</span></span>' +
        '<span class="sc-history-right">' + riskChips(r.stats) + statusBadge(r.status) + '</span>' +
      '</div>').join('') : '<div class="empty">还没有审查记录。上传文件后点击「发起审查」。</div>'
    return '<div class="card" style="margin-bottom:14px">' +
        '<div class="fw600" style="font-size:14.5px;margin-bottom:10px">上传文件</div>' +
        '<div class="bd-upload-row">' +
          '<div class="field"><label>文件类型</label><select class="input" id="docTypeSel"><option value="tender"' + (state.forms.docType === 'tender' ? ' selected' : '') + '>招标文件</option><option value="bid"' + (state.forms.docType === 'bid' ? ' selected' : '') + '>投标文件</option></select></div>' +
          bidderField +
          '<div style="min-width:200px;flex:1"><label class="small muted" style="display:block;margin-bottom:5px">文件（PDF / DOCX / TXT / MD，≤30MB）</label>' +
            '<label class="bd-upload-file" id="filePickLabel"><input type="file" id="lotFileInput" accept=".pdf,.docx,.txt,.md">' + (state.selectedFile ? '📄 ' + esc(state.selectedFile.name) : '点击选择文件…') + '</label></div>' +
          '<button type="button" class="btn btn-primary" id="uploadDocBtn"' + (!state.selectedFile || state.uploading ? ' disabled' : '') + '>' + (state.uploading ? '<span class="btn-spin"></span>上传解析中…' : '上传并解析') + '</button>' +
        '</div>' +
        msg(state.error) +
        '<div class="small muted" style="margin-top:8px">解析由内核 docengine 完成，保留页码与坐标用于原文定位；PDF 支持坐标高亮。</div>' +
      '</div>' +
      '<div class="card" style="padding:0;overflow:hidden;margin-bottom:14px">' +
        '<div class="row-between" style="padding:12px 16px;border-bottom:1px solid var(--border-light)"><div class="fw600">标段文件 <span class="count small muted">' + state.docs.length + '</span></div></div>' +
        '<div style="overflow-x:auto"><table class="pl-table"><thead><tr><th>类型</th><th>投标人</th><th>文件名</th><th>大小 / 页数</th><th style="width:110px">操作</th></tr></thead><tbody>' + docs + '</tbody></table></div>' +
      '</div>' +
      '<div class="card">' +
        '<div class="row-between" style="margin-bottom:6px"><div class="fw600" style="font-size:14.5px">审查记录 <span class="count small muted">' + state.reviews.length + '</span></div><button type="button" class="btn btn-sm" id="refreshLotBtn">刷新</button></div>' +
        '<div class="sc-history-list" style="margin-top:4px">' + reviews + '</div>' +
      '</div>'
  }

  function renderPricingResult(run) {
    if (!run) return ''
    const results = Array.isArray(run.results) ? run.results : []
    const rows = results.map((r) =>
      '<tr class="' + (r.valid ? '' : 'bd-invalid') + '"><td>' + (r.rank > 0 ? '<span class="bd-rank ' + (r.rank === 1 ? 'top' : '') + '">' + r.rank + '</span>' : '—') + '</td>' +
      '<td class="fw600">' + esc(r.bidder_name) + '</td><td>' + Number(r.total_price).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 }) + '</td>' +
      '<td>' + (r.valid ? '<span class="badge ok">有效</span>' : '<span class="badge danger">无效</span> ' + esc(r.excluded_reason || '')) + '</td>' +
      '<td>' + (r.valid ? Number(r.price_score).toFixed(2) : '-') + '</td>' +
      '<td>' + (r.valid ? (r.deviation_pct > 0 ? '+' : '') + Number(r.deviation_pct).toFixed(2) + '%' : '-') + '</td>' +
      '<td class="small muted">' + esc(r.excluded_reason || '') + '</td></tr>').join('')
    const rule = run.rule || {}
    return '<div class="card" style="margin-top:14px">' +
      '<div class="row-between"><div class="fw600" style="font-size:14.5px">清标评分复算结果</div>' +
        '<button type="button" class="btn btn-sm btn-primary" data-export-pricing="' + esc(run.id) + '">导出 Excel</button></div>' +
      '<div class="bd-stat-row">' +
        '<div class="bd-kpi"><div class="v brand">' + Number(run.benchmark).toFixed(2) + '</div><div class="l">基准价（元）</div></div>' +
        '<div class="bd-kpi"><div class="v">' + (results.filter((r) => r.valid).length) + ' / ' + results.length + '</div><div class="l">有效报价 / 全部报价</div></div>' +
        '<div class="bd-kpi"><div class="v">' + (rule.full_score || 100) + '</div><div class="l">价格满分</div></div>' +
        '<div class="bd-kpi"><div class="v">' + (Number(rule.max_price) > 0 ? Number(rule.max_price).toLocaleString('zh-CN') : '未设') + '</div><div class="l">最高限价（元）</div></div>' +
      '</div>' +
      '<div class="bd-formula">' + esc(run.formula || '') + '</div>' +
      '<div style="overflow-x:auto;margin-top:10px"><table class="pl-table"><thead><tr><th>排名</th><th>投标人</th><th>投标报价（元）</th><th>有效性</th><th>价格分</th><th>偏差</th><th>说明</th></tr></thead><tbody>' +
        (rows || '<tr><td colspan="7"><div class="empty">暂无结果</div></td></tr>') + '</tbody></table></div>' +
      '<div class="small muted" style="margin-top:8px">计算时间：' + fmtTime(run.created_at) + ' · 结果由插件代码确定性复算，不经过大模型。</div>' +
    '</div>'
  }

  function renderPricingTab() {
    const l = state.lot
    const quotes = state.quotes.length ? state.quotes.map((q) =>
      '<tr><td class="fw600">' + esc(q.bidder_name) + '</td><td>' + Number(q.total_price).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 }) + '</td><td class="small muted">' + esc(q.notes || '—') + '</td>' +
      '<td><button type="button" class="btn btn-sm" data-del-quote="' + esc(q.id) + '">删除</button></td></tr>').join('')
      : '<tr><td colspan="4"><div class="empty">还没有录入报价。按投标人录入开标报价后可计算清标结果。</div></td></tr>'
    const latest = state.pricingResult || state.pricingLatest
    return '<div class="pl-grid2">' +
      '<div class="card"><div class="fw600" style="font-size:15px;margin-bottom:10px">录入投标报价</div>' +
        '<div class="field"><label>投标人名称</label><input class="input" id="quoteName" placeholder="与投标文件一致" value="' + esc(state.forms.quoteName) + '"></div>' +
        '<div class="field"><label>投标报价（元，含税总价）</label><input class="input" id="quotePrice" type="number" min="0" step="0.01" placeholder="0.00" value="' + esc(state.forms.quotePrice) + '"></div>' +
        '<div class="field"><label>备注（可选）</label><input class="input" id="quoteNotes" value="' + esc(state.forms.quoteNotes) + '"></div>' +
        msg(state.error) +
        '<button type="button" class="btn btn-primary" id="saveQuoteBtn">保存报价</button>' +
        '<div style="border-top:1px solid var(--border-light);margin:16px 0 12px"></div>' +
        '<div class="fw600" style="margin-bottom:8px">清标复算（代码规则）</div>' +
        '<div class="field"><label>价格满分</label><input class="input" id="fullScore" type="number" min="1" value="' + esc(state.forms.fullScore) + '"></div>' +
        '<div class="small muted" style="margin-bottom:10px">规则：' + (Number(l.max_price) > 0 ? '报价需 ≤ 最高限价 ' + Number(l.max_price).toLocaleString('zh-CN') + ' 元；' : '') + '基准价 = 有效报价算术平均；价格分 = 满分 × 基准价 ÷ 报价。</div>' +
        '<button type="button" class="btn btn-primary" id="runPricingBtn"' + (state.busy === 'pricing' ? ' disabled' : '') + '>' + (state.busy === 'pricing' ? '<span class="btn-spin"></span>复算中…' : '计算清标评分') + '</button>' +
      '</div>' +
      '<div>' +
        '<div class="card" style="padding:0;overflow:hidden"><div class="row-between" style="padding:12px 16px;border-bottom:1px solid var(--border-light)"><div class="fw600">报价清单 <span class="count small muted">' + state.quotes.length + '</span></div></div>' +
          '<div style="overflow-x:auto"><table class="pl-table"><thead><tr><th>投标人</th><th>投标报价（元）</th><th>备注</th><th style="width:80px">操作</th></tr></thead><tbody>' + quotes + '</tbody></table></div></div>' +
        renderPricingResult(latest) +
      '</div>' +
    '</div>'
  }

  function renderLot() {
    const l = state.lot
    const tabs = '<div class="pl-tabs"><button type="button" class="pl-tab ' + (state.lotTab === 'docs' ? 'active' : '') + '" data-lot-tab="docs">文件与审查</button>' +
      '<button type="button" class="pl-tab ' + (state.lotTab === 'pricing' ? 'active' : '') + '" data-lot-tab="pricing">清标评分</button></div>'
    app.innerHTML = '<div class="pl-page">' +
      '<div class="pl-head"><div>' + crumbs([{ label: '项目列表', id: 'projects', kind: 'projects' }, { label: l.project_name || '项目', id: l.project_id, kind: 'project' }, { label: l.name }]) +
        '<div class="bd-lot-head" style="margin-top:6px"><h1>' + esc(l.name) + '</h1>' +
        (Number(l.max_price) > 0 ? '<span class="badge info">最高限价 ' + Number(l.max_price).toLocaleString('zh-CN') + ' 元</span>' : '<span class="badge">未设最高限价</span>') + '</div>' +
        '<p>' + (l.code ? esc(l.code) + ' · ' : '') + esc(l.project_name || '') + '</p></div></div>' +
      tabs + (state.lotTab === 'docs' ? renderDocsTab() : renderPricingTab()) +
    '</div>'
    bindLot()
    if (window.SW.refreshSelects) window.SW.refreshSelects()
  }

  function bindLot() {
    bindNav()
    app.querySelectorAll('[data-lot-tab]').forEach((b) => { b.onclick = () => { state.lotTab = b.getAttribute('data-lot-tab'); renderLot() } })
    if (state.lotTab === 'docs') {
      const sel = document.getElementById('docTypeSel')
      if (sel) sel.onchange = () => { state.forms.docType = sel.value; state.error = ''; renderLot() }
      const bidder = document.getElementById('bidderName')
      if (bidder) bidder.oninput = () => { state.forms.bidder = bidder.value }
      const fi = document.getElementById('lotFileInput')
      if (fi) fi.onchange = () => { state.selectedFile = (fi.files && fi.files[0]) || null; state.error = ''; renderLot() }
      const up = document.getElementById('uploadDocBtn')
      if (up) up.onclick = uploadLotDoc
      const rf = document.getElementById('refreshLotBtn')
      if (rf) rf.onclick = () => openLot(state.lot.id)
      app.querySelectorAll('[data-review-doc]').forEach((b) => { b.onclick = () => createReview(b.getAttribute('data-review-doc')) })
      app.querySelectorAll('[data-open-review]').forEach((b) => {
        b.onclick = () => openReview(b.getAttribute('data-open-review'))
        b.style.cursor = 'pointer'
      })
    } else {
      const bindInput = (id, key) => { const el = document.getElementById(id); if (el) el.oninput = () => { state.forms[key] = el.value } }
      bindInput('quoteName', 'quoteName'); bindInput('quotePrice', 'quotePrice'); bindInput('quoteNotes', 'quoteNotes'); bindInput('fullScore', 'fullScore')
      const save = document.getElementById('saveQuoteBtn'); if (save) save.onclick = saveQuote
      const run = document.getElementById('runPricingBtn'); if (run) run.onclick = runPricing
      app.querySelectorAll('[data-del-quote]').forEach((b) => { b.onclick = () => deleteQuote(b.getAttribute('data-del-quote')) })
      app.querySelectorAll('[data-export-pricing]').forEach((b) => { b.onclick = () => exportPricing(b.getAttribute('data-export-pricing'), b) })
    }
  }

  async function uploadLotDoc() {
    if (!state.selectedFile || state.uploading) return
    if (state.forms.docType === 'bid' && !state.forms.bidder.trim()) { state.error = '投标文件需要填写投标人名称'; renderLot(); return }
    state.uploading = true; state.error = ''
    renderLot()
    const fd = new FormData()
    fd.append('file', state.selectedFile)
    fd.append('doc_type', state.forms.docType)
    if (state.forms.bidder.trim()) fd.append('bidder_name', state.forms.bidder.trim())
    try {
      const r = await api.json('/lots/' + state.lot.id + '/documents', { method: 'POST', form: true, body: fd })
      toast('已解析 ' + r.filename + '（' + r.page_count + ' 页 / ' + r.chars + ' 字符）')
      state.selectedFile = null
      if (state.forms.docType === 'bid') state.forms.bidder = ''
      state.uploading = false
      await openLot(state.lot.id)
    } catch (e) { state.uploading = false; state.error = '上传解析失败：' + e.message; renderLot() }
  }

  async function createReview(docId) {
    state.busy = 'review-' + docId; state.error = ''
    renderLot()
    try {
      const r = await api.json('/lots/' + state.lot.id + '/reviews', { method: 'POST', json: { document_id: docId } })
      state.busy = ''
      openReview(r.id)
    } catch (e) { state.busy = ''; state.error = '发起审查失败：' + e.message; renderLot() }
  }

  async function saveQuote() {
    if (!state.forms.quoteName.trim()) { toast('请填写投标人名称', 'error'); return }
    state.busy = 'quote'; state.error = ''
    try {
      await api.json('/lots/' + state.lot.id + '/quotes', { method: 'POST', json: { bidder_name: state.forms.quoteName.trim(), total_price: Number(state.forms.quotePrice) || 0, notes: state.forms.quoteNotes.trim() } })
      state.forms.quoteName = ''; state.forms.quotePrice = ''; state.forms.quoteNotes = ''
      state.busy = ''
      toast('报价已保存')
      await openLot(state.lot.id)
      state.lotTab = 'pricing'; renderLot()
    } catch (e) { state.busy = ''; state.error = e.message; renderLot() }
  }

  async function deleteQuote(id) {
    try { await api.json('/quotes/' + id, { method: 'DELETE' }); await openLot(state.lot.id); state.lotTab = 'pricing'; renderLot() } catch (e) { toast(e.message, 'error') }
  }

  async function runPricing() {
    state.busy = 'pricing'; state.error = ''
    renderLot()
    try {
      const run = await api.json('/lots/' + state.lot.id + '/pricing', { method: 'POST', json: { full_score: Number(state.forms.fullScore) || 100 } })
      state.pricingResult = run
      state.busy = ''
      toast('清标评分已复算')
      renderLot()
    } catch (e) { state.busy = ''; state.error = e.message; renderLot() }
  }

  async function exportPricing(id, btn) {
    if (btn) btn.disabled = true
    try { await window.SW.downloadFrom('/pricing/' + id + '/export', '清标评分.xlsx'); toast('已导出 Excel') } catch (e) { toast(e.message, 'error') } finally { if (btn) btn.disabled = false }
  }

  // ---------- shared review view ----------
  function destroyViewer() { if (viewer) { try { viewer.destroy() } catch (e) { /* ignore */ } viewer = null } }

  function openReview(reviewId) {
    destroyViewer()
    state.view = 'review'
    app.innerHTML = '<div class="pl-page"><div id="rv-root"></div></div>'
    const root = document.getElementById('rv-root')
    viewer = window.SW.openReviewView(root, {
      reviewId: reviewId,
      titlePrefix: '招投标审核报告',
      backLabel: '返回标段',
      onBack: () => { const lotId = state.lot && state.lot.id; destroyViewer(); if (lotId) openLot(lotId); else loadProjects() },
    })
  }

  document.addEventListener('keydown', (e) => { if (e.key === 'Escape' && state.modal) { e.preventDefault(); closeModal() } })
  window.SW.onToken(() => { if (state.view === 'review' && viewer) viewer.refresh() })
  loadProjects()
})()
