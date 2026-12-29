import { useEffect, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api, fmtTime, listOf } from '../api'
import { Alert, Badge, Field, Json, Modal, StatusBadge, toast, Select, MoreMenu } from '../ui'
import Icon from '../icons'

function useRefresh(keys) {
  const qc = useQueryClient()
  return () => keys.forEach((k) => qc.invalidateQueries({ queryKey: [k] }))
}

export function Skills() {
  const skills = useQuery({ queryKey: ['callables', 'skill'], queryFn: () => api('/callables?kind=skill') })
  const [editSk, setEditSk] = useState(null)
  const openEditSk = (sk) => {
    let sp = {}
    try { sp = typeof sk.spec === 'string' ? JSON.parse(sk.spec) : (sk.spec || {}) } catch { /* ignore */ }
    setEditSk({ id: sk.id, key: sk.key, title: sk.title || sk.key, description: sk.description || '', instruction: sp.instruction || '', category: sp.category || '', triggers: (sp.triggers || []).join('，') })
  }
  const saveSk = async () => {
    if (!editSk) return
    try {
      await api(`/skills/${editSk.id}`, { method: 'PATCH', body: { title: editSk.title, description: editSk.description, instruction: editSk.instruction, category: editSk.category, triggers: editSk.triggers.split(/[,，]/).map((t) => t.trim()).filter(Boolean) } })
      toast('技能已保存并发布新版本'); setEditSk(null); refresh()
    } catch (e) { toast(e.message, 'error') }
  }
  const delSk = async (sk) => {
    if (!confirm(`确认删除技能「${sk.title || sk.key}」？删除后引用该技能的应用将无法调用。`)) return
    try { await api(`/skills/${sk.id}`, { method: 'DELETE' }); toast('技能已删除'); refresh() } catch (e) { toast(e.message, 'error') }
  }
  const [open, setOpen] = useState(false)
  const [content, setContent] = useState('---\nname: contract-summary\ndescription: 合同要点摘要技能\n---\n\n# 合同摘要\n1. 提取当事人、金额、期限、违约责任\n2. 按风险等级标注\n')
  const [err, setErr] = useState('')
  const refresh = useRefresh(['callables', 'skill'])
  const submit = async () => {
    setErr('')
    try {
      await api('/skills/import-md', { method: 'POST', body: { content } })
      toast('SKILL.md 已导入并发布'); setOpen(false); refresh()
    } catch (e) { setErr(e.message) }
  }
  return (
    <div>
      <div className="page-head">
        <div><h1>Skills</h1><p>原子能力（技能）资源：支持 SKILL.md 导入、版本化与发布。</p></div>
        <button className="btn btn-primary" onClick={() => setOpen(true)}>导入 SKILL.md</button>
      </div>
      <div className="card">
        {listOf(skills.data).length === 0 ? <div className="empty">暂无技能，点击右上角导入 SKILL.md</div> : (
          <div className="table-wrap"><table className="table">
            <thead><tr><th>名称</th><th>标识</th><th>当前版本</th><th>描述</th><th>更新时间</th><th>操作</th></tr></thead>
            <tbody>{listOf(skills.data).map((s) => (
              <tr key={s.id}><td><b>{s.title || s.key}</b></td><td className="mono small">{s.ref}</td><td><Badge tone={s.current_version ? 'ok' : 'warn'}>v{s.current_version}</Badge></td><td>{s.description}</td><td className="small muted">{fmtTime(s.updated_at)}</td>
                <td><MoreMenu items={[{ label: '编辑', onClick: () => openEditSk(s) }, { label: '删除', danger: true, onClick: () => delSk(s) }]} /></td></tr>
            ))}</tbody>
          </table></div>
        )}
      </div>
      {editSk && (
        <Modal title={`编辑技能 · ${editSk.key}`} onClose={() => setEditSk(null)} wide>
          <div className="form-row">
            <Field label="名称"><input className="input" value={editSk.title} onChange={(e) => setEditSk({ ...editSk, title: e.target.value })} /></Field>
            <Field label="分类"><input className="input" value={editSk.category} onChange={(e) => setEditSk({ ...editSk, category: e.target.value })} placeholder="data / office / viz…" /></Field>
          </div>
          <Field label="描述"><input className="input" value={editSk.description} onChange={(e) => setEditSk({ ...editSk, description: e.target.value })} /></Field>
          <Field label="触发词（逗号分隔）"><input className="input" value={editSk.triggers} onChange={(e) => setEditSk({ ...editSk, triggers: e.target.value })} placeholder="表格, excel, 统计" /></Field>
          <Field label="技能指令（注入系统提示的步骤说明）"><textarea className="input mono" rows={8} value={editSk.instruction} onChange={(e) => setEditSk({ ...editSk, instruction: e.target.value })} /></Field>
          <div className="modal-actions"><button className="btn" onClick={() => setEditSk(null)}>取消</button><button className="btn btn-primary" onClick={saveSk}>保存并发布新版本</button></div>
        </Modal>
      )}
      {open && (
        <Modal title="导入 SKILL.md" onClose={() => setOpen(false)} wide>
          {err && <Alert kind="error">{err}</Alert>}
          <Field label="SKILL.md 内容" hint="front matter 需要 name 与 description"><textarea className="input mono" rows={12} value={content} onChange={(e) => setContent(e.target.value)} /></Field>
          <div className="modal-actions"><button className="btn" onClick={() => setOpen(false)}>取消</button><button className="btn btn-primary" onClick={submit}>导入并发布</button></div>
        </Modal>
      )}
    </div>
  )
}

