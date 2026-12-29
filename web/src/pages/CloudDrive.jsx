import { useMemo, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api, downloadFile, fmtTime, listOf } from '../api'
import { Alert, Badge, Field, Modal, Select, StatusBadge, toast, MoreMenu } from '../ui'
import Icon from '../icons'

const CATEGORIES = [
  { value: 'contract', label: '合同文档' },
  { value: 'policy', label: '制度文件' },
  { value: 'project', label: '项目资料' },
  { value: 'finance', label: '财务凭证' },
  { value: 'other', label: '其他文档' },
]
const CAT_LABEL = Object.fromEntries(CATEGORIES.map((c) => [c.value, c.label]))
const CLS_LABEL = { 0: '公开', 1: '内部', 2: '敏感', 3: '核心' }

function fmtSize(n) {
  if (!n) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(2)} MB`
}
function extOf(name = '') {
  const i = name.lastIndexOf('.')
  return i > 0 ? name.slice(i + 1).toUpperCase().slice(0, 4) : 'FILE'
}
function fileIcon(name = '') {
  if (/\.(png|jpe?g|webp|bmp|gif)$/i.test(name)) return 'image'
  if (/\.(mp3|wav|m4a|ogg|flac|aac)$/i.test(name)) return 'audio'
  if (/\.(mp4|mov|webm|mkv)$/i.test(name)) return 'video'
  if (/\.(xlsx?|csv)$/i.test(name)) return 'usage'
  if (/\.(pdf)$/i.test(name)) return 'file'
  return 'file'
}

export default function CloudDrive() {
  const qc = useQueryClient()
  const filesQ = useQuery({ queryKey: ['drive-files'], queryFn: () => api('/drive/files') })
  const foldersQ = useQuery({ queryKey: ['drive-folders'], queryFn: () => api('/drive/folders') })
  const fileRef = useRef(null)
  const [selFolder, setSelFolder] = useState('all')
  const [selCat, setSelCat] = useState('')
  const [q, setQ] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [uploadOpen, setUploadOpen] = useState(false)
  const [uploadForm, setUploadForm] = useState({ file: null, folder_id: '', category: 'contract', tags: '', description: '', classification: 1, archive_no: '', visibility: '' })
  const [editFile, setEditFile] = useState(null)
  const [folderModal, setFolderModal] = useState(null) // { mode:'create'|'edit', id?, parent_id, name, category, description }
  const [preview, setPreview] = useState(null) // { file, loading, data, err }
  const [grantFile, setGrantFile] = useState(null)
  const [grants, setGrants] = useState([])
  const [gdepts, setGdepts] = useState([])
  const [gform, setGform] = useState({ subject_type: 'dept', subject_id: '', expires_at: '' })
  const [verModal, setVerModal] = useState(null) // { file, versions, documents, loading, err }
  const [verFile, setVerFile] = useState(null)
  const [verBusy, setVerBusy] = useState(false)
  const verInputRef = useRef(null)
  const loadGrants = async (f) => {
    try { setGrants(listOf(await api(`/grants?resource_type=drive_file&resource_id=${f.id}`))) } catch { setGrants([]) }
  }
  const openGrants = async (f) => {
    setGrantFile(f); setGform({ subject_type: 'dept', subject_id: '', expires_at: '' })
    loadGrants(f)
    try { setGdepts(listOf(await api('/departments'))) } catch { setGdepts([]) }
  }
  const addGrant = async () => {
    if (!grantFile || !gform.subject_id.trim()) { toast('请选择/填写授权主体', 'error'); return }
    try {
      await api('/grants', { method: 'POST', body: { resource_type: 'drive_file', resource_id: grantFile.id, subject_type: gform.subject_type, subject_id: gform.subject_id.trim(), expires_at: gform.expires_at || undefined } })
      toast('已授权'); setGform({ ...gform, subject_id: '', expires_at: '' }); loadGrants(grantFile)
    } catch (e) { toast(e.message, 'error') }
  }
  const delGrant = async (g) => {
    try { await api(`/grants/${g.id}`, { method: 'DELETE' }); loadGrants(grantFile) } catch (e) { toast(e.message, 'error') }
  }

  const files = listOf(filesQ.data)
  const folders = listOf(foldersQ.data)
  const folderMap = useMemo(() => Object.fromEntries(folders.map((f) => [f.id, f])), [folders])
  const childrenOf = (parentId) => folders.filter((f) => (f.parent_id || null) === (parentId || null))
  const folderPath = (id) => {
    const parts = []
    let cur = folderMap[id]
    let guard = 0
    while (cur && guard++ < 10) { parts.unshift(cur.name); cur = cur.parent_id ? folderMap[cur.parent_id] : null }
    return parts.join(' / ')
  }

  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['drive-files'] })
    qc.invalidateQueries({ queryKey: ['drive-folders'] })
  }

  const filtered = useMemo(() => {
    const kw = q.trim().toLowerCase()
    return files.filter((f) => {
      if (selFolder === 'unfiled' && f.folder_id) return false
      if (selFolder !== 'all' && selFolder !== 'unfiled' && f.folder_id !== selFolder) return false
      if (selCat && f.category !== selCat) return false
      if (kw) {
        const hay = [f.filename, f.archive_no, f.description, (f.tags || []).join(' '), f.category].join(' ').toLowerCase()
        if (!hay.includes(kw)) return false
      }
      return true
    })
  }, [files, selFolder, selCat, q])

  const totalSize = files.reduce((s, f) => s + (f.size || 0), 0)
  const catCounts = useMemo(() => {
    const m = {}
    for (const f of files) { const k = f.category || 'other'; m[k] = (m[k] || 0) + 1 }
    return m
  }, [files])

  const pickFile = (f) => {
    setUploadForm((u) => ({ ...u, file: f }))
  }
  const openUpload = () => {
    setUploadForm({ file: null, folder_id: selFolder !== 'all' && selFolder !== 'unfiled' ? selFolder : '', category: selCat || 'contract', tags: '', description: '', classification: 1, archive_no: '' })
    setErr(''); setUploadOpen(true)
  }
  const submitUpload = async () => {
    if (!uploadForm.file) { setErr('请选择要上传的文件'); return }
    if (uploadForm.file.size > 20 * 1024 * 1024) { setErr('单文件不超过 20MB'); return }
    setBusy(true); setErr('')
    const fd = new FormData()
    fd.append('file', uploadForm.file)
    if (uploadForm.folder_id) fd.append('folder_id', uploadForm.folder_id)
    if (uploadForm.category) fd.append('category', uploadForm.category)
    if (uploadForm.tags.trim()) fd.append('tags', uploadForm.tags)
    if (uploadForm.description.trim()) fd.append('description', uploadForm.description.trim())
    if (uploadForm.archive_no.trim()) fd.append('archive_no', uploadForm.archive_no.trim())
    fd.append('classification', String(uploadForm.classification))
    if (uploadForm.visibility) fd.append('visibility', uploadForm.visibility)
    try {
      await api('/drive/files', { method: 'POST', form: true, body: fd })
      toast('文档已上传')
      setUploadOpen(false); refresh()
    } catch (e) { setErr(e.message) } finally { setBusy(false) }
  }
  const saveEdit = async () => {
    if (!editFile) return
    setBusy(true)
    try {
      const tags = String(editFile.tagsText || '').split(/[,，]/).map((s) => s.trim()).filter(Boolean)
      await api(`/drive/files/${editFile.id}`, { method: 'PATCH', body: {
        folder_id: editFile.folder_id || '', category: editFile.category || '', tags,
        description: editFile.description || '', classification: Number(editFile.classification) || 0,
        archive_no: editFile.archive_no || '', enabled: editFile.enabled !== false,
        ...(editFile.visibility ? { visibility: editFile.visibility } : {}),
      } })
      toast('文档信息已更新'); setEditFile(null); refresh()
    } catch (e) { toast(e.message, 'error') } finally { setBusy(false) }
  }
  const del = async (f) => {
    if (!confirm(`确认删除文档「${f.filename}」？删除后不可恢复。`)) return
    try { await api(`/drive/files/${f.id}`, { method: 'DELETE' }); refresh(); toast('已删除') } catch (e) {
      if (e.code === 'E_CONFLICT' && (e.details?.documents || 0) > 0) {
        const names = (e.details?.datasets || []).join('、')
        if (confirm(`该文档仍被知识库（${names}）引用 ${e.details.documents} 个文档。\n是否级联删除：同时从这些知识库移除索引？删除后不可恢复。`)) {
          try { await api(`/drive/files/${f.id}?cascade=true`, { method: 'DELETE' }); refresh(); toast('已级联删除'); return } catch (e2) { toast(e2.message, 'error'); return }
        }
      } else toast(e.message, 'error')
    }
  }
  const download = async (f) => {
    try { await downloadFile(`/drive/files/${f.id}/download`, f.filename) } catch (e) { toast(e.message, 'error') }
  }
  const openPreview = async (f) => {
    setPreview({ file: f, loading: true, data: null, err: '' })
    try {
      const d = await api(`/drive/files/${f.id}/preview`)
      setPreview({ file: f, loading: false, data: d, err: '' })
    } catch (e) { setPreview({ file: f, loading: false, data: null, err: e.message }) }
  }
  const openVersions = async (f) => {
    setVerModal({ file: f, versions: [], documents: [], loading: true, err: '' })
    try {
      const d = await api(`/drive/files/${f.id}/versions`)
      setVerModal({ file: f, versions: d.versions || [], documents: d.documents || [], loading: false, err: '' })
    } catch (e) { setVerModal({ file: f, versions: [], documents: [], loading: false, err: e.message }) }
  }
  const pickNewVersion = (f) => {
    setVerFile(f)
    setTimeout(() => verInputRef.current?.click(), 0)
  }
  const submitNewVersion = async (e) => {
    const file = e.target.files?.[0]
    e.target.value = ''
    if (!file || !verFile) return
    if (file.size > 20 * 1024 * 1024) { toast('单文件不超过 20MB', 'error'); setVerFile(null); return }
    const target = verFile
    setVerBusy(true)
    try {
      const fd = new FormData()
      fd.append('file', file)
      const r = await api(`/drive/files/${target.id}/versions`, { method: 'POST', form: true, body: fd })
      toast(`已更新为 v${r.version}${r.affected_documents ? `，正在同步 ${r.affected_documents} 个知识库文档` : ''}`)
      refresh()
      if (verModal?.file?.id === target.id) openVersions(target)
    } catch (err) { toast(err.message, 'error') } finally { setVerBusy(false); setVerFile(null) }
  }
  const restoreVersion = async (f, v) => {
    if (!confirm(`确认回滚到 v${v}？将生成新版本并同步关联知识库`)) return
    setVerBusy(true)
    try {
      const r = await api(`/drive/files/${f.id}/versions/${v}/restore`, { method: 'POST' })
      toast(`已回滚为新版本 v${r.version}${r.affected_documents ? `，正在同步 ${r.affected_documents} 个知识库文档` : ''}`)
      refresh(); openVersions(f)
    } catch (e) { toast(e.message, 'error') } finally { setVerBusy(false) }
  }
  const saveFolder = async () => {
    if (!folderModal) return
    if (!folderModal.name.trim()) { toast('请输入目录名称', 'error'); return }
    setBusy(true)
    try {
      if (folderModal.mode === 'create') {
        await api('/drive/folders', { method: 'POST', body: { name: folderModal.name.trim(), parent_id: folderModal.parent_id || '', category: folderModal.category || '', description: folderModal.description || '' } })
        toast('文档目录已创建')
      } else {
        await api(`/drive/folders/${folderModal.id}`, { method: 'PATCH', body: { name: folderModal.name.trim(), parent_id: folderModal.parent_id || '', category: folderModal.category || '', description: folderModal.description || '' } })
        toast('文档目录已更新')
      }
      setFolderModal(null); refresh()
    } catch (e) { toast(e.message, 'error') } finally { setBusy(false) }
  }
  const delFolder = async (f) => {
    if (!confirm(`确认删除目录「${f.name}」？子目录会一并删除，目录内文档将变为未归档。`)) return
    try { await api(`/drive/folders/${f.id}`, { method: 'DELETE' }); if (selFolder === f.id) setSelFolder('all'); refresh(); toast('目录已删除') } catch (e) { toast(e.message, 'error') }
  }
  const renderFolderTree = (parentId, depth = 0) => childrenOf(parentId).map((f) => (
    <div key={f.id}>
      <div className={`arch-folder ${selFolder === f.id ? 'active' : ''}`} style={{ paddingLeft: 10 + depth * 14 }} onClick={() => { setSelFolder(f.id); setSelCat('') }}>
        <Icon name={childrenOf(f.id).length > 0 ? 'drive' : 'file'} size={14} />
        <span className="ellipsis flex1" title={f.name}>{f.name}</span>
        <span className="arch-folder-count">{f.file_count || 0}</span>
        <span className="arch-folder-actions" onClick={(e) => e.stopPropagation()}>
          <button title="编辑目录" onClick={() => setFolderModal({ mode: 'edit', id: f.id, parent_id: f.parent_id || '', name: f.name, category: f.category || '', description: f.description || '' })}><Icon name="edit" size={12} /></button>
          <button title="删除目录" onClick={() => delFolder(f)}><Icon name="trash" size={12} /></button>
        </span>
      </div>
      {renderFolderTree(f.id, depth + 1)}
    </div>
  ))

  const curFolder = selFolder !== 'all' && selFolder !== 'unfiled' ? folderMap[selFolder] : null
  const curTitle = selFolder === 'all' ? '全部文档' : selFolder === 'unfiled' ? '未归档文档' : folderPath(selFolder)

  return (
    <div className="arch-page">
      <input ref={verInputRef} type="file" hidden onChange={submitNewVersion} />
      <div className="page-head">
        <div>
          <h1>文档管理</h1>
          <p>企业文档统一管理：文档目录树、类别/标签/密级/文档号管理、全文预览与检索；知识库文档均引用此处的唯一文件来源，上传新版本后自动同步到关联知识库。</p>
        </div>
        <div className="actions">
          <button className="btn" onClick={() => setFolderModal({ mode: 'create', parent_id: curFolder?.id || '', name: '', category: '', description: '' })}><Icon name="plus" size={15} />新建目录</button>
          <button className="btn btn-primary" onClick={openUpload}><Icon name="upload" size={15} />上传文档</button>
        </div>
      </div>

      <div className="arch-layout">
        <aside className="card arch-side">
          <div className="arch-side-head">
            <span className="arch-side-ico"><Icon name="drive" size={18} /></span>
            <div><div className="fw600">文档库</div><div className="small muted">{files.length} 份文档 · {fmtSize(totalSize)}</div></div>
          </div>
          <div className="arch-side-scroll">
            <div className="arch-group-title">文档视图</div>
            <button className={`arch-nav ${selFolder === 'all' ? 'active' : ''}`} onClick={() => { setSelFolder('all'); setSelCat('') }}><Icon name="apps" size={14} /><span className="flex1">全部文档</span><span className="arch-folder-count">{files.length}</span></button>
            <button className={`arch-nav ${selFolder === 'unfiled' ? 'active' : ''}`} onClick={() => { setSelFolder('unfiled'); setSelCat('') }}><Icon name="file" size={14} /><span className="flex1">未归档</span><span className="arch-folder-count">{files.filter((f) => !f.folder_id).length}</span></button>

            <div className="arch-group-title">文档类别</div>
            {CATEGORIES.map((c) => (
              <button key={c.value} className={`arch-nav ${selCat === c.value && selFolder === 'all' ? 'active' : ''}`} onClick={() => { setSelCat(selCat === c.value ? '' : c.value); setSelFolder('all') }}>
                <span className={`arch-cat-dot cat-${c.value}`} /><span className="flex1">{c.label}</span><span className="arch-folder-count">{catCounts[c.value] || 0}</span>
              </button>
            ))}

            <div className="arch-group-title row-between" style={{ display: 'flex' }}>
              <span>文档目录</span>
              <button className="arch-mini-btn" title="新建目录" onClick={() => setFolderModal({ mode: 'create', parent_id: '', name: '', category: '', description: '' })}><Icon name="plus" size={12} /></button>
            </div>
            {folders.length === 0 ? <div className="small muted" style={{ padding: '6px 10px 10px' }}>暂无目录，点击 + 创建</div> : renderFolderTree(null)}
          </div>
        </aside>

        <section className="arch-main">
          <div className="grid grid-4 arch-stats">
            <div className="stat"><div className="label"><Icon name="drive" size={14} />文档总数</div><div className="value">{files.length}</div></div>
            <div className="stat"><div className="label"><Icon name="server" size={14} />占用空间</div><div className="value">{fmtSize(totalSize)}</div></div>
            <div className="stat"><div className="label"><Icon name="drive" size={14} />文档目录</div><div className="value">{folders.length}</div></div>
            <div className="stat"><div className="label"><Icon name="safety" size={14} />单文件上限</div><div className="value">20<small>MB</small></div></div>
          </div>

          <div className="card arch-list-card">
            <div className="arch-toolbar">
              <div className="arch-toolbar-title">
                <span className="fw600" style={{ fontSize: 15 }}>{curTitle}</span>
                {curCatLabel(selCat) && <Badge tone="info">{curCatLabel(selCat)}</Badge>}
                <span className="small muted">共 {filtered.length} 份</span>
              </div>
              <div className="row" style={{ gap: 8, marginLeft: 'auto' }}>
                <div className="search-box"><Icon name="search" size={14} /><input className="input" placeholder="搜索文档号 / 名称 / 标签 / 说明" value={q} onChange={(e) => setQ(e.target.value)} /></div>
                <Select className="input" value={selCat} onChange={(e) => setSelCat(e.target.value)}>
                  <option value="">全部类别</option>
                  {CATEGORIES.map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}
                </Select>
              </div>
            </div>
            {err && <Alert kind="error">{err}</Alert>}
            {filtered.length === 0 ? (
              <div className="arch-empty">
                <span className="arch-empty-ico"><Icon name="drive" size={26} /></span>
                <div className="fw600" style={{ marginTop: 10 }}>{files.length === 0 ? '文档库为空' : '当前筛选下没有文档'}</div>
                <div className="small muted" style={{ marginTop: 4 }}>上传文档后，可按目录、类别、标签与文档号检索与预览；更新文件会自动同步到关联知识库。</div>
                <button className="btn btn-primary" style={{ marginTop: 12 }} onClick={openUpload}><Icon name="upload" size={14} />上传文档</button>
              </div>
            ) : (
              <div className="table-wrap">
                <table className="table arch-table">
                  <thead><tr><th>文档号</th><th>文档名称</th><th>类别</th><th>所属目录</th><th>密级</th><th>大小</th><th>上传时间</th><th>操作</th></tr></thead>
                  <tbody>
                    {filtered.map((f) => (
                      <tr key={f.id} className={f.enabled === false ? 'arch-row-disabled' : ''}>
                        <td className="mono small nowrap" title={f.archive_no || '-'}>{f.archive_no || '-'}</td>
                        <td>
                          <div className="kn-doc-cell">
                            <span className="kn-file-ext">{extOf(f.filename)}</span>
                            <div className="arch-doc-body">
                              <div className="row" style={{ gap: 6, minWidth: 0 }}>
                                <button className="kn-doc-name" onClick={() => openPreview(f)} title="预览文档">{f.filename}</button>
                                <Badge tone="muted">v{f.version || 1}</Badge>
                                {(f.kb_refs || 0) > 0 && <Badge tone="info">知识库 {f.kb_refs}</Badge>}
                              </div>
                              {(f.tags?.length > 0 || f.description) && (
                                <div className="arch-doc-sub">
                                  {(f.tags || []).map((t) => <span key={t} className="arch-tag">{t}</span>)}
                                  {f.description && <span className="arch-doc-desc ellipsis" title={f.description}>{f.description}</span>}
                                </div>
                              )}
                            </div>
                          </div>
                        </td>
                        <td><span className="arch-cell">{f.category ? <Badge tone="info">{CAT_LABEL[f.category] || f.category}</Badge> : <span className="muted small">未分类</span>}</span></td>
                        <td className="small muted"><span className="arch-cell arch-cell-ellipsis" title={f.folder_id ? (f.folder_name || folderPath(f.folder_id)) : '未归档'}>{f.folder_id ? (f.folder_name || folderPath(f.folder_id)) : <span className="muted">未归档</span>}</span></td>
                        <td className="small"><span className="arch-cell">{CLS_LABEL[f.classification ?? 1] || '内部'}</span></td>
                        <td className="small muted nowrap"><span className="arch-cell">{fmtSize(f.size)}</span></td>
                        <td className="small muted nowrap" title={fmtTime(f.created_at)}><span className="arch-cell">{fmtTime(f.created_at).slice(0, 16)}</span></td>
                        <td className="actions-cell">
                          <div className="arch-actions">
                            <button className="btn btn-sm btn-primary" onClick={() => openPreview(f)}>预览</button>
                            <button className="btn btn-sm" onClick={() => setEditFile({ ...f, tagsText: (f.tags || []).join('，') })}>编辑</button>
                            <button className="btn btn-sm btn-icon" onClick={() => download(f)} title="下载" aria-label="下载"><Icon name="download" size={14} /></button>
                            <MoreMenu items={[
                              { label: '更新文件（新版本）', onClick: () => pickNewVersion(f) },
                              { label: '版本历史', onClick: () => openVersions(f) },
                              { label: '授权（跨部门/用户）', onClick: () => openGrants(f) },
                              { label: '删除', danger: true, onClick: () => del(f) },
                            ]} />
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </section>
      </div>

      {uploadOpen && (
        <Modal title="上传文档" onClose={() => setUploadOpen(false)} wide>
          {err && <><Alert kind="error">{err}</Alert><div style={{ height: 10 }} /></>}
          <div className="arch-upload-zone" onClick={() => fileRef.current?.click()} onDragOver={(e) => e.preventDefault()} onDrop={(e) => { e.preventDefault(); pickFile(e.dataTransfer.files?.[0]) }}>
            <input ref={fileRef} type="file" hidden onChange={(e) => { pickFile(e.target.files?.[0]); e.target.value = '' }} />
            {uploadForm.file ? (
              <div className="row" style={{ gap: 10, justifyContent: 'center' }}>
                <span className="kn-file-ext">{extOf(uploadForm.file.name)}</span>
                <div style={{ textAlign: 'left' }}><div className="fw600">{uploadForm.file.name}</div><div className="small muted">{fmtSize(uploadForm.file.size)} · 点击更换文件</div></div>
              </div>
            ) : (
              <><span className="arch-empty-ico"><Icon name="upload" size={22} /></span><div style={{ marginTop: 6 }}>点击或拖拽文件到此处（≤ 20MB）</div></>
            )}
          </div>
          <div className="form-row" style={{ marginTop: 14 }}>
            <Field label="所属目录"><Select className="input" value={uploadForm.folder_id} onChange={(e) => setUploadForm({ ...uploadForm, folder_id: e.target.value })}><option value="">未归档（不放入目录）</option>{folders.map((f) => <option key={f.id} value={f.id}>{folderPath(f.id)}</option>)}</Select></Field>
            <Field label="文档类别"><Select className="input" value={uploadForm.category} onChange={(e) => setUploadForm({ ...uploadForm, category: e.target.value })}>{CATEGORIES.map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}</Select></Field>
            <Field label="文档号" hint="留空自动生成"><input className="input mono" value={uploadForm.archive_no} onChange={(e) => setUploadForm({ ...uploadForm, archive_no: e.target.value })} placeholder="如 HT-2026-001" /></Field>
            <Field label="密级"><Select className="input" value={uploadForm.classification} onChange={(e) => setUploadForm({ ...uploadForm, classification: Number(e.target.value) })}>{[0, 1, 2, 3].map((n) => <option key={n} value={n}>{n} 级 · {CLS_LABEL[n]}</option>)}</Select></Field>
            <Field label="可见范围" hint="决定哪些员工/部门可见：部门可见仅本部门（可在编辑中追加跨部门授权）；不选默认按创建者所在部门">
              <Select className="input" value={uploadForm.visibility} onChange={(e) => setUploadForm({ ...uploadForm, visibility: e.target.value })}>
                <option value="">自动（有部门→本部门，否则全租户）</option>
                <option value="dept">本部门可见</option><option value="tenant">全租户可见</option><option value="private">仅自己可见</option><option value="space">所属空间可见</option>
              </Select>
            </Field>
          </div>
          <Field label="标签（逗号分隔）"><input className="input" value={uploadForm.tags} onChange={(e) => setUploadForm({ ...uploadForm, tags: e.target.value })} placeholder="如 采购, 2026年度, 已用印" /></Field>
          <Field label="文档说明"><textarea className="input" rows={2} value={uploadForm.description} onChange={(e) => setUploadForm({ ...uploadForm, description: e.target.value })} placeholder="简要说明文档内容、来源或保管期限" /></Field>
          <div className="modal-actions">
            <button className="btn" onClick={() => setUploadOpen(false)}>取消</button>
            <button className="btn btn-primary" onClick={submitUpload} disabled={busy || !uploadForm.file}>{busy ? '上传中...' : '确认上传'}</button>
          </div>
        </Modal>
      )}

      {editFile && (
        <Modal title="编辑文档信息" onClose={() => setEditFile(null)} wide>
          <div className="arch-edit-head"><span className="kn-file-ext">{extOf(editFile.filename)}</span><div><div className="fw600">{editFile.filename}</div><div className="small muted mono">{editFile.archive_no}</div></div></div>
          <div className="form-row">
            <Field label="所属目录"><Select className="input" value={editFile.folder_id || ''} onChange={(e) => setEditFile({ ...editFile, folder_id: e.target.value })}><option value="">未归档（不放入目录）</option>{folders.map((f) => <option key={f.id} value={f.id}>{folderPath(f.id)}</option>)}</Select></Field>
            <Field label="文档类别"><Select className="input" value={editFile.category || ''} onChange={(e) => setEditFile({ ...editFile, category: e.target.value })}><option value="">未分类</option>{CATEGORIES.map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}</Select></Field>
            <Field label="文档号"><input className="input mono" value={editFile.archive_no || ''} onChange={(e) => setEditFile({ ...editFile, archive_no: e.target.value })} /></Field>
            <Field label="密级"><Select className="input" value={editFile.classification ?? 1} onChange={(e) => setEditFile({ ...editFile, classification: Number(e.target.value) })}>{[0, 1, 2, 3].map((n) => <option key={n} value={n}>{n} 级 · {CLS_LABEL[n]}</option>)}</Select></Field>
            <Field label="可见范围"><Select className="input" value={editFile.visibility || 'tenant'} onChange={(e) => setEditFile({ ...editFile, visibility: e.target.value })}>
              <option value="dept">本部门可见</option><option value="tenant">全租户可见</option><option value="private">仅自己可见</option><option value="space">所属空间可见</option>
            </Select></Field>
          </div>
          <Field label="标签（逗号分隔）"><input className="input" value={editFile.tagsText || ''} onChange={(e) => setEditFile({ ...editFile, tagsText: e.target.value })} /></Field>
          <Field label="文档说明"><textarea className="input" rows={2} value={editFile.description || ''} onChange={(e) => setEditFile({ ...editFile, description: e.target.value })} /></Field>
          <label className="checkbox" style={{ marginBottom: 6 }}><input type="checkbox" checked={editFile.enabled !== false} onChange={(e) => setEditFile({ ...editFile, enabled: e.target.checked })} />启用该文档（停用后保留记录，并同步停用关联的知识库文档）</label>
          <div className="modal-actions">
            <button className="btn" onClick={() => setEditFile(null)}>取消</button>
            <button className="btn btn-primary" onClick={saveEdit} disabled={busy}>{busy ? '保存中...' : '保存'}</button>
          </div>
        </Modal>
      )}

      {folderModal && (
        <Modal title={folderModal.mode === 'create' ? '新建文档目录' : '编辑文档目录'} onClose={() => setFolderModal(null)}>
          <Field label="目录名称"><input className="input" autoFocus value={folderModal.name} onChange={(e) => setFolderModal({ ...folderModal, name: e.target.value })} placeholder="如 2026 年度采购合同" /></Field>
          <Field label="上级目录"><Select className="input" value={folderModal.parent_id || ''} onChange={(e) => setFolderModal({ ...folderModal, parent_id: e.target.value })}><option value="">根目录</option>{folders.filter((f) => f.id !== folderModal.id).map((f) => <option key={f.id} value={f.id}>{folderPath(f.id)}</option>)}</Select></Field>
          <Field label="默认类别"><Select className="input" value={folderModal.category || ''} onChange={(e) => setFolderModal({ ...folderModal, category: e.target.value })}><option value="">不指定</option>{CATEGORIES.map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}</Select></Field>
          <Field label="目录说明"><input className="input" value={folderModal.description} onChange={(e) => setFolderModal({ ...folderModal, description: e.target.value })} placeholder="说明归档范围与保管要求" /></Field>
          <div className="modal-actions">
            <button className="btn" onClick={() => setFolderModal(null)}>取消</button>
            <button className="btn btn-primary" onClick={saveFolder} disabled={busy}>{busy ? '保存中...' : '保存'}</button>
          </div>
        </Modal>
      )}

      {grantFile && (
        <Modal title={`文档授权 · ${grantFile.filename}`} onClose={() => setGrantFile(null)} wide>
          <div className="small muted" style={{ marginBottom: 10 }}>当前可见范围：{({ tenant: '全租户可见', dept: '本部门可见', private: '仅自己可见', space: '所属空间可见' })[grantFile.visibility] || grantFile.visibility || '-'}。下方可追加跨部门/按用户/按角色授权（带可选到期时间），授权即时生效。</div>
          <div className="table-wrap" style={{ marginBottom: 10 }}>
            <table className="table">
              <thead><tr><th>主体</th><th>说明</th><th>到期</th><th></th></tr></thead>
              <tbody>
                {grants.length === 0 && <tr><td colSpan={4} className="small muted">暂无额外授权</td></tr>}
                {grants.map((g) => (
                  <tr key={g.id}><td><Badge tone="info">{g.subject_type}</Badge></td><td>{g.subject_name || g.subject_id}</td><td className="small muted">{g.expires_at ? fmtTime(g.expires_at) : '长期'}</td><td><button className="btn btn-sm btn-danger" onClick={() => delGrant(g)}>撤销</button></td></tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="row" style={{ gap: 8, alignItems: 'flex-end', flexWrap: 'wrap' }}>
            <div style={{ width: 110 }}><Field label="主体类型"><Select className="input" value={gform.subject_type} onChange={(e) => setGform({ ...gform, subject_type: e.target.value, subject_id: '' })}><option value="dept">部门</option><option value="role">角色</option><option value="user">用户邮箱</option></Select></Field></div>
            <div style={{ flex: 1, minWidth: 160 }}><Field label="授权主体">
              {gform.subject_type === 'dept' ? (
                <Select className="input" value={gform.subject_id} onChange={(e) => setGform({ ...gform, subject_id: e.target.value })}><option value="">选择部门</option>{gdepts.map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}</Select>
              ) : gform.subject_type === 'role' ? (
                <Select className="input" value={gform.subject_id} onChange={(e) => setGform({ ...gform, subject_id: e.target.value })}><option value="">选择角色</option><option value="admin">admin</option><option value="editor">editor</option><option value="member">member</option><option value="viewer">viewer</option></Select>
              ) : (
                <input className="input" placeholder="user@company.com" value={gform.subject_id} onChange={(e) => setGform({ ...gform, subject_id: e.target.value })} />
              )}
            </Field></div>
            <div style={{ width: 150 }}><Field label="到期时间（可选）"><input className="input" type="date" value={gform.expires_at} onChange={(e) => setGform({ ...gform, expires_at: e.target.value })} /></Field></div>
            <button className="btn" onClick={addGrant}>添加授权</button>
          </div>
          <div className="modal-actions"><button className="btn btn-primary" onClick={() => setGrantFile(null)}>完成</button></div>
        </Modal>
      )}
      {verModal && (
        <Modal title={`版本历史 · ${verModal.file.filename}`} onClose={() => setVerModal(null)} wide>
          {verModal.err && <Alert kind="error">{verModal.err}</Alert>}
          <div className="row-between" style={{ marginBottom: 10 }}>
            <div className="small muted">每次更新文件都会生成新版本，并自动重新同步关联的知识库文档（重新解析、分块、生成向量）。</div>
            <button className="btn btn-sm btn-primary" disabled={verBusy} onClick={() => pickNewVersion(verModal.file)}><Icon name="upload" size={13} />{verBusy ? '处理中...' : '上传新版本'}</button>
          </div>
          {verModal.loading ? <div className="muted" style={{ padding: 12 }}>加载中...</div> : (
            <div className="table-wrap" style={{ marginBottom: 14 }}>
              <table className="table">
                <thead><tr><th>版本</th><th>文件名</th><th>大小</th><th>上传人</th><th>上传时间</th><th>操作</th></tr></thead>
                <tbody>
                  {verModal.versions.map((v) => (
                    <tr key={v.version}>
                      <td><Badge tone={v.current ? 'ok' : 'muted'}>v{v.version}{v.current ? ' · 当前' : ''}</Badge></td>
                      <td>{v.filename}</td>
                      <td className="small muted">{fmtSize(v.size)}</td>
                      <td className="small muted">{v.created_by || '-'}</td>
                      <td className="small muted nowrap">{fmtTime(v.created_at)}</td>
                      <td>{!v.current && <button className="btn btn-sm" disabled={verBusy} onClick={() => restoreVersion(verModal.file, v.version)}>回滚到此版本</button>}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <div className="card-title" style={{ margin: '4px 0 8px' }}>关联的知识库文档（{verModal.documents.length}）</div>
          {verModal.documents.length === 0 ? <div className="small muted">尚未被任何知识库引用。</div> : (
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>知识库</th><th>文档</th><th>索引状态</th><th>同步状态</th><th>已同步版本</th></tr></thead>
                <tbody>
                  {verModal.documents.map((d) => (
                    <tr key={d.id}>
                      <td>{d.dataset_name}</td>
                      <td className="small muted mono" title={d.id}>{String(d.id).slice(0, 8)}</td>
                      <td><StatusBadge status={d.status} />{d.enabled === false && <Badge tone="muted">已停用</Badge>}</td>
                      <td>
                        {d.sync_status === 'failed'
                          ? <Badge tone="danger">同步失败</Badge>
                          : d.sync_status === 'syncing' || d.sync_status === 'pending'
                            ? <Badge tone="warn">同步中</Badge>
                            : <Badge tone="ok">已同步</Badge>}
                        {d.sync_error && <div className="small" style={{ color: 'var(--danger)', marginTop: 2 }}>{d.sync_error}</div>}
                      </td>
                      <td className="small muted">v{d.drive_version || '-'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Modal>
      )}
      {preview && (
        <Modal title={`文档预览 · ${preview.file.filename}`} onClose={() => setPreview(null)} wide>
          <div className="arch-preview-meta">
            <span className="kn-file-ext">{extOf(preview.file.filename)}</span>
            <div style={{ minWidth: 0, flex: 1 }}>
              <div className="fw600">{preview.file.filename}</div>
              <div className="small muted">文档号 {preview.file.archive_no || '-'} · {CAT_LABEL[preview.file.category] || '未分类'} · {preview.file.folder_id ? folderPath(preview.file.folder_id) : '未归档'} · {CLS_LABEL[preview.file.classification ?? 1]} · 可见范围 {({ tenant: '全租户', dept: '本部门', private: '仅自己', space: '空间' })[preview.file.visibility] || preview.file.visibility || '-'} · {fmtSize(preview.file.size)} · {fmtTime(preview.file.created_at)}</div>
              {preview.file.description && <div className="small muted" style={{ marginTop: 2 }}>{preview.file.description}</div>}
            </div>
            <button className="btn btn-sm" onClick={() => download(preview.file)}><Icon name="download" size={13} />下载</button>
          </div>
          {preview.loading && <div className="muted" style={{ padding: 24 }}>正在解析文档内容...</div>}
          {preview.err && <Alert kind="error">{preview.err}</Alert>}
          {preview.data && (
            <>
              <div className="small muted" style={{ marginBottom: 6 }}>内容预览（共 {preview.data.chars} 字符）</div>
              <pre className="arch-preview-text">{preview.data.text || '（该文件暂不支持文本预览，请下载查看）'}</pre>
            </>
          )}
        </Modal>
      )}
    </div>
  )
}

function curCatLabel(v) {
  return v ? (CAT_LABEL[v] || v) : ''
}
