import { useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api, fmtTime, listOf } from '../api'
import { Alert, Badge, Field, Modal, MoreMenu, StatusBadge, toast, Select } from '../ui'
import Icon from '../icons'

const STRATEGY_LABEL = { general: '通用分块', parent_child: '父子分块', table: '表格分块', qa: 'Q&A 分块' }

function fileExt(name = '') {
  const i = name.lastIndexOf('.')
  return i > 0 ? name.slice(i + 1).toUpperCase().slice(0, 4) : 'FILE'
}
function fmtSize(n) {
  const v = Number(n) || 0
  if (v < 1024) return `${v} B`
  if (v < 1024 * 1024) return `${(v / 1024).toFixed(1)} KB`
  return `${(v / 1024 / 1024).toFixed(1)} MB`
}

export default function Knowledge() {
  const qc = useQueryClient()
  const datasetsQ = useQuery({ queryKey: ['datasets'], queryFn: () => api('/datasets'), refetchInterval: 4000 })
  const datasets = listOf(datasetsQ.data)
  const [sel, setSel] = useState(null)
  const [tab, setTab] = useState('docs')
  const [open, setOpen] = useState(false)
  const [err, setErr] = useState('')
  const [kw, setKw] = useState('')
  const [docQ, setDocQ] = useState('')
  const [previewDoc, setPreviewDoc] = useState(null)
  const [form, setForm] = useState({ name: '', description: '', classification: 1, embedding_model: '', strategy: 'general', max_chars: 800, shared: false, visibility: 'space' })
  const [editChunk, setEditChunk] = useState(null) // { id, text }
  const [chunkBusy, setChunkBusy] = useState('')
  const [addOpen, setAddOpen] = useState(false)
  const [addText, setAddText] = useState('')
  const [addPage, setAddPage] = useState(1)
  const [policyOpen, setPolicyOpen] = useState(false)
  const [policyForm, setPolicyForm] = useState({ strategy: 'general', max_chars: 800, overlap: 80 })
  const [docBusy, setDocBusy] = useState('')
  const [pickOpen, setPickOpen] = useState(false)
  const [pickQ, setPickQ] = useState('')
  const [pickBusy, setPickBusy] = useState('')
  const fileRef = useRef(null)

  const drivePickQ = useQuery({ queryKey: ['drive-files-pick'], queryFn: () => api('/drive/files'), enabled: pickOpen })

  const docsQ = useQuery({
    queryKey: ['docs', sel], queryFn: () => api(`/datasets/${sel}/documents`), enabled: !!sel,
    refetchInterval: (q) => (listOf(q.state.data).some((d) => ['pending', 'parsing', 'parsed', 'indexing'].includes(d.status) || ['pending', 'syncing'].includes(d.sync_status)) ? 1200 : false),
  })
  const chunksQ = useQuery({
    queryKey: ['chunks', previewDoc?.id], queryFn: () => api(`/documents/${previewDoc.id}/chunks`),
    enabled: !!previewDoc,
  })

  const [searchQ, setSearchQ] = useState('')
  const [searchDs, setSearchDs] = useState('')
  const [searchMode, setSearchMode] = useState('hybrid')
  const [searchRes, setSearchRes] = useState(null)
  const [searching, setSearching] = useState(false)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [setForm2, setSetForm2] = useState(null)
  const [grants, setGrants] = useState([])
  const [depts, setDepts] = useState([])
  const [grantForm, setGrantForm] = useState({ subject_type: 'dept', subject_id: '', expires_at: '' })
  const VIS_LABEL = { space: '仅所属空间/共享', tenant: '全租户可见', dept: '本部门可见', private: '仅创建者' }

  const openSettings = async () => {
    if (!curDs) return
    let cp = {}, rp = {}
    try { cp = JSON.parse(curDs.chunk_policy || '{}') } catch { /* ignore */ }
    try { rp = JSON.parse(curDs.retrieval_policy || '{}') } catch { /* ignore */ }
    setSetForm2({
      strategy: cp.strategy || 'general', max_chars: cp.max_chars || 800, overlap: cp.overlap ?? 80,
      mode: rp.mode || '', top_k: rp.top_k || 0, vector_weight: rp.vector_weight ?? 0.5, keyword_weight: rp.keyword_weight ?? 0.5,
      score_threshold: rp.score_threshold ?? 0, rerank: !!rp.rerank,
      visibility: curDs.visibility || 'space',
    })
    setGrantForm({ subject_type: 'dept', subject_id: '', expires_at: '' })
    setSettingsOpen(true)
    try { setDepts(listOf(await api('/departments'))) } catch { setDepts([]) }
    try { setGrants(listOf(await api(`/grants?resource_type=dataset&resource_id=${curDs.id}`))) } catch { setGrants([]) }
  }
  const saveSettings = async (rebuild) => {
    if (!curDs || !setForm2) return
    setChunkBusy('settings')
    try {
      const body = {
        chunk_policy: { strategy: setForm2.strategy, max_chars: Number(setForm2.max_chars) || 800, overlap: Number(setForm2.overlap) || 0 },
        retrieval_policy: {
          mode: setForm2.mode || '', top_k: Number(setForm2.top_k) || 0,
          vector_weight: Number(setForm2.vector_weight), keyword_weight: Number(setForm2.keyword_weight),
          score_threshold: Number(setForm2.score_threshold) || 0, rerank: !!setForm2.rerank,
        },
        visibility: setForm2.visibility,
      }
      await api(`/datasets/${curDs.id}`, { method: 'PATCH', body })
      if (rebuild) await api(`/datasets/${curDs.id}/reindex`, { method: 'POST' })
      toast(rebuild ? '设置已保存并重建索引' : '知识库设置已保存')
      qc.invalidateQueries({ queryKey: ['datasets'] }); qc.invalidateQueries({ queryKey: ['dataset', sel] })
    } catch (e) { toast(e.message, 'error') } finally { setChunkBusy('') }
  }
  const addGrant = async () => {
    if (!curDs || !grantForm.subject_id.trim()) { toast('请填写授权主体（部门/角色/邮箱）', 'error'); return }
    try {
      await api('/grants', { method: 'POST', body: { resource_type: 'dataset', resource_id: curDs.id, subject_type: grantForm.subject_type, subject_id: grantForm.subject_id.trim(), expires_at: grantForm.expires_at || undefined } })
      toast('已授权'); setGrantForm({ ...grantForm, subject_id: '', expires_at: '' })
      setGrants(listOf(await api(`/grants?resource_type=dataset&resource_id=${curDs.id}`)))
    } catch (e) { toast(e.message, 'error') }
  }
  const delGrant = async (g) => {
    try { await api(`/grants/${g.id}`, { method: 'DELETE' }); setGrants(listOf(await api(`/grants?resource_type=dataset&resource_id=${curDs.id}`))) } catch (e) { toast(e.message, 'error') }
  }

  const toggleDsEnabled = async (d) => {
    const next = d.enabled === false
    try {
      await api(`/datasets/${d.id}`, { method: 'PATCH', body: { enabled: next } })
      toast(next ? `知识库「${d.name}」已上线` : `知识库「${d.name}」已下线，不再参与检索`)
      qc.invalidateQueries({ queryKey: ['datasets'] }); qc.invalidateQueries({ queryKey: ['dataset', d.id] })
    } catch (e) { toast(e.message, 'error') }
  }
  const delDs = async (d) => {
    if (!confirm(`确认删除知识库「${d.name}」？其中的文档与分块将一并删除，且不可恢复。`)) return
    try {
      await api(`/datasets/${d.id}`, { method: 'DELETE' })
      toast('知识库已删除')
      if (sel === d.id) backList()
      qc.invalidateQueries({ queryKey: ['datasets'] })
    } catch (e) { toast(e.message, 'error') }
  }
  const dsMenuItems = (d) => [
    { label: d.enabled === false ? '上线（恢复检索）' : '下线（停止检索）', onClick: () => toggleDsEnabled(d) },
    { label: '删除知识库', danger: true, onClick: () => delDs(d) },
  ]

  const curDs = datasets.find((d) => d.id === sel)
  const list = datasets.filter((d) => !kw.trim() || (d.name + (d.description || '')).toLowerCase().includes(kw.trim().toLowerCase()))
  const docs = listOf(docsQ.data)
  const docsFiltered = docs.filter((d) => !docQ.trim() || d.filename.toLowerCase().includes(docQ.trim().toLowerCase()))

  const openDs = (d) => {
    setSel(d.id); setTab('docs'); setDocQ(''); setPreviewDoc(null)
    setSearchDs(d.id); setSearchRes(null); setSearchQ('')
  }
  const backList = () => { setSel(null); setTab('docs'); setPreviewDoc(null); setDocQ(''); setSearchRes(null) }

  const createDs = async (e) => {
    e.preventDefault(); setErr('')
    if (!form.name.trim()) { setErr('请输入知识库名称'); return }
    try {
      const ds = await api('/datasets', { method: 'POST', body: {
        name: form.name.trim(), description: form.description, classification: Number(form.classification),
        embedding_model: form.embedding_model, shared: form.shared, visibility: form.visibility,
        chunk_policy: { strategy: form.strategy, max_chars: Number(form.max_chars), overlap: 80 },
      } })
      toast('知识库已创建'); setOpen(false)
      setForm({ name: '', description: '', classification: 1, embedding_model: '', strategy: 'general', max_chars: 800, shared: false, visibility: 'space' })
      qc.invalidateQueries({ queryKey: ['datasets'] })
      openDs(ds)
    } catch (e2) { setErr(e2.message) }
  }

  const upload = async (file) => {
    if (!file || !sel) return
    const fd = new FormData()
    fd.append('file', file)
    try {
      const r = await api(`/datasets/${sel}/documents`, { method: 'POST', form: true, body: fd })
      toast(r.deduplicated ? '文档已存在（按 sha256 去重）' : '已上传并归档到文档管理，开始解析入库')
      qc.invalidateQueries({ queryKey: ['docs', sel] })
      qc.invalidateQueries({ queryKey: ['datasets'] })
    } catch (e) { toast(e.message, 'error') }
  }

  const attachFromDrive = async (f) => {
    if (!sel) return
    setPickBusy(f.id)
    try {
      const r = await api(`/datasets/${sel}/documents/from-drive`, { method: 'POST', body: { drive_file_id: f.id } })
      toast(r.already_linked ? '该文档已关联到本知识库' : '已从文档管理关联，开始解析入库')
      setPickOpen(false)
      qc.invalidateQueries({ queryKey: ['docs', sel] }); qc.invalidateQueries({ queryKey: ['datasets'] })
    } catch (e) { toast(e.message, 'error') } finally { setPickBusy('') }
  }

  const delDoc = async (doc) => {
    const managed = !!doc.drive_file_id
    if (!confirm(managed ? `确认从本知识库移除 ${doc.filename}？不会删除文档管理中的文件。` : `确认删除文档 ${doc.filename}？`)) return
    try {
      await api(`/documents/${doc.id}`, { method: 'DELETE' })
      if (previewDoc?.id === doc.id) setPreviewDoc(null)
      qc.invalidateQueries({ queryKey: ['docs', sel] }); qc.invalidateQueries({ queryKey: ['datasets'] })
    } catch (e) { toast(e.message, 'error') }
  }

  const search = async () => {
    if (!searchQ.trim()) return
    setSearching(true); setSearchRes(null)
    try {
      const body = { query: searchQ, mode: searchMode, top_k: 8 }
      if (searchDs && searchDs !== 'all') body.dataset_ids = [searchDs]
      setSearchRes(await api('/knowledge/search', { method: 'POST', body }))
    } catch (e) { toast(e.message, 'error') } finally { setSearching(false) }
  }

  const reloadChunks = () => { if (previewDoc) qc.invalidateQueries({ queryKey: ['chunks', previewDoc.id] }) }
  const toggleChunk = async (c) => {
    setChunkBusy(c.id)
    try {
      await api(`/chunks/${c.id}`, { method: 'PATCH', body: { enabled: !c.enabled } })
      reloadChunks()
      toast(!c.enabled ? '已启用该分块' : '已停用该分块')
    } catch (e) { toast(e.message, 'error') } finally { setChunkBusy('') }
  }
  const saveChunk = async () => {
    if (!editChunk) return
    if (!editChunk.text.trim()) { toast('分块内容不能为空', 'error'); return }
    setChunkBusy(editChunk.id)
    try {
      await api(`/chunks/${editChunk.id}`, { method: 'PATCH', body: { text: editChunk.text } })
      setEditChunk(null); reloadChunks(); qc.invalidateQueries({ queryKey: ['datasets'] })
      toast('分块已更新并重新生成向量')
    } catch (e) { toast(e.message, 'error') } finally { setChunkBusy('') }
  }
  const deleteChunk = async (c) => {
    if (!confirm(`确认删除分块 #${c.seq}？`)) return
    setChunkBusy(c.id)
    try {
      await api(`/chunks/${c.id}`, { method: 'DELETE' })
      reloadChunks(); qc.invalidateQueries({ queryKey: ['datasets'] })
      toast('分块已删除')
    } catch (e) { toast(e.message, 'error') } finally { setChunkBusy('') }
  }
  const addChunk = async () => {
    if (!previewDoc || !addText.trim()) return
    setChunkBusy('add')
    try {
      await api(`/documents/${previewDoc.id}/chunks`, { method: 'POST', body: { text: addText.trim(), page_from: Number(addPage) || 1, page_to: Number(addPage) || 1 } })
      setAddText(''); setAddOpen(false); reloadChunks(); qc.invalidateQueries({ queryKey: ['datasets'] })
      toast('已新增分块并生成向量')
    } catch (e) { toast(e.message, 'error') } finally { setChunkBusy('') }
  }
  const reindexDoc = async (d) => {
    setDocBusy(d.id)
    try {
      await api(`/documents/${d.id}/reindex`, { method: 'POST' })
      qc.invalidateQueries({ queryKey: ['docs', sel] }); qc.invalidateQueries({ queryKey: ['datasets'] })
      if (previewDoc?.id === d.id) reloadChunks()
      toast('已重新解析并重建分块索引')
    } catch (e) { toast(e.message, 'error') } finally { setDocBusy('') }
  }
  const toggleDoc = async (d) => {
    setDocBusy(d.id)
    try {
      await api(`/documents/${d.id}`, { method: 'PATCH', body: { enabled: !(d.enabled !== false) } })
      qc.invalidateQueries({ queryKey: ['docs', sel] })
      toast(d.enabled !== false ? '已停用该文档（不参与检索）' : '已启用该文档')
    } catch (e) { toast(e.message, 'error') } finally { setDocBusy('') }
  }
  const openPolicy = () => {
    let p = {}
    try { p = JSON.parse(curDs?.chunk_policy || '{}') } catch { /* ignore */ }
    setPolicyForm({ strategy: p.strategy || 'general', max_chars: p.max_chars || 800, overlap: p.overlap ?? 80 })
    setPolicyOpen(true)
  }
  const savePolicy = async (rebuild) => {
    if (!curDs) return
    setChunkBusy('policy')
    try {
      await api(`/datasets/${curDs.id}`, { method: 'PATCH', body: { chunk_policy: { strategy: policyForm.strategy, max_chars: Number(policyForm.max_chars) || 800, overlap: Number(policyForm.overlap) || 0 } } })
      if (rebuild) {
        const r = await api(`/datasets/${curDs.id}/reindex`, { method: 'POST' })
        toast(`分块设置已保存，已重建 ${r.documents || 0} 个文档的分块索引`)
      } else {
        toast('分块设置已保存（对后续上传/重建文档生效）')
      }
      setPolicyOpen(false)
      qc.invalidateQueries({ queryKey: ['datasets'] }); qc.invalidateQueries({ queryKey: ['docs', sel] })
      if (previewDoc) reloadChunks()
    } catch (e) { toast(e.message, 'error') } finally { setChunkBusy('') }
  }

  const createModal = open && (
    <Modal title="新建知识库" onClose={() => setOpen(false)}>
      {err && <Alert kind="error">{err}</Alert>}
      <Field label="知识库名称"><input className="input" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="如 制度知识库 / 产品手册" autoFocus /></Field>
      <Field label="描述"><input className="input" value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} placeholder="简要说明包含的资料范围" /></Field>
      <div className="form-row">
        <Field label="密级" hint="0 公开 / 1 内部 / 2 敏感 / 3 核心">
          <Select className="input" value={form.classification} onChange={(e) => setForm({ ...form, classification: e.target.value })}>
            {[0, 1, 2, 3].map((n) => <option key={n} value={n}>{n} 级</option>)}
          </Select>
        </Field>
        <Field label="嵌入模型（可选）" hint="留空使用默认 embedding，未配置时仅全文检索"><input className="input" value={form.embedding_model} onChange={(e) => setForm({ ...form, embedding_model: e.target.value })} placeholder="如 mock-embed" /></Field>
      </div>
      <div className="form-row">
        <Field label="分块策略">
          <Select className="input" value={form.strategy} onChange={(e) => setForm({ ...form, strategy: e.target.value })}>
            <option value="general">通用（general）</option><option value="parent_child">父子分块（parent_child）</option><option value="table">表格（table）</option><option value="qa">Q&amp;A</option>
          </Select>
        </Field>
        <Field label="最大分块字符数"><input className="input" type="number" value={form.max_chars} onChange={(e) => setForm({ ...form, max_chars: e.target.value })} /></Field>
        <Field label="企业共享"><Select className="input" value={String(form.shared)} onChange={(e) => setForm({ ...form, shared: e.target.value === 'true' })}><option value="false">否（仅所属空间）</option><option value="true">是（租户内共享）</option></Select></Field>
        <Field label="可见范围" hint="决定哪些员工/部门可检索该知识库">
          <Select className="input" value={form.visibility} onChange={(e) => setForm({ ...form, visibility: e.target.value })}>
            <option value="space">仅所属空间 / 共享</option><option value="tenant">全租户可见</option><option value="dept">本部门可见</option><option value="private">仅创建者</option>
          </Select>
        </Field>
      </div>
      <div className="modal-actions">
        <button className="btn" onClick={() => setOpen(false)}>取消</button>
        <button className="btn btn-primary" onClick={createDs}>创建知识库</button>
      </div>
    </Modal>
  )

  // ---------- 详情视图（文档 / 召回测试） ----------
  if (curDs) {
    const chunks = listOf(chunksQ.data)
    const strategy = (() => { try { return JSON.parse(curDs.chunk_policy || '{}')?.strategy || 'general' } catch { return 'general' } })()
    return (
      <div className="stack">
        <div className="kn-crumb">
          <button className="kn-back" onClick={backList}><Icon name="chevronRight" size={13} style={{ transform: 'rotate(180deg)' }} />知识库</button>
          <span className="muted">/</span>
          <span className="ellipsis">{curDs.name}</span>
        </div>

        <div className="kn-detail-head">
          <div className="row" style={{ gap: 12, alignItems: 'flex-start', minWidth: 0 }}>
            <span className="kn-ico lg"><Icon name="knowledge" size={20} /></span>
            <div style={{ minWidth: 0 }}>
              <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                <h1 className="kn-title">{curDs.name}</h1>
                <Badge tone="muted">密级 {curDs.classification}</Badge>
                {curDs.shared && <Badge tone="info">企业共享</Badge>}
                <Badge tone="info">{VIS_LABEL[curDs.visibility || 'space']}</Badge>
                {curDs.enabled === false && <Badge tone="warn">已下线</Badge>}
              </div>
              <div className="small muted" style={{ marginTop: 4 }}>{curDs.description || '暂无描述'}</div>
            </div>
          </div>
          <div className="row" style={{ flexShrink: 0 }}>
            <input ref={fileRef} type="file" style={{ display: 'none' }} onChange={(e) => { upload(e.target.files?.[0]); e.target.value = '' }} />
            <button className="btn" onClick={openSettings}><Icon name="settings" size={14} />知识库设置</button>
            <button className="btn" onClick={openPolicy}><Icon name="settings" size={14} />分块设置</button>
            <button className="btn" onClick={() => setTab('recall')}><Icon name="search" size={14} />召回测试</button>
            <button className="btn" onClick={() => { setPickQ(''); setPickOpen(true) }}><Icon name="drive" size={14} />从文档管理选择</button>
            <button className="btn btn-primary" onClick={() => fileRef.current?.click()} title="上传后自动归档到文档管理，作为唯一文件来源"><Icon name="upload" size={14} />上传并归档</button>
            <MoreMenu items={dsMenuItems(curDs)} label="更多操作" />
          </div>
        </div>
        {curDs.enabled === false && (
          <div className="kn-offline-bar">
            <Icon name="info" size={14} />
            <span>该知识库已下线：应用与助手检索不会命中其中的内容，文档与索引均保留，上线后立即恢复。</span>
            <button className="btn btn-sm btn-primary" onClick={() => toggleDsEnabled(curDs)}>重新上线</button>
          </div>
        )}

        <div className="kn-stats">
          <div className="kn-stat"><div className="k">文档数</div><div className="v">{curDs.doc_count ?? 0}</div></div>
          <div className="kn-stat"><div className="k">分块数</div><div className="v">{curDs.chunk_count ?? 0}</div></div>
          <div className="kn-stat"><div className="k">嵌入模型</div><div className="v sm">{curDs.embedding_model || '默认 / 未指定'}</div></div>
          <div className="kn-stat"><div className="k">分块策略</div><div className="v sm">{STRATEGY_LABEL[strategy] || strategy}</div></div>
          <div className="kn-stat"><div className="k">所属空间</div><div className="v sm">{curDs.space_name || '-'}</div></div>
        </div>

        <div className="tabs kn-tabs">
          <button className={`tab ${tab === 'docs' ? 'active' : ''}`} onClick={() => setTab('docs')}>文档<span className="count">{docs.length}</span></button>
          <button className={`tab ${tab === 'recall' ? 'active' : ''}`} onClick={() => setTab('recall')}>召回测试</button>
        </div>

        {tab === 'docs' && (
          <div className="card" style={{ padding: '0 0 4px' }}>
            <div className="kn-toolbar" style={{ padding: '12px 16px 4px' }}>
              <div className="search-box"><Icon name="search" size={14} /><input className="input" placeholder="搜索文档名称" value={docQ} onChange={(e) => setDocQ(e.target.value)} /></div>
              <div className="spacer" />
              <span className="small muted">支持 PDF / DOCX / XLSX / PPTX / HTML / Markdown / TXT</span>
            </div>
            {docs.length === 0 ? (
              <div className="kn-empty">
                <span className="kn-empty-ico"><Icon name="knowledge" size={26} /></span>
                <div className="kn-empty-title">还没有文档</div>
                <div className="kn-empty-desc">上传企业制度、产品手册或合同范本（自动归档到文档管理），或直接从文档管理选择已有文件；系统会自动解析、分块并建立混合索引。</div>
                <div className="row" style={{ gap: 8, justifyContent: 'center' }}>
                  <button className="btn" onClick={() => { setPickQ(''); setPickOpen(true) }}><Icon name="drive" size={14} />从文档管理选择</button>
                  <button className="btn btn-primary" onClick={() => fileRef.current?.click()}><Icon name="upload" size={14} />上传并归档第一份文档</button>
                </div>
              </div>
            ) : (
              <div className="table-wrap">
                <table className="table kn-doc-table">
                  <thead><tr><th>文档名称</th><th>状态</th><th>页数</th><th>大小</th><th>上传时间</th><th style={{ width: 260 }}>操作</th></tr></thead>
                  <tbody>
                    {docsFiltered.map((d) => (
                      <tr key={d.id}>
                        <td>
                          <div className="kn-doc-cell">
                            <span className="kn-file-ext">{fileExt(d.filename)}</span>
                            <div style={{ minWidth: 0 }}>
                              <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                                <button className="kn-doc-name" onClick={() => setPreviewDoc(d)} title="查看分块">{d.filename}</button>
                                {d.drive_file_id && <Badge tone="info">文档管理</Badge>}
                                {d.drive_file_id && <Badge tone="muted">v{d.drive_version || 1}</Badge>}
                              </div>
                              {d.error && <div className="small" style={{ color: 'var(--danger)', marginTop: 2 }}>{d.error}</div>}
                              {d.drive_file_id && d.sync_status === 'failed' && d.sync_error && <div className="small" style={{ color: 'var(--danger)', marginTop: 2 }}>同步失败：{d.sync_error}</div>}
                            </div>
                          </div>
                        </td>
                        <td>
                          <StatusBadge status={d.status} />
                          {!d.drive_file_id && d.enabled === false && <Badge tone="muted">已停用</Badge>}
                          {d.drive_file_id && d.sync_status === 'syncing' && <Badge tone="warn">同步中</Badge>}
                          {d.drive_file_id && d.sync_status === 'failed' && <Badge tone="danger">同步失败</Badge>}
                        </td>
                        <td className="small">{d.page_count || '-'}</td>
                        <td className="small muted nowrap">{fmtSize(d.size)}</td>
                        <td className="small muted nowrap">{fmtTime(d.created_at)}</td>
                        <td className="actions-cell">
                          <button className="btn btn-sm btn-primary" onClick={() => { setPreviewDoc(d); setEditChunk(null); setAddOpen(false); setAddText('') }}>分块管理</button>{' '}
                          {!d.drive_file_id && <button className="btn btn-sm" disabled={docBusy === d.id} onClick={() => reindexDoc(d)} title="重新解析并重建分块">{docBusy === d.id ? '重建中...' : '重建'}</button>}{' '}
                          {!d.drive_file_id && <button className="btn btn-sm" disabled={docBusy === d.id} onClick={() => toggleDoc(d)}>{d.enabled === false ? '启用' : '停用'}</button>}{' '}
                          <button className="btn btn-sm btn-danger" onClick={() => delDoc(d)} title={d.drive_file_id ? '仅从本知识库移除，不删除文档管理中的文件' : ''}>{d.drive_file_id ? '移除' : '删除'}</button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
                {docsFiltered.length === 0 && <div className="empty" style={{ padding: '28px 12px' }}>没有匹配「{docQ}」的文档</div>}
              </div>
            )}
          </div>
        )}

        {tab === 'recall' && (
          <div className="stack">
            <div className="card kn-recall-card">
              <div className="card-title">召回测试</div>
              <div className="small muted" style={{ marginBottom: 12 }}>输入问题验证分块与混合检索效果；结果按相关性排序，可在答案中引用。</div>
              <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                <div className="search-box" style={{ flex: 1, minWidth: 260 }}>
                  <Icon name="search" size={14} />
                  <input className="input" placeholder="输入要测试的问题，例如：报销流程是什么？" value={searchQ} onChange={(e) => setSearchQ(e.target.value)} onKeyDown={(e) => e.key === 'Enter' && search()} />
                </div>
                <Select className="input kn-recall-ds" value={searchDs} onChange={(e) => setSearchDs(e.target.value)}>
                  <option value="all">全部可访问知识库</option>
                  {datasets.filter((d) => d.enabled !== false).map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}
                </Select>
                <div className="seg">
                  {[['hybrid', '混合'], ['keyword', '全文'], ['vector', '向量']].map(([v, l]) => (
                    <button key={v} className={searchMode === v ? 'active' : ''} onClick={() => setSearchMode(v)}>{l}</button>
                  ))}
                </div>
                <button className="btn btn-primary" onClick={search} disabled={searching || !searchQ.trim()}>{searching ? '检索中...' : '开始测试'}</button>
              </div>
            </div>

            {searchRes && (
              <div className="card" style={{ padding: '0 0 6px' }}>
                <div className="kn-result-head">
                  <span className="card-title" style={{ margin: 0 }}>召回结果（{searchRes.hits?.length || 0}）</span>
                  <span className="small muted">耗时 {searchRes.latency_ms} ms · 模式 {({ hybrid: '混合检索', keyword: '全文检索', vector: '向量检索' })[searchRes.mode] || searchRes.mode}{searchRes.degraded ? ` · 降级：${searchRes.degraded}` : ''}</span>
                </div>
                {searchRes.hits?.length === 0 && <div style={{ padding: '12px 16px' }}><Alert kind="warn">没有召回结果：可尝试调整问题表述、切换检索模式，或确认文档已完成解析入库。</Alert></div>}
                <div className="kn-hits">
                  {(searchRes.hits || []).map((h, i) => (
                    <div key={h.chunk_id} className="kn-hit">
                      <div className="kn-hit-head">
                        <span className="kn-hit-no">{i + 1}</span>
                        <b className="ellipsis" title={h.filename}>{h.filename}</b>
                        <span className="small muted nowrap">第 {h.page_from} 页</span>
                        <span className="kn-score">{Number(h.score).toFixed(4)}</span>
                      </div>
                      <div className="kn-hit-quote">{h.quote}</div>
                    </div>
                  ))}
                </div>
              </div>
            )}
          </div>
        )}

        {pickOpen && (
          <Modal title="从文档管理选择" onClose={() => setPickOpen(false)} wide>
            <div className="small muted" style={{ marginBottom: 10 }}>选择文档管理中的文件关联到本知识库：直接引用同一文件，不复制；在文档管理上传新版本后会自动重新同步。</div>
            <div className="row" style={{ marginBottom: 10 }}>
              <div className="search-box" style={{ flex: 1 }}>
                <Icon name="search" size={14} />
                <input className="input" placeholder="搜索文档名称 / 文档号" value={pickQ} onChange={(e) => setPickQ(e.target.value)} autoFocus />
              </div>
            </div>
            {drivePickQ.isLoading && <div className="small muted" style={{ padding: 10 }}>加载中...</div>}
            {!drivePickQ.isLoading && (() => {
              const all = listOf(drivePickQ.data)
              const kw = pickQ.trim().toLowerCase()
              const list = all.filter((f) => !kw || (f.filename + ' ' + (f.archive_no || '')).toLowerCase().includes(kw))
              if (all.length === 0) return <div className="empty">文档管理暂无文件，可先到「文档管理」上传</div>
              if (list.length === 0) return <div className="empty">没有匹配「{pickQ}」的文档</div>
              return (
                <div className="table-wrap" style={{ maxHeight: 420, overflow: 'auto' }}>
                  <table className="table">
                    <thead><tr><th>文档</th><th>文档号</th><th>版本</th><th>大小</th><th>操作</th></tr></thead>
                    <tbody>
                      {list.map((f) => (
                        <tr key={f.id}>
                          <td><div className="kn-doc-cell"><span className="kn-file-ext">{fileExt(f.filename)}</span><div style={{ minWidth: 0 }}><div className="ellipsis" style={{ fontWeight: 600 }}>{f.filename}</div>{f.enabled === false && <Badge tone="muted">已停用</Badge>}</div></div></td>
                          <td className="small muted mono">{f.archive_no || '-'}</td>
                          <td className="small muted">v{f.version || 1}</td>
                          <td className="small muted nowrap">{fmtSize(f.size)}</td>
                          <td><button className="btn btn-sm btn-primary" disabled={pickBusy === f.id} onClick={() => attachFromDrive(f)}>{pickBusy === f.id ? '关联中...' : '关联到本知识库'}</button></td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )
            })()}
          </Modal>
        )}

        {previewDoc && (
          <Modal title={`分块管理 · ${previewDoc.filename}`} onClose={() => { setPreviewDoc(null); setEditChunk(null); setAddOpen(false) }} wide>
            <div className="row-between kn-chunk-top">
              <div className="small muted">状态 <StatusBadge status={previewDoc.status} /> · {previewDoc.page_count || 0} 页 · {fmtSize(previewDoc.size)} · 共 <b>{chunks.length}</b> 个分块（启用 {chunks.filter((c) => c.enabled !== false).length}）</div>
              <div className="row" style={{ gap: 8 }}>
                <button className="btn btn-sm" onClick={() => { setAddOpen((v) => !v); setAddText('') }}><Icon name="plus" size={13} />新增分块</button>
                {!previewDoc.drive_file_id && <button className="btn btn-sm" disabled={docBusy === previewDoc.id} onClick={() => reindexDoc(previewDoc)}><Icon name="refresh" size={13} />{docBusy === previewDoc.id ? '重建中...' : '重新解析分块'}</button>}
              </div>
            </div>
            {addOpen && (
              <div className="kn-add-chunk">
                <textarea className="input" rows={3} placeholder="输入新增分块文本（保存后自动生成全文索引与向量）" value={addText} onChange={(e) => setAddText(e.target.value)} autoFocus />
                <div className="row-between" style={{ marginTop: 8 }}>
                  <div className="row" style={{ gap: 6 }}><span className="small muted">页码</span><input className="input" type="number" min="1" style={{ width: 80 }} value={addPage} onChange={(e) => setAddPage(e.target.value)} /></div>
                  <div className="row" style={{ gap: 8 }}>
                    <button className="btn btn-sm" onClick={() => { setAddOpen(false); setAddText('') }}>取消</button>
                    <button className="btn btn-sm btn-primary" disabled={!addText.trim() || chunkBusy === 'add'} onClick={addChunk}>{chunkBusy === 'add' ? '保存中...' : '添加分块'}</button>
                  </div>
                </div>
              </div>
            )}
            {chunksQ.isLoading ? <div className="muted" style={{ padding: 12 }}>加载分块...</div> : chunks.length === 0 ? <div className="empty">暂无分块（文档可能尚未解析完成，可点击「重新解析分块」）</div> : (
              <div className="kn-chunk-list">
                {chunks.map((c) => {
                  const editing = editChunk?.id === c.id
                  const disabled = c.enabled === false
                  return (
                    <div key={c.id} className={`kn-chunk ${disabled ? 'disabled' : ''} ${editing ? 'editing' : ''}`}>
                      <div className="kn-chunk-head">
                        <div className="row" style={{ gap: 8 }}>
                          <span className="kn-chunk-seq">#{c.seq}</span>
                          <span className="small muted">第 {c.page_from}-{c.page_to} 页</span>
                          {disabled && <Badge tone="muted">已停用</Badge>}
                          <span className="small muted">{String(c.text || '').length} 字符</span>
                        </div>
                        <div className="row" style={{ gap: 6 }}>
                          <label className="kn-switch" title={disabled ? '启用分块' : '停用分块'}>
                            <input type="checkbox" checked={!disabled} disabled={chunkBusy === c.id} onChange={() => toggleChunk(c)} />
                            <span>{disabled ? '启用' : '启用中'}</span>
                          </label>
                          {!editing ? (
                            <>
                              <button className="btn btn-sm" disabled={chunkBusy === c.id} onClick={() => setEditChunk({ id: c.id, text: c.text || '' })}><Icon name="edit" size={12} />编辑</button>
                              <button className="btn btn-sm btn-danger" disabled={chunkBusy === c.id} onClick={() => deleteChunk(c)}><Icon name="trash" size={12} /></button>
                            </>
                          ) : (
                            <>
                              <button className="btn btn-sm btn-primary" disabled={chunkBusy === c.id} onClick={saveChunk}>{chunkBusy === c.id ? '保存中...' : '保存并重建向量'}</button>
                              <button className="btn btn-sm" onClick={() => setEditChunk(null)}>取消</button>
                            </>
                          )}
                        </div>
                      </div>
                      {editing
                        ? <textarea className="input kn-chunk-edit" rows={5} value={editChunk.text} onChange={(e) => setEditChunk({ ...editChunk, text: e.target.value })} />
                        : <div className="kn-chunk-text">{c.text}</div>}
                    </div>
                  )
                })}
              </div>
            )}
          </Modal>
        )}

        {settingsOpen && setForm2 && (
          <Modal title={`知识库设置 · ${curDs.name}`} onClose={() => setSettingsOpen(false)} wide>
            <div className="card-title" style={{ margin: '4px 0 8px' }}>分块策略</div>
            <div className="form-row">
              <Field label="分块策略">
                <Select className="input" value={setForm2.strategy} onChange={(e) => setSetForm2({ ...setForm2, strategy: e.target.value })}>
                  <option value="general">通用（段落/长度切分）</option>
                  <option value="parent_child">父子分块（子块检索、父块上下文）</option>
                  <option value="table">表格（按行切分）</option>
                  <option value="qa">Q&amp;A（按问答对切分）</option>
                </Select>
              </Field>
              <Field label="最大分块字符数"><input className="input" type="number" value={setForm2.max_chars} onChange={(e) => setSetForm2({ ...setForm2, max_chars: e.target.value })} /></Field>
              <Field label="重叠字符数"><input className="input" type="number" value={setForm2.overlap} onChange={(e) => setSetForm2({ ...setForm2, overlap: e.target.value })} /></Field>
            </div>
            <div className="card-title" style={{ margin: '12px 0 8px' }}>检索策略（召回测试与 Agent 检索均生效）</div>
            <div className="form-row">
              <Field label="检索模式" hint="留空则跟随请求；默认 hybrid = 向量 + 全文 RRF 融合">
                <Select className="input" value={setForm2.mode} onChange={(e) => setSetForm2({ ...setForm2, mode: e.target.value })}>
                  <option value="">跟随请求（默认混合）</option><option value="hybrid">混合 hybrid</option><option value="vector">向量 vector</option><option value="keyword">全文 keyword</option>
                </Select>
              </Field>
              <Field label="Top-K" hint="0 表示使用请求值或默认 8"><input className="input" type="number" min="0" max="50" value={setForm2.top_k} onChange={(e) => setSetForm2({ ...setForm2, top_k: e.target.value })} /></Field>
              <Field label="重排 Rerank">
                <Select className="input" value={String(setForm2.rerank)} onChange={(e) => setSetForm2({ ...setForm2, rerank: e.target.value === 'true' })}>
                  <option value="false">关闭</option><option value="true">开启（需配置 rerank 模型或走默认）</option>
                </Select>
              </Field>
            </div>
            <div className="form-row">
              <Field label="向量权重"><input className="input" type="number" step="0.05" min="0" max="1" value={setForm2.vector_weight} onChange={(e) => setSetForm2({ ...setForm2, vector_weight: e.target.value })} /></Field>
              <Field label="全文权重"><input className="input" type="number" step="0.05" min="0" max="1" value={setForm2.keyword_weight} onChange={(e) => setSetForm2({ ...setForm2, keyword_weight: e.target.value })} /></Field>
              <Field label="相对分数阈值" hint="0–1，按最高分归一后过滤弱尾部命中（0 不过滤）"><input className="input" type="number" step="0.05" min="0" max="1" value={setForm2.score_threshold} onChange={(e) => setSetForm2({ ...setForm2, score_threshold: e.target.value })} /></Field>
            </div>
            <div className="card-title" style={{ margin: '12px 0 8px' }}>可见范围与授权</div>
            <div className="form-row">
              <Field label="可见范围" hint="部门可见时自动归属创建者所在部门；全租户可见面向所有员工（仍受密级限制）">
                <Select className="input" value={setForm2.visibility} onChange={(e) => setSetForm2({ ...setForm2, visibility: e.target.value })}>
                  <option value="space">仅所属空间 / 共享</option><option value="tenant">全租户可见</option><option value="dept">本部门可见</option><option value="private">仅创建者</option>
                </Select>
              </Field>
            </div>
            <div className="small muted" style={{ marginBottom: 6 }}>额外授权（文档级/跨部门授权，带可选到期时间）：</div>
            <div className="table-wrap" style={{ marginBottom: 8 }}>
              <table className="table">
                <thead><tr><th>主体</th><th>说明</th><th>到期</th><th></th></tr></thead>
                <tbody>
                  {grants.length === 0 && <tr><td colSpan={4} className="small muted">暂无额外授权</td></tr>}
                  {grants.map((g) => (
                    <tr key={g.id}>
                      <td><Badge tone="info">{g.subject_type}</Badge></td>
                      <td>{g.subject_name || g.subject_id}</td>
                      <td className="small muted">{g.expires_at ? fmtTime(g.expires_at) : '长期'}</td>
                      <td><button className="btn btn-sm btn-danger" onClick={() => delGrant(g)}>撤销</button></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div className="row" style={{ gap: 8, alignItems: 'flex-end', flexWrap: 'wrap' }}>
              <div style={{ width: 110 }}>
                <Field label="主体类型"><Select className="input" value={grantForm.subject_type} onChange={(e) => setGrantForm({ ...grantForm, subject_type: e.target.value, subject_id: '' })}>
                  <option value="dept">部门</option><option value="role">角色</option><option value="user">用户邮箱</option>
                </Select></Field>
              </div>
              <div style={{ flex: 1, minWidth: 160 }}>
                <Field label="授权主体">
                  {grantForm.subject_type === 'dept' ? (
                    <Select className="input" value={grantForm.subject_id} onChange={(e) => setGrantForm({ ...grantForm, subject_id: e.target.value })}>
                      <option value="">选择部门</option>
                      {depts.map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}
                    </Select>
                  ) : grantForm.subject_type === 'role' ? (
                    <Select className="input" value={grantForm.subject_id} onChange={(e) => setGrantForm({ ...grantForm, subject_id: e.target.value })}>
                      <option value="">选择角色</option><option value="admin">admin</option><option value="editor">editor</option><option value="member">member</option><option value="viewer">viewer</option>
                    </Select>
                  ) : (
                    <input className="input" placeholder="user@company.com" value={grantForm.subject_id} onChange={(e) => setGrantForm({ ...grantForm, subject_id: e.target.value })} />
                  )}
                </Field>
              </div>
              <div style={{ width: 150 }}>
                <Field label="到期时间（可选）"><input className="input" type="date" value={grantForm.expires_at} onChange={(e) => setGrantForm({ ...grantForm, expires_at: e.target.value })} /></Field>
              </div>
              <button className="btn" onClick={addGrant}>添加授权</button>
            </div>
            <div className="modal-actions">
              <button className="btn" onClick={() => setSettingsOpen(false)}>关闭</button>
              <button className="btn" disabled={chunkBusy === 'settings'} onClick={() => saveSettings(false)}>仅保存设置</button>
              <button className="btn btn-primary" disabled={chunkBusy === 'settings'} onClick={() => saveSettings(true)}>{chunkBusy === 'settings' ? '保存中...' : '保存并重建索引'}</button>
            </div>
          </Modal>
        )}
        {policyOpen && (
          <Modal title="分块设置" onClose={() => setPolicyOpen(false)}>
            <Alert kind="info">分块设置对后续上传的文档生效；修改后可选择「保存并重建索引」立即对所有已有文档重新分块并生成向量。</Alert>
            <div style={{ height: 12 }} />
            <div className="form-row">
              <Field label="分块策略">
                <Select className="input" value={policyForm.strategy} onChange={(e) => setPolicyForm({ ...policyForm, strategy: e.target.value })}>
                  <option value="general">通用（按段落/长度切分）</option>
                  <option value="parent_child">父子分块（子块检索、父块上下文）</option>
                  <option value="table">表格（按表格行切分）</option>
                  <option value="qa">Q&amp;A（按问答对切分）</option>
                </Select>
              </Field>
              <Field label="最大分块字符数"><input className="input" type="number" min="100" max="4000" value={policyForm.max_chars} onChange={(e) => setPolicyForm({ ...policyForm, max_chars: e.target.value })} /></Field>
              <Field label="重叠字符数"><input className="input" type="number" min="0" max="1000" value={policyForm.overlap} onChange={(e) => setPolicyForm({ ...policyForm, overlap: e.target.value })} /></Field>
            </div>
            <div className="modal-actions">
              <button className="btn" onClick={() => setPolicyOpen(false)}>取消</button>
              <button className="btn" disabled={chunkBusy === 'policy'} onClick={() => savePolicy(false)}>仅保存设置</button>
              <button className="btn btn-primary" disabled={chunkBusy === 'policy'} onClick={() => savePolicy(true)}>{chunkBusy === 'policy' ? '正在重建索引...' : '保存并重建索引'}</button>
            </div>
          </Modal>
        )}
      </div>
    )
  }

  // ---------- 列表视图 ----------
  return (
    <div className="stack">
      <div className="page-head">
        <div><h1>知识库</h1><p>管理企业知识资产：上传文档自动解析、分块并建立 pgvector + 中文全文混合索引，供应用与助手检索引用。</p></div>
        <div className="actions">
          <button className="btn btn-primary" onClick={() => { setErr(''); setOpen(true) }}><Icon name="plus" size={14} />新建知识库</button>
        </div>
      </div>

      <div className="card kn-list-card">
        <div className="kn-toolbar">
          <div className="search-box"><Icon name="search" size={14} /><input className="input" placeholder="搜索知识库名称 / 描述" value={kw} onChange={(e) => setKw(e.target.value)} /></div>
          <div className="spacer" />
          <span className="small muted">共 {datasets.length} 个知识库</span>
        </div>
        {datasets.length === 0 ? (
          <div className="kn-empty">
            <span className="kn-empty-ico"><Icon name="knowledge" size={26} /></span>
            <div className="kn-empty-title">还没有知识库</div>
            <div className="kn-empty-desc">创建知识库并上传文档，应用和智能助手即可基于这些资料回答问题并给出来源引用。</div>
            <button className="btn btn-primary" onClick={() => { setErr(''); setOpen(true) }}><Icon name="plus" size={14} />新建知识库</button>
          </div>
        ) : list.length === 0 ? (
          <div className="empty" style={{ padding: '36px 12px' }}>没有匹配「{kw}」的知识库</div>
        ) : (
          <div className="table-wrap">
            <table className="table kn-list-table">
              <thead><tr><th>知识库</th><th>规模</th><th>嵌入模型</th><th>所属空间</th><th>更新时间</th><th style={{ width: 140 }}>操作</th></tr></thead>
              <tbody>
                {list.map((d) => (
                  <tr key={d.id} className={`kn-row ${d.enabled === false ? 'kn-row-off' : ''}`} onClick={() => openDs(d)}>
                    <td>
                      <div className="kn-doc-cell">
                        <span className="kn-ico"><Icon name="knowledge" size={16} /></span>
                        <div style={{ minWidth: 0 }}>
                          <div className="row" style={{ gap: 6 }}>
                            <span className="kn-name">{d.name}</span>
                            {d.enabled === false && <Badge tone="warn">已下线</Badge>}
                            {d.shared && <Badge tone="info">企业共享</Badge>}
                            <Badge tone="muted">密级 {d.classification}</Badge>
                          </div>
                          <div className="kn-desc ellipsis" title={d.description}>{d.description || '暂无描述'}</div>
                        </div>
                      </div>
                    </td>
                    <td className="small nowrap">{d.doc_count ?? 0} 文档<div className="cell-sub">{d.chunk_count ?? 0} 分块</div></td>
                    <td className="mono small muted">{d.embedding_model || '默认'}</td>
                    <td className="small muted">{d.space_name || '-'}</td>
                    <td className="small muted nowrap">{fmtTime(d.updated_at || d.created_at)}</td>
                    <td className="actions-cell" onClick={(e) => e.stopPropagation()}>
                      <div className="kn-row-actions">
                        <button className="btn btn-sm btn-primary" onClick={() => openDs(d)}>进入</button>
                        <MoreMenu items={dsMenuItems(d)} label="更多操作" />
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
      {createModal}
    </div>
  )
}