export function Tools() {
  const tools = useQuery({ queryKey: ['tools'], queryFn: () => api('/tools') })
  const [editTool, setEditTool] = useState(null)
  const [modal, setModal] = useState(null)
  const [err, setErr] = useState('')
  const [oas, setOas] = useState('{\n  "openapi": "3.0.0",\n  "info": {"title": "订单系统"},\n  "servers": [{"url": "http://host.docker.internal:9100"}],\n  "paths": {\n    "/orders/{order_id}": {\n      "get": {\n        "operationId": "getOrder",\n        "summary": "查询订单",\n        "parameters": [{"name": "order_id", "in": "path", "required": true, "schema": {"type": "string"}}],\n        "responses": {"200": {"description": "ok"}}\n      }\n    }\n  }\n}')
  const [oasForm, setOasForm] = useState({ base_url: '', prefix: '', effect: 'read', approval: 'none' })
  const [mcpForm, setMcpForm] = useState({ server_url: 'http://host.docker.internal:9101/mcp', prefix: 'mcp', effect: 'read', approval: 'none' })
  const refresh = useRefresh(['tools'])
  const openEditTool = (t) => {
    let inputSchema = '{}'
    try { inputSchema = JSON.stringify(t.spec?.input_schema || {}, null, 2) } catch { /* ignore */ }
    setEditTool({ id: t.id, key: t.key, ref: t.ref, description: t.description || '', effect: t.effect || 'read', approval: t.approval || 'none', input_schema_text: inputSchema, source: t.source || 'http', version: t.current_version, mcp_declaration: t.mcp_declaration, err: '' })
  }
  const saveTool = async () => {
    if (!editTool) return
    let inputSchema
    try { inputSchema = JSON.parse(editTool.input_schema_text || '{}') } catch { setEditTool({ ...editTool, err: '输入参数 Schema 不是合法 JSON' }); return }
    try {
      await api(`/tools/${editTool.id}`, { method: 'PATCH', body: { description: editTool.description, effect: editTool.effect, approval: editTool.approval, input_schema: inputSchema } })
      toast('工具已保存并发布新版本'); setEditTool(null); refresh()
    } catch (e) { setEditTool({ ...editTool, err: e.message }) }
  }
  const delTool = async (t) => {
    if (!confirm(`确认删除工具 ${t.ref}？引用它的应用/工作流将调用失败。`)) return
    try { await api(`/tools/${t.id}`, { method: 'DELETE' }); toast('工具已删除'); setEditTool(null); refresh() } catch (e) { toast(e.message, 'error') }
  }
  const importOas = async () => {
    setErr('')
    try {
      const doc = JSON.parse(oas)
      const r = await api('/tools/import-openapi', { method: 'POST', body: { document: doc, ...oasForm } })
      toast(`已导入 ${r.count} 个工具`); setModal(null); refresh()
    } catch (e) { setErr(e.message) }
  }
  const connectMcp = async () => {
    setErr('')
    try {
      const r = await api('/tools/mcp/connect', { method: 'POST', body: mcpForm })
      toast(`已接入 ${r.count} 个 MCP 工具`); setModal(null); refresh()
    } catch (e) { setErr(e.message) }
  }
  return (
    <div>
      <div className="page-head">
        <div><h1>连接器与工具</h1><p>OpenAPI 3 导入 / MCP 接入；风险分级 read · compute · write，写操作强制审批，带限流/熔断/人工深链。</p></div>
        <div className="row">
          <button className="btn" onClick={() => { setErr(''); setModal('mcp') }}>接入 MCP</button>
          <button className="btn btn-primary" onClick={() => { setErr(''); setModal('oas') }}>导入 OpenAPI</button>
        </div>
      </div>
      <div className="grid grid-2">
        {listOf(tools.data).map((t) => (
          <div key={t.id} className="card res-card">
            <div className="res-card-head">
              <div style={{ minWidth: 0 }}>
                <b className="res-card-title mono ellipsis" title={t.ref}>{t.ref}</b>
                <div className="res-card-tags">
                  <Badge tone={t.effect === 'write' ? 'warn' : 'muted'}>{t.effect || 'read'}</Badge>
                  <Badge tone="info">{t.source || 'http'}</Badge>
                  <Badge tone="muted">审批 {t.approval || 'none'}</Badge>
                  <Badge tone="muted">v{t.current_version}</Badge>
                </div>
              </div>
              <button type="button" className="res-gear" onClick={() => openEditTool(t)} title="工具设置" aria-label="工具设置"><Icon name="settings" size={16} /></button>
            </div>
            <div className="small muted res-card-sub">{t.description || '无描述'}</div>
          </div>
        ))}
      </div>
      {listOf(tools.data).length === 0 && <div className="card"><div className="empty">暂无工具</div></div>}

      {editTool && (
        <Modal title={`工具设置 · ${editTool.ref}`} onClose={() => setEditTool(null)} wide>
          {editTool.err && <Alert kind="error">{editTool.err}</Alert>}
          <div className="res-kv">
            <span><em>标识</em><code>{editTool.ref}</code></span>
            <span><em>来源</em>{editTool.source}</span>
            <span><em>当前版本</em>v{editTool.version}</span>
          </div>
          <Field label="说明"><input className="input" value={editTool.description} onChange={(e) => setEditTool({ ...editTool, description: e.target.value })} /></Field>
          <div className="form-row">
            <Field label="风险分级" hint="write 分级调用前强制审批">
              <Select className="input" value={editTool.effect} onChange={(e) => setEditTool({ ...editTool, effect: e.target.value })}>
                <option value="read">read</option><option value="compute">compute</option><option value="write">write（强制审批）</option>
              </Select>
            </Field>
            <Field label="审批策略">
              <Select className="input" value={editTool.approval} onChange={(e) => setEditTool({ ...editTool, approval: e.target.value })}>
                <option value="none">none</option><option value="risk_based">risk_based</option><option value="always">always</option>
              </Select>
            </Field>
          </div>
          <Field label="输入参数 Schema（JSON Schema）" hint="模型调用该工具时校验入参；修改后发布为新版本"><textarea className="input mono" rows={8} value={editTool.input_schema_text} onChange={(e) => setEditTool({ ...editTool, input_schema_text: e.target.value })} /></Field>
          {editTool.mcp_declaration && (
            <details>
              <summary className="small" style={{ cursor: 'pointer' }}>MCP 声明（只读）</summary>
              <pre className="code" style={{ marginTop: 6, maxHeight: 200 }}>{JSON.stringify(editTool.mcp_declaration, null, 2)}</pre>
            </details>
          )}
          <div className="modal-actions">
            <button type="button" className="btn btn-danger" onClick={() => delTool(editTool)}>删除工具</button>
            <span style={{ flex: 1 }} />
            <button className="btn" onClick={() => setEditTool(null)}>取消</button>
            <button className="btn btn-primary" onClick={saveTool}>保存并发布新版本</button>
          </div>
        </Modal>
      )}
      {modal === 'oas' && (
        <Modal title="导入 OpenAPI 3" onClose={() => setModal(null)} wide>
          {err && <Alert kind="error">{err}</Alert>}
          <div className="form-row">
            <Field label="Base URL（可选，覆盖 servers）"><input className="input" value={oasForm.base_url} onChange={(e) => setOasForm({ ...oasForm, base_url: e.target.value })} /></Field>
            <Field label="工具前缀"><input className="input" value={oasForm.prefix} onChange={(e) => setOasForm({ ...oasForm, prefix: e.target.value })} placeholder="如 erp" /></Field>
            <Field label="风险分级">
              <Select className="input" value={oasForm.effect} onChange={(e) => setOasForm({ ...oasForm, effect: e.target.value })}>
                <option value="read">read</option><option value="compute">compute</option><option value="write">write（强制审批）</option>
              </Select>
            </Field>
          </div>
          <Field label="OpenAPI JSON"><textarea className="input mono" rows={14} value={oas} onChange={(e) => setOas(e.target.value)} /></Field>
          <div className="modal-actions"><button className="btn" onClick={() => setModal(null)}>取消</button><button className="btn btn-primary" onClick={importOas}>导入</button></div>
        </Modal>
      )}
      {modal === 'mcp' && (
        <Modal title="接入 MCP 服务" onClose={() => setModal(null)}>
          {err && <Alert kind="error">{err}</Alert>}
          <Field label="MCP 服务地址（需在 HTTP_ALLOWLIST 白名单内）"><input className="input" value={mcpForm.server_url} onChange={(e) => setMcpForm({ ...mcpForm, server_url: e.target.value })} /></Field>
          <div className="form-row">
            <Field label="前缀"><input className="input" value={mcpForm.prefix} onChange={(e) => setMcpForm({ ...mcpForm, prefix: e.target.value })} /></Field>
            <Field label="风险分级">
              <Select className="input" value={mcpForm.effect} onChange={(e) => setMcpForm({ ...mcpForm, effect: e.target.value })}>
                <option value="read">read</option><option value="compute">compute</option><option value="write">write</option>
              </Select>
            </Field>
          </div>
          <div className="modal-actions"><button className="btn" onClick={() => setModal(null)}>取消</button><button className="btn btn-primary" onClick={connectMcp}>连接并导入</button></div>
        </Modal>
      )}
    </div>
  )
}

