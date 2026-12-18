import { useEffect, useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useParams } from 'react-router-dom'
import { api, fmtNum, fmtTime, listOf, waitRun } from '../api'
import { Alert, Badge, DiffView, Field, JsonEditor, StatusBadge, toast } from '../ui'

const KIND_LABEL = { standard: '标准', workflow: '单工作流', agent: 'Agent', multi_agent: '多 Agent', claw: 'Claw 等价' }
const TABS = ['应用设置', '知识管理', '工作流管理', '应用发布', '应用运营']

export default function AppEditor() {
  const { id } = useParams()
  const qc = useQueryClient()
  const [tab, setTab] = useState('应用设置')
  const appQ = useQuery({ queryKey: ['app', id], queryFn: () => api(`/apps/${id}`) })
  const providersQ = useQuery({ queryKey: ['providers'], queryFn: () => api('/model-providers') })
  const datasetsQ = useQuery({ queryKey: ['datasets'], queryFn: () => api('/datasets') })
  const toolsQ = useQuery({ queryKey: ['tools'], queryFn: () => api('/tools') })
  const wfsQ = useQuery({ queryKey: ['callables', 'workflow'], queryFn: () => api('/callables?kind=workflow') })
  const agentsQ = useQuery({ queryKey: ['callables', 'agent'], queryFn: () => api('/callables?kind=agent') })
  const app = appQ.data
  const [form, setForm] = useState(null)
  const [savedAt, setSavedAt] = useState('')
  const [tabErr, setTabErr] = useState('')
  const [tabMsg, setTabMsg] = useState('')

  useEffect(() => {
    if (!app) return
    setForm({ name: app.name, description: app.description, kind: app.kind, callable_ref: app.callable_ref,
      config: { prompt: '', welcome: '', model: '', examples: [], knowledge: [], tools: [], sub_agents: [], variables: {}, ...(app.config || {}) } })
  }, [app?.id, app?.updated_at])

  if (appQ.isLoading || !form) return <div className="muted">加载中...</div>
  if (appQ.error) return <Alert kind="error">{appQ.error.message}</Alert>

  const setCfg = (patch) => setForm((f) => ({ ...f, config: { ...f.config, ...patch } }))
  const dirty = JSON.stringify({ ...app.config, examples: app.config?.examples || [] }) !== JSON.stringify({ ...form.config, examples: form.config.examples || [] }) || app.name !== form.name || app.description !== form.description

  const save = async (silent) => {
    try {
      await api(`/apps/${id}`, { method: 'PATCH', body: { name: form.name, description: form.description, kind: form.kind, callable_ref: form.callable_ref, config: form.config } })
      await qc.invalidateQueries({ queryKey: ['app', id] })
      setSavedAt(new Date().toLocaleTimeString('zh-CN'))
      if (!silent) toast('草稿已保存')
    } catch (e) { toast(e.message, 'error') }
  }

  const refsForKind = form.kind === 'workflow' ? listOf(wfsQ.data) : listOf(agentsQ.data)

  return (
    <div className="stack">
      <div className="row-between">
        <div>
          <div className="row">
            <h1 style={{ margin: 0, fontSize: 23 }}>{form.name}</h1>
            <Badge tone="info">{KIND_LABEL[form.kind] || form.kind}</Badge>
            <StatusBadge status={app.status} />
            {app.has_pending_diff ? <Badge tone="warn">待发布</Badge> : <Badge tone="ok">与发布一致</Badge>}
          </div>
          <div className="small muted" style={{ marginTop: 4 }}>key: <span className="mono">{app.key}</span> · 已发布 v{app.published_version} · 自动保存 {savedAt || fmtTime(app.autosaved_at)}</div>
        </div>
        <div className="row">
          <button className="btn" onClick={() => save(false)} disabled={!dirty}>保存草稿</button>
          <button className="btn" onClick={() => { setTab('应用发布') }}>前往发布</button>
        </div>
      </div>

      <div className="tabs">
        {TABS.map((t) => <button key={t} className={`tab ${tab === t ? 'active' : ''}`} onClick={() => { setTab(t); setTabErr(''); setTabMsg('') }}>{t}</button>)}
      </div>

      <div className="grid" style={{ gridTemplateColumns: 'minmax(0, 1fr) 380px', alignItems: 'start' }}>
        <div>
          {tab === '应用设置' && (
            <div className="card stack">
              <div className="grid grid-2" style={{ gap: 14 }}>
                <div>
                  <Field label="应用名称"><input className="input" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></Field>
                  <Field label="描述"><input className="input" value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} /></Field>
                  <Field label="应用模式">
                    <select className="input" value={form.kind} onChange={(e) => setForm({ ...form, kind: e.target.value })}>
                      {Object.entries(KIND_LABEL).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
                    </select>
                  </Field>
                  {form.kind !== 'standard' && (
                    <Field label="绑定可调用体" hint="发布前校验要求该 callable 已发布">
                      <select className="input" value={form.callable_ref} onChange={(e) => setForm({ ...form, callable_ref: e.target.value })}>
                        <option value="">请选择</option>
                        {refsForKind.map((c) => <option key={c.id} value={c.ref}>{c.ref}（v{c.current_version}）</option>)}
                      </select>
                    </Field>
                  )}
                </div>
                <div>
                  <Field label="模型" hint="可选：deepseek-chat / 内网 vLLM / mock-chat；留空用默认 chat 模型">
                    <select className="input" value={form.config.model || ''} onChange={(e) => setCfg({ model: e.target.value })}>
                      <option value="">默认 chat 模型</option>
                      {listOf(providersQ.data).filter((p) => p.model_type === 'chat').map((p) => <option key={p.id} value={p.key}>{p.key} · {p.model || p.kind}</option>)}
                    </select>
                  </Field>
                  <Field label="欢迎语（≤200 字）"><input className="input" value={form.config.welcome || ''} maxLength={200} onChange={(e) => setCfg({ welcome: e.target.value })} /></Field>
                  <Field label="示例问题（每行一条，最多 3 条）" hint={`${(form.config.examples || []).length}/3`}>
                    <textarea className="input" rows={3} value={(form.config.examples || []).join('\n')} onChange={(e) => setCfg({ examples: e.target.value.split('\n').map((s) => s.trim()).filter(Boolean).slice(0, 3) })} />
                  </Field>
                </div>
              </div>
              <Field label={`系统提示词（${(form.config.prompt || '').length}/100000 字符）`}>
                <textarea className="input" rows={6} value={form.config.prompt || ''} onChange={(e) => setCfg({ prompt: e.target.value })} placeholder="定义助手的角色、边界与输出格式" />
              </Field>

              <div className="grid grid-2">
                <div>
                  <div className="card-title">知识（被引用数据集）</div>
                  {listOf(datasetsQ.data).map((d) => {
                    const on = (form.config.knowledge || []).includes(d.id)
                    return (
                      <label key={d.id} className="row" style={{ marginBottom: 6, cursor: 'pointer' }}>
                        <input type="checkbox" checked={on} onChange={(e) => {
                          const cur = new Set(form.config.knowledge || [])
                          if (e.target.checked) cur.add(d.id); else cur.delete(d.id)
                          setCfg({ knowledge: [...cur] })
                        }} />
                        <span>{d.name}</span><span className="small muted">{d.doc_count} 文档 / {d.chunk_count} 块</span>
                      </label>
                    )
                  })}
                  {listOf(datasetsQ.data).length === 0 && <div className="small muted">暂无知识库，请先到「知识库」创建并上传文档。</div>}
                </div>
                <div>
                  <div className="card-title">工具（callable 引用白名单）</div>
                  {listOf(toolsQ.data).map((t) => {
                    const on = (form.config.tools || []).includes(t.ref)
                    return (
                      <label key={t.id} className="row" style={{ marginBottom: 6, cursor: 'pointer' }}>
                        <input type="checkbox" checked={on} onChange={(e) => {
                          const cur = new Set(form.config.tools || [])
                          if (e.target.checked) cur.add(t.ref); else cur.delete(t.ref)
                          setCfg({ tools: [...cur] })
                        }} />
                        <span className="mono small">{t.ref}</span>
                        <Badge tone={t.effect === 'write' ? 'warn' : 'muted'}>{t.effect || 'read'}</Badge>
                      </label>
                    )
                  })}
                  {listOf(toolsQ.data).length === 0 && <div className="small muted">暂无工具，请到「连接器与工具」导入 OpenAPI / 接入 MCP。</div>}
                </div>
              </div>

              <div className="grid grid-2">
                <div>
                  <div className="card-title">子 Agent（≤20）</div>
                  <div className="small muted" style={{ marginBottom: 6 }}>已选 {(form.config.sub_agents || []).length}/20</div>
                  {listOf(agentsQ.data).map((a) => {
                    const on = (form.config.sub_agents || []).includes(a.ref)
                    return (
                      <label key={a.id} className="row" style={{ marginBottom: 4, cursor: 'pointer' }}>
                        <input type="checkbox" checked={on} onChange={(e) => {
                          const cur = new Set(form.config.sub_agents || [])
                          if (e.target.checked) cur.add(a.ref); else cur.delete(a.ref)
                          setCfg({ sub_agents: [...cur].slice(0, 20) })
                        }} />
                        <span className="mono small">{a.ref}</span>
                      </label>
                    )
                  })}
                </div>
                <div>
                  <div className="card-title">变量（JSON）</div>
                  <JsonEditor value={form.config.variables || {}} rows={4} onChange={(v) => setCfg({ variables: v || {} })} />
                  <div className="small muted" style={{ marginTop: 4 }}>平台内置能力：知识 {listOf(datasetsQ.data).length} · 工具 {listOf(toolsQ.data).length} · 内置 8（Claw 等价 P2）</div>
                </div>
              </div>
              <div className="row"><button className="btn btn-primary" onClick={() => save(false)} disabled={!dirty}>保存草稿</button></div>
            </div>
          )}

          {tab === '知识管理' && <KnowledgeTab app={app} form={form} datasets={listOf(datasetsQ.data)} setCfg={setCfg} save={() => save(false)} />}
          {tab === '工作流管理' && <WorkflowTab appId={id} workflows={listOf(wfsQ.data)} onChanged={() => qc.invalidateQueries({ queryKey: ['app', id] })} />}
          {tab === '应用发布' && <PublishTab app={app} onReload={() => { qc.invalidateQueries({ queryKey: ['app', id] }); qc.invalidateQueries({ queryKey: ['apps'] }) }} />}
          {tab === '应用运营' && <OpsTab appId={id} />}
        </div>

        <ChatPreview app={app} form={form} dirty={dirty} save={save} />
      </div>
    </div>
  )
}

