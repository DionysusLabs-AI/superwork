import { useEffect, useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, fmtNum, fmtTime, listOf, waitRun, asObj } from '../api'
import { Alert, Badge, DiffView, Field, JsonEditor, Modal, StatusBadge, toast } from '../ui'
import Icon from '../icons'

const KIND_META = {
  standard: { label: '标准', desc: '模型 + 提示词 + 知识库 + 显式挂载工具，无沙箱，回复稳定' },
  workflow: { label: '单工作流', desc: '指定 workflow 响应所有对话，适合确定性流程' },
  agent: { label: 'Agent', desc: '自主规划、工具调用、写操作审批' },
  multi_agent: { label: '多 Agent', desc: '主控 Agent 委派子 Agent（≤20）协同完成任务' },
  claw: { label: 'Claw 等价', desc: '本地沙箱 + 内置工具 Read/Write/Edit/Glob/Grep/Bash（离线禁用联网）' },
}
const TABS = ['应用设置', '知识管理', '工作流管理', '应用发布', '应用运营']
const BUILTIN = ['read', 'write', 'edit', 'glob', 'grep', 'bash', 'web_search', 'web_fetch']

export default function AppEditor() {
  const { id } = useParams()
  const nav = useNavigate()
  const qc = useQueryClient()
  const [tab, setTab] = useState('应用设置')
  const appQ = useQuery({ queryKey: ['app', id], queryFn: () => api(`/apps/${id}`) })
  const providersQ = useQuery({ queryKey: ['providers'], queryFn: () => api('/model-providers') })
  const datasetsQ = useQuery({ queryKey: ['datasets'], queryFn: () => api('/datasets') })
  const toolsQ = useQuery({ queryKey: ['tools'], queryFn: () => api('/tools') })
  const wfsQ = useQuery({ queryKey: ['callables', 'workflow'], queryFn: () => api('/callables?kind=workflow') })
  const agentsQ = useQuery({ queryKey: ['callables', 'agent'], queryFn: () => api('/callables?kind=agent') })
  const skillsQ = useQuery({ queryKey: ['callables', 'skill'], queryFn: () => api('/callables?kind=skill') })
  const memQ = useQuery({ queryKey: ['memory'], queryFn: () => api('/memory-stores') })
  const meQ = useQuery({ queryKey: ['me'], queryFn: () => api('/auth/me') })
  const caps = meQ.data?.capabilities || {}
  const pro = !!(caps.pro_mode_allowed && caps.pro_mode)
  const app = appQ.data
  const [form, setForm] = useState(null)
  const [savedAt, setSavedAt] = useState('')
  const [saving, setSaving] = useState(false)
  const [optOpen, setOptOpen] = useState(false)
  const [optGoal, setOptGoal] = useState('')
  const [optBusy, setOptBusy] = useState(false)
  const [issues, setIssues] = useState(null)
  const [validating, setValidating] = useState(false)
  const [pubMsg, setPubMsg] = useState('')
  const [pubErr, setPubErr] = useState('')
  const [pendingAp, setPendingAp] = useState(null)

  useEffect(() => {
    if (!app) return
    setForm({
      name: app.name, description: app.description, kind: app.kind, callable_ref: app.callable_ref,
      config: { prompt: '', welcome: '', model: '', examples: [], knowledge: [], tools: [], sub_agents: [], skills: [], builtin_tools: [], memory_stores: [], variables: {}, ...(app.config || {}) },
    })
    setIssues(null); setPubMsg(''); setPubErr(''); setPendingAp(null)
  }, [app?.id, app?.updated_at])

  if (appQ.isLoading || !form) return <div className="muted" style={{ padding: 20 }}>加载中...</div>
  if (appQ.error) return <Alert kind="error">{appQ.error.message}</Alert>

  const cfg = form.config
  const setCfg = (patch) => setForm((f) => ({ ...f, config: { ...f.config, ...patch } }))
  const norm = (c) => JSON.stringify({ ...c, examples: c.examples || [], knowledge: [...(c.knowledge || [])].sort(), tools: [...(c.tools || [])].sort(), sub_agents: [...(c.sub_agents || [])].sort(), skills: [...(c.skills || [])].sort(), builtin_tools: [...(c.builtin_tools || [])].sort(), memory_stores: [...(c.memory_stores || [])].sort() })
  const dirty = norm(app.config || {}) !== norm(cfg) || app.name !== form.name || app.description !== form.description || app.kind !== form.kind || app.callable_ref !== form.callable_ref

  const save = async (silent) => {
    setSaving(true)
    try {
      await api(`/apps/${id}`, { method: 'PATCH', body: { name: form.name, description: form.description, kind: form.kind, callable_ref: form.callable_ref, config: form.config } })
      await qc.invalidateQueries({ queryKey: ['app', id] })
      qc.invalidateQueries({ queryKey: ['apps'] })
      setSavedAt(new Date().toLocaleTimeString('zh-CN', { hour12: false }))
      if (!silent) toast('草稿已保存')
    } catch (e) { toast(e.message, 'error') } finally { setSaving(false) }
  }
  const toggleList = (key, val, max) => {
    const cur = new Set(cfg[key] || [])
    if (cur.has(val)) cur.delete(val); else cur.add(val)
    setCfg({ [key]: [...cur].slice(0, max) })
  }

  const validate = async () => {
    setValidating(true); setPubErr(''); setPubMsg('')
    try {
      if (dirty) await save(true)
      const r = await api(`/apps/${id}/validate`, { method: 'POST' })
      setIssues(r.issues)
      if (r.valid) setPubMsg('发布前校验通过：模型可用、引用完整、配额未超限')
      return r
    } catch (e) { setPubErr(e.message); return { valid: false, issues: [] } } finally { setValidating(false) }
  }
  const publishNow = async () => {
    setPubErr(''); setPubMsg(''); setPendingAp(null); setTab('应用发布')
    try {
      if (dirty) await save(true)
      const v = await api(`/apps/${id}/validate`, { method: 'POST' })
      setIssues(v.issues)
      if (!v.valid) { setPubErr(`发布前校验未通过（${v.issues.length} 项），请先修复`); return }
      const r = await api(`/apps/${id}/publish`, { method: 'POST' })
      if (r.status === 'pending_approval') {
        setPendingAp(r.approval)
        setPubMsg(`发布申请已创建，等待审批（审批单 ${String(r.approval.id).slice(0, 8)}）`)
      } else {
        setPubMsg('发布成功')
        qc.invalidateQueries({ queryKey: ['app', id] }); qc.invalidateQueries({ queryKey: ['apps'] })
      }
    } catch (e) { setPubErr(e.message); if (e.details?.issues) setIssues(e.details.issues) }
  }
  const decidePending = async (approve) => {
    try {
      await api(`/approvals/${pendingAp.id}/decide`, { method: 'POST', body: { approve, comment: approve ? '批准发布' : '驳回' } })
      setPendingAp(null); setPubMsg(approve ? '已批准，发布成功' : '已驳回发布申请')
      qc.invalidateQueries({ queryKey: ['app', id] }); qc.invalidateQueries({ queryKey: ['apps'] }); qc.invalidateQueries({ queryKey: ['approvals'] })
    } catch (e) { setPubErr(e.message) }
  }
  const optimize = async () => {
    setOptBusy(true)
    try {
      if (dirty) await save(true)
      const r = await api(`/apps/${id}/optimize-prompt`, { method: 'POST', body: { instruction: optGoal } })
      setCfg({ prompt: r.prompt || cfg.prompt })
      setOptOpen(false); setOptGoal(''); toast('提示词已优化并写入草稿，请保存')
    } catch (e) { toast(e.message, 'error') } finally { setOptBusy(false) }
  }

  const toggleCodeInterpreter = () => {
    const next = !cfg.code_interpreter
    if (next && !caps.code) { toast('代码执行未开启：请联系管理员在「运维管理」开启代码执行并部署代码沙箱', 'error'); return }
    if (next && !caps.sandbox_configured) { toast('代码沙箱未部署（需要 compose 启用 code profile 并配置 SANDBOX_URL）', 'error'); return }
    setCfg({ code_interpreter: next })
  }
  const refsForKind = form.kind === 'workflow' ? listOf(wfsQ.data) : listOf(agentsQ.data)
  const boundWorkflows = (cfg.workflows || [])
  const counts = {
    knowledge: (cfg.knowledge || []).length, tools: (cfg.tools || []).length, sub_agents: (cfg.sub_agents || []).length,
    skills: (cfg.skills || []).length, examples: (cfg.examples || []).length, prompt: (cfg.prompt || '').length,
  }

  return (
    <div className="stack">
      <div className="row" style={{ fontSize: 12.5, color: 'var(--ink-3)', marginBottom: -6 }}>
        <Link to="/apps">应用开发</Link><Icon name="chevronRight" size={12} /><span>{form.name}</span>
      </div>
      <div className="row-between" style={{ alignItems: 'flex-start' }}>
        <div>
          <div className="row" style={{ gap: 8 }}>
            <h1 style={{ fontSize: 20, lineHeight: '28px', margin: 0 }}>{form.name || '未命名应用'}</h1>
            <Badge tone="info">{KIND_META[form.kind]?.label || form.kind}</Badge>
            <StatusBadge status={app.status} />
            {app.has_pending_diff ? <Badge tone="warn">待发布</Badge> : <Badge tone="ok">与已发布一致</Badge>}
            {cfg.code_interpreter && <Badge tone="info">代码解释器</Badge>}
          </div>
          <div className="small muted" style={{ marginTop: 4 }}>
            key <span className="mono">{app.key}</span> · 已发布 v{app.published_version} · 自动保存 {savedAt || fmtTime(app.autosaved_at)} {dirty && <span style={{ color: 'var(--warning)' }}>· 有未保存修改</span>}
          </div>
        </div>
        <div className="row">
          <button className="btn" onClick={() => save(false)} disabled={!dirty || saving}><Icon name="check" size={14} />{saving ? '保存中...' : '保存草稿'}</button>
          <button className="btn" onClick={() => setOptOpen(true)}><Icon name="sparkles" size={14} />智能协作</button>
          <button className="btn" onClick={() => nav('/eval')}><Icon name="eval" size={14} />评测</button>
          <button className="btn btn-primary" onClick={publishNow}><Icon name="upload" size={14} />发布</button>
        </div>
      </div>

      <div className="tabs" style={{ marginBottom: 4 }}>
        {TABS.map((t) => (
          <button key={t} className={`tab ${tab === t ? 'active' : ''}`} onClick={() => { setTab(t) }}>
            {t}{t === '工作流管理' && boundWorkflows.length > 0 && <span className="count">{boundWorkflows.length}</span>}
          </button>
        ))}
      </div>

      {tab === '应用设置' && (
        <div className="editor-layout">
          <div>
            <div className="editor-section">
              <div className="es-head"><div className="es-title">基本信息</div><Badge tone="muted">应用 ID {String(app.id).slice(0, 8)}</Badge></div>
              <div className="form-row">
                <Field label="应用名称"><input className="input" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></Field>
                <Field label="描述"><input className="input" value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} /></Field>
                <Field label="应用模式">
                  <select className="input" value={form.kind} onChange={(e) => setForm({ ...form, kind: e.target.value })}>
                    {Object.entries(KIND_META).map(([k, v]) => <option key={k} value={k}>{v.label}</option>)}
                  </select>
                </Field>
                {form.kind !== 'standard' && (
                  <Field label="绑定可调用体" hint="发布前校验要求该 callable 已发布">
                    <select className="input" value={form.callable_ref} onChange={(e) => setForm({ ...form, callable_ref: e.target.value })}>
                      <option value="">请选择已发布 {form.kind === 'workflow' ? '工作流' : 'Agent'}</option>
                      {refsForKind.map((c) => <option key={c.id} value={c.ref}>{c.ref}（v{c.current_version}）</option>)}
                    </select>
                  </Field>
                )}
              </div>
              <div className="small muted" style={{ marginTop: 8 }}>{KIND_META[form.kind]?.desc}</div>
            </div>

            {(form.kind === 'agent' || form.kind === 'multi_agent' || form.kind === 'claw') && (
              <div className="editor-section">
                <div className="es-head">
                  <div className="es-title">专业能力<span className="adv-tag">需专业模式</span></div>
                </div>
                {pro ? (
                  <div className="adv-panel-box" style={{ marginTop: 0 }}>
                    <div className="code-toggle-row">
                      <div>
                        <div className="fw600">代码解释器（Python 隔离沙箱）</div>
                        <div className="small muted" style={{ marginTop: 3 }}>
                          Agent 可调用内置 <span className="mono">python</span> 工具执行计算与数据处理（无外网、512MB 内存、单次 ≤30s），产物文件可在运行详情下载；写文件/执行属于写操作，走审批。发布时强制审批。
                        </div>
                      </div>
                      <button type="button" className={`pro-toggle ${cfg.code_interpreter ? 'on' : ''}`} onClick={toggleCodeInterpreter}>
                        <span>{cfg.code_interpreter ? '已开启' : '未开启'}</span><span className="switch"><i /></span>
                      </button>
                    </div>
                    {!caps.code && <Alert kind="warn">当前租户未开启代码执行，或沙箱服务未部署；开启后此开关才能生效。</Alert>}
                  </div>
                ) : (
                  <div className="adv-lock">开启顶栏「专业模式」后可配置代码解释器等高级能力；不确定时可先使用标准问答或 Agent。</div>
                )}
              </div>
            )}

            <div className="editor-section">
              <div className="es-head">
                <div className="es-title">模型与提示词<span className="count">{counts.prompt}/100000 字符</span></div>
                <button className="btn btn-sm" onClick={() => setOptOpen(true)}><Icon name="sparkles" size={13} />一键优化</button>
              </div>
              <div className="form-row" style={{ marginBottom: 12 }}>
                <Field label="模型" hint="留空使用租户默认 chat 模型；离线测试可选 mock-chat">
                  <select className="input" value={cfg.model || ''} onChange={(e) => setCfg({ model: e.target.value })}>
                    <option value="">默认 chat 模型</option>
                    {listOf(providersQ.data).filter((p) => p.model_type === 'chat').map((p) => <option key={p.id} value={p.key}>{p.key} · {p.model || p.kind}</option>)}
                  </select>
                </Field>
                <Field label="模型参数摘要" hint="Agent/Workflow 模式由绑定的 callable 决定模型">
                  <div className="input" style={{ display: 'flex', alignItems: 'center', background: '#f7f8fa', color: 'var(--ink-2)' }}>{cfg.model || '使用默认模型'} · 写操作强制审批</div>
                </Field>
              </div>
              <Field label="系统提示词" hint="定义助手角色、边界、输出格式与安全准则（作为 system prompt 注入）">
                <textarea className="input" rows={8} value={cfg.prompt || ''} onChange={(e) => setCfg({ prompt: e.target.value })} placeholder="例如：你是企业制度问答助手，仅依据知识库回答并使用 [编号] 引用来源；资料不足时明确说明。" />
              </Field>
            </div>

            <div className="editor-section">
              <div className="es-head"><div className="es-title">知识、工具与推理资源</div><span className="small muted">所有资源可被多个应用引用</span></div>
              <div className="grid grid-2" style={{ gap: 16 }}>
                <div>
                  <div className="section-title">知识库 <span className="small muted" style={{ fontWeight: 400 }}>已选 {counts.knowledge} · 引用数据集</span></div>
                  <div style={{ border: '1px solid var(--border-light)', borderRadius: 3, padding: 10, maxHeight: 168, overflowY: 'auto' }} className="check-list">
                    {listOf(datasetsQ.data).map((d) => (
                      <label key={d.id} className="checkbox">
                        <input type="checkbox" checked={(cfg.knowledge || []).includes(d.id)} onChange={() => toggleList('knowledge', d.id, 100)} />
                        <span className="flex1 ellipsis">{d.name}</span>
                        <span className="small muted nowrap">{d.doc_count} 文档 / {d.chunk_count} 块</span>
                      </label>
                    ))}
                    {listOf(datasetsQ.data).length === 0 && <div className="small muted">暂无知识库，请先到「知识库」创建并上传文档</div>}
                  </div>
                  <div className="small muted" style={{ marginTop: 6 }}>标准模式已支持自动检索 + 引用；也可在 Workflow 节点中显式配置。</div>
                </div>
                <div>
                  <div className="section-title">扩展工具与连接器 <span className="small muted" style={{ fontWeight: 400 }}>已选 {counts.tools} · 上限 1000</span></div>
                  <div style={{ border: '1px solid var(--border-light)', borderRadius: 3, padding: 10, maxHeight: 168, overflowY: 'auto' }} className="check-list">
                    {listOf(toolsQ.data).map((t) => (
                      <label key={t.id} className="checkbox">
                        <input type="checkbox" checked={(cfg.tools || []).includes(t.ref)} onChange={() => toggleList('tools', t.ref, 1000)} />
                        <span className="mono small flex1 ellipsis">{t.ref}</span>
                        <Badge tone={t.effect === 'write' ? 'warn' : 'muted'}>{t.effect || 'read'}</Badge>
                      </label>
                    ))}
                    {listOf(toolsQ.data).length === 0 && <div className="small muted">暂无工具，可在「连接器与工具」导入 OpenAPI 3 或接入 MCP</div>}
                  </div>
                  <div className="small muted" style={{ marginTop: 6 }}>effect=write 的工具在执行前强制进入审批挂起。</div>
                </div>
              </div>

              <details className="tech-details" open={pro} style={{ marginTop: 16 }}>
                <summary>高级资源：技能 Skills / 子 Agent{form.kind === 'claw' ? ' / 工作区内置工具' : ''}（专业模式）</summary>
                <div className="stack" style={{ marginTop: 10, gap: 14 }}>
              <div className="grid grid-2" style={{ gap: 16 }}>
                <div>
                  <div className="section-title">技能 Skills <span className="small muted" style={{ fontWeight: 400 }}>已选 {counts.skills} · 上限 80</span></div>
                  <div style={{ border: '1px solid var(--border-light)', borderRadius: 3, padding: 10, maxHeight: 140, overflowY: 'auto' }} className="check-list">
                    {listOf(skillsQ.data).map((sk) => (
                      <label key={sk.id} className="checkbox"><input type="checkbox" checked={(cfg.skills || []).includes(sk.ref)} onChange={() => toggleList('skills', sk.ref, 80)} /><span className="mono small flex1 ellipsis">{sk.ref}</span><span className="small muted">{sk.title}</span></label>
                    ))}
                    {listOf(skillsQ.data).length === 0 && <div className="small muted">暂无技能，可在「Skills」导入 SKILL.md</div>}
                  </div>
                </div>
                <div>
                  <div className="section-title">子 Agent <span className="small muted" style={{ fontWeight: 400 }}>已选 {counts.sub_agents} · 上限 20</span></div>
                  <div style={{ border: '1px solid var(--border-light)', borderRadius: 3, padding: 10, maxHeight: 140, overflowY: 'auto' }} className="check-list">
                    {listOf(agentsQ.data).map((a) => (
                      <label key={a.id} className="checkbox"><input type="checkbox" checked={(cfg.sub_agents || []).includes(a.ref)} onChange={() => toggleList('sub_agents', a.ref, 20)} /><span className="mono small flex1 ellipsis">{a.ref}</span><span className="small muted">{a.title}</span></label>
                    ))}
                    {listOf(agentsQ.data).length === 0 && <div className="small muted">暂无可用 Agent</div>}
                  </div>
                </div>
              </div>

              {form.kind === 'claw' && (
                <div style={{ marginTop: 16 }}>
                  <div className="section-title">Claw 内置工具 <span className="small muted" style={{ fontWeight: 400 }}>Read / Write / Edit / Glob / Grep / Bash；离线禁用 WebSearch / WebFetch</span></div>
                  <div className="style-chips">
                    {BUILTIN.map((b) => (
                      <button type="button" key={b} className={`chip clickable ${(cfg.builtin_tools || []).includes(b)} ? 'active' : ''}`} onClick={() => toggleList('builtin_tools', b, 8)}>
                        {b}{['write', 'edit', 'bash'].includes(b) ? ' · 审批' : ''}
                      </button>
                    ))}
                  </div>
                  <div className="small muted" style={{ marginTop: 6 }}>实际生效的内置工具由绑定的 Agent 的 builtin_tools 声明；此处为应用层展示与配置草稿。沙箱工作区按租户/应用隔离，路径不可逃逸。</div>
                </div>
              )}
                </div>
              </details>
            </div>

            <div className="editor-section">
              <div className="es-head"><div className="es-title">对话体验</div></div>
              <div className="form-row">
                <Field label={`欢迎语（${(cfg.welcome || '').length}/200 字）`}><input className="input" value={cfg.welcome || ''} maxLength={200} onChange={(e) => setCfg({ welcome: e.target.value })} placeholder="你好，请问有什么可以帮你？" /></Field>
                <Field label={`示例问题（${counts.examples}/3，每行一条）`}>
                  <textarea className="input" rows={3} value={(cfg.examples || []).join('\n')} onChange={(e) => setCfg({ examples: e.target.value.split('\n').map((s) => s.trim()).filter(Boolean).slice(0, 3) })} placeholder={'报销流程是什么？\n合同审批需要哪些材料？'} />
                </Field>
              </div>
            </div>

            <div className="editor-section">
              <div className="es-head"><div className="es-title">变量与记忆</div></div>
              <div className="grid grid-2" style={{ gap: 16 }}>
                <div>
                  <div className="section-title">变量（JSON）</div>
                  <JsonEditor value={cfg.variables || {}} rows={5} onChange={(v) => setCfg({ variables: v || {} })} />
                  <div className="small muted" style={{ marginTop: 4 }}>可用于提示词模板变量与 Workflow 上下文。</div>
                </div>
                <div>
                  <div className="section-title">长期记忆库 <span className="small muted" style={{ fontWeight: 400 }}>已选 {counts.memory_stores || (cfg.memory_stores || []).length}</span></div>
                  <div style={{ border: '1px solid var(--border-light)', borderRadius: 3, padding: 10, maxHeight: 120, overflowY: 'auto' }} className="check-list">
                    {listOf(memQ.data).map((m) => (
                      <label key={m.id} className="checkbox"><input type="checkbox" checked={(cfg.memory_stores || []).includes(m.id)} onChange={() => toggleList('memory_stores', m.id, 20)} /><span className="flex1 ellipsis">{m.name}</span><span className="small muted">{m.scope === 'user' ? '用户级' : '应用级'}</span></label>
                    ))}
                    {listOf(memQ.data).length === 0 && <div className="small muted">暂无记忆库，可在「记忆库」创建并写入条目</div>}
                  </div>
                </div>
              </div>
              <details style={{ marginTop: 14 }}>
                <summary style={{ cursor: 'pointer', fontSize: 13, color: 'var(--brand)' }}>高级设置（config JSON 原文）</summary>
                <div style={{ marginTop: 10 }}>
                  <JsonEditor key={JSON.stringify(cfg)} value={cfg} rows={12} onChange={(v) => v && setForm({ ...form, config: v })} />
                </div>
              </details>
            </div>

            <div className="row" style={{ marginTop: 14 }}>
              <button className="btn btn-primary" onClick={() => save(false)} disabled={!dirty || saving}><Icon name="check" size={14} />{saving ? '保存中...' : '保存草稿'}</button>
              <span className="small muted">草稿与已发布版本互不影响；发布需校验并走审批。</span>
            </div>
          </div>
          <div className="preview-panel"><ChatPreview app={app} form={form} dirty={dirty} save={save} /></div>
        </div>
      )}

      {tab === '知识管理' && (
        <KnowledgeTab app={app} form={form} datasets={listOf(datasetsQ.data)} setCfg={setCfg} save={() => save(false)} />
      )}
      {tab === '工作流管理' && (
        <WorkflowTab appId={id} appKey={app.key} workflows={listOf(wfsQ.data)} onChanged={() => qc.invalidateQueries({ queryKey: ['app', id] })} setCfg={setCfg} cfg={cfg} />
      )}
      {tab === '应用发布' && (
        <PublishTab app={app} issues={issues} validating={validating} validate={validate} pubMsg={pubMsg} pubErr={pubErr}
          pendingAp={pendingAp} publishNow={publishNow} decidePending={decidePending}
          onReload={() => { qc.invalidateQueries({ queryKey: ['app', id] }); qc.invalidateQueries({ queryKey: ['apps'] }) }} />
      )}
      {tab === '应用运营' && <OpsTab appId={id} />}

      {optOpen && (
        <Modal title="智能协作 · 一键优化提示词" onClose={() => setOptOpen(false)}>
          <Alert kind="info">调用当前模型对提示词进行结构化优化，结果写入草稿，不会自动发布。</Alert>
          <div style={{ height: 12 }} />
          <Field label="优化目标（可选）">
            <textarea className="input" rows={3} value={optGoal} onChange={(e) => setOptGoal(e.target.value)} placeholder="例如：让回答必须带引用编号，并明确拒答边界；或压缩到 300 字以内" />
          </Field>
          <Field label="当前提示词预览"><div className="code-light" style={{ maxHeight: 140 }}>{cfg.prompt || '（空）'}</div></Field>
          <div className="modal-actions">
            <button className="btn" onClick={() => setOptOpen(false)}>取消</button>
            <button className="btn btn-primary" onClick={optimize} disabled={optBusy}><Icon name="sparkles" size={14} />{optBusy ? '优化中...' : '生成优化建议并应用'}</button>
          </div>
        </Modal>
      )}
    </div>
  )
}