const MODEL_TYPE_LABEL = { chat: '对话 chat', embedding: '向量 embedding', rerank: '重排 rerank', multimodal: '多模态 multimodal', parse: '解析 parse', ocr: 'OCR' }

export function Models() {
  const providers = useQuery({ queryKey: ['providers'], queryFn: () => api('/model-providers') })
  const [open, setOpen] = useState(false)
  const [editId, setEditId] = useState('')
  const [err, setErr] = useState('')
  const [tests, setTests] = useState({})
  const [form, setForm] = useState({ key: '', name: '', kind: 'openai_compatible', base_url: '', api_key: '', model: '', model_type: 'chat', is_default: false, features_text: '{\n  "tool_calling": true,\n  "json_mode": true\n}' })
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.value })
  const refresh = useRefresh(['providers'])
  const emptyForm = { key: '', name: '', kind: 'openai_compatible', base_url: '', api_key: '', model: '', model_type: 'chat', is_default: false, features_text: '{\n  "tool_calling": true,\n  "json_mode": true\n}' }
  const openCreate = () => { setErr(''); setTests({}); setEditId(''); setForm(emptyForm); setOpen(true) }
  const openEdit = (p) => {
    setErr(''); setTests({}); setEditId(p.id)
    setForm({ key: p.key, name: p.name || p.key, kind: p.kind || 'openai_compatible', base_url: p.base_url || '', api_key: '', model: p.model || '', model_type: p.model_type || 'chat', is_default: !!p.is_default, features_text: JSON.stringify(p.features || {}, null, 2) })
    setOpen(true)
  }
  const save = async () => {
    setErr('')
    let features = {}
    try { features = JSON.parse(form.features_text || '{}') } catch { setErr('附加参数 features 不是合法 JSON'); return }
    const body = { ...form, features, is_default: !!form.is_default }
    delete body.features_text
    try {
      if (editId) {
        delete body.key
        if (!body.api_key) delete body.api_key
        await api(`/model-providers/${editId}`, { method: 'PATCH', body })
        toast('模型配置已保存')
      } else {
        if (!body.key.trim() || !body.name.trim()) { setErr('标识 key 与名称不能为空'); return }
        await api('/model-providers', { method: 'POST', body })
        toast('模型已添加')
      }
      setOpen(false); refresh()
    } catch (e) { setErr(e.message) }
  }
  const test = async (id) => {
    try { const r = await api(`/model-providers/${id}/test`, { method: 'POST' }); setTests({ ...tests, [id]: r }) } catch (e) { setTests({ ...tests, [id]: { ok: false, error: e.message } }) }
  }
  const del = async () => {
    if (!editId) return
    if (!confirm(`确认删除模型 ${form.key}？删除后引用它的应用将无法调用。`)) return
    try { await api(`/model-providers/${editId}`, { method: 'DELETE' }); toast('模型已删除'); setOpen(false); refresh() } catch (e) { toast(e.message, 'error') }
  }
  const tRes = editId ? tests[editId] : null
  return (
    <div>
      <div className="page-head">
        <div><h1>模型</h1><p>不预置模型权重：OpenAI 兼容协议接入在线 API 或内网 vLLM；未配置时相关功能明确返回 E_MODEL_UNAVAILABLE。内置 mock 仅用于离线测试。</p></div>
        <button className="btn btn-primary" onClick={openCreate}>添加模型</button>
      </div>
      <div className="grid grid-2">
        {listOf(providers.data).map((p) => (
          <div key={p.id} className="card res-card">
            <div className="res-card-head">
              <div style={{ minWidth: 0 }}>
                <b className="res-card-title ellipsis" title={p.name || p.key}>{p.name || p.key}</b>
                <div className="res-card-tags">
                  <Badge tone={p.model_type === 'multimodal' ? 'ok' : 'info'}>{MODEL_TYPE_LABEL[p.model_type] || p.model_type}</Badge>
                  {p.is_default && <Badge tone="ok">默认</Badge>}
                  {p.has_api_key && <Badge tone="muted">已配置密钥</Badge>}
                </div>
              </div>
              <button type="button" className="res-gear" onClick={() => openEdit(p)} title="模型设置" aria-label="模型设置"><Icon name="settings" size={16} /></button>
            </div>
            <div className="small muted mono res-card-sub">{p.key} · {p.kind} · {p.model}{p.base_url ? ` · ${p.base_url}` : ''}</div>
          </div>
        ))}
      </div>
      {listOf(providers.data).length === 0 && <div className="card"><div className="empty">尚未配置任何模型。可先添加 mock 模型（离线测试），或接入 OpenAI 兼容服务。</div></div>}
      {open && (
        <Modal title={editId ? '模型设置' : '添加模型'} onClose={() => setOpen(false)} wide>
          {err && <Alert kind="error">{err}</Alert>}
          <div className="form-row">
            <Field label="标识 key"><input className="input" value={form.key} onChange={set('key')} disabled={!!editId} /></Field>
            <Field label="名称"><input className="input" value={form.name} onChange={set('name')} /></Field>
            <Field label="类型">
              <Select className="input" value={form.kind} onChange={set('kind')}>
                <option value="openai_compatible">openai_compatible</option><option value="vllm">vllm</option><option value="mock">mock（离线测试）</option>
              </Select>
            </Field>
          </div>
          <div className="form-row">
            <Field label="Base URL"><input className="input" value={form.base_url} onChange={set('base_url')} placeholder="如 http://vllm:8001/v1" disabled={form.kind === 'mock'} /></Field>
            <Field label="模型名"><input className="input" value={form.model} onChange={set('model')} placeholder="如 deepseek-chat / qwen2.5-32b" /></Field>
            <Field label="模型用途">
              <Select className="input" value={form.model_type} onChange={set('model_type')}>
                <option value="chat">对话 chat</option><option value="multimodal">多模态 multimodal（图片 / 音频 / 视频）</option><option value="embedding">向量 embedding</option><option value="rerank">重排 rerank</option><option value="parse">解析 parse</option><option value="ocr">OCR</option>
              </Select>
            </Field>
          </div>
          {form.model_type === 'multimodal' && (
            <Alert kind="info">多模态模型用于分析图片 / 音频 / 视频附件。请填写 OpenAI 兼容的 <code>/v1/chat/completions</code> 地址与模型名；设为默认后，对话中的媒体附件会自动调用该模型分析。</Alert>
          )}
          <div className="form-row">
            <Field label={editId ? 'API Key（留空表示不修改）' : 'API Key（可选，加密存储）'}><input className="input" type="password" value={form.api_key} onChange={(e) => setForm({ ...form, api_key: e.target.value })} /></Field>
            <Field label="设为默认"><Select className="input" value={String(form.is_default)} onChange={(e) => setForm({ ...form, is_default: e.target.value === 'true' })}><option value="true">是</option><option value="false">否</option></Select></Field>
          </div>
          <Field label="附加参数 features（JSON）" hint="如 tool_calling / json_mode / ctx_window 等能力声明"><textarea className="input mono" rows={4} value={form.features_text} onChange={(e) => setForm({ ...form, features_text: e.target.value })} /></Field>
          {tRes && <Alert kind={tRes.ok ? 'ok' : 'error'}>{tRes.ok ? `测试成功：${tRes.reply || ('dim=' + tRes.dim)}（${tRes.latency_ms}ms）` : `测试失败：${tRes.error}`}</Alert>}
          <div className="modal-actions">
            {editId && <button type="button" className="btn" onClick={() => test(editId)}>连接测试</button>}
            {editId && <button type="button" className="btn btn-danger" onClick={del}>删除模型</button>}
            {editId && <span style={{ flex: 1 }} />}
            <button className="btn" onClick={() => setOpen(false)}>取消</button>
            <button className="btn btn-primary" onClick={save}>{editId ? '保存' : '添加'}</button>
          </div>
        </Modal>
      )}
    </div>
  )
}

