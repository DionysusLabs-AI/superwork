import { useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api, fmtTime, listOf } from '../api'
import { Alert, Badge, Field, Modal, StatusBadge, toast } from '../ui'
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
  const [form, setForm] = useState({ name: '', description: '', classification: 1, embedding_model: '', strategy: 'general', max_chars: 800, shared: false })
  const fileRef = useRef(null)

  const docsQ = useQuery({
    queryKey: ['docs', sel], queryFn: () => api(`/datasets/${sel}/documents`), enabled: !!sel,
    refetchInterval: (q) => (listOf(q.state.data).some((d) => ['pending', 'parsing', 'parsed', 'indexing'].includes(d.status)) ? 1200 : false),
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
        embedding_model: form.embedding_model, shared: form.shared,
        chunk_policy: { strategy: form.strategy, max_chars: Number(form.max_chars), overlap: 80 },
      } })
      toast('知识库已创建'); setOpen(false)
      setForm({ name: '', description: '', classification: 1, embedding_model: '', strategy: 'general', max_chars: 800, shared: false })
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
      toast(r.deduplicated ? '文档已存在（按 sha256 去重）' : '已上传，开始解析入库')
      qc.invalidateQueries({ queryKey: ['docs', sel] })
      qc.invalidateQueries({ queryKey: ['datasets'] })
    } catch (e) { toast(e.message, 'error') }
  }

  const delDoc = async (doc) => {
    if (!confirm(`确认删除文档 ${doc.filename}？`)) return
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

  const createModal = open && (
    <Modal title="新建知识库" onClose={() => setOpen(false)}>
      {err && <Alert kind="error">{err}</Alert>}
      <Field label="知识库名称"><input className="input" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="如 制度知识库 / 产品手册" autoFocus /></Field>
      <Field label="描述"><input className="input" value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} placeholder="简要说明包含的资料范围" /></Field>
      <div className="form-row">
        <Field label="密级" hint="0 公开 / 1 内部 / 2 敏感 / 3 核心">
          <select className="input" value={form.classification} onChange={(e) => setForm({ ...form, classification: e.target.value })}>
            {[0, 1, 2, 3].map((n) => <option key={n} value={n}>{n} 级</option>)}
          </select>
        </Field>
        <Field label="嵌入模型（可选）" hint="留空使用默认 embedding，未配置时仅全文检索"><input className="input" value={form.embedding_model} onChange={(e) => setForm({ ...form, embedding_model: e.target.value })} placeholder="如 mock-embed" /></Field>
      </div>
      <div className="form-row">
        <Field label="分块策略">
          <select className="input" value={form.strategy} onChange={(e) => setForm({ ...form, strategy: e.target.value })}>
            <option value="general">通用（general）</option><option value="parent_child">父子分块（parent_child）</option><option value="table">表格（table）</option><option value="qa">Q&amp;A</option>
          </select>
        </Field>
        <Field label="最大分块字符数"><input className="input" type="number" value={form.max_chars} onChange={(e) => setForm({ ...form, max_chars: e.target.value })} /></Field>
        <Field label="企业共享"><select className="input" value={String(form.shared)} onChange={(e) => setForm({ ...form, shared: e.target.value === 'true' })}><option value="false">否（仅所属空间）</option><option value="true">是（租户内共享）</option></select></Field>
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
              </div>
              <div className="small muted" style={{ marginTop: 4 }}>{curDs.description || '暂无描述'}</div>
            </div>
          </div>
          <div className="row" style={{ flexShrink: 0 }}>
            <input ref={fileRef} type="file" style={{ display: 'none' }} onChange={(e) => { upload(e.target.files?.[0]); e.target.value = '' }} />
            <button className="btn" onClick={() => setTab('recall')}><Icon name="search" size={14} />召回测试</button>
            <button className="btn btn-primary" onClick={() => fileRef.current?.click()}><Icon name="upload" size={14} />上传文档</button>
          </div>
        </div>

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
                <div className="kn-empty-desc">上传企业制度、产品手册或合同范本，系统会自动解析、分块并建立混合索引。</div>
                <button className="btn btn-primary" onClick={() => fileRef.current?.click()}><Icon name="upload" size={14} />上传第一份文档</button>
              </div>
            ) : (
              <div className="table-wrap">
                <table className="table kn-doc-table">
                  <thead><tr><th>文档名称</th><th>状态</th><th>页数</th><th>大小</th><th>上传时间</th><th style={{ width: 150 }}>操作</th></tr></thead>
                  <tbody>
                    {docsFiltered.map((d) => (
                      <tr key={d.id}>
                        <td>
                          <div className="kn-doc-cell">
                            <span className="kn-file-ext">{fileExt(d.filename)}</span>
                            <div style={{ minWidth: 0 }}>
                              <button className="kn-doc-name" onClick={() => setPreviewDoc(d)} title="查看分块">{d.filename}</button>
                              {d.error && <div className="small" style={{ color: 'var(--danger)', marginTop: 2 }}>{d.error}</div>}
                            </div>
                          </div>
                        </td>
                        <td><StatusBadge status={d.status} /></td>
                        <td className="small">{d.page_count || '-'}</td>
                        <td className="small muted nowrap">{fmtSize(d.size)}</td>
                        <td className="small muted nowrap">{fmtTime(d.created_at)}</td>
                        <td className="actions-cell">
                          <button className="btn btn-sm" onClick={() => setPreviewDoc(d)}>分块</button>{' '}
                          <button className="btn btn-sm btn-danger" onClick={() => delDoc(d)}>删除</button>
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
                <select className="input kn-recall-ds" value={searchDs} onChange={(e) => setSearchDs(e.target.value)}>
                  <option value="all">全部可访问知识库</option>
                  {datasets.map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}
                </select>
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

        {previewDoc && (
          <Modal title={`分块预览 · ${previewDoc.filename}`} onClose={() => setPreviewDoc(null)} wide>
            <div className="row-between" style={{ marginBottom: 10 }}>
              <div className="small muted">状态 <StatusBadge status={previewDoc.status} /> · {previewDoc.page_count || 0} 页 · {fmtSize(previewDoc.size)}</div>
              <span className="small muted">共 {chunks.length} 个分块</span>
            </div>
            {chunksQ.isLoading ? <div className="muted">加载分块...</div> : chunks.length === 0 ? <div className="empty">暂无分块（文档可能尚未解析完成）</div> : (
              <div className="kn-chunk-list">
                {chunks.map((c) => (
                  <div key={c.id} className="kn-chunk">
                    <div className="kn-chunk-head"><span>#{c.seq}</span><span>第 {c.page_from}-{c.page_to} 页</span></div>
                    <div className="kn-chunk-text">{c.text}</div>
                  </div>
                ))}
              </div>
            )}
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
              <thead><tr><th>知识库</th><th>规模</th><th>嵌入模型</th><th>所属空间</th><th>更新时间</th><th style={{ width: 100 }}>操作</th></tr></thead>
              <tbody>
                {list.map((d) => (
                  <tr key={d.id} className="kn-row" onClick={() => openDs(d)}>
                    <td>
                      <div className="kn-doc-cell">
                        <span className="kn-ico"><Icon name="knowledge" size={16} /></span>
                        <div style={{ minWidth: 0 }}>
                          <div className="row" style={{ gap: 6 }}>
                            <span className="kn-name">{d.name}</span>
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
                      <button className="btn btn-sm btn-primary" onClick={() => openDs(d)}>进入</button>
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
