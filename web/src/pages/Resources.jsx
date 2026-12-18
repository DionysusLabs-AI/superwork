import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api, fmtTime, listOf } from '../api'
import { Alert, Badge, Field, Json, Modal, StatusBadge, toast } from '../ui'

function useRefresh(keys) {
  const qc = useQueryClient()
  return () => keys.forEach((k) => qc.invalidateQueries({ queryKey: [k] }))
}

export function Skills() {
  const skills = useQuery({ queryKey: ['callables', 'skill'], queryFn: () => api('/callables?kind=skill') })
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
            <thead><tr><th>名称</th><th>标识</th><th>当前版本</th><th>描述</th><th>更新时间</th></tr></thead>
            <tbody>{listOf(skills.data).map((s) => (
              <tr key={s.id}><td><b>{s.title || s.key}</b></td><td className="mono small">{s.ref}</td><td><Badge tone={s.current_version ? 'ok' : 'warn'}>v{s.current_version}</Badge></td><td>{s.description}</td><td className="small muted">{fmtTime(s.updated_at)}</td></tr>
            ))}</tbody>
          </table></div>
        )}
      </div>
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
  const [modal, setModal] = useState(null)
  const [err, setErr] = useState('')
  const [oas, setOas] = useState('{\n  "openapi": "3.0.0",\n  "info": {"title": "订单系统"},\n  "servers": [{"url": "http://host.docker.internal:9100"}],\n  "paths": {\n    "/orders/{order_id}": {\n      "get": {\n        "operationId": "getOrder",\n        "summary": "查询订单",\n        "parameters": [{"name": "order_id", "in": "path", "required": true, "schema": {"type": "string"}}],\n        "responses": {"200": {"description": "ok"}}\n      }\n    }\n  }\n}')
  const [oasForm, setOasForm] = useState({ base_url: '', prefix: '', effect: 'read', approval: 'none' })
  const [mcpForm, setMcpForm] = useState({ server_url: 'http://host.docker.internal:9101/mcp', prefix: 'mcp', effect: 'read', approval: 'none' })
  const refresh = useRefresh(['tools'])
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
          <div key={t.id} className="card">
            <div className="row-between">
              <b className="mono">{t.ref}</b>
              <div className="row" style={{ gap: 6 }}>
                <Badge tone={t.effect === 'write' ? 'warn' : 'muted'}>{t.effect || 'read'}</Badge>
                <Badge tone="info">{t.source || 'http'}</Badge>
              </div>
            </div>
            <div className="small muted" style={{ margin: '6px 0' }}>{t.description || '无描述'}</div>
            <div className="row small"><span>审批策略：<b>{t.approval || 'none'}</b></span><span>v{t.current_version}</span></div>
            <details style={{ marginTop: 8 }}>
              <summary className="small" style={{ cursor: 'pointer' }}>MCP 声明</summary>
              <pre className="code" style={{ marginTop: 6, maxHeight: 200 }}>{JSON.stringify(t.mcp_declaration, null, 2)}</pre>
            </details>
          </div>
        ))}
      </div>
      {listOf(tools.data).length === 0 && <div className="card"><div className="empty">暂无工具</div></div>}

      {modal === 'oas' && (
        <Modal title="导入 OpenAPI 3" onClose={() => setModal(null)} wide>
          {err && <Alert kind="error">{err}</Alert>}
          <div className="form-row">
            <Field label="Base URL（可选，覆盖 servers）"><input className="input" value={oasForm.base_url} onChange={(e) => setOasForm({ ...oasForm, base_url: e.target.value })} /></Field>
            <Field label="工具前缀"><input className="input" value={oasForm.prefix} onChange={(e) => setOasForm({ ...oasForm, prefix: e.target.value })} placeholder="如 erp" /></Field>
            <Field label="风险分级">
              <select className="input" value={oasForm.effect} onChange={(e) => setOasForm({ ...oasForm, effect: e.target.value })}>
                <option value="read">read</option><option value="compute">compute</option><option value="write">write（强制审批）</option>
              </select>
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
              <select className="input" value={mcpForm.effect} onChange={(e) => setMcpForm({ ...mcpForm, effect: e.target.value })}>
                <option value="read">read</option><option value="compute">compute</option><option value="write">write</option>
              </select>
            </Field>
          </div>
          <div className="modal-actions"><button className="btn" onClick={() => setModal(null)}>取消</button><button className="btn btn-primary" onClick={connectMcp}>连接并导入</button></div>
        </Modal>
      )}
    </div>
  )
}

