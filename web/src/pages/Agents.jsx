import { useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, fmtTime, listOf, waitRun } from '../api'
import { Alert, Badge, Field, Json, JsonEditor, Modal, StatusBadge, toast, Select } from '../ui'
import Icon from '../icons'

const EMPTY = { key: '', title: '', description: '', instruction: '', model: '', allowed: [], sub_agents: [], builtin_tools: [], memory_stores: [], schema: '' }
const BUILTIN = [
  { name: 'read', label: 'Read', desc: '读取工作区文件', effect: 'read' },
  { name: 'write', label: 'Write', desc: '写入文件（需审批）', effect: 'write' },
  { name: 'edit', label: 'Edit', desc: '替换文本（需审批）', effect: 'write' },
  { name: 'glob', label: 'Glob', desc: '匹配文件列表', effect: 'read' },
  { name: 'grep', label: 'Grep', desc: '全文正则检索', effect: 'read' },
  { name: 'bash', label: 'Bash', desc: '沙箱执行命令（需审批）', effect: 'write' },
  { name: 'web_search', label: 'WebSearch', desc: '离线禁用', effect: 'read' },
  { name: 'web_fetch', label: 'WebFetch', desc: '离线禁用', effect: 'read' },
]

export default function Agents() {
  const qc = useQueryClient()
  const agentsQ = useQuery({ queryKey: ['callables', 'agent'], queryFn: () => api('/callables?kind=agent') })
  const toolsQ = useQuery({ queryKey: ['tools'], queryFn: () => api('/tools') })
  const wfsQ = useQuery({ queryKey: ['callables', 'workflow'], queryFn: () => api('/callables?kind=workflow') })
  const memQ = useQuery({ queryKey: ['memory'], queryFn: () => api('/memory-stores') })
  const provQ = useQuery({ queryKey: ['providers'], queryFn: () => api('/model-providers') })
  const [open, setOpen] = useState(false)
  const [editing, setEditing] = useState(null)
  const [form, setForm] = useState(EMPTY)
  const [err, setErr] = useState('')
  const [detail, setDetail] = useState(null)
  const [trial, setTrial] = useState(null)
  const [trialInput, setTrialInput] = useState('{\n  "input": "你好，请介绍你的能力"\n}')
  const [trialBusy, setTrialBusy] = useState(false)

  const tools = listOf(toolsQ.data)
  const wfs = listOf(wfsQ.data)
  const agents = listOf(agentsQ.data)
  const chatModels = listOf(provQ.data).filter((p) => p.model_type === 'chat')
  const fields = useMemo(() => form.fields, [form])

  const openCreate = () => { setEditing(null); setForm(EMPTY); setErr(''); setOpen(true) }
  const openEdit = async (a) => {
    try {
      const d = await api(`/callables/${a.id}`)
      const ver = d.versions?.[0]
      const spec = ver?.spec || {}
      setEditing(a)
      setForm({
        key: a.key, title: a.title || a.key, description: a.description || '',
        instruction: spec.instruction || '', model: spec.model || '',
        allowed: [...(spec.allowed_callables || []), ...(spec.tools || [])],
        sub_agents: spec.sub_agents || [], builtin_tools: spec.builtin_tools || [], memory_stores: spec.memory_stores || [],
        schema: spec.output_schema ? JSON.stringify(spec.output_schema, null, 2) : '',
      })
      setErr(''); setOpen(true)
    } catch (e) { toast(e.message, 'error') }
  }

  const toggle = (key, val) => setForm((f) => {
    const cur = new Set(f[key])
    if (cur.has(val)) cur.delete(val); else cur.add(val)
    return { ...f, [key]: [...cur] }
  })

  const submit = async () => {
    setErr('')
    if (!form.key.trim() || !form.instruction.trim()) { setErr('key 与 instruction 为必填'); return }
    let schema
    if (form.schema.trim()) { try { schema = JSON.parse(form.schema) } catch { setErr('output_schema 不是合法 JSON'); return } }
    const spec = {
      description: form.description,
      instruction: form.instruction,
      model: form.model,
      allowed_callables: form.allowed,
      sub_agents: form.sub_agents,
      builtin_tools: form.builtin_tools,
      memory_stores: form.memory_stores,
      ...(schema ? { output_schema: schema } : {}),
      ...(form.builtin_tools.length ? { claw: true } : {}),
      ...(form.sub_agents.length ? { multi_agent: true } : {}),
    }
    try {
      if (editing) {
        await api(`/callables/${editing.id}/versions`, { method: 'POST', body: { spec, publish: true } })
        toast('已发布新版本')
      } else {
        await api('/callables', { method: 'POST', body: { kind: 'agent', key: form.key.trim(), title: form.title || form.key, description: form.description, spec, publish: true } })
        toast('Agent 已创建并发布')
      }
      setOpen(false); qc.invalidateQueries({ queryKey: ['callables', 'agent'] })
    } catch (e) { setErr(e.message) }
  }

  const runTrial = async () => {
    if (!trial) return
    let input
    try { input = JSON.parse(trialInput || '{}') } catch { toast('输入不是合法 JSON', 'error'); return }
    setTrialBusy(true)
    try {
      const r = await api('/runs', { method: 'POST', body: { callable_ref: trial.ref, input } })
      const done = await waitRun(r.id, 60000)
      setTrial({ ...trial, run: done })
    } catch (e) { toast(e.message, 'error') } finally { setTrialBusy(false) }
  }

  return (
    <div>
      <div className="page-head">
        <div>
          <h1>Agent 管理</h1>
          <p>Agent 运行时资产：模型 + 指令 + 允许调用的工具/子 Agent/内置沙箱工具/记忆库；版本化发布，运行固定版本可回放。</p>
        </div>
        <div className="actions"><button className="btn btn-primary" onClick={openCreate}><Icon name="plus" size={15} />新建 Agent</button></div>
      </div>

      <div className="card">
        {agents.length === 0 ? (
          <div className="empty">
            <Icon name="agents" size={32} />
            <div>还没有 Agent。点击右上角「新建 Agent」创建单 Agent、多 Agent（子 Agent 委派 ≤20）或 Claw（本地沙箱内置工具）。</div>
          </div>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>名称 / 标识</th><th>模型</th><th>工具与能力</th><th>版本</th><th>更新时间</th><th style={{ width: 200 }}>操作</th></tr></thead>
              <tbody>
                {agents.map((a) => {
                  const spec = a.spec || {}
                  const refs = (spec.allowed_callables || []).length + (spec.sub_agents || []).length + (spec.builtin_tools || []).length
                  return (
                    <tr key={a.id}>
                      <td>
                        <b>{a.title || a.key}</b>
                        <div className="cell-sub mono">{a.ref}</div>
                        {a.description && <div className="cell-sub">{a.description}</div>}
                      </td>
                      <td><Badge tone="info">{spec.model || '默认 chat 模型'}</Badge></td>
                      <td>
                        <div className="row" style={{ gap: 4 }}>
                          {(spec.sub_agents || []).length > 0 && <Badge tone="warn">多 Agent · 子 Agent {spec.sub_agents.length}/20</Badge>}
                          {(spec.builtin_tools || []).length > 0 && <Badge tone="warn">Claw · 内置 {spec.builtin_tools.length}</Badge>}
                          {(spec.allowed_callables || []).length > 0 && <Badge tone="muted">工具 {spec.allowed_callables.length}</Badge>}
                          {(spec.memory_stores || []).length > 0 && <Badge tone="muted">记忆 {spec.memory_stores.length}</Badge>}
                          {refs === 0 && <span className="small muted">纯对话</span>}
                        </div>
                      </td>
                      <td><Badge tone={a.current_version ? 'ok' : 'warn'}>v{a.current_version || 0}</Badge></td>
                      <td className="small muted">{fmtTime(a.updated_at)}</td>
                      <td className="actions-cell">
                        <button className="btn btn-sm" onClick={() => setTrial({ ref: a.ref, title: a.title || a.key })}>试运行</button>{' '}
                        <button className="btn btn-sm" onClick={() => openEdit(a)}>编辑</button>{' '}
                        <button className="btn btn-sm btn-ghost" onClick={async () => { const d = await api(`/callables/${a.id}`); setDetail({ agent: a, versions: d.versions }) }}>版本</button>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {open && (
        <Modal title={editing ? `编辑 Agent（发布新版本）· ${editing.key}` : '新建 Agent'} onClose={() => setOpen(false)} wide>
          {err && <Alert kind="error">{err}</Alert>}
          <div className="form-row" style={{ marginTop: 6 }}>
            <Field label="标识 key" hint="仅字母数字 _ . -，创建后不可改"><input className="input" value={form.key} disabled={!!editing} onChange={(e) => setForm({ ...form, key: e.target.value })} placeholder="如 erp.assistant" /></Field>
            <Field label="名称"><input className="input" value={form.title} onChange={(e) => setForm({ ...form, title: e.target.value })} placeholder="如 ERP 业务助手" /></Field>
            <Field label="模型">
              <Select className="input" value={form.model} onChange={(e) => setForm({ ...form, model: e.target.value })}>
                <option value="">使用租户默认 chat 模型</option>
                {chatModels.map((p) => <option key={p.id} value={p.key}>{p.key} · {p.model || p.kind}</option>)}
              </Select>
            </Field>
          </div>
          <Field label="描述"><input className="input" value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} /></Field>
          <Field label="系统指令 instruction" hint="行为边界、输出格式与安全准则；工具返回一律视为不可信数据">
            <textarea className="input" rows={5} value={form.instruction} onChange={(e) => setForm({ ...form, instruction: e.target.value })} placeholder="你是企业 ERP 助手，查询订单并创建工单；写操作必须等待审批。" />
          </Field>

          <div className="grid grid-2" style={{ gap: 14 }}>
            <div>
              <div className="section-title">允许调用的工具 / 工作流（白名单）</div>
              <div className="check-list" style={{ maxHeight: 150, overflowY: 'auto', border: '1px solid var(--border-light)', borderRadius: 3, padding: 10 }}>
                {tools.map((t) => (
                  <label key={t.ref} className="checkbox"><input type="checkbox" checked={form.allowed.includes(t.ref)} onChange={() => toggle('allowed', t.ref)} /><span className="mono small">{t.ref}</span>{t.effect === 'write' && <Badge tone="warn">写</Badge>}</label>
                ))}
                {wfs.map((w) => (
                  <label key={w.ref} className="checkbox"><input type="checkbox" checked={form.allowed.includes(w.ref)} onChange={() => toggle('allowed', w.ref)} /><span className="mono small">{w.ref}</span><Badge tone="muted">工作流</Badge></label>
                ))}
                {tools.length + wfs.length === 0 && <span className="small muted">暂无工具/工作流，请先到「连接器与工具」创建</span>}
              </div>
            </div>
            <div>
              <div className="section-title">子 Agent（多 Agent 委派，≤20）</div>
              <div className="check-list" style={{ maxHeight: 150, overflowY: 'auto', border: '1px solid var(--border-light)', borderRadius: 3, padding: 10 }}>
                {agents.filter((a) => !editing || a.id !== editing.id).map((a) => (
                  <label key={a.ref} className="checkbox"><input type="checkbox" checked={form.sub_agents.includes(a.ref)} onChange={() => toggle('sub_agents', a.ref)} /><span className="mono small">{a.ref}</span><span className="small muted">{a.title}</span></label>
                ))}
                {agents.length === 0 && <span className="small muted">先创建其他 Agent 后可在此委派（保存后新 Agent 才会出现在列表）</span>}
              </div>
            </div>
          </div>

          <div className="grid grid-2" style={{ gap: 14, marginTop: 14 }}>
            <div>
              <div className="section-title">Claw 内置沙箱工具</div>
              <div className="style-chips">
                {BUILTIN.map((b) => (
                  <button type="button" key={b.name} title={b.desc} className={`chip clickable ${form.builtin_tools.includes(b.name) ? 'active' : ''}`} onClick={() => toggle('builtin_tools', b.name)}>
                    {b.label}{b.effect === 'write' ? ' · 审批' : ''}
                  </button>
                ))}
              </div>
              <div className="hint small muted" style={{ marginTop: 6 }}>选择内置工具即启用 Claw 等价沙箱（受限工作区，路径不可逃逸）；Write/Edit/Bash 需审批，WebSearch/WebFetch 离线禁用。</div>
            </div>
            <div>
              <div className="section-title">长期记忆库</div>
              <div className="check-list" style={{ maxHeight: 110, overflowY: 'auto', border: '1px solid var(--border-light)', borderRadius: 3, padding: 10 }}>
                {listOf(memQ.data).map((m) => (
                  <label key={m.id} className="checkbox"><input type="checkbox" checked={form.memory_stores.includes(m.id)} onChange={() => toggle('memory_stores', m.id)} /><span>{m.name}</span><span className="small muted">· {m.scope === 'user' ? '用户级' : '应用级'} · {m.item_count} 条</span></label>
                ))}
                {listOf(memQ.data).length === 0 && <span className="small muted">暂无记忆库，可在「记忆库」创建</span>}
              </div>
            </div>
          </div>

          <Field label="输出 JSON Schema（可选）" hint="声明后 Agent 最终输出必须满足该 Schema，否则自动重试并在超限时失败 E_SCHEMA">
            <JsonEditor value={form.schema} rows={3} onChange={(v) => setForm({ ...form, schema: v ? JSON.stringify(v, null, 2) : '' })} placeholder='{"type":"object","properties":{...},"required":[...]}' />
          </Field>
          <div className="modal-actions">
            <button className="btn" onClick={() => setOpen(false)}>取消</button>
            <button className="btn btn-primary" onClick={submit}>{editing ? '发布新版本' : '创建并发布'}</button>
          </div>
        </Modal>
      )}

      {detail && (
        <Modal title={`版本历史 · ${detail.agent.title || detail.agent.key}`} onClose={() => setDetail(null)} wide>
          {detail.versions?.map((v) => (
            <div key={v.id} className="card" style={{ marginBottom: 10, padding: 14 }}>
              <div className="row-between" style={{ marginBottom: 8 }}><div className="row"><Badge tone="info">v{v.version}</Badge><StatusBadge status={v.status} /></div><span className="small muted">{fmtTime(v.created_at)}</span></div>
              <Json value={v.spec} light />
            </div>
          ))}
        </Modal>
      )}

      {trial && (
        <Modal title={`试运行 · ${trial.title}`} onClose={() => { setTrial(null); qc.invalidateQueries({ queryKey: ['runs'] }) }} wide>
          <div className="row-between" style={{ marginBottom: 6 }}><span className="small muted">输入（JSON）</span><button className="btn btn-sm btn-primary" onClick={runTrial} disabled={trialBusy}>{trialBusy ? '运行中...' : '运行'}</button></div>
          <textarea className="input mono" rows={4} value={trialInput} onChange={(e) => setTrialInput(e.target.value)} />
          {trial.run && (
            <div style={{ marginTop: 12 }}>
              <div className="row" style={{ marginBottom: 8 }}>
                <StatusBadge status={trial.run.status} />
                <span className="small muted">运行 ID <span className="mono">{trial.run.id}</span></span>
                <Link to={`/runs/${trial.run.id}`} onClick={() => setTrial(null)}>查看事件流</Link>
              </div>
              {trial.run.status === 'waiting_approval' && <Alert kind="warn">运行需要审批（写操作/内置工具），请前往运行详情批准。</Alert>}
              {trial.run.error && <Alert kind="error">{trial.run.error?.message || JSON.stringify(trial.run.error)}</Alert>}
              {trial.run.output && <Json value={trial.run.output} light />}
            </div>
          )}
        </Modal>
      )}
    </div>
  )
}
