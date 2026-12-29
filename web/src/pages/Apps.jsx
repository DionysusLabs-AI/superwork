import { useEffect, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'
import { api, listOf, fmtTime, getActiveSpaceId } from '../api'
import { Alert, Badge, Field, Modal, StatusBadge, toast, Select, MoreMenu } from '../ui'
import Icon from '../icons'
import { AppIcon } from '../AppIcon'

// 分层：常用三种模式直接展示；多 Agent / Claw 放在「高级模式」里，并受租户能力开关控制
const MODES = [
  { key: 'standard', label: '标准问答', desc: '模型 + 提示词 + 知识库 + 显式挂载工具，无沙箱，回复稳定', tier: 'common' },
  { key: 'workflow', label: '单工作流', desc: '指定已发布 workflow 响应所有对话，确定性流程', tier: 'common' },
  { key: 'agent', label: 'Agent', desc: '自主规划、工具调用、写操作审批', tier: 'common' },
  { key: 'multi_agent', label: '多 Agent', desc: '主控 Agent 委派子 Agent（≤20）协同', tier: 'advanced', cap: 'multi_agent', capLabel: '多 Agent 能力未开启（管理员在运维管理开启）' },
  { key: 'claw', label: '本地工作区', desc: '本地隔离工作区 + 内置工具 Read/Write/Edit/Glob/Grep/Bash（离线禁用联网）', tier: 'advanced', cap: 'claw', capLabel: '本地工作区能力未开启（管理员在运维管理开启）' },
]
const KIND_LABEL = Object.fromEntries(MODES.map((m) => [m.key, m.label]))

export default function Apps() {
  const qc = useQueryClient()
  const nav = useNavigate()
  const [spaceId] = useState(getActiveSpaceId())
  const apps = useQuery({ queryKey: ['apps', spaceId], queryFn: () => api('/apps' + (spaceId ? `?space_id=${spaceId}` : '')), refetchInterval: 8000 })
  const workflows = useQuery({ queryKey: ['callables', 'workflow'], queryFn: () => api('/callables?kind=workflow') })
  const agents = useQuery({ queryKey: ['callables', 'agent'], queryFn: () => api('/callables?kind=agent') })
  const meQ = useQuery({ queryKey: ['me'], queryFn: () => api('/auth/me') })
  const caps = meQ.data?.capabilities || {}
  const [status, setStatus] = useState('')
  const [kindF, setKindF] = useState('')
  const [q, setQ] = useState('')
  const [show, setShow] = useState(false)
  const [advOpen, setAdvOpen] = useState(false)
  const [err, setErr] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const EMPTY = { key: '', name: '', description: '', kind: 'standard', callable_ref: '', prompt: '', welcome: '你好，请问有什么可以帮你？', model: '' }
  const [form, setForm] = useState(EMPTY)
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.value })
  const refs = form.kind === 'workflow' ? listOf(workflows.data) : listOf(agents.data)
  const needsRef = form.kind !== 'standard'
  const modeLocked = (m) => m.cap && !caps[m.cap]

  useEffect(() => { if (!show) { setErr(''); setAdvOpen(false) } }, [show])

  const openCreate = (kind = 'standard') => {
    const m = MODES.find((x) => x.key === kind)
    if (m?.tier === 'advanced') setAdvOpen(true)
    setForm({ ...EMPTY, kind }); setErr(''); setShow(true)
  }

  const create = async (e) => {
    e.preventDefault(); setErr('')
    if (!form.key.trim() || !form.name.trim()) { setErr('应用标识 key 与应用名称为必填'); return }
    if (needsRef && !form.callable_ref) { setErr(`「${KIND_LABEL[form.kind]}」模式需要绑定已发布的 ${form.kind === 'workflow' ? '工作流' : 'Agent'}`); return }
    setSubmitting(true)
    const config = { prompt: form.prompt, welcome: form.welcome, model: form.model, examples: [] }
    try {
      const app = await api('/apps', { method: 'POST', body: { key: form.key.trim(), name: form.name.trim(), description: form.description, kind: form.kind, callable_ref: needsRef ? form.callable_ref : '', config } })
      toast('应用已创建')
      setShow(false); setForm(EMPTY)
      qc.invalidateQueries({ queryKey: ['apps'] })
      nav(`/apps/${app.id}`)
    } catch (e2) { setErr(e2.message) } finally { setSubmitting(false) }
  }

  const archiveApp = async (a) => {
    if (!confirm(`确认下架应用「${a.name}」？下架需审批，下架后员工无法在应用入口使用。`)) return
    try { const r = await api(`/apps/${a.id}/archive`, { method: 'POST', body: {} }); toast(r.status === 'pending_approval' ? '下架申请已提交，等待审批' : '应用已下架'); qc.invalidateQueries({ queryKey: ['apps'] }); qc.invalidateQueries({ queryKey: ['approvals'] }) } catch (e) { toast(e.message, 'error') }
  }
  const deleteApp = async (a) => {
    if (!confirm(`确认彻底删除应用「${a.name}」？删除不可恢复（已发布应用需先下架）。`)) return
    try { await api(`/apps/${a.id}`, { method: 'DELETE' }); toast('应用已删除'); qc.invalidateQueries({ queryKey: ['apps'] }) } catch (e) { toast(e.message, 'error') }
  }
  const all = listOf(apps.data)
  const list = all.filter((a) => (!status || a.status === status) && (!kindF || a.kind === kindF) && (!q.trim() || (a.name + a.key + (a.description || '')).toLowerCase().includes(q.trim().toLowerCase())))
  const commonModes = MODES.filter((m) => m.tier === 'common')
  const advModes = MODES.filter((m) => m.tier === 'advanced')

  const modeCard = (m) => {
    const locked = modeLocked(m)
    return (
      <button type="button" key={m.key} disabled={locked}
        className={`mode-card ${form.kind === m.key ? 'active' : ''} ${locked ? 'locked' : ''}`}
        title={locked ? m.capLabel : m.desc}
        onClick={() => !locked && setForm({ ...form, kind: m.key, callable_ref: '' })}>
        <div className="m-title">{m.label}{form.kind === m.key && <Icon name="check" size={14} style={{ color: 'var(--brand)' }} />}</div>
        <div className="m-desc">{locked ? m.capLabel : m.desc}</div>
      </button>
    )
  }

  return (
    <div>
      <div className="page-head">
        <div>
          <h1>应用开发</h1>
          <p>应用是交付单元：引用 Workflow / Agent / Skill / 知识库 / 连接器，按模式编排；草稿自动保存，发布与下架走审批。</p>
        </div>
        <div className="actions">
          <Link className="btn" to="/templates"><Icon name="template" size={15} />应用模板</Link>
          <button className="btn btn-primary" onClick={() => openCreate('standard')}><Icon name="plus" size={15} />新建应用</button>
        </div>
      </div>

      <div className="filters">
        <div className="seg">
          {[['', '全部'], ['published', '已发布'], ['draft', '草稿'], ['archived', '已下架']].map(([v, l]) => (
            <button key={v} className={status === v ? 'active' : ''} onClick={() => setStatus(v)}>{l}{v === '' ? ` ${all.length}` : ` ${all.filter((a) => a.status === v).length}`}</button>
          ))}
        </div>
        <Select className="input" style={{ width: 140 }} value={kindF} onChange={(e) => setKindF(e.target.value)}>
          <option value="">全部模式</option>
          {MODES.filter((m) => !modeLocked(m)).map((m) => <option key={m.key} value={m.key}>{m.label}</option>)}
        </Select>
        <div className="spacer" />
        <div className="search-box">
          <Icon name="search" size={14} />
          <input className="input" placeholder="搜索应用名称 / 标识" value={q} onChange={(e) => setQ(e.target.value)} />
        </div>
      </div>

      <div className="card" style={{ padding: '4px 0 0' }}>
        {list.length === 0 ? (
          <div className="empty" style={{ padding: '44px 16px' }}>
            <Icon name="apps" size={34} />
            <div style={{ marginBottom: 12 }}>{all.length === 0 ? '还没有应用，可以到工作台一句话生成，或选择一种模式手动创建' : '没有符合筛选条件的应用'}</div>
            {all.length === 0 && <div className="row" style={{ justifyContent: 'center' }}><Link className="btn" to="/">去工作台生成</Link><button className="btn btn-primary" onClick={() => openCreate('standard')}><Icon name="plus" size={15} />新建应用</button></div>}
          </div>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>应用</th><th>模式</th><th>绑定可调用体</th><th>状态</th><th>发布状态</th><th>更新时间</th><th style={{ width: 150 }}>操作</th></tr></thead>
              <tbody>
                {list.map((a) => (
                  <tr key={a.id}>
                    <td>
                      <div className="apps-cell">
                        <AppIcon size={38} />
                        <div style={{ minWidth: 0 }}>
                          <Link to={`/apps/${a.id}`} className="apps-name">{a.name}</Link>
                          <div className="cell-sub"><span className="mono">{a.key}</span>{a.description ? ` · ${a.description}` : ''}</div>
                        </div>
                      </div>
                    </td>
                    <td><Badge tone="info">{KIND_LABEL[a.kind] || a.kind}</Badge></td>
                    <td className="mono small">{a.callable_ref || <span className="muted">—</span>}</td>
                    <td><StatusBadge status={a.status} /></td>
                    <td>{a.has_pending_diff ? <Badge tone="warn">有未发布变更</Badge> : <Badge tone="ok">与发布一致</Badge>}</td>
                    <td className="small muted">{fmtTime(a.updated_at)}</td>
                    <td className="actions-cell">
                      <Link className="btn btn-sm btn-primary" to={`/apps/${a.id}`}>打开编辑器</Link>
                      <MoreMenu items={[
                        a.status === 'published' ? { label: '下架（需审批）', onClick: () => archiveApp(a) } : null,
                        a.status !== 'published' ? { label: '删除', danger: true, onClick: () => deleteApp(a) } : null,
                      ]} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {show && (
        <Modal title="新建应用" onClose={() => setShow(false)} wide>
          {err && <Alert kind="error">{err}</Alert>}
          <form onSubmit={create} style={{ marginTop: 6 }}>
            <div className="field">
              <label>应用模式</label>
              <div className="mode-grid mode-grid-3">
                {commonModes.map(modeCard)}
              </div>
              <button type="button" className="adv-panel-toggle" onClick={() => setAdvOpen((v) => !v)}>
                <Icon name={advOpen ? 'chevron' : 'chevronRight'} size={12} />
                <span>高级模式（多 Agent 协同 / 本地隔离工作区）</span>
                <span className="adv-tag">专业用户</span>
              </button>
              {advOpen && (
                <div className="adv-panel-box">
                  <div className="mode-grid mode-grid-2">
                    {advModes.map(modeCard)}
                  </div>
                  <div className="small muted" style={{ marginTop: 8 }}>高级模式依赖租户能力开关与独立沙箱服务；不确定先用标准问答或 Agent，之后可切换。</div>
                </div>
              )}
            </div>
            <div className="form-row" style={{ marginTop: 14 }}>
              <Field label="应用标识 key" hint="租户内唯一，仅字母数字 _ . -"><input className="input" value={form.key} onChange={set('key')} placeholder="如 contract-assistant" required /></Field>
              <Field label="应用名称"><input className="input" value={form.name} onChange={set('name')} placeholder="如 合同审查助手" required /></Field>
            </div>
            <Field label="描述"><input className="input" value={form.description} onChange={set('description')} placeholder="简要说明应用用途" /></Field>
            {needsRef && (
              <Field label={`绑定可调用体（已发布 ${form.kind === 'workflow' ? '工作流' : 'Agent'}）`} hint={form.kind === 'claw' ? '本地工作区模式需绑定在 Agent 管理中声明了 builtin_tools 的 Agent' : form.kind === 'multi_agent' ? '多 Agent 模式需绑定声明了 sub_agents 的 Agent' : '发布前校验要求该 callable 已发布'}>
                <Select className="input" value={form.callable_ref} onChange={set('callable_ref')}>
                  <option value="">请选择</option>
                  {refs.map((c) => <option key={c.id} value={c.ref}>{c.ref} · {c.title || c.key}（v{c.current_version}）</option>)}
                </Select>
                {refs.length === 0 && <span className="hint" style={{ color: 'var(--warning)' }}>暂无可用的{form.kind === 'workflow' ? '工作流' : ' Agent'}，请先到「{form.kind === 'workflow' ? '工作流编排 / Agent 管理' : 'Agent 管理'}」创建并发布。</span>}
              </Field>
            )}
            {form.kind === 'standard' && (
              <>
                <Field label="系统提示词" hint="标准模式生效；其余模式由绑定的 workflow / agent 决定"><textarea className="input" rows={4} value={form.prompt} onChange={set('prompt')} placeholder="你是企业知识助手，仅依据知识库回答并引用来源。" /></Field>
                <div className="form-row">
                  <Field label="欢迎语（≤200 字）"><input className="input" value={form.welcome} onChange={set('welcome')} maxLength={200} /></Field>
                  <Field label="模型（可选）" hint="留空使用租户默认 chat 模型"><input className="input" value={form.model} onChange={set('model')} placeholder="如 deepseek-chat / mock-chat" /></Field>
                </div>
              </>
            )}
            <div className="modal-actions">
              <button type="button" className="btn" onClick={() => setShow(false)}>取消</button>
              <button className="btn btn-primary" disabled={submitting}>{submitting ? '创建中...' : '创建并进入编辑器'}</button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  )
}