export function Models() {
  const providers = useQuery({ queryKey: ['providers'], queryFn: () => api('/model-providers') })
  const [open, setOpen] = useState(false)
  const [err, setErr] = useState('')
  const [tests, setTests] = useState({})
  const [form, setForm] = useState({ key: 'mock-chat', name: '离线 Mock 对话模型', kind: 'mock', base_url: '', api_key: '', model: 'mock-chat', model_type: 'chat', is_default: true, features: { tool_calling: true, json_mode: true, ctx_window: 32768 } })
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.value })
  const refresh = useRefresh(['providers'])
  const create = async (e) => {
    e.preventDefault(); setErr('')
    try {
      const body = { ...form, is_default: form.is_default, features: typeof form.features === 'string' ? JSON.parse(form.features) : form.features }
      await api('/model-providers', { method: 'POST', body })
      toast('模型已添加'); setOpen(false); refresh()
    } catch (e2) { setErr(e2.message) }
  }
  const test = async (p) => {
    try { const r = await api(`/model-providers/${p.id}/test`, { method: 'POST' }); setTests({ ...tests, [p.id]: r }) } catch (e) { setTests({ ...tests, [p.id]: { ok: false, error: e.message } }) }
  }
  const del = async (p) => {
    if (!confirm(`确认删除模型 ${p.key}？`)) return
    try { await api(`/model-providers/${p.id}`, { method: 'DELETE' }); refresh() } catch (e) { toast(e.message, 'error') }
  }
  return (
    <div>
      <div className="page-head">
        <div><h1>模型</h1><p>不预置模型权重：OpenAI 兼容协议接入在线 API 或内网 vLLM；未配置时相关功能明确返回 E_MODEL_UNAVAILABLE。内置 mock 仅用于离线测试。</p></div>
        <button className="btn btn-primary" onClick={() => setOpen(true)}>添加模型</button>
      </div>
      <div className="grid grid-2">
        {listOf(providers.data).map((p) => (
          <div key={p.id} className="card">
            <div className="row-between">
              <b>{p.name || p.key}</b>
              <div className="row" style={{ gap: 6 }}>
                <Badge tone="info">{p.model_type}</Badge>
                {p.is_default && <Badge tone="ok">默认</Badge>}
                {p.has_api_key && <Badge tone="muted">已配置密钥</Badge>}
              </div>
            </div>
            <div className="small muted mono" style={{ margin: '6px 0' }}>{p.key} · {p.kind} · {p.model} {p.base_url ? `· ${p.base_url}` : ''}</div>
            <div className="row" style={{ marginTop: 10 }}>
              <button className="btn btn-sm" onClick={() => test(p)}>连接测试</button>
              <button className="btn btn-sm btn-danger" onClick={() => del(p)}>删除</button>
            </div>
            {tests[p.id] && <Alert kind={tests[p.id].ok ? 'ok' : 'error'}>{tests[p.id].ok ? `测试成功：${tests[p.id].reply || ('dim=' + tests[p.id].dim)}（${tests[p.id].latency_ms}ms）` : `测试失败：${tests[p.id].error}`}</Alert>}
          </div>
        ))}
      </div>
      {listOf(providers.data).length === 0 && <div className="card"><div className="empty">尚未配置任何模型。可先添加 mock 模型（离线测试），或接入 OpenAI 兼容服务。</div></div>}
      {open && (
        <Modal title="添加模型" onClose={() => setOpen(false)} wide>
          {err && <Alert kind="error">{err}</Alert>}
          <div className="form-row">
            <Field label="标识 key"><input className="input" value={form.key} onChange={set('key')} /></Field>
            <Field label="名称"><input className="input" value={form.name} onChange={set('name')} /></Field>
            <Field label="类型">
              <select className="input" value={form.kind} onChange={set('kind')}>
                <option value="openai_compatible">openai_compatible</option><option value="vllm">vllm</option><option value="mock">mock（离线测试）</option>
              </select>
            </Field>
          </div>
          <div className="form-row">
            <Field label="Base URL"><input className="input" value={form.base_url} onChange={set('base_url')} placeholder="如 http://vllm:8001/v1" disabled={form.kind === 'mock'} /></Field>
            <Field label="模型名"><input className="input" value={form.model} onChange={set('model')} placeholder="如 deepseek-chat / qwen2.5-32b" /></Field>
            <Field label="模型用途">
              <select className="input" value={form.model_type} onChange={set('model_type')}>
                <option value="chat">chat</option><option value="embedding">embedding</option><option value="rerank">rerank</option><option value="parse">parse</option><option value="ocr">ocr</option>
              </select>
            </Field>
          </div>
          <div className="form-row">
            <Field label="API Key（可选，加密存储）"><input className="input" type="password" value={form.api_key} onChange={set('api_key')} /></Field>
            <Field label="设为默认"><select className="input" value={String(form.is_default)} onChange={(e) => setForm({ ...form, is_default: e.target.value === 'true' })}><option value="true">是</option><option value="false">否</option></select></Field>
          </div>
          <div className="modal-actions"><button className="btn" onClick={() => setOpen(false)}>取消</button><button className="btn btn-primary" onClick={create}>添加</button></div>
        </Modal>
      )}
    </div>
  )
}