function KnowledgeTab({ app, form, datasets, setCfg, save }) {
  const bound = datasets.filter((d) => (form.config.knowledge || []).includes(d.id))
  return (
    <div className="card stack">
      <div className="card-title">应用知识库绑定</div>
      <div className="small muted">从下方选择数据集加入应用；保存后可以在右侧对话预览中看到引用效果。知识库明细管理（上传、分块、召回测试）请到 <Link to="/knowledge">知识库</Link> 页面。</div>
      {bound.length === 0 && <Alert kind="warn">尚未绑定任何知识库。</Alert>}
      <div className="grid grid-2">
        {bound.map((d) => (
          <div key={d.id} className="card" style={{ padding: 14 }}>
            <div className="row-between"><b>{d.name}</b><Badge tone="info">密级 {d.classification}</Badge></div>
            <div className="small muted" style={{ margin: '4px 0' }}>{d.description || '无描述'}</div>
            <div className="small">{d.doc_count} 个文档 · {d.chunk_count} 个分块 · 嵌入模型 {d.embedding_model || '默认/未配置'}</div>
            <button className="btn btn-sm btn-danger" style={{ marginTop: 8 }} onClick={() => { setCfg({ knowledge: (form.config.knowledge || []).filter((x) => x !== d.id) }); save() }}>移除</button>
          </div>
        ))}
      </div>
      <div className="card-title" style={{ marginTop: 8 }}>可添加的数据集</div>
      {datasets.filter((d) => !(form.config.knowledge || []).includes(d.id)).map((d) => (
        <div key={d.id} className="row-between" style={{ padding: '6px 0', borderBottom: '1px solid #eef2f7' }}>
          <div><b>{d.name}</b> <span className="small muted">· {d.doc_count} 文档 · {d.space_name}</span></div>
          <button className="btn btn-sm" onClick={() => { setCfg({ knowledge: [...(form.config.knowledge || []), d.id] }); save() }}>绑定</button>
        </div>
      ))}
    </div>
  )
}