export function Memory() {
  const qc = useQueryClient()
  const stores = useQuery({ queryKey: ['memory'], queryFn: () => api('/memory-stores') })
  const [sel, setSel] = useState(null)
  const [open, setOpen] = useState(false)
  const [form, setForm] = useState({ name: '', scope: 'app', description: '' })
  const [content, setContent] = useState('')
  const [err, setErr] = useState('')
  const items = useQuery({ queryKey: ['memory-items', sel], queryFn: () => api(`/memory-stores/${sel}/items`), enabled: !!sel })
  const refresh = useRefresh(['memory', 'memory-items'])
  const storeList = listOf(stores.data)

  useEffect(() => {
    if (storeList.length > 0 && !sel) setSel(storeList[0].id)
    if (sel && storeList.length > 0 && !storeList.some((s) => s.id === sel)) setSel(storeList[0].id)
  }, [stores.data])

  const create = async () => {
    setErr('')
    if (!form.name.trim()) { setErr('请输入记忆库名称'); return }
    try {
      const r = await api('/memory-stores', { method: 'POST', body: form })
      setOpen(false); setForm({ name: '', scope: 'app', description: '' })
      await qc.invalidateQueries({ queryKey: ['memory'] })
      if (r?.id) setSel(r.id)
    } catch (e) { setErr(e.message) }
  }
  const addItem = async () => {
    if (!content.trim()) return
    try { await api(`/memory-stores/${sel}/items`, { method: 'POST', body: { content: content.trim() } }); setContent(''); refresh() } catch (e) { toast(e.message, 'error') }
  }
  const [storeEdit, setStoreEdit] = useState(null)
  const saveStoreEdit = async () => {
    if (!storeEdit) return
    if (!storeEdit.name.trim()) { toast('记忆库名称不能为空', 'error'); return }
    try {
      await api(`/memory-stores/${storeEdit.id}`, { method: 'PATCH', body: { name: storeEdit.name.trim(), description: storeEdit.description } })
      toast('记忆库已保存'); setStoreEdit(null); refresh()
    } catch (e) { toast(e.message, 'error') }
  }
  const deleteStoreEdit = async () => {
    if (!storeEdit) return
    const target = storeList.find((x) => x.id === storeEdit.id)
    if (!confirm(`确认删除记忆库「${storeEdit.name}」及其全部 ${target?.item_count ?? 0} 条记忆？删除不可恢复。`)) return
    try {
      await api(`/memory-stores/${storeEdit.id}`, { method: 'DELETE' })
      toast('记忆库已删除'); if (sel === storeEdit.id) setSel(null); setStoreEdit(null)
      qc.invalidateQueries({ queryKey: ['memory'] })
    } catch (e) { toast(e.message, 'error') }
  }
  const delItem = async (it) => {
    if (!confirm('确认删除这条记忆？')) return
    try { await api(`/memory-stores/${sel}/items/${it.id}`, { method: 'DELETE' }); refresh() } catch (e) { toast(e.message, 'error') }
  }
  const cur = storeList.find((s) => s.id === sel)
  const itemList = listOf(items.data)

  return (
    <div className="stack mem-page">
      <div className="page-head">
        <div>
          <h1>记忆库</h1>
          <p>用户级 / 应用级长期记忆资源：被应用引用后自动注入上下文，写入与读取均记录审计。</p>
        </div>
        <button className="btn btn-primary" onClick={() => { setErr(''); setOpen(true) }}><Icon name="plus" size={15} />新建记忆库</button>
      </div>

      <div className="mem-layout">
        <aside className="card mem-side">
          <div className="mem-side-head">
            <div className="card-title" style={{ margin: 0 }}>记忆库<span className="count">{storeList.length}</span></div>
          </div>
          <div className="mem-store-list">
            {storeList.map((s) => (
              <div key={s.id} className="mem-store-wrap">
                <button type="button" className={`mem-store ${sel === s.id ? 'active' : ''}`} onClick={() => setSel(s.id)}>
                  <span className="mem-store-ico"><Icon name="memory" size={17} /></span>
                  <span className="mem-store-main">
                    <span className="mem-store-name ellipsis">{s.name}</span>
                    <span className="mem-store-meta">{s.scope === 'user' ? '按用户隔离' : '应用共享'} · {s.item_count ?? 0} 条记忆</span>
                  </span>
                  <Icon name="chevronRight" size={14} className="mem-store-arrow" />
                </button>
                <button type="button" className="mem-store-gear" onClick={(e) => { e.stopPropagation(); setStoreEdit({ id: s.id, name: s.name, description: s.description || '', scope: s.scope }) }} title="记忆库设置" aria-label="记忆库设置"><Icon name="settings" size={14} /></button>
              </div>
            ))}
            {storeList.length === 0 && (
              <div className="mem-empty-side">
                <span className="mem-empty-ico"><Icon name="memory" size={26} /></span>
                <div className="fw600" style={{ marginTop: 10 }}>暂无记忆库</div>
                <div className="small muted" style={{ marginTop: 4 }}>点击右上角「新建记忆库」，沉淀可复用的长期记忆</div>
              </div>
            )}
          </div>
        </aside>

        <section className="card mem-main">
          {!cur ? (
            <div className="mem-empty-main">
              <span className="mem-empty-ico lg"><Icon name="memory" size={34} /></span>
              <div className="fw600" style={{ marginTop: 12 }}>选择左侧记忆库查看条目</div>
              <div className="small muted" style={{ marginTop: 4 }}>记忆库按应用共享或按用户隔离，最多可在应用编辑器中引用 20 个</div>
            </div>
          ) : (
            <>
              <div className="mem-main-head">
                <div style={{ minWidth: 0 }}>
                  <div className="mem-main-title">
                    <span className="ellipsis">{cur.name}</span>
                    <Badge tone="info">{cur.scope === 'user' ? '按用户隔离' : '应用共享'}</Badge>
                  </div>
                  <div className="small muted" style={{ marginTop: 4 }}>{cur.description || '长期记忆会作为背景上下文注入到引用它的应用中；每次读写均记录审计日志。'}</div>
                </div>
                <div className="row" style={{ gap: 8, flexShrink: 0 }}>
                  <span className="mem-count">{itemList.length} 条记忆</span>
                </div>
              </div>

              <div className="mem-composer">
                <textarea
                  className="input" rows={2}
                  placeholder="写入一条长期记忆，例如：该用户偏好简洁的分点回答，金额统一使用人民币…"
                  value={content} onChange={(e) => setContent(e.target.value)}
                  onKeyDown={(e) => { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) addItem() }}
                />
                <button className="btn btn-primary" onClick={addItem} disabled={!content.trim()}><Icon name="plus" size={14} />写入记忆</button>
              </div>

              <div className="mem-items">
                {items.isLoading && <div className="small muted" style={{ padding: 8 }}>加载中...</div>}
                {!items.isLoading && itemList.length === 0 && (
                  <div className="mem-empty-main" style={{ flex: 1 }}>
                    <span className="mem-empty-ico lg"><Icon name="memory" size={30} /></span>
                    <div className="fw600" style={{ marginTop: 12 }}>还没有记忆条目</div>
                    <div className="small muted" style={{ marginTop: 4 }}>在上方输入框写入第一条记忆，或让引用该记忆库的应用在对话中自动沉淀</div>
                  </div>
                )}
                {itemList.map((it, idx) => (
                  <div key={it.id} className="mem-item">
                    <span className="mem-item-no">{String(idx + 1).padStart(2, '0')}</span>
                    <div style={{ minWidth: 0, flex: 1 }}>
                      <div className="mem-item-text">{it.content}</div>
                      <div className="small muted" style={{ marginTop: 5 }}>{fmtTime(it.created_at)}</div>
                    </div>
                    <MoreMenu items={[{ label: '删除这条记忆', danger: true, onClick: () => delItem(it) }]} />
                  </div>
                ))}
              </div>
            </>
          )}
        </section>
      </div>

      {storeEdit && (
        <Modal title="记忆库设置" onClose={() => setStoreEdit(null)}>
          <div className="res-kv">
            <span><em>作用域</em>{storeEdit.scope === 'user' ? '按用户隔离' : '应用共享'}</span>
          </div>
          <Field label="名称"><input className="input" autoFocus value={storeEdit.name} onChange={(e) => setStoreEdit({ ...storeEdit, name: e.target.value })} /></Field>
          <Field label="描述"><textarea className="input" rows={3} value={storeEdit.description} onChange={(e) => setStoreEdit({ ...storeEdit, description: e.target.value })} placeholder="简要说明记忆库用途" /></Field>
          <div className="modal-actions">
            <button type="button" className="btn btn-danger" onClick={deleteStoreEdit}>删除记忆库</button>
            <span style={{ flex: 1 }} />
            <button className="btn" onClick={() => setStoreEdit(null)}>取消</button>
            <button className="btn btn-primary" onClick={saveStoreEdit}>保存</button>
          </div>
        </Modal>
      )}
      {open && (
        <Modal title="新建记忆库" onClose={() => setOpen(false)}>
          {err && <><Alert kind="error">{err}</Alert><div style={{ height: 12 }} /></>}
          <Field label="名称"><input className="input" autoFocus value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="如 客户偏好记忆" /></Field>
          <Field label="作用域" hint="应用共享：同一应用的所有用户共用；按用户隔离：每个用户维护自己的记忆">
            <Select className="input" value={form.scope} onChange={(e) => setForm({ ...form, scope: e.target.value })}><option value="app">应用共享</option><option value="user">按用户隔离</option></Select>
          </Field>
          <Field label="描述"><input className="input" value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} placeholder="简要说明记忆库用途" /></Field>
          <div className="modal-actions"><button className="btn" onClick={() => setOpen(false)}>取消</button><button className="btn btn-primary" onClick={create}>创建</button></div>
        </Modal>
      )}
    </div>
  )
}

