import { useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api, fmtTime, listOf } from '../api'
import { Alert, Badge, Field, Modal, StatusBadge, toast } from '../ui'

export default function Knowledge() {
  const qc = useQueryClient()
  const datasets = useQuery({ queryKey: ['datasets'], queryFn: () => api('/datasets'), refetchInterval: 3000 })
  const [sel, setSel] = useState(null)
  const [open, setOpen] = useState(false)
  const [err, setErr] = useState('')
  const [form, setForm] = useState({ name: '', description: '', classification: 1, embedding_model: '', strategy: 'general', max_chars: 800, shared: false })
  const fileRef = useRef(null)

  const docs = useQuery({ queryKey: ['docs', sel], queryFn: () => api(`/datasets/${sel}/documents`), enabled: !!sel, refetchInterval: (q) => (listOf(q.state.data).some((d) => ['pending', 'parsing', 'parsed', 'indexing'].includes(d.status)) ? 1200 : false) })
  const [docSel, setDocSel] = useState(null)
  const chunks = useQuery({ queryKey: ['chunks', docSel], queryFn: () => api(`/documents/${docSel}/chunks`), enabled: !!docSel })

  const [searchQ, setSearchQ] = useState('')
  const [searchDs, setSearchDs] = useState('')
  const [searchMode, setSearchMode] = useState('hybrid')
  const [searchRes, setSearchRes] = useState(null)
  const [searching, setSearching] = useState(false)

  const createDs = async (e) => {
    e.preventDefault(); setErr('')
    try {
      const ds = await api('/datasets', { method: 'POST', body: {
        name: form.name, description: form.description, classification: Number(form.classification),
        embedding_model: form.embedding_model, shared: form.shared,
        chunk_policy: { strategy: form.strategy, max_chars: Number(form.max_chars), overlap: 80 },
      } })
      toast('知识库已创建'); setOpen(false); setSel(ds.id)
      setForm({ name: '', description: '', classification: 1, embedding_model: '', strategy: 'general', max_chars: 800, shared: false })
      qc.invalidateQueries({ queryKey: ['datasets'] })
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
    try { await api(`/documents/${doc.id}`, { method: 'DELETE' }); qc.invalidateQueries({ queryKey: ['docs', sel] }); qc.invalidateQueries({ queryKey: ['datasets'] }) } catch (e) { toast(e.message, 'error') }
  }

  const search = async () => {
    if (!searchQ.trim()) return
    setSearching(true); setSearchRes(null)
    try {
      const body = { query: searchQ, mode: searchMode, top_k: 8 }
      if (searchDs) body.dataset_ids = [searchDs]
      const r = await api('/knowledge/search', { method: 'POST', body })
      setSearchRes(r)
    } catch (e) { toast(e.message, 'error') } finally { setSearching(false) }
  }

  const curDs = listOf(datasets.data).find((d) => d.id === sel)

  return (
    <div>
      <div className="page-head">
        <div><h1>知识库</h1><p>PG 单栈：pgvector + 中文全文 + RRF 混合检索，ACL 前置过滤；四种分块策略：通用 / parent-child / 表格 / Q&amp;A。</p></div>
        <button className="btn btn-primary" onClick={() => setOpen(true)}>新建知识库</button>
      </div>

      <div className="split" style={{ gridTemplateColumns: '300px minmax(0, 1fr)' }}>
        <div className="card">
          <div className="card-title">数据集（{listOf(datasets.data).length}）</div>
          {listOf(datasets.data).map((d) => (
            <button key={d.id} onClick={() => { setSel(d.id); setDocSel(null) }} style={{ width: '100%', textAlign: 'left', border: '1px solid ' + (sel === d.id ? '#93c5fd' : 'var(--line)'), background: sel === d.id ? '#eff6ff' : '#fff', borderRadius: 8, padding: 10, marginBottom: 8, cursor: 'pointer' }}>
              <div className="row-between"><b>{d.name}</b><Badge tone="info">{d.classification} 级</Badge></div>
              <div className="small muted">{d.doc_count} 文档 · {d.chunk_count} 分块{d.shared ? ' · 企业共享' : ''}</div>
            </button>
          ))}
          {listOf(datasets.data).length === 0 && <div className="empty">暂无知识库</div>}
        </div>

        <div className="stack">
          {!sel ? <div className="card"><div className="empty">选择左侧知识库查看文档与分块</div></div> : (
            <div className="card">
              <div className="row-between">
                <div>
                  <div className="card-title" style={{ marginBottom: 4 }}>{curDs?.name}</div>
                  <div className="small muted">{curDs?.description} · 嵌入模型：{curDs?.embedding_model || '未指定（使用默认/仅全文）'} · 空间：{curDs?.space_name}</div>
                </div>
                <div className="row">
                  <input ref={fileRef} type="file" style={{ display: 'none' }} onChange={(e) => { upload(e.target.files?.[0]); e.target.value = '' }} />
                  <button className="btn btn-primary" onClick={() => fileRef.current?.click()}>上传文档</button>
                </div>
              </div>
              <div style={{ height: 12 }} />
              {listOf(docs.data).length === 0 ? <div className="empty">还没有文档，支持 PDF / DOCX / XLSX / PPTX / HTML / Markdown / TXT</div> : (
                <div className="table-wrap">
                  <table className="table">
                    <thead><tr><th>文件名</th><th>大小</th><th>状态</th><th>页数</th><th>上传时间</th><th></th></tr></thead>
                    <tbody>
                      {listOf(docs.data).map((d) => (
                        <tr key={d.id}>
                          <td><button className="btn btn-ghost btn-sm" style={{ padding: 0, fontWeight: 600 }} onClick={() => setDocSel(d.id)}>{d.filename}</button>{d.error && <div className="small" style={{ color: 'var(--danger)' }}>{d.error}</div>}</td>
                          <td className="small">{(d.size / 1024).toFixed(1)} KB</td>
                          <td><StatusBadge status={d.status} /></td>
                          <td>{d.page_count || '-'}</td>
                          <td className="small muted">{fmtTime(d.created_at)}</td>
                          <td className="row" style={{ gap: 4 }}>
                            <button className="btn btn-sm" onClick={() => setDocSel(d.id)}>分块</button>
                            <button className="btn btn-sm btn-danger" onClick={() => delDoc(d)}>删除</button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
              {docSel && (
                <div style={{ marginTop: 14 }}>
                  <div className="card-title">分块预览（{listOf(chunks.data).length}）</div>
                  <div className="stack" style={{ maxHeight: 360, overflowY: 'auto' }}>
                    {listOf(chunks.data).map((c) => (
                      <div key={c.id} className="card" style={{ padding: 10 }}>
                        <div className="small muted">#{c.seq} · 第 {c.page_from}-{c.page_to} 页</div>
                        <div style={{ whiteSpace: 'pre-wrap', marginTop: 4, fontSize: 14 }}>{c.text}</div>
                      </div>
                    ))}
                  </div>
                </div>
              )}
            </div>
          )}

          <div className="card">
            <div className="card-title">召回测试</div>
            <div className="row">
              <input className="input" style={{ flex: 1, minWidth: 200 }} placeholder="输入问题，例如：报销流程是什么？" value={searchQ} onChange={(e) => setSearchQ(e.target.value)} onKeyDown={(e) => e.key === 'Enter' && search()} />
              <select className="input" style={{ maxWidth: 200 }} value={searchDs} onChange={(e) => setSearchDs(e.target.value)}>
                <option value="">全部可访问数据集</option>
                {listOf(datasets.data).map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}
              </select>
              <select className="input" style={{ maxWidth: 120 }} value={searchMode} onChange={(e) => setSearchMode(e.target.value)}>
                <option value="hybrid">混合</option><option value="keyword">全文</option><option value="vector">向量</option>
              </select>
              <button className="btn btn-primary" onClick={search} disabled={searching}>{searching ? '检索中...' : '召回测试'}</button>
            </div>
            {searchRes && (
              <div className="stack" style={{ marginTop: 12 }}>
                <div className="small muted">耗时 {searchRes.latency_ms} ms · 模式 {searchRes.mode} {searchRes.degraded ? `· 降级：${searchRes.degraded}` : ''}</div>
                {searchRes.hits.length === 0 && <Alert kind="warn">没有召回结果</Alert>}
                {searchRes.hits.map((h, i) => (
                  <div key={h.chunk_id} className="card" style={{ padding: 12 }}>
                    <div className="row-between"><b>[{i + 1}] {h.filename}</b><span className="small muted">第 {h.page_from} 页 · 分数 {h.score.toFixed(4)}</span></div>
                    <div style={{ marginTop: 6, whiteSpace: 'pre-wrap' }}>{h.quote}</div>
                  </div>
                ))}
              </div>
            )}
          </div>
        </div>
      </div>

      {open && (
        <Modal title="新建知识库" onClose={() => setOpen(false)}>
          {err && <Alert kind="error">{err}</Alert>}
          <Field label="名称"><input className="input" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></Field>
          <Field label="描述"><input className="input" value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} /></Field>
          <div className="form-row">
            <Field label="密级（0 公开 / 1 内部 / 2 敏感 / 3 核心）">
              <select className="input" value={form.classification} onChange={(e) => setForm({ ...form, classification: e.target.value })}>
                {[0, 1, 2, 3].map((n) => <option key={n} value={n}>{n}</option>)}
              </select>
            </Field>
            <Field label="嵌入模型（可选）" hint="留空则使用默认 embedding，未配置时仅全文检索"><input className="input" value={form.embedding_model} onChange={(e) => setForm({ ...form, embedding_model: e.target.value })} placeholder="如 mock-embed" /></Field>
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
          <div className="modal-actions"><button className="btn" onClick={() => setOpen(false)}>取消</button><button className="btn btn-primary" onClick={createDs}>创建</button></div>
        </Modal>
      )}
    </div>
  )
}