export function Memory() {
  const stores = useQuery({ queryKey: ['memory'], queryFn: () => api('/memory-stores') })
  const [sel, setSel] = useState(null)
  const [open, setOpen] = useState(false)
  const [form, setForm] = useState({ name: '', scope: 'app', description: '' })
  const [content, setContent] = useState('')
  const items = useQuery({ queryKey: ['memory-items', sel], queryFn: () => api(`/memory-stores/${sel}/items`), enabled: !!sel })
  const refresh = useRefresh(['memory', 'memory-items'])
  const create = async () => {
    try { await api('/memory-stores', { method: 'POST', body: form }); setOpen(false); setForm({ name: '', scope: 'app', description: '' }); refresh() } catch (e) { toast(e.message, 'error') }
  }
  const addItem = async () => {
    if (!content.trim()) return
    try { await api(`/memory-stores/${sel}/items`, { method: 'POST', body: { content } }); setContent(''); refresh() } catch (e) { toast(e.message, 'error') }
  }
  return (
    <div>
      <div className="page-head"><div><h1>记忆库</h1><p>用户级 / 应用级长期记忆资源，被应用引用，读写进审计。</p></div><button className="btn btn-primary" onClick={() => setOpen(true)}>新建记忆库</button></div>
      <div className="split">
        <div className="card">
          <div className="card-title">记忆库（{listOf(stores.data).length}）</div>
          {listOf(stores.data).map((s) => (
            <button key={s.id} className={`nav-item`} style={{ width: '100%', background: sel === s.id ? '#eef2ff' : 'transparent', color: sel === s.id ? '#1e40af' : 'var(--ink)', border: 'none', textAlign: 'left' }} onClick={() => setSel(s.id)}>
              <div><b>{s.name}</b> <Badge tone="info">{s.scope}</Badge></div>
              <div className="small muted">{s.item_count} 条记忆</div>
            </button>
          ))}
          {listOf(stores.data).length === 0 && <div className="empty">暂无记忆库</div>}
        </div>
        <div className="card">
          {!sel ? <div className="empty">选择左侧记忆库查看条目</div> : (
            <div className="stack">
              <div className="row"><input className="input" placeholder="写入一条长期记忆..." value={content} onChange={(e) => setContent(e.target.value)} /><button className="btn btn-primary" onClick={addItem}>写入</button></div>
              {listOf(items.data).map((it) => <div key={it.id} className="card" style={{ padding: 12 }}><div>{it.content}</div><div className="small muted">{fmtTime(it.created_at)}</div></div>)}
              {listOf(items.data).length === 0 && <div className="empty">暂无记忆条目</div>}
            </div>
          )}
        </div>
      </div>
      {open && <Modal title="新建记忆库" onClose={() => setOpen(false)}>
        <Field label="名称"><input className="input" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></Field>
        <Field label="作用域"><select className="input" value={form.scope} onChange={(e) => setForm({ ...form, scope: e.target.value })}><option value="app">应用共享</option><option value="user">按用户隔离</option></select></Field>
        <Field label="描述"><input className="input" value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} /></Field>
        <div className="modal-actions"><button className="btn" onClick={() => setOpen(false)}>取消</button><button className="btn btn-primary" onClick={create}>创建</button></div>
      </Modal>}
    </div>
  )
}