export function Credentials() {
  const list = useQuery({ queryKey: ['credentials'], queryFn: () => api('/credentials') })
  const [open, setOpen] = useState(false)
  const [editId, setEditId] = useState('')
  const [form, setForm] = useState({ name: '', scope: 'custom', kind: 'api_key', secret: '' })
  const refresh = useRefresh(['credentials'])
  const openCreateCred = () => { setEditId(''); setForm({ name: '', scope: 'custom', kind: 'api_key', secret: '' }); setOpen(true) }
  const openEditCred = (c) => { setEditId(c.id); setForm({ name: c.name, scope: c.scope, kind: c.kind, secret: '' }); setOpen(true) }
  const create = async () => {
    try {
      if (editId) {
        const body = { name: form.name, scope: form.scope, kind: form.kind }
        if (form.secret) body.secret = form.secret
        await api(`/credentials/${editId}`, { method: 'PATCH', body })
        toast('凭证已更新')
      } else {
        await api('/credentials', { method: 'POST', body: form })
        toast('凭证已创建')
      }
      setOpen(false); setForm({ name: '', scope: 'custom', kind: 'api_key', secret: '' }); refresh()
    } catch (e) { toast(e.message, 'error') }
  }
  const del = async (c) => { try { await api(`/credentials/${c.id}`, { method: 'DELETE' }); refresh() } catch (e) { toast(e.message, 'error') } }
  return (
    <div>
      <div className="page-head"><div><h1>授权凭证</h1><p>AES-256-GCM 加密存储，执行时按需解密；被应用引用的凭证不可删除。</p></div><button className="btn btn-primary" onClick={openCreateCred}>新建凭证</button></div>
      <div className="card"><table className="table">
        <thead><tr><th>名称</th><th>作用域</th><th>类型</th><th>被引用</th><th>创建时间</th><th></th></tr></thead>
        <tbody>{listOf(list.data).map((c) => <tr key={c.id}><td><b>{c.name}</b></td><td><Badge tone="info">{c.scope}</Badge></td><td>{c.kind}</td><td>{c.ref_count}</td><td className="small muted">{fmtTime(c.created_at)}</td><td><MoreMenu items={[{ label: '编辑', onClick: () => openEditCred(c) }, { label: '删除', danger: true, onClick: () => del(c) }]} /></td></tr>)}</tbody>
      </table>{listOf(list.data).length === 0 && <div className="empty">暂无凭证</div>}</div>
      {open && <Modal title={editId ? '编辑凭证' : '新建凭证'} onClose={() => setOpen(false)}>
        <Field label="名称"><input className="input" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></Field>
        <div className="form-row">
          <Field label="作用域"><Select className="input" value={form.scope} onChange={(e) => setForm({ ...form, scope: e.target.value })}><option value="custom">自定义</option><option value="enterprise_shared">企业共享</option></Select></Field>
          <Field label="类型"><input className="input" value={form.kind} onChange={(e) => setForm({ ...form, kind: e.target.value })} /></Field>
        </div>
        <Field label={editId ? '密钥内容（留空表示不轮换）' : '密钥内容（不落日志）'}><input className="input" type="password" value={form.secret} onChange={(e) => setForm({ ...form, secret: e.target.value })} /></Field>
        <div className="modal-actions"><button className="btn" onClick={() => setOpen(false)}>取消</button><button className="btn btn-primary" onClick={create}>保存</button></div>
      </Modal>}
    </div>
  )
}