function KnowledgeTab({ app, form, datasets, setCfg, save }) {
  const bound = datasets.filter((d) => (form.config.knowledge || []).includes(d.id))
  return (
    <div className="card">
      <div className="row-between" style={{ marginBottom: 12 }}>
        <div><div className="card-title" style={{ margin: 0 }}>应用知识库绑定</div><div className="small muted" style={{ marginTop: 2 }}>绑定后在标准应用对话中自动检索并附带引用；明细管理（上传/分块/召回测试）前往 <Link to="/knowledge">知识库</Link>。</div></div>
        <Badge tone="info">已绑定 {bound.length}</Badge>
      </div>
      {bound.length === 0 && <Alert kind="warn">尚未绑定任何知识库。</Alert>}
      <div className="grid grid-2" style={{ marginTop: 12 }}>
        {bound.map((d) => (
          <div key={d.id} className="card" style={{ padding: 14 }}>
            <div className="row-between"><b>{d.name}</b><Badge tone="info">密级 {d.classification}</Badge></div>
            <div className="small muted" style={{ margin: '4px 0' }}>{d.description || '无描述'}</div>
            <div className="small">{d.doc_count} 个文档 · {d.chunk_count} 个分块 · 嵌入模型 {d.embedding_model || '默认/未配置'}</div>
            <div style={{ marginTop: 8 }}><button className="btn btn-sm btn-danger" onClick={() => setCfg({ knowledge: (form.config.knowledge || []).filter((x) => x !== d.id) })}>移除</button></div>
          </div>
        ))}
      </div>
      <div className="section-title" style={{ marginTop: 18 }}>可添加的数据集</div>
      {datasets.filter((d) => !(form.config.knowledge || []).includes(d.id)).map((d) => (
        <div key={d.id} className="row-between" style={{ padding: '8px 0', borderBottom: '1px solid var(--border-light)' }}>
          <div><b>{d.name}</b> <span className="small muted">· {d.doc_count} 文档 · {d.space_name} · 密级 {d.classification}</span></div>
          <button className="btn btn-sm" onClick={() => { setCfg({ knowledge: [...(form.config.knowledge || []), d.id] }); save() }}>绑定</button>
        </div>
      ))}
      {datasets.length === 0 && <div className="empty">暂无可用数据集</div>}
    </div>
  )
}

