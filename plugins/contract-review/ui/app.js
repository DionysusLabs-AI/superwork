(function () {
  const { api, esc, fmtTime, toast } = window.SW
  const app = document.getElementById('app')

  const CONTRACT_TYPES = [
    ['purchase', '采购合同'], ['service', '服务合同'], ['construction', '建设工程合同'],
    ['lease', '租赁合同'], ['cooperation', '合作合同'], ['other', '其他'],
  ]
  const STANCES = [['party_a', '甲方（采购方 / 委托方）'], ['party_b', '乙方（供应方 / 受托方）'], ['neutral', '中立审查']]
  const TYPE_LABEL = Object.fromEntries(CONTRACT_TYPES)
  const STANCE_LABEL = Object.fromEntries(STANCES)
  const STATUS_LABEL = { running: '审查中', succeeded: '已完成', failed: '失败', queued: '排队中' }

  const state = {
    view: 'home', // home | review
    reviewId: '',
    contractType: 'purchase',
    stance: 'party_a',
    doc: null,
    uploading: false,
    creating: false,
    dragOver: false,
    error: '',
    reviews: [],
    reviewsLoading: false,
  }
  let viewer = null
  let fileInput = null

  function header() {
    return '<div class="pl-head"><div><h1>合同审查</h1><p>上传合同，依据法律法规、公司制度与标准范本逐项审查并定位原文；支持逐项处置与 Word 报告导出。</p></div></div>'
  }

  function renderHome() {
    const doc = state.doc
    const dropClass = 'sc-drop' + (state.dragOver ? ' over' : '') + (doc ? ' has-file' : '')
    let dropInner
    if (doc) {
      dropInner = '<div class="sc-file-card">' +
        '<span class="sc-file-ico">📄</span>' +
        '<div style="min-width:0;flex:1"><div class="fw600 ellipsis" title="' + esc(doc.filename) + '">' + esc(doc.filename) + '</div>' +
        '<div class="small muted">' + doc.page_count + ' 页 · ' + doc.chars + ' 字符 · ' + Math.max(1, Math.round((doc.size || 0) / 1024)) + ' KB</div></div>' +
        '<button type="button" class="btn btn-sm" id="reuploadBtn">重新上传</button>' +
        '<button type="button" class="btn btn-sm btn-ghost" id="removeBtn" title="移除文件">✕</button>' +
        '</div>'
    } else if (state.uploading) {
      dropInner = '<div class="sc-drop-inner"><span class="sc-drop-ico spinning"><svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M20 11a8 8 0 1 0-2.3 5.7"/><path d="M20 4v7h-7"/></svg></span><div class="fw600">正在上传并解析文档（含 OCR）…</div><div class="small muted">解析完成后即可开始审查</div></div>'
    } else {
      dropInner = '<div class="sc-drop-inner"><span class="sc-drop-ico" style="font-size:22px">⇪</span><div class="fw600">点击或拖拽上传合同文件到此处</div>' +
        '<div class="small muted">支持 PDF / DOCX / TXT / MD；PDF 可定位原文并高亮坐标</div></div>'
    }
    const options = (list, cur) => list.map(([v, l]) => '<option value="' + v + '"' + (v === cur ? ' selected' : '') + '>' + esc(l) + '</option>').join('')
    const history = state.reviews.length ? state.reviews.map((r) => {
      const st = r.stats || {}
      const risks = r.status === 'succeeded'
        ? '<span class="sc-history-risks"><i class="high">高 ' + (st.high || 0) + '</i><i class="medium">中 ' + (st.medium || 0) + '</i><i class="low">低 ' + (st.low || 0) + '</i></span>'
        : ''
      return '<button type="button" class="sc-history-row" data-review="' + esc(r.id) + '">' +
        '<span class="sc-history-ico">📄</span>' +
        '<span class="sc-history-main"><span class="sc-history-name ellipsis">' + esc(r.filename || '未命名合同') + '</span>' +
        '<span class="sc-history-meta">' + fmtTime(r.created_at) + ' · ' + esc(TYPE_LABEL[r.contract_type] || r.contract_type || '') + ' · ' + esc(STANCE_LABEL[r.stance] || '') + (r.error ? ' · ' + esc(r.error) : '') + '</span></span>' +
        '<span class="sc-history-right">' + risks + '<span class="badge ' + (r.status === 'succeeded' ? 'ok' : r.status === 'failed' ? 'danger' : 'warn') + '">' + esc(STATUS_LABEL[r.status] || r.status) + '</span></span>' +
        '</button>'
    }).join('') : '<div class="empty">还没有审查记录。上传合同并开始审查后，记录会保存在这里。</div>'

    app.innerHTML = '<div class="pl-page">' + header() +
      '<div class="sc-start" style="margin-bottom:14px"><div class="card sc-form-card">' +
        '<div class="sc-form-title"><span class="sc-step">1</span>送审合同</div>' +
        '<div class="' + dropClass + '" id="drop">' +
          '<input type="file" id="fileInput" accept=".pdf,.docx,.txt,.md" style="display:none">' + dropInner +
        '</div>' +
        '<div class="sc-form-title" style="margin-top:18px"><span class="sc-step">2</span>审查设置</div>' +
        '<div class="sc-fields">' +
          '<div class="field"><label>合同类型</label><select class="input" id="ctype">' + options(CONTRACT_TYPES, state.contractType) + '</select></div>' +
          '<div class="field"><label>我方立场</label><select class="input" id="stance">' + options(STANCES, state.stance) + '</select></div>' +
        '</div>' +
        (state.error ? '<div class="small" style="color:#b42318;margin-top:10px">' + esc(state.error) + '</div>' : '') +
        '<div class="sc-submit-row">' +
          '<button type="button" class="btn btn-primary btn-lg" id="startBtn"' + (!doc || state.uploading || state.creating ? ' disabled' : '') + '>' + (state.creating ? '<span class="btn-spin"></span>正在创建审查任务…' : '开始审查') + '</button>' +
          '<span class="small muted">审查在后台执行，可离开页面稍后在历史记录查看结果；PDF 支持原文定位高亮</span>' +
        '</div>' +
      '</div></div>' +
      '<div class="sc-start"><div class="card sc-history-card">' +
        '<div class="sc-history-head"><div class="sc-panel-title" style="margin:0">历史审查记录 <span class="count">' + state.reviews.length + '</span></div>' +
        '<button type="button" class="btn btn-sm" id="refreshBtn">刷新</button></div>' +
        '<div class="sc-history-list">' + history + '</div>' +
      '</div></div>' +
    '</div>'
    bindHome()
  }

  function bindHome() {
    fileInput = document.getElementById('fileInput')
    const drop = document.getElementById('drop')
    const openPicker = () => { if (!state.uploading && fileInput) fileInput.click() }
    if (drop) {
      drop.onclick = (ev) => { if (ev.target && ev.target.closest('.sc-file-card')) return; openPicker() }
      drop.ondragover = (ev) => { ev.preventDefault(); if (!state.dragOver) { state.dragOver = true; drop.classList.add('over') } }
      drop.ondragleave = () => { state.dragOver = false; drop.classList.remove('over') }
      drop.ondrop = (ev) => { ev.preventDefault(); state.dragOver = false; const f = ev.dataTransfer && ev.dataTransfer.files && ev.dataTransfer.files[0]; if (f) uploadFile(f) }
    }
    if (fileInput) fileInput.onchange = () => { const f = fileInput.files && fileInput.files[0]; fileInput.value = ''; if (f) uploadFile(f) }
    const re = document.getElementById('reuploadBtn'); if (re) re.onclick = (ev) => { ev.stopPropagation(); openPicker() }
    const rm = document.getElementById('removeBtn'); if (rm) rm.onclick = (ev) => { ev.stopPropagation(); state.doc = null; state.error = ''; renderHome() }
    const ct = document.getElementById('ctype'); if (ct) ct.onchange = () => { state.contractType = ct.value }
    const st = document.getElementById('stance'); if (st) st.onchange = () => { state.stance = st.value }
    const start = document.getElementById('startBtn'); if (start) start.onclick = startReview
    const rf = document.getElementById('refreshBtn'); if (rf) rf.onclick = () => loadReviews(true)
    app.querySelectorAll('[data-review]').forEach((el) => { el.onclick = () => openReview(el.getAttribute('data-review')) })
    if (window.SW.refreshSelects) window.SW.refreshSelects()
  }

  async function loadReviews(notify) {
    try {
      const r = await api.json('/reviews')
      state.reviews = (r && r.items) || []
    } catch (e) {
      state.reviews = []
      if (notify) toast(e.message, 'error')
    }
    if (state.view === 'home') renderHome()
  }

  async function uploadFile(file) {
    state.error = ''
    state.uploading = true
    renderHome()
    const fd = new FormData()
    fd.append('file', file)
    try {
      const r = await api.json('/documents', { method: 'POST', form: true, body: fd })
      state.doc = r
      toast('已解析 ' + r.filename + '（' + r.page_count + ' 页 / ' + r.chars + ' 字符）')
    } catch (e) {
      state.error = '文档上传失败：' + e.message
    } finally {
      state.uploading = false
      renderHome()
    }
  }

  async function startReview() {
    if (!state.doc || state.creating) return
    state.creating = true
    state.error = ''
    renderHome()
    try {
      const r = await api.json('/reviews', { method: 'POST', json: { document_id: state.doc.id, contract_type: state.contractType, stance: state.stance } })
      state.creating = false
      openReview(r.id)
    } catch (e) {
      state.creating = false
      state.error = '创建审查失败：' + e.message
      renderHome()
    }
  }

  function destroyViewer() {
    if (viewer) { try { viewer.destroy() } catch (e) { /* ignore */ } viewer = null }
  }

  function openReview(reviewId) {
    destroyViewer()
    state.view = 'review'
    state.reviewId = reviewId
    app.innerHTML = '<div class="pl-page"><div id="rv-root"></div></div>'
    const root = document.getElementById('rv-root')
    viewer = window.SW.openReviewView(root, {
      reviewId: reviewId,
      titlePrefix: '合同审查报告',
      contractTypeLabel: (k) => TYPE_LABEL[k] || k,
      stanceLabel: (k) => STANCE_LABEL[k] || k,
      onBack: goHome,
    })
  }

  function goHome() {
    destroyViewer()
    state.view = 'home'
    state.error = ''
    renderHome()
    loadReviews(false)
  }

  ;(function boot() {
    window.SW.onToken(() => { if (state.view === 'review' && viewer) viewer.refresh() })
    renderHome()
    loadReviews(false)
  })()
})()
