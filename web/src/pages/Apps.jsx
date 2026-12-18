import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'
import { api, listOf, fmtTime } from '../api'
import { Alert, Badge, Field, Modal, StatusBadge, toast } from '../ui'

const KIND_LABEL = { standard: '标准', workflow: '单工作流', agent: 'Agent', multi_agent: '多 Agent', claw: 'Claw 等价' }

export default function Apps() {
  const qc = useQueryClient()
  const nav = useNavigate()
  const apps = useQuery({ queryKey: ['apps'], queryFn: () => api('/apps') })
  const workflows = useQuery({ queryKey: ['callables', 'workflow'], queryFn: () => api('/callables?kind=workflow') })
  const agents = useQuery({ queryKey: ['callables', 'agent'], queryFn: () => api('/callables?kind=agent') })
  const [show, setShow] = useState(false)
  const [err, setErr] = useState('')
  const [form, setForm] = useState({ key: '', name: '', description: '', kind: 'standard', callable_ref: '', prompt: '', welcome: '你好，请问有什么可以帮你？', model: '' })
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.value })
  const refs = form.kind === 'workflow' ? listOf(workflows.data) : form.kind === 'agent' ? listOf(agents.data) : []

  const create = async (e) => {
    e.preventDefault(); setErr('')
    const config = { prompt: form.prompt, welcome: form.welcome, model: form.model, examples: [] }
    try {
      const app = await api('/apps', { method: 'POST', body: { key: form.key, name: form.name, description: form.description, kind: form.kind, callable_ref: form.kind === 'standard' ? '' : form.callable_ref, config } })
      toast('应用已创建')
      setShow(false)
      qc.invalidateQueries({ queryKey: ['apps'] })
      nav(`/apps/${app.id}`)
    } catch (e2) { setErr(e2.message) }
  }

  return (
    <div>
      <div className="page-head">
        <div><h1>应用开发</h1><p>应用是交付单元：引用 workflow / agent / skill / 知识库 / 连接器，发布走下架审批。</p></div>
        <button className="btn btn-primary" onClick={() => setShow(true)}>新建应用</button>
      </div>
      <div className="card">
        {listOf(apps.data).length === 0 ? <div className="empty">还没有应用，点击右上角「新建应用」或从「应用模板」安装。</div> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>名称</th><th>标识</th><th>模式</th><th>绑定</th><th>状态</th><th>待发布</th><th>更新时间</th><th></th></tr></thead>
              <tbody>
                {listOf(apps.data).map((a) => (
                  <tr key={a.id}>
                    <td><Link to={`/apps/${a.id}`} style={{ fontWeight: 600 }}>{a.name}</Link><div className="small muted">{a.description}</div></td>
                    <td className="mono small">{a.key}</td>
                    <td><Badge tone="info">{KIND_LABEL[a.kind] || a.kind}</Badge></td>
                    <td className="mono small">{a.callable_ref || '-'}</td>
                    <td><StatusBadge status={a.status} /></td>
                    <td>{a.has_pending_diff ? <Badge tone="warn">有变更</Badge> : <Badge tone="ok">无变更</Badge>}</td>
                    <td className="small muted">{fmtTime(a.updated_at)}</td>
                    <td><Link className="btn btn-sm" to={`/apps/${a.id}`}>打开编辑器</Link></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <Modal title="新建应用" onClose={() => setShow(false)}>
        {err && <Alert kind="error">{err}</Alert>}
        <form onSubmit={create} style={{ marginTop: 10 }}>
          <div className="form-row">
            <Field label="应用标识 key"><input className="input" value={form.key} onChange={set('key')} placeholder="如 contract-assistant" required /></Field>
            <Field label="应用名称"><input className="input" value={form.name} onChange={set('name')} placeholder="如 合同审查助手" required /></Field>
          </div>
          <Field label="描述"><input className="input" value={form.description} onChange={set('description')} /></Field>
          <div className="form-row">
            <Field label="应用模式">
              <select className="input" value={form.kind} onChange={set('kind')}>
                <option value="standard">标准（模型 + 提示词 + 知识库）</option>
                <option value="workflow">单工作流（指定 workflow 响应）</option>
                <option value="agent">Agent（自主规划 + 工具调用）</option>
                <option value="multi_agent">多 Agent（子代理委派）</option>
                <option value="claw">Claw 等价（本地沙箱）</option>
              </select>
            </Field>
            {form.kind !== 'standard' && (
              <Field label="绑定可调用体（已发布）">
                <select className="input" value={form.callable_ref} onChange={set('callable_ref')} required>
                  <option value="">请选择 {form.kind === 'workflow' ? '工作流' : 'Agent'}</option>
                  {refs.map((c) => <option key={c.id} value={c.ref}>{c.ref} · {c.title || c.key}</option>)}
                </select>
              </Field>
            )}
          </div>
          <Field label="系统提示词" hint="标准模式生效；其余模式由绑定的 workflow/agent 决定"><textarea className="input" rows={4} value={form.prompt} onChange={set('prompt')} placeholder="你是企业知识助手，请用中文回答。" /></Field>
          <div className="form-row">
            <Field label="欢迎语（≤200 字）"><input className="input" value={form.welcome} onChange={set('welcome')} maxLength={200} /></Field>
            <Field label="模型（可选）" hint="留空使用租户默认 chat 模型"><input className="input" value={form.model} onChange={set('model')} placeholder="如 deepseek-chat / mock-chat" /></Field>
          </div>
          <div className="modal-actions">
            <button type="button" className="btn" onClick={() => setShow(false)}>取消</button>
            <button className="btn btn-primary">创建并进入编辑器</button>
          </div>
        </form>
      </Modal>
    </div>
  )
}