function WorkflowTab({ appId, appKey, workflows, onChanged }) {
  const qc = useQueryClient()
  const [sel, setSel] = useState('')
  const list = useQuery({ queryKey: ['app-wf', appId], queryFn: () => api(`/apps/${appId}/workflows`) })
  const add = async () => {
    if (!sel) return
    try {
      await api(`/apps/${appId}/workflows`, { method: 'POST', body: { callable_ref: sel, name: workflows.find((w) => w.ref === sel)?.title || '' } })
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
    if (!confirm(`确认移除工作流绑定「${w.name}」？`)) return
    try { await api(`/apps/${appId}/workflows/${w.id}`, { method: 'DELETE' }); qc.invalidateQueries({ queryKey: ['app-wf', appId] }); onChanged?.() } catch (e) { toast(e.message, 'error') }
  }
  return (
    <div className="card">
      <div className="row-between" style={{ marginBottom: 12 }}>
        <div><div className="card-title" style={{ margin: 0 }}>应用内工作流管理</div><div className="small muted" style={{ marginTop: 2 }}>工作流需已发布才能启用；未启用的工作流不能挂载到 Agent。画布支持 21 类节点拖拽编排与试运行。</div></div>
        <div className="row">
          <select className="input" style={{ width: 320 }} value={sel} onChange={(e) => setSel(e.target.value)}>
            <option value="">选择已发布工作流（{workflows.length}）</option>
            {workflows.map((c) => <option key={c.id} value={c.ref}>{c.ref}（v{c.current_version}）</option>)}
          </select>
          <button className="btn btn-primary" onClick={add} disabled={!sel}><Icon name="plus" size={14} />添加工作流</button>
        </div>
      </div>
      {listOf(list.data).length === 0 ? (
        <div className="empty"><Icon name="apps" size={28} /><div>尚未绑定工作流</div></div>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead><tr><th>名称</th><th>绑定工作流</th><th>发布状态</th><th>启用</th><th>更新时间</th><th>操作</th></tr></thead>
            <tbody>
              {listOf(list.data).map((w) => (
                <tr key={w.id}>
                  <td><b>{w.name}</b><div className="cell-sub">{w.description || '—'}</div></td>
                  <td>{w.workflow_id ? <Link to={`/workflows/${w.workflow_id}`}><span className="mono small">{w.workflow_ref || '编辑画布'}</span> · 打开画布</Link> : '-'}</td>
                  <td><StatusBadge status={w.publish_state} /></td>
                  <td><label className="checkbox"><input type="checkbox" checked={w.enabled} onChange={() => toggle(w)} />{w.enabled ? '已启用' : '未启用'}</label></td>
                  <td className="small muted">{fmtTime(w.updated_at)}</td>
                  <td className="actions-cell">
                    {w.workflow_id && <><Link className="btn btn-sm" to={`/workflows/${w.workflow_id}`}>编辑画布</Link>{' '}</>}
                    <button className="btn btn-sm btn-danger" onClick={() => del(w)}>移除</button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}

function PublishTab({ app, issues, validating, validate, pubMsg, pubErr, pendingAp, publishNow, decidePending, onReload }) {
  const diff = useQuery({ queryKey: ['app-diff', app.id, app.updated_at], queryFn: () => api(`/apps/${app.id}/diff`) })
  const pubs = useQuery({ queryKey: ['app-pubs', app.id], queryFn: () => api(`/apps/${app.id}/publications`) })
  const chans = useQuery({ queryKey: ['app-chans', app.id], queryFn: () => api(`/apps/${app.id}/channels`) })
  const trigs = useQuery({ queryKey: ['app-trigs', app.id], queryFn: () => api(`/apps/${app.id}/triggers`) })
  const ops = useQuery({ queryKey: ['app-ops', app.id], queryFn: () => api(`/apps/${app.id}/ops`) })
  const [newChan, setNewChan] = useState('api')
  const [trigKind, setTrigKind] = useState('webhook')
  const [trigName, setTrigName] = useState('')
  const [trigToken, setTrigToken] = useState('')
  const [trigInterval, setTrigInterval] = useState('300')

  const addChan = async () => {
    try { await api(`/apps/${app.id}/channels`, { method: 'POST', body: { kind: newChan, name: newChan } }); chans.refetch(); toast('渠道已添加') } catch (e) { toast(e.message, 'error') }
  }
  const delTrig = async (t) => {
    if (!confirm(`确认删除触发器「${t.name}」？`)) return
    try { await api(`/apps/${app.id}/triggers/${t.id}`, { method: 'DELETE' }); trigs.refetch(); toast('触发器已删除') } catch (e) { toast(e.message, 'error') }
  }
  const addTrig = async () => {
    const config = trigKind === 'webhook' ? { token: trigToken } : { interval_seconds: Math.max(10, Number(trigInterval) || 300), input: { input: '定时触发' } }
    try {
      await api(`/apps/${app.id}/triggers`, { method: 'POST', body: { kind: trigKind, name: trigName || trigKind, config } })
      trigs.refetch(); setTrigName(''); setTrigToken(''); toast(trigKind === 'schedule' ? '定时触发器已添加（最小间隔 10 秒）' : 'Webhook 触发器已添加')
    } catch (e) { toast(e.message, 'error') }
  }

  return (
    <div className="stack">
      {(pubMsg || pubErr) && <Alert kind={pubErr ? 'error' : 'ok'}>{pubErr || pubMsg}</Alert>}
      {pendingAp && (
        <Alert kind="warn">
          待审批：{pendingAp.summary}（审批单 <span className="mono">{String(pendingAp.id).slice(0, 8)}</span>）—— 应用发布需租户管理员批准后生效。
          <div className="row" style={{ marginTop: 8 }}>
            <button className="btn btn-ok btn-sm" onClick={() => decidePending(true)}>批准发布</button>
            <button className="btn btn-danger btn-sm" onClick={() => decidePending(false)}>驳回</button>
            <Link className="btn btn-sm btn-ghost" to="/approvals">前往审批中心</Link>
          </div>
        </Alert>
      )}

      <div className="editor-layout">
        <div className="stack">
          <div className="card">
            <div className="row-between" style={{ marginBottom: 10 }}>
              <div className="card-title" style={{ margin: 0 }}>发布前校验</div>
              <button className="btn" onClick={validate} disabled={validating}><Icon name="check" size={14} />{validating ? '校验中...' : '执行发布前校验'}</button>
            </div>
            <div className="small muted" style={{ marginBottom: 10 }}>校验项：模型可用性、绑定 callable 已发布且类型匹配、启用工作流已发布、知识库/工具引用存在、提示词/欢迎语/示例/子 Agent 配额上限。</div>
            {issues === null && <Alert kind="info">尚未校验。点击右上角「执行发布前校验」或直接点击右上角「发布」。</Alert>}
            {issues && issues.length === 0 && <Alert kind="ok">校验通过：模型可用、引用完整、配额未超限。可以发布当前草稿。</Alert>}
            {issues && issues.length > 0 && (
              <div className="stack" style={{ gap: 6 }}>
                {issues.map((it, i) => <Alert kind="error" key={i}><b>{it.field}</b>（{it.code}）：{it.message}</Alert>)}
              </div>
            )}
            <div className="row" style={{ marginTop: 12 }}>
              <button className="btn btn-primary" onClick={publishNow}><Icon name="upload" size={14} />发布当前草稿</button>
              <span className="small muted">发布将生成不可变 app_versions 快照并记录发布历史；发布/下架需审批。</span>
            </div>
          </div>

          <div className="card">
            <div className="card-title">待发布差异</div>
            {diff.isLoading ? <div className="muted">加载中...</div> : <DiffView diff={diff.data} />}
          </div>
        </div>

        <div className="stack">
          <div className="card">
            <div className="card-title">服务状态</div>
            <div className="grid grid-2" style={{ gap: 10 }}>
              <div><div className="small muted">总运行</div><div className="fw600" style={{ fontSize: 20 }}>{ops.data?.total_runs ?? 0}</div></div>
              <div><div className="small muted">成功 / 失败</div><div className="fw600" style={{ fontSize: 20 }}>{ops.data?.succeeded ?? 0} / {ops.data?.failed ?? 0}</div></div>
              <div><div className="small muted">平均耗时</div><div className="fw600" style={{ fontSize: 20 }}>{Math.round(ops.data?.avg_latency_ms || 0)}<span className="small"> ms</span></div></div>
              <div><div className="small muted">Token 用量</div><div className="fw600" style={{ fontSize: 20 }}>{fmtNum(ops.data?.tokens || 0)}</div></div>
            </div>
            <div className="mt12"><Link to="/runs">查看全部运行 →</Link></div>
          </div>

          <div className="card">
            <div className="card-title">发布历史</div>
            {listOf(pubs.data).length === 0 ? <div className="small muted">暂无发布记录</div> : (
              <table className="table">
                <thead><tr><th>版本</th><th>渠道</th><th>状态</th><th>时间</th></tr></thead>
                <tbody>{listOf(pubs.data).map((p) => <tr key={p.id}><td><b>v{p.version}</b></td><td>{p.channel}</td><td><StatusBadge status={p.status} /></td><td className="small muted nowrap">{fmtTime(p.created_at)}</td></tr>)}</tbody>
              </table>
            )}
          </div>

          <div className="card">
            <div className="card-title">发布渠道</div>
            {listOf(chans.data).map((c) => <div key={c.id} className="row-between" style={{ padding: '5px 0' }}><Badge tone="info">{c.kind}</Badge><span className="small flex1">{c.name} · {c.status}</span></div>)}
            <div className="row" style={{ marginTop: 10 }}>
              <select className="input" style={{ maxWidth: 140 }} value={newChan} onChange={(e) => setNewChan(e.target.value)}>
                {['api', 'portal', 'wecom', 'feishu', 'embed'].map((k) => <option key={k}>{k}</option>)}
              </select>
              <button className="btn btn-sm" onClick={addChan}>添加渠道</button>
            </div>
          </div>

          <div className="card">
            <div className="card-title">触发器</div>
            {listOf(trigs.data).length === 0 && <div className="small muted" style={{ marginBottom: 8 }}>暂无触发器</div>}
            {listOf(trigs.data).map((t) => (
              <div key={t.id} style={{ padding: '8px 0', borderBottom: '1px solid var(--border-light)' }}>
                <div className="row-between"><div className="row"><Badge tone={t.kind === 'webhook' ? 'info' : 'muted'}>{t.kind}</Badge><b>{t.name}</b></div><div className="row"><span className="small muted">{t.enabled ? '启用' : '停用'}</span><button className="btn btn-sm btn-danger" onClick={() => delTrig(t)}>删除</button></div></div>
                <div className="small muted" style={{ marginTop: 3 }}>
                  {t.next_run_at ? `下次触发 ${fmtTime(t.next_run_at)} · ` : ''}{t.last_run_at ? `上次 ${fmtTime(t.last_run_at)}` : '尚未触发'}
                </div>
                {t.kind === 'webhook' && (
                  <div className="mono small" style={{ marginTop: 4, wordBreak: 'break-all', color: 'var(--ink-2)' }}>POST /api/v1/hooks/{app.key}/{t.id}{t.config?.token ? ' · Header X-Trigger-Token' : ' · 无需令牌'}</div>
                )}
              </div>
            ))}
            <div style={{ marginTop: 10 }}>
              <div className="row" style={{ marginBottom: 8 }}>
                <select className="input" style={{ maxWidth: 120 }} value={trigKind} onChange={(e) => setTrigKind(e.target.value)}>
                  <option value="webhook">webhook</option><option value="schedule">schedule</option>
                </select>
                <input className="input" style={{ maxWidth: 140 }} placeholder="名称" value={trigName} onChange={(e) => setTrigName(e.target.value)} />
              </div>
              {trigKind === 'webhook'
                ? <input className="input" placeholder="触发令牌 Token（可选）" value={trigToken} onChange={(e) => setTrigToken(e.target.value)} />
                : <input className="input" type="number" min="10" placeholder="间隔秒数（≥10）" value={trigInterval} onChange={(e) => setTrigInterval(e.target.value)} />}
              <button className="btn btn-sm btn-primary" style={{ marginTop: 8 }} onClick={addTrig}><Icon name="plus" size={13} />添加触发器</button>
            </div>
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
  const rate = o.total_runs ? Math.round((o.succeeded / o.total_runs) * 100) : 0
  return (
    <div className="stack">
      <div className="grid grid-4">
        <div className="stat"><div className="ico"><Icon name="runs" size={17} /></div><div className="label">总运行次数</div><div className="value">{o.total_runs ?? 0}</div></div>
        <div className="stat"><div className="ico"><Icon name="check" size={17} /></div><div className="label">成功率</div><div className="value">{rate}<small>%</small></div></div>
        <div className="stat"><div className="ico"><Icon name="usage" size={17} /></div><div className="label">平均耗时</div><div className="value">{Math.round(o.avg_latency_ms || 0)}<small>ms</small></div></div>
        <div className="stat"><div className="ico"><Icon name="models" size={17} /></div><div className="label">Token 用量</div><div className="value">{fmtNum(o.tokens)}</div></div>
      </div>
      <div className="card">
        <div className="row-between" style={{ marginBottom: 10 }}>
          <div className="card-title" style={{ margin: 0 }}>最近运行</div>
          <Link to="/runs" className="small">全部运行 →</Link>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead><tr><th>运行 ID</th><th>状态</th><th>开始时间</th><th>结束时间</th><th>耗时</th><th></th></tr></thead>
            <tbody>
              {listOf(runs.data).map((r) => {
                const ms = r.started_at && r.ended_at ? new Date(r.ended_at) - new Date(r.started_at) : null
                return (
                  <tr key={r.id}>
                    <td><Link to={`/runs/${r.id}`} className="mono">{String(r.id).slice(0, 8)}</Link></td>
                    <td><StatusBadge status={r.status} /></td>
                    <td className="small muted">{fmtTime(r.created_at)}</td>
                    <td className="small muted">{fmtTime(r.ended_at)}</td>
                    <td className="small">{ms != null ? `${ms} ms` : '-'}</td>
                    <td><Link className="btn btn-sm" to={`/runs/${r.id}`}>详情</Link></td>
                  </tr>
                )
              })}
            </tbody>
          </table>
          {listOf(runs.data).length === 0 && <div className="empty">暂无运行记录</div>}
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
      const done = await waitRun(run.id, 60000)
      if (done.status === 'succeeded') {
        const out = asObj(done.output)
        setMsgs((m) => [...m, { role: 'assistant', text: out.content || out.reply || out.text || JSON.stringify(out), citations: out.citations }])
      } else if (done.status === 'waiting_approval') {
        setNotice({ text: '该操作需要审批，运行已挂起。可前往运行详情或审批中心批准后自动续跑。', runId: done.id, kind: 'warn' })
        setMsgs((m) => [...m, { role: 'assistant', text: '⏳ 工具写操作等待审批，运行已挂起。' }])
      } else if (done.status === 'waiting_input') {
        setNotice({ text: '流程等待人工输入：' + (done.error?.message || ''), runId: done.id, kind: 'info' })
        setMsgs((m) => [...m, { role: 'assistant', text: '⏳ 流程等待人工输入，请前往运行详情提交。' }])
      } else {
        setMsgs((m) => [...m, { role: 'assistant', text: `运行${done.status === 'failed' ? '失败' : done.status}：${done.error?.message || ''}` }])
      }
    } catch (e) {
      setMsgs((m) => [...m, { role: 'assistant', text: '错误：' + e.message }])
    } finally { setBusy(false) }
  }

  return (
    <div className="card" style={{ padding: 16 }}>
      <div className="row-between" style={{ marginBottom: 10 }}>
        <div className="row" style={{ gap: 6 }}><div className="card-title" style={{ margin: 0 }}>预览与调试</div><Badge tone="warn">草稿态</Badge></div>
        <button className="btn btn-sm btn-ghost" onClick={() => { setMsgs([]); setNotice(null) }}>清空</button>
      </div>
      <div className="small muted" style={{ marginBottom: 10 }}>可直接用当前草稿调试运行（不要求已发布）</div>
      <div className="chat">
        <div className="msgs">
          {msgs.length === 0 && (
            <div className="empty" style={{ padding: '28px 8px' }}>
              <Icon name="portal" size={26} />
              <div style={{ marginTop: 6 }}>{form.config.welcome || '发送消息，预览当前应用效果'}</div>
              {form.config.examples?.length > 0 && (
                <div className="style-chips" style={{ justifyContent: 'center', marginTop: 10 }}>
                  {form.config.examples.map((ex) => <button key={ex} className="chip clickable" onClick={() => setText(ex)}>{ex}</button>)}
                </div>
              )}
            </div>
          )}
          {msgs.map((m, i) => (
            <div key={i} className={`bubble ${m.role}`}>
              {m.text}
              {m.citations?.length > 0 && (
                <div className="small" style={{ marginTop: 6, opacity: .9 }}>
                  {m.citations.map((c, j) => <div key={j}>[{j + 1}] {c.filename} 第 {c.page_from} 页</div>)}
                </div>
              )}
            </div>
          ))}
          {busy && <div className="bubble assistant"><span className="muted">正在运行...</span></div>}
        </div>
        <div className="composer">
          <input className="input" placeholder="输入消息，Enter 发送..." value={text} onChange={(e) => setText(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter' && !e.nativeEvent.isComposing) send() }} />
          <button className="btn btn-primary" onClick={send} disabled={busy || !text.trim()}><Icon name="play" size={13} />{busy ? '...' : '发送'}</button>
        </div>
      </div>
      {notice && <div style={{ marginTop: 10 }}><Alert kind={notice.kind}><span>{notice.text}</span><Link to={`/runs/${notice.runId}`} style={{ marginLeft: 8, fontWeight: 500 }}>前往处理 →</Link></Alert></div>}
    </div>
  )
}