export function Credentials() {
  const list = useQuery({ queryKey: ['credentials'], queryFn: () => api('/credentials') })
  const [open, setOpen] = useState(false)
  const [form, setForm] = useState({ name: '', scope: 'custom', kind: 'api_key', secret: '' })
  const refresh = useRefresh(['credentials'])
  const create = async () => {
    try { await api('/credentials', { method: 'POST', body: form }); setOpen(false); setForm({ name: '', scope: 'custom', kind: 'api_key', secret: '' }); refresh() } catch (e) { toast(e.message, 'error') }
  }
  const del = async (c) => { try { await api(`/credentials/${c.id}`, { method: 'DELETE' }); refresh() } catch (e) { toast(e.message, 'error') } }
  return (
    <div>
      <div className="page-head"><div><h1>授权凭证</h1><p>AES-256-GCM 加密存储，执行时按需解密；被应用引用的凭证不可删除。</p></div><button className="btn btn-primary" onClick={() => setOpen(true)}>新建凭证</button></div>
      <div className="card"><table className="table">
        <thead><tr><th>名称</th><th>作用域</th><th>类型</th><th>被引用</th><th>创建时间</th><th></th></tr></thead>
        <tbody>{listOf(list.data).map((c) => <tr key={c.id}><td><b>{c.name}</b></td><td><Badge tone="info">{c.scope}</Badge></td><td>{c.kind}</td><td>{c.ref_count}</td><td className="small muted">{fmtTime(c.created_at)}</td><td><button className="btn btn-sm btn-danger" onClick={() => del(c)}>删除</button></td></tr>)}</tbody>
      </table>{listOf(list.data).length === 0 && <div className="empty">暂无凭证</div>}</div>
      {open && <Modal title="新建凭证" onClose={() => setOpen(false)}>
        <Field label="名称"><input className="input" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></Field>
        <div className="form-row">
          <Field label="作用域"><select className="input" value={form.scope} onChange={(e) => setForm({ ...form, scope: e.target.value })}><option value="custom">自定义</option><option value="enterprise_shared">企业共享</option></select></Field>
          <Field label="类型"><input className="input" value={form.kind} onChange={(e) => setForm({ ...form, kind: e.target.value })} /></Field>
        </div>
        <Field label="密钥内容（不落日志）"><input className="input" type="password" value={form.secret} onChange={(e) => setForm({ ...form, secret: e.target.value })} /></Field>
        <div className="modal-actions"><button className="btn" onClick={() => setOpen(false)}>取消</button><button className="btn btn-primary" onClick={create}>保存</button></div>
      </Modal>}
    </div>
  )
}

export function Prompts() {
  const list = useQuery({ queryKey: ['prompts'], queryFn: () => api('/prompts') })
  const [open, setOpen] = useState(false)
  const [form, setForm] = useState({ key: '', name: '', content: '' })
  const refresh = useRefresh(['prompts'])
  const create = async () => {
    try { await api('/prompts', { method: 'POST', body: { ...form, variables_schema: {} } }); setOpen(false); setForm({ key: '', name: '', content: '' }); refresh() } catch (e) { toast(e.message, 'error') }
  }
  return (
    <div>
      <div className="page-head"><div><h1>提示词</h1><p>可复用提示词资源（版本化）。</p></div><button className="btn btn-primary" onClick={() => setOpen(true)}>新建提示词</button></div>
      <div className="grid grid-2">
        {listOf(list.data).map((p) => <div key={p.id} className="card"><div className="row-between"><b>{p.name || p.key}</b><Badge tone="info">v{p.version}</Badge></div><div className="small muted mono">{p.key}</div><pre className="code-light" style={{ marginTop: 8 }}>{p.content}</pre></div>)}
      </div>
      {listOf(list.data).length === 0 && <div className="card"><div className="empty">暂无提示词</div></div>}
      {open && <Modal title="新建提示词" onClose={() => setOpen(false)}>
        <Field label="key"><input className="input" value={form.key} onChange={(e) => setForm({ ...form, key: e.target.value })} /></Field>
        <Field label="名称"><input className="input" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></Field>
        <Field label="内容"><textarea className="input" rows={8} value={form.content} onChange={(e) => setForm({ ...form, content: e.target.value })} /></Field>
        <div className="modal-actions"><button className="btn" onClick={() => setOpen(false)}>取消</button><button className="btn btn-primary" onClick={create}>保存</button></div>
      </Modal>}
    </div>
  )
}