function WorkflowTab({ appId, workflows, onChanged }) {
  const qc = useQueryClient()
  const [sel, setSel] = useState('')
  const list = useQuery({ queryKey: ['app-wf', appId], queryFn: () => api(`/apps/${appId}/workflows`) })
  const add = async () => {
    if (!sel) return
    try {
      await api(`/apps/${appId}/workflows`, { method: 'POST', body: { callable_ref: sel } })
      toast('已绑定工作流'); setSel(''); qc.invalidateQueries({ queryKey: ['app-wf', appId] }); onChanged?.()
    } catch (e) { toast(e.message, 'error') }
  }
  const toggle = async (w) => {
    try {
      await api(`/apps/${appId}/workflows/${w.id}`, { method: 'PATCH', body: { enabled: !w.enabled } })
      qc.invalidateQueries({ queryKey: ['app-wf', appId] })
    } catch (e) { toast(e.message, 'error') }
  }
  const del = async (w) => {
    try { await api(`/apps/${appId}/workflows/${w.id}`, { method: 'DELETE' }); qc.invalidateQueries({ queryKey: ['app-wf', appId] }) } catch (e) { toast(e.message, 'error') }
  }
  return (
    <div className="card stack">
      <div className="card-title">应用内工作流管理</div>
      <div className="small muted">未启用的工作流不能挂载到 Agent；工作流需已发布才能启用。</div>
      <div className="row">
        <select className="input" style={{ maxWidth: 420 }} value={sel} onChange={(e) => setSel(e.target.value)}>
          <option value="">选择已发布工作流</option>
          {workflows.map((c) => <option key={c.id} value={c.ref}>{c.ref}（v{c.current_version}）</option>)}
        </select>
        <button className="btn btn-primary" onClick={add} disabled={!sel}>添加工作流</button>
      </div>
      {listOf(list.data).length === 0 ? <div className="empty">尚未绑定工作流</div> : (
        <div className="table-wrap">
          <table className="table">
            <thead><tr><th>名称</th><th>工作流</th><th>发布状态</th><th>启用</th><th>更新时间</th><th></th></tr></thead>
            <tbody>
              {listOf(list.data).map((w) => (
                <tr key={w.id}>
                  <td><b>{w.name}</b><div className="small muted">{w.description}</div></td>
                  <td>{w.workflow_id ? <Link to={`/workflows/${w.workflow_id}`}>编辑画布</Link> : '-'}</td>
                  <td><StatusBadge status={w.publish_state} /></td>
                  <td><label className="row" style={{ gap: 6 }}><input type="checkbox" checked={w.enabled} onChange={() => toggle(w)} />{w.enabled ? '已启用' : '未启用'}</label></td>
                  <td className="small muted">{fmtTime(w.updated_at)}</td>
                  <td><button className="btn btn-sm btn-danger" onClick={() => del(w)}>移除</button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}

function PublishTab({ app, onReload }) {
  const [msg, setMsg] = useState('')
  const [err, setErr] = useState('')
  const [issues, setIssues] = useState(null)
  const [pendingAp, setPendingAp] = useState(null)
  const diff = useQuery({ queryKey: ['app-diff', app.id, app.updated_at], queryFn: () => api(`/apps/${app.id}/diff`) })
  const pubs = useQuery({ queryKey: ['app-pubs', app.id], queryFn: () => api(`/apps/${app.id}/publications`) })
  const chans = useQuery({ queryKey: ['app-chans', app.id], queryFn: () => api(`/apps/${app.id}/channels`) })
  const trigs = useQuery({ queryKey: ['app-trigs', app.id], queryFn: () => api(`/apps/${app.id}/triggers`) })
  const ops = useQuery({ queryKey: ['app-ops', app.id], queryFn: () => api(`/apps/${app.id}/ops`) })
  const [newChan, setNewChan] = useState('api')
  const [newTrig, setNewTrig] = useState('webhook')

  const validate = async () => {
    setErr(''); setMsg('')
    try {
      const r = await api(`/apps/${app.id}/validate`, { method: 'POST' })
      setIssues(r.issues)
      if (r.valid) setMsg('发布前校验通过')
    } catch (e) { setErr(e.message) }
  }
  const publish = async () => {
    setErr(''); setMsg(''); setPendingAp(null)
    try {
      const r = await api(`/apps/${app.id}/publish`, { method: 'POST' })
      if (r.status === 'pending_approval') {
        setPendingAp(r.approval)
        setMsg(`发布申请已创建，等待审批（审批单 ${String(r.approval.id).slice(0, 8)}）。请到「审批中心」批准后生效。`)
      } else {
        setMsg('发布成功')
        onReload()
      }
    } catch (e) {
      setErr(e.message)
      if (e.details?.issues) setIssues(e.details.issues)
    }
  }
  const decidePending = async (approve) => {
    try {
      await api(`/approvals/${pendingAp.id}/decide`, { method: 'POST', body: { approve, comment: approve ? '批准发布' : '驳回' } })
      setPendingAp(null); setMsg(approve ? '已批准，发布成功' : '已驳回')
      onReload()
    } catch (e) { setErr(e.message) }
  }
  const addChan = async () => {
    try { await api(`/apps/${app.id}/channels`, { method: 'POST', body: { kind: newChan, name: newChan } }); chans.refetch() } catch (e) { toast(e.message, 'error') }
  }
  const addTrig = async () => {
    try { await api(`/apps/${app.id}/triggers`, { method: 'POST', body: { kind: newTrig, name: newTrig, config: {} } }); trigs.refetch() } catch (e) { toast(e.message, 'error') }
  }

  return (
    <div className="stack">
      <div className="card stack">
        <div className="card-title">发布前校验与发布</div>
        <div className="row">
          <button className="btn" onClick={validate}>执行发布前校验</button>
          <button className="btn btn-primary" onClick={publish}>发布当前草稿</button>
        </div>
        {msg && <Alert kind="ok">{msg}</Alert>}
        {err && <Alert kind="error">{err}</Alert>}
        {issues && (
          <div>
            {issues.length === 0 ? <Alert kind="ok">校验通过：模型可用、引用完整、配额未超限</Alert> : (
              <div className="stack" style={{ gap: 6 }}>
                {issues.map((it, i) => (
                  <Alert kind="error" key={i}><b>{it.field}</b>（{it.code}）：{it.message}</Alert>
                ))}
              </div>
            )}
          </div>
        )}
        {pendingAp && (
          <Alert kind="warn">
            待审批：{pendingAp.summary}{'\n'}
            <span className="row" style={{ marginTop: 8 }}>
              <button className="btn btn-ok btn-sm" onClick={() => decidePending(true)}>批准发布</button>
              <button className="btn btn-danger btn-sm" onClick={() => decidePending(false)}>驳回</button>
            </span>
          </Alert>
        )}
      </div>

      <div className="card">
        <div className="card-title">待发布差异</div>
        {diff.isLoading ? <div className="muted">加载中...</div> : <DiffView diff={diff.data} />}
      </div>

      <div className="grid grid-2">
        <div className="card">
          <div className="card-title">发布历史</div>
          {listOf(pubs.data).length === 0 ? <div className="muted">暂无发布记录</div> : (
            <table className="table"><thead><tr><th>版本</th><th>渠道</th><th>状态</th><th>时间</th></tr></thead>
              <tbody>{listOf(pubs.data).map((p) => <tr key={p.id}><td>v{p.version}</td><td>{p.channel}</td><td><StatusBadge status={p.status} /></td><td className="small muted">{fmtTime(p.created_at)}</td></tr>)}</tbody>
            </table>
          )}
        </div>
        <div className="card">
          <div className="card-title">服务状态</div>
          <div className="grid grid-3" style={{ gap: 8 }}>
            <div><div className="small muted">总运行</div><b>{ops.data?.total_runs ?? 0}</b></div>
            <div><div className="small muted">成功</div><b>{ops.data?.succeeded ?? 0}</b></div>
            <div><div className="small muted">失败</div><b>{ops.data?.failed ?? 0}</b></div>
            <div><div className="small muted">平均耗时</div><b>{Math.round(ops.data?.avg_latency_ms || 0)} ms</b></div>
          </div>
        </div>
      </div>

      <div className="grid grid-2">
        <div className="card">
          <div className="card-title">发布渠道</div>
          {listOf(chans.data).map((c) => <div key={c.id} className="row-between" style={{ padding: '4px 0' }}><Badge tone="info">{c.kind}</Badge><span className="small">{c.name} · {c.status}</span></div>)}
          <div className="row" style={{ marginTop: 10 }}>
            <select className="input" style={{ maxWidth: 180 }} value={newChan} onChange={(e) => setNewChan(e.target.value)}>
              {['api', 'portal', 'wecom', 'feishu', 'embed'].map((k) => <option key={k}>{k}</option>)}
            </select>
            <button className="btn btn-sm" onClick={addChan}>添加渠道</button>
          </div>
        </div>
        <div className="card">
          <div className="card-title">触发器</div>
          {listOf(trigs.data).length === 0 && <div className="small muted">暂无触发器</div>}
          {listOf(trigs.data).map((t) => <div key={t.id} className="row-between" style={{ padding: '4px 0' }}><Badge>{t.kind}</Badge><span className="small">{t.name} · {t.enabled ? '启用' : '停用'}</span></div>)}
          <div className="row" style={{ marginTop: 10 }}>
            <select className="input" style={{ maxWidth: 180 }} value={newTrig} onChange={(e) => setNewTrig(e.target.value)}>
              <option value="webhook">webhook</option><option value="schedule">schedule</option>
            </select>
            <button className="btn btn-sm" onClick={addTrig}>添加触发器</button>
          </div>
        </div>
      </div>
    </div>
  )
}

function OpsTab({ appId }) {
  const ops = useQuery({ queryKey: ['app-ops', appId], queryFn: () => api(`/apps/${appId}/ops`) })
  const runs = useQuery({ queryKey: ['runs', 'app', appId], queryFn: () => api(`/runs?app_id=${appId}&limit=20`) })
  const o = ops.data || {}
  return (
    <div className="stack">
      <div className="grid grid-4">
        <div className="stat"><div className="label">总运行</div><div className="value">{o.total_runs ?? 0}</div></div>
        <div className="stat"><div className="label">成功率</div><div className="value">{o.total_runs ? Math.round((o.succeeded / o.total_runs) * 100) : 0}%</div></div>
        <div className="stat"><div className="label">平均耗时</div><div className="value">{Math.round(o.avg_latency_ms || 0)}<span style={{ fontSize: 14 }}> ms</span></div></div>
        <div className="stat"><div className="label">Token 用量</div><div className="value">{fmtNum(o.tokens)}</div></div>
      </div>
      <div className="card">
        <div className="card-title">最近运行</div>
        <div className="table-wrap">
          <table className="table">
            <thead><tr><th>运行 ID</th><th>状态</th><th>开始</th><th>结束</th></tr></thead>
            <tbody>
              {listOf(runs.data).map((r) => (
                <tr key={r.id}><td><Link to={`/runs/${r.id}`} className="mono">{String(r.id).slice(0, 8)}</Link></td><td><StatusBadge status={r.status} /></td><td className="small muted">{fmtTime(r.created_at)}</td><td className="small muted">{fmtTime(r.ended_at)}</td></tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  )
}

function ChatPreview({ app, form, dirty, save }) {
  const [msgs, setMsgs] = useState([])
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState(null)

  const send = async () => {
    if (!text.trim() || busy) return
    const q = text.trim(); setText(''); setNotice(null)
    setMsgs((m) => [...m, { role: 'user', text: q }])
    setBusy(true)
    try {
      if (dirty) await save(true)
      const run = await api(`/apps/${app.id}/debug`, { method: 'POST', body: { input: { input: q, query: q } } })
      const done = await waitRun(run.id, 45000)
      if (done.status === 'succeeded') {
        let out = {}
        try { out = JSON.parse(done.output || '{}') } catch {}
        setMsgs((m) => [...m, { role: 'assistant', text: out.content || out.reply || out.text || JSON.stringify(out), citations: out.citations }])
      } else if (done.status === 'waiting_approval') {
        setNotice({ text: '该操作需要审批，已挂起。', runId: done.id })
        setMsgs((m) => [...m, { role: 'assistant', text: '⏳ 工具写操作需要审批，运行已挂起。请到运行详情或审批中心处理。' }])
      } else if (done.status === 'waiting_input') {
        setNotice({ text: '流程等待人工输入。', runId: done.id })
        setMsgs((m) => [...m, { role: 'assistant', text: '⏳ 流程等待人工输入：' + (done.error?.message || '') }])
      } else {
        setMsgs((m) => [...m, { role: 'assistant', text: `运行${done.status}：${done.error?.message || ''}` }])
      }
    } catch (e) {
      setMsgs((m) => [...m, { role: 'assistant', text: '错误：' + e.message }])
    } finally { setBusy(false) }
  }

  return (
    <div className="card">
      <div className="row-between" style={{ marginBottom: 8 }}>
        <div className="card-title" style={{ margin: 0 }}>对话预览</div>
        <button className="btn btn-sm btn-ghost" onClick={() => setMsgs([])}>清空</button>
      </div>
      <div className="small muted" style={{ marginBottom: 8 }}>草稿态可直接调试运行（不要求已发布）</div>
      <div className="chat">
        <div className="msgs">
          {msgs.length === 0 && <div className="empty">{form.config.welcome || '输入问题进行调试'}</div>}
          {msgs.map((m, i) => (
            <div key={i} className={`bubble ${m.role}`}>
              {m.text}
              {m.citations?.length > 0 && <div className="small" style={{ marginTop: 6, opacity: .85 }}>引用：{m.citations.map((c) => `${c.filename} p${c.page_from}`).join('；')}</div>}
            </div>
          ))}
        </div>
        <div className="composer">
          <input className="input" placeholder="输入消息..." value={text} onChange={(e) => setText(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') send() }} />
          <button className="btn btn-primary" onClick={send} disabled={busy}>{busy ? '...' : '发送'}</button>
        </div>
      </div>
      {notice && <Alert kind="warn"><span>{notice.text}</span><Link to={`/runs/${notice.runId}`} style={{ marginLeft: 8 }}>前往处理</Link></Alert>}
    </div>
  )
}