export function Prompts() {
  const list = useQuery({ queryKey: ['prompts'], queryFn: () => api('/prompts') })
  const [open, setOpen] = useState(false)
  const [editId, setEditId] = useState('')
  const [form, setForm] = useState({ key: '', name: '', content: '' })
  const refresh = useRefresh(['prompts'])
  const openCreatePrompt = () => { setEditId(''); setForm({ key: '', name: '', content: '' }); setOpen(true) }
  const openEditPrompt = (p) => { setEditId(p.id); setForm({ key: p.key, name: p.name || '', content: p.content || '' }); setOpen(true) }
  const create = async () => {
    try {
      if (editId) {
        await api(`/prompts/${editId}`, { method: 'PATCH', body: { name: form.name, content: form.content } })
        toast('提示词已保存为新版本')
      } else {
        await api('/prompts', { method: 'POST', body: { ...form, variables_schema: {} } })
        toast('提示词已创建')
      }
      setOpen(false); setForm({ key: '', name: '', content: '' }); refresh()
    } catch (e) { toast(e.message, 'error') }
  }
  const delPrompt = async (p) => {
    if (!confirm(`确认删除提示词「${p.name || p.key}」及其全部版本？`)) return
    try { await api(`/prompts/${p.id}`, { method: 'DELETE' }); toast('提示词已删除'); refresh() } catch (e) { toast(e.message, 'error') }
  }
  return (
    <div>
      <div className="page-head"><div><h1>提示词</h1><p>可复用提示词资源（版本化）。</p></div><button className="btn btn-primary" onClick={openCreatePrompt}>新建提示词</button></div>
      <div className="grid grid-2">
        {listOf(list.data).map((p) => <div key={p.id} className="card"><div className="row-between"><b>{p.name || p.key}</b><div className="row" style={{ gap: 6 }}><Badge tone="info">v{p.version}</Badge><MoreMenu items={[{ label: '编辑', onClick: () => openEditPrompt(p) }, { label: '删除', danger: true, onClick: () => delPrompt(p) }]} /></div></div><div className="small muted mono">{p.key}</div><pre className="code-light" style={{ marginTop: 8 }}>{p.content}</pre></div>)}
      </div>
      {listOf(list.data).length === 0 && <div className="card"><div className="empty">暂无提示词</div></div>}
      {open && <Modal title={editId ? '编辑提示词（保存为新版本）' : '新建提示词'} onClose={() => setOpen(false)}>
        <Field label="key"><input className="input" value={form.key} disabled={!!editId} onChange={(e) => setForm({ ...form, key: e.target.value })} /></Field>
        <Field label="名称"><input className="input" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></Field>
        <Field label="内容"><textarea className="input" rows={8} value={form.content} onChange={(e) => setForm({ ...form, content: e.target.value })} /></Field>
        <div className="modal-actions"><button className="btn" onClick={() => setOpen(false)}>取消</button><button className="btn btn-primary" onClick={create}>保存</button></div>
      </Modal>}
    </div>
  )
}
