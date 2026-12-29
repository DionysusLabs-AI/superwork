import { useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, downloadFile, fmtNum, fmtTime, listOf } from '../api'
import { Alert, Badge, Field, Modal, StatusBadge, toast, Select } from '../ui'
import Icon from '../icons'

export function Usage() {
  const [by, setBy] = useState('kind')
  const totals = useQuery({ queryKey: ['usage'], queryFn: () => api('/usage') })
  const summary = useQuery({ queryKey: ['usage-summary', by], queryFn: () => api(`/usage/summary?by=${by}`) })
  const t = totals.data?.totals || {}
  const rows = listOf(summary.data)
  const maxQty = useMemo(() => Math.max(1, ...rows.map((r) => r.qty || 0)), [rows])
  return (
    <div className="stack">
      <div className="page-head">
        <div><h1>数据报表</h1><p>按空间 / 应用 / 模型 / 用户 / 日期聚合用量；PU 等价 = Token/1000 + 工具调用×2 + 步骤。配额与限频设置见「计费资源」。</p></div>
        <div className="actions"><Link className="btn" to="/billing">计费资源与配额 →</Link></div>
      </div>
      <div className="grid grid-4">
        <div className="stat"><div className="ico"><Icon name="models" size={18} /></div><div className="label">模型 Token</div><div className="value">{fmtNum(t.model_tokens)}</div></div>
        <div className="stat"><div className="ico"><Icon name="tools" size={18} /></div><div className="label">工具调用</div><div className="value">{fmtNum(t.tool_calls)}</div></div>
        <div className="stat"><div className="ico"><Icon name="runs" size={18} /></div><div className="label">执行步骤</div><div className="value">{fmtNum(t.steps)}</div></div>
        <div className="stat"><div className="ico"><Icon name="billing" size={18} /></div><div className="label">PU 等价</div><div className="value">{fmtNum(totals.data?.pu_equivalent)}</div></div>
      </div>
      <div className="card">
        <div className="row-between" style={{ marginBottom: 10 }}>
          <div className="card-title" style={{ margin: 0 }}>用量明细</div>
          <Select className="input" style={{ width: 160 }} value={by} onChange={(e) => setBy(e.target.value)}>
            <option value="kind">按类型</option><option value="space">按空间</option><option value="app">按应用</option><option value="model">按模型</option><option value="user">按用户</option><option value="day">按日期</option>
          </Select>
        </div>
        {rows.length === 0 ? <div className="empty">暂无用量数据</div> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>维度</th><th>类型</th><th>数量</th><th style={{ width: 200 }}>占比</th><th>记录数</th></tr></thead>
              <tbody>
                {rows.map((r, i) => (
                  <tr key={i}>
                    <td className="mono small">{r.key || <span className="muted">全部</span>}</td>
                    <td><Badge tone="muted">{r.kind}</Badge></td>
                    <td className="fw600">{fmtNum(r.qty)}</td>
                    <td><div className="quota-bar" style={{ marginTop: 0 }}><i style={{ width: `${Math.min(100, Math.round((r.qty / maxQty) * 100))}%` }} /></div></td>
                    <td className="small muted">{r.entries}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  )
}

export function Permissions() {
  const qc = useQueryClient()
  const users = useQuery({ queryKey: ['users'], queryFn: () => api('/users') })
  const spaces = useQuery({ queryKey: ['spaces'], queryFn: () => api('/spaces') })
  const roles = useQuery({ queryKey: ['roles'], queryFn: () => api('/roles') })
  const resets = useQuery({ queryKey: ['password-resets'], queryFn: () => api('/users/password-resets'), refetchInterval: 15000 })
  const [userForm, setUserForm] = useState({ email: '', display_name: '', password: '', role: 'member' })
  const [spaceForm, setSpaceForm] = useState({ name: '', slug: '' })
  const [member, setMember] = useState({ space_id: '', email: '', role: 'editor' })
  const [msg, setMsg] = useState(''); const [err, setErr] = useState('')
  const [members, setMembers] = useState(null)
  const [resetTarget, setResetTarget] = useState(null) // { user, request }

  const createUser = async () => {
    setErr(''); setMsg('')
    try { await api('/users', { method: 'POST', body: userForm }); setMsg('用户已创建'); setUserForm({ email: '', display_name: '', password: '', role: 'member' }); qc.invalidateQueries({ queryKey: ['users'] }) } catch (e) { setErr(e.message) }
  }
  const createSpace = async () => {
    setErr(''); setMsg('')
    try { await api('/spaces', { method: 'POST', body: spaceForm }); setMsg('空间已创建'); setSpaceForm({ name: '', slug: '' }); qc.invalidateQueries({ queryKey: ['spaces'] }) } catch (e) { setErr(e.message) }
  }
  const addMember = async () => {
    setErr(''); setMsg('')
    try { await api(`/spaces/${member.space_id}/members`, { method: 'POST', body: { email: member.email, role: member.role } }); setMsg('空间成员已添加'); setMembers(null) } catch (e) { setErr(e.message) }
  }
  const viewMembers = async (s) => {
    try { const r = await api(`/spaces/${s.id}/members`); setMembers({ space: s, items: listOf(r) }) } catch (e) { toast(e.message, 'error') }
  }
  const rejectReset = async (r) => {
    if (!confirm(`确认忽略 ${r.email} 的密码重置申请？`)) return
    try {
      await api(`/users/password-resets/${r.id}/resolve`, { method: 'POST', body: { action: 'reject', note: '管理员已忽略' } })
      toast('已忽略该申请'); qc.invalidateQueries({ queryKey: ['password-resets'] })
    } catch (e) { toast(e.message, 'error') }
  }
  const resetList = listOf(resets.data)
  const pendingResets = resetList.filter((r) => r.status === 'pending')

  return (
    <div className="stack">
      <div className="page-head"><div><h1>权限管理</h1><p>账号、角色与空间成员管理；用户忘记密码时在此审批重置申请并设置临时密码。数据权限按租户 → 空间 → 资源三级 + 数据集密级过滤（data_scope 由服务端计算，不信任模型输出）。</p></div></div>
      {msg && <Alert kind="ok">{msg}</Alert>}{err && <Alert kind="error">{err}</Alert>}

      {pendingResets.length > 0 && (
        <div className="card reset-card">
          <div className="row-between" style={{ marginBottom: 10 }}>
            <div><div className="card-title" style={{ margin: 0 }}>密码重置申请 <span className="count">{pendingResets.length} 条待处理</span></div><div className="small muted" style={{ marginTop: 2 }}>用户在登录页「忘记密码」提交；核实身份后重置临时密码并线下告知用户。</div></div>
            <button className="btn btn-sm" onClick={() => resets.refetch()}><Icon name="refresh" size={13} />刷新</button>
          </div>
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>用户</th><th>邮箱</th><th>补充说明</th><th>申请时间</th><th>操作</th></tr></thead>
              <tbody>
                {pendingResets.map((r) => (
                  <tr key={r.id}>
                    <td><b>{r.display_name || '—'}</b></td>
                    <td>{r.email}</td>
                    <td className="small muted">{r.note || '—'}</td>
                    <td className="small muted nowrap">{fmtTime(r.requested_at)}</td>
                    <td className="actions-cell">
                      <button className="btn btn-sm btn-primary" onClick={() => setResetTarget({ user: { id: r.user_id, email: r.email, display_name: r.display_name }, request: r })}>重置密码</button>{' '}
                      <button className="btn btn-sm btn-danger" onClick={() => rejectReset(r)}>忽略</button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}

      <div className="grid grid-2">
        <div className="card">
          <div className="card-title">用户（{listOf(users.data).length}）</div>
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>邮箱</th><th>姓名</th><th>状态</th><th style={{ width: 96 }}>操作</th></tr></thead>
              <tbody>
                {listOf(users.data).map((u) => (
                  <tr key={u.id}>
                    <td>{u.email}</td><td>{u.display_name}</td><td><StatusBadge status={u.status} /></td>
                    <td><button className="btn btn-sm" onClick={() => setResetTarget({ user: u, request: null })}>重置密码</button></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="divider" style={{ margin: '14px 0' }} />
          <div className="section-title">新建用户</div>
          <div className="form-row">
            <Field label="邮箱"><input className="input" value={userForm.email} onChange={(e) => setUserForm({ ...userForm, email: e.target.value })} placeholder="user@company.com" /></Field>
            <Field label="姓名"><input className="input" value={userForm.display_name} onChange={(e) => setUserForm({ ...userForm, display_name: e.target.value })} /></Field>
            <Field label="初始密码（≥8 位）"><input className="input" type="password" value={userForm.password} onChange={(e) => setUserForm({ ...userForm, password: e.target.value })} /></Field>
            <Field label="租户角色"><Select className="input" value={userForm.role} onChange={(e) => setUserForm({ ...userForm, role: e.target.value })}><option value="member">member（成员）</option><option value="admin">admin（管理员）</option></Select></Field>
          </div>
          <button className="btn btn-primary" onClick={createUser}>创建用户</button>
        </div>

        <div className="card">
          <div className="card-title">空间（{listOf(spaces.data).length}）</div>
          {listOf(spaces.data).map((s) => (
            <div key={s.id} className="row-between" style={{ padding: '7px 0', borderBottom: '1px solid var(--border-light)' }}>
              <span><b>{s.name}</b> <span className="small muted mono">({s.slug})</span></span>
              <button className="btn btn-sm" onClick={() => viewMembers(s)}>查看成员</button>
            </div>
          ))}
          {members && (
            <div style={{ marginTop: 10, padding: 12, background: '#f7f8fa', borderRadius: 3 }}>
              <div className="row-between" style={{ marginBottom: 6 }}><b>空间成员 · {members.space.name}</b><button className="btn btn-sm btn-ghost" onClick={() => setMembers(null)}>收起</button></div>
              <table className="table">
                <thead><tr><th>邮箱</th><th>姓名</th><th>空间角色</th></tr></thead>
                <tbody>{members.items.map((m, i) => <tr key={i}><td>{m.email}</td><td>{m.display_name}</td><td><Badge tone="info">{m.role}</Badge></td></tr>)}</tbody>
              </table>
            </div>
          )}
          <div className="divider" style={{ margin: '14px 0' }} />
          <div className="section-title">新建空间</div>
          <div className="form-row">
            <Field label="空间名称"><input className="input" value={spaceForm.name} onChange={(e) => setSpaceForm({ ...spaceForm, name: e.target.value })} /></Field>
            <Field label="slug（可选）"><input className="input" value={spaceForm.slug} onChange={(e) => setSpaceForm({ ...spaceForm, slug: e.target.value })} /></Field>
          </div>
          <button className="btn" onClick={createSpace}>创建空间</button>
          <div className="divider" style={{ margin: '14px 0' }} />
          <div className="section-title">添加空间成员</div>
          <div className="form-row">
            <Field label="空间"><Select className="input" value={member.space_id} onChange={(e) => setMember({ ...member, space_id: e.target.value })}><option value="">选择空间</option>{listOf(spaces.data).map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}</Select></Field>
            <Field label="用户邮箱"><input className="input" value={member.email} onChange={(e) => setMember({ ...member, email: e.target.value })} /></Field>
            <Field label="空间角色"><Select className="input" value={member.role} onChange={(e) => setMember({ ...member, role: e.target.value })}><option value="admin">admin（管理）</option><option value="editor">editor（构建者）</option><option value="member">member（使用者）</option><option value="viewer">viewer（只读观察者）</option></Select></Field>
          </div>
          <button className="btn" onClick={addMember} disabled={!member.space_id || !member.email}>添加成员</button>
        </div>
      </div>

      {resetList.length > 0 && (
        <div className="card">
          <div className="card-title">密码重置记录</div>
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>用户</th><th>状态</th><th>申请时间</th><th>处理时间</th><th>处理人</th><th>备注</th></tr></thead>
              <tbody>
                {resetList.map((r) => (
                  <tr key={r.id}>
                    <td>{r.email}</td>
                    <td><Badge tone={r.status === 'pending' ? 'warn' : r.status === 'resolved' ? 'ok' : 'muted'}>{r.status === 'pending' ? '待处理' : r.status === 'resolved' ? '已重置' : '已忽略'}</Badge></td>
                    <td className="small muted nowrap">{fmtTime(r.requested_at)}</td>
                    <td className="small muted nowrap">{r.resolved_at ? fmtTime(r.resolved_at) : '—'}</td>
                    <td className="small muted">{r.resolved_by || '—'}</td>
                    <td className="small muted">{r.resolve_note || r.note || '—'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}

      <div className="card">
        <div className="card-title">角色与权限点（RBAC）</div>
        <div className="grid grid-2">
          {listOf(roles.data).map((r) => (
            <div key={r.role} className="card" style={{ padding: 14, boxShadow: 'none' }}>
              <div className="row-between" style={{ marginBottom: 8 }}>
                <div className="row"><b>{r.role}</b><Badge tone={r.role === 'owner' || r.role === 'admin' || r.role === 'space_admin' ? 'info' : 'muted'}>{r.description || '角色'}</Badge></div>
                <span className="small muted">{(r.permissions || []).length} 个权限点</span>
              </div>
              <div className="style-chips">
                {(r.permissions || []).slice(0, 24).map((p, i) => <span key={i} className="tag mono">{p.resource}:{p.action}</span>)}
                {(r.permissions || []).length > 24 && <span className="tag">… 其余 {r.permissions.length - 24} 项</span>}
              </div>
            </div>
          ))}
        </div>
      </div>

      {resetTarget && (
        <ResetPasswordModal
          target={resetTarget}
          onClose={() => setResetTarget(null)}
          onDone={() => { qc.invalidateQueries({ queryKey: ['password-resets'] }); qc.invalidateQueries({ queryKey: ['users'] }) }}
        />
      )}
    </div>
  )
}

function ResetPasswordModal({ target, onClose, onDone }) {
  const gen = () => {
    const chars = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789'
    let s = 'Sw@'
    for (let i = 0; i < 7; i++) s += chars[Math.floor(Math.random() * chars.length)]
    return s
  }
  const [pwd, setPwd] = useState(gen)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [done, setDone] = useState(false)
  const copy = () => {
    if (navigator.clipboard) navigator.clipboard.writeText(pwd).then(() => toast('临时密码已复制')).catch(() => {})
    else toast('当前环境不支持一键复制，请手动选择复制', 'error')
  }
  const submit = async (e) => {
    e.preventDefault(); setErr('')
    if (pwd.length < 8) { setErr('临时密码至少 8 位'); return }
    setBusy(true)
    try {
      if (target.request) {
        await api(`/users/password-resets/${target.request.id}/resolve`, { method: 'POST', body: { action: 'reset', new_password: pwd, note: '管理员已重置密码' } })
      } else {
        await api(`/users/${target.user.id}/reset-password`, { method: 'POST', body: { new_password: pwd } })
      }
      setDone(true); onDone?.(); toast('密码已重置')
    } catch (e2) { setErr(e2.message) } finally { setBusy(false) }
  }
  const u = target.user
  return (
    <Modal title="重置用户密码" onClose={onClose} narrow>
      {done ? (
        <div>
          <Alert kind="ok">已重置 <b>{u.email}</b> 的密码，请将下方临时密码线下告知用户，并提醒登录后立即修改。</Alert>
          <div className="reset-done-box">
            <div className="small muted">临时密码（仅本次显示）</div>
            <div className="row" style={{ marginTop: 6 }}>
              <code className="reset-pwd">{pwd}</code>
              <button className="btn btn-sm" onClick={copy}>复制</button>
            </div>
          </div>
          <div className="modal-actions"><button className="btn btn-primary" onClick={onClose}>完成</button></div>
        </div>
      ) : (
        <form onSubmit={submit}>
          {err && <><Alert kind="error">{err}</Alert><div style={{ height: 12 }} /></>}
          <div className="reset-target">
            <span className="avatar">{(u.display_name || u.email || 'U').slice(0, 1).toUpperCase()}</span>
            <div><div className="fw600">{u.display_name || '用户'}</div><div className="small muted">{u.email}</div></div>
          </div>
          {target.request?.note && <div className="small muted" style={{ marginBottom: 12 }}>用户说明：{target.request.note}</div>}
          <Field label="新的临时密码（至少 8 位）" hint="重置后该用户所有待处理的密码重置申请将一并关闭">
            <div className="row" style={{ flexWrap: 'nowrap' }}>
              <input className="input mono" value={pwd} onChange={(e) => setPwd(e.target.value)} />
              <button type="button" className="btn" onClick={() => setPwd(gen())}>重新生成</button>
            </div>
          </Field>
          <div className="modal-actions">
            <button type="button" className="btn" onClick={onClose}>取消</button>
            <button className="btn btn-primary" disabled={busy}>{busy ? '重置中...' : '确认重置密码'}</button>
          </div>
        </form>
      )}
    </Modal>
  )
}

export function Ops() {
  const qc = useQueryClient()
  const rules = useQuery({ queryKey: ['alert-rules'], queryFn: () => api('/alert-rules') })
  const alerts = useQuery({ queryKey: ['alerts'], queryFn: () => api('/alerts') })
  const pluginsQ = useQuery({ queryKey: ['plugins'], queryFn: () => api('/plugins') })
  const lic = useQuery({ queryKey: ['license'], queryFn: () => api('/license/status') })
  const info = useQuery({ queryKey: ['sysinfo'], queryFn: () => api('/system/info') })
  const featQ = useQuery({ queryKey: ['admin-features'], queryFn: () => api('/admin/features') })
  const providersQ = useQuery({ queryKey: ['providers'], queryFn: () => api('/model-providers') })
  const deptsQ = useQuery({ queryKey: ['departments'], queryFn: () => api('/departments') })
  const [orgForm, setOrgForm] = useState({ name: '', parent_id: '' })
  const [orgDept, setOrgDept] = useState('')
  const [orgEmail, setOrgEmail] = useState('')
  const deptMembersQ = useQuery({ queryKey: ['dept-members', orgDept], queryFn: () => api(`/departments/${orgDept}/members`), enabled: !!orgDept })
  const createDept = async () => {
    if (!orgForm.name.trim()) { toast('请输入部门名称', 'error'); return }
    try {
      await api('/departments', { method: 'POST', body: { name: orgForm.name.trim(), parent_id: orgForm.parent_id || '' } })
      setOrgForm({ name: '', parent_id: '' }); qc.invalidateQueries({ queryKey: ['departments'] }); toast('部门已创建')
    } catch (e) { toast(e.message, 'error') }
  }
  const deleteDept = async (d) => {
    if (!confirm(`确认删除部门「${d.name}」？其成员关系将一并移除。`)) return
    try { await api(`/departments/${d.id}`, { method: 'DELETE' }); if (orgDept === d.id) setOrgDept(''); qc.invalidateQueries({ queryKey: ['departments'] }) } catch (e) { toast(e.message, 'error') }
  }
  const addDeptMember = async () => {
    if (!orgDept || !orgEmail.trim()) { toast('请填写成员邮箱', 'error'); return }
    try {
      await api(`/departments/${orgDept}/members`, { method: 'POST', body: { email: orgEmail.trim() } })
      setOrgEmail(''); qc.invalidateQueries({ queryKey: ['dept-members', orgDept] }); qc.invalidateQueries({ queryKey: ['departments'] }); toast('成员已加入部门')
    } catch (e) { toast(e.message, 'error') }
  }
  const removeDeptMember = async (uid) => {
    try { await api(`/departments/${orgDept}/members/${uid}`, { method: 'DELETE' }); qc.invalidateQueries({ queryKey: ['dept-members', orgDept] }); qc.invalidateQueries({ queryKey: ['departments'] }) } catch (e) { toast(e.message, 'error') }
  }
  const [featSaving, setFeatSaving] = useState('')
  const feat = featQ.data?.features || {}
  const sandboxReady = !!featQ.data?.sandbox_configured
  const toggleFeature = async (key, val) => {
    setFeatSaving(key); setErr(''); setMsg('')
    try {
      const r = await api('/admin/features', { method: 'PUT', body: { features: { [key]: val } } })
      qc.setQueryData(['admin-features'], r)
      qc.invalidateQueries({ queryKey: ['me'] })
      setMsg(`${val ? '已开启' : '已关闭'}：${{ code_enabled: '代码执行', claw_enabled: '本地隔离工作区', multi_agent_enabled: '多 Agent 协同', agent_exec_enabled: '普通成员执行能力', sandbox_bash_enabled: '沙箱命令执行' }[key] || key}`)
    } catch (e) { setErr(e.message) } finally { setFeatSaving('') }
  }
  const savePolicy = async (patch, label) => {
    setFeatSaving('policy'); setErr(''); setMsg('')
    try {
      const r = await api('/admin/features', { method: 'PUT', body: { features: patch } })
      qc.setQueryData(['admin-features'], r)
      qc.invalidateQueries({ queryKey: ['me'] })
      setMsg('已保存：' + label)
    } catch (e) { setErr(e.message) } finally { setFeatSaving('') }
  }
  const [rule, setRule] = useState({ name: '', metric: 'error_rate', comparator: 'gt', threshold: 0.2, window_seconds: 300 })
  const [licStr, setLicStr] = useState('')
  const [msg, setMsg] = useState(''); const [err, setErr] = useState('')

  const createRule = async () => {
    setErr(''); setMsg('')
    if (!rule.name.trim()) { setErr('请输入告警规则名称'); return }
    try { await api('/alert-rules', { method: 'POST', body: rule }); setMsg('告警规则已创建'); setRule({ ...rule, name: '' }); qc.invalidateQueries({ queryKey: ['alert-rules'] }) } catch (e) { setErr(e.message) }
  }
  const activate = async () => {
    setErr(''); setMsg('')
    try { await api('/license/activate', { method: 'POST', body: { license: licStr } }); setMsg('许可证已激活'); setLicStr(''); qc.invalidateQueries({ queryKey: ['license'] }) } catch (e) { setErr(e.message) }
  }

  return (
    <div className="stack">
      <div className="page-head">
        <div><h1>运维管理</h1><p>告警规则与历史、业务插件（启停/刷新注册）、离线许可证、系统自检。Prometheus 指标暴露于内网 :9090/metrics。</p></div>
      </div>
      {msg && <Alert kind="ok">{msg}</Alert>}{err && <Alert kind="error">{err}</Alert>}

      <div className="card">
        <div className="row-between" style={{ marginBottom: 10 }}>
          <div>
            <div className="card-title" style={{ margin: 0 }}>专业能力开关</div>
            <div className="small muted" style={{ marginTop: 2 }}>控制租户是否允许使用高隔离/高成本能力；关闭后相关能力的创建、配置与运行全部被服务端拒绝，前端入口同步隐藏。</div>
          </div>
          {sandboxReady ? <Badge tone="ok">代码沙箱服务已连接</Badge> : <Badge tone="warn">代码沙箱未部署</Badge>}
        </div>
        {!sandboxReady && <Alert kind="warn">未检测到代码沙箱服务（SANDBOX_URL 为空）：即使开启「代码执行」，Python 代码节点与代码解释器也无法运行。请使用 compose 启用 code profile 并配置 SANDBOX_URL=http://code-sandboxd:8000。</Alert>}
        {['code_enabled', 'agent_exec_enabled', 'sandbox_bash_enabled', 'claw_enabled', 'multi_agent_enabled'].map((key) => {
          const meta = {
            code_enabled: ['代码执行（Python 沙箱）', 'Workflow 代码节点与 Agent 代码解释器；独立无外网容器、只读根文件系统、单次 ≤120s（部署可配），产物可下载。关闭后代码节点/代码解释器/本地工作区（Claw）均不可用。'],
            agent_exec_enabled: ['普通成员执行能力', '开启后，空间角色为 member 的员工可在智能工作台使用 Python 沙箱、沙箱文件读写、文档生成与管理员白名单内的连接器（无需构建者权限）；写外部系统的操作仍需审批。'],
            sandbox_bash_enabled: ['沙箱命令执行（Bash）', '允许执行助手在隔离工作区运行 shell 命令（无外网、仅工作区可见）；关闭后仅保留 Python 与文件工具。'],
            claw_enabled: ['本地隔离工作区（Claw）', 'Agent 在隔离工作区内使用 Read/Write/Edit/Glob/Grep/Bash 内置工具；写操作与 Bash 走审批，离线禁用联网。'],
            multi_agent_enabled: ['多 Agent 协同', '主控 Agent 可委派子 Agent（≤20）并行/串联完成子任务，带深度与预算限制。'],
          }[key]
          const on = key === 'sandbox_bash_enabled' ? feat[key] !== false : !!feat[key]
          const disabled = featSaving === key || key === 'sandbox_bash_enabled' || ((key === 'code_enabled' || key === 'agent_exec_enabled') && !sandboxReady && !on)
          return (
            <div key={key} className="cap-switch-row">
              <div style={{ minWidth: 0 }}>
                <div className="fw600">{meta[0]} <span className="mono small muted">{key}</span></div>
                <div className="small muted" style={{ marginTop: 2 }}>{meta[1]}</div>
              </div>
              <button type="button" className={`pro-toggle ${on ? 'on' : ''}`} disabled={disabled} onClick={() => toggleFeature(key, !on)} title={key === 'sandbox_bash_enabled' ? '随沙箱策略生效，默认开启' : (disabled && !sandboxReady ? '代码沙箱未部署，无法开启' : '')}>
                <span>{featSaving === key ? '保存中...' : on ? '已开启' : '未开启'}</span><span className="switch"><i /></span>
              </button>
            </div>
          )
        })}
        <div className="cap-switch-row">
          <div style={{ minWidth: 0 }}>
            <div className="fw600">沙箱内执行审批策略 <span className="mono small muted">sandbox_exec_policy</span></div>
            <div className="small muted" style={{ marginTop: 2 }}>自动放行：沙箱内 Python / 文件 / Bash（无外网、工作区隔离）直接执行并记审计与配额；需审批：每次执行前挂起等待审批（仅构建者/管理员可批）。外部系统写操作始终强制审批。</div>
          </div>
          <Select className="input" style={{ width: 190 }} value={feat.sandbox_exec_policy || 'auto'} disabled={featSaving === 'policy'} onChange={(e) => savePolicy({ sandbox_exec_policy: e.target.value }, e.target.value === 'auto' ? '沙箱内执行自动放行' : '沙箱内执行需人工审批')}>
            <option value="auto">自动放行（auto）</option>
            <option value="approve">需审批（approve）</option>
          </Select>
        </div>
        <div className="cap-switch-row">
          <div style={{ minWidth: 0 }}>
            <div className="fw600">工作台默认模型 <span className="mono small muted">workbench_model</span></div>
            <div className="small muted" style={{ marginTop: 2 }}>设置「SuperWork 助手」使用的模型（留空则使用租户默认 chat 模型）。保存后下一次对话生效。</div>
          </div>
          <Select className="input" style={{ width: 230 }} value={feat.workbench_model || ''} disabled={featSaving === 'policy'} onChange={(e) => savePolicy({ workbench_model: e.target.value }, e.target.value || '租户默认模型')}>
            <option value="">租户默认模型</option>
            {listOf(providersQ.data).filter((p) => p.model_type === 'chat').map((p) => <option key={p.id} value={p.key}>{p.key} · {p.model || p.kind}</option>)}
          </Select>
        </div>
        <div className="small muted" style={{ marginTop: 10 }}>代码/执行能力入口按角色与开关展示；普通成员需分配到空间的 member 角色。<Link to="/code">查看代码沙箱状态与审计 →</Link></div>
      </div>

      <div className="card">
        <div className="row-between" style={{ marginBottom: 12 }}>
          <div><div className="card-title" style={{ margin: 0 }}>组织架构（部门）</div><div className="small muted" style={{ marginTop: 2 }}>部门用于文档管理与知识库的可见范围控制：成员只能看到「全租户可见」「本部门可见」或被显式授权的文档/知识库；并与外部 SSO 部门可映射。</div></div>
          <Badge tone="info">{listOf(deptsQ.data).length} 个部门</Badge>
        </div>
        <div className="grid grid-2" style={{ gap: 16 }}>
          <div>
            <div className="row" style={{ gap: 8, alignItems: 'flex-end', marginBottom: 10 }}>
              <div style={{ flex: 1 }}><Field label="新部门名称"><input className="input" value={orgForm.name} onChange={(e) => setOrgForm({ ...orgForm, name: e.target.value })} placeholder="如 法务部 / 财务部 / 采购中心" /></Field></div>
              <div style={{ width: 150 }}><Field label="上级部门"><Select className="input" value={orgForm.parent_id} onChange={(e) => setOrgForm({ ...orgForm, parent_id: e.target.value })}><option value="">根部门</option>{listOf(deptsQ.data).map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}</Select></Field></div>
              <button className="btn btn-primary" style={{ marginBottom: 14 }} onClick={createDept}>创建部门</button>
            </div>
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>部门</th><th>成员</th><th style={{ width: 150 }}>操作</th></tr></thead>
                <tbody>
                  {listOf(deptsQ.data).length === 0 && <tr><td colSpan={3} className="small muted">暂无部门，请先创建</td></tr>}
                  {listOf(deptsQ.data).map((d) => {
                    const parent = listOf(deptsQ.data).find((x) => x.id === d.parent_id)
                    return (
                      <tr key={d.id}>
                        <td><b>{d.name}</b>{parent && <span className="small muted"> · 上级：{parent.name}</span>}</td>
                        <td>{d.member_count ?? 0}</td>
                        <td><div className="row" style={{ gap: 6 }}><button className="btn btn-sm" onClick={() => setOrgDept(d.id)}>管理成员</button><button className="btn btn-sm btn-danger" onClick={() => deleteDept(d)}>删除</button></div></td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          </div>
          <div>
            {orgDept ? (
              <>
                <div className="ae-picker-title" style={{ marginBottom: 8 }}><span>部门成员 · {listOf(deptsQ.data).find((d) => d.id === orgDept)?.name}</span></div>
                <div className="row" style={{ gap: 8, marginBottom: 10 }}>
                  <input className="input" style={{ flex: 1 }} placeholder="成员邮箱（需已存在账号）" value={orgEmail} onChange={(e) => setOrgEmail(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') addDeptMember() }} />
                  <button className="btn" onClick={addDeptMember}>加入部门</button>
                </div>
                <div className="table-wrap">
                  <table className="table">
                    <thead><tr><th>成员</th><th>邮箱</th><th></th></tr></thead>
                    <tbody>
                      {listOf(deptMembersQ.data).length === 0 && <tr><td colSpan={3} className="small muted">该部门暂无成员</td></tr>}
                      {listOf(deptMembersQ.data).map((m) => (
                        <tr key={m.user_id}><td>{m.display_name || '-'}</td><td className="small muted">{m.email}</td><td><button className="btn btn-sm btn-ghost" onClick={() => removeDeptMember(m.user_id)}>移出</button></td></tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </>
            ) : (
              <div className="empty" style={{ padding: 24 }}>选择左侧部门的「管理成员」查看或调整部门成员</div>
            )}
          </div>
        </div>
      </div>

      <div className="card">
        <div className="row-between" style={{ marginBottom: 10 }}>
          <div><div className="card-title" style={{ margin: 0 }}>业务插件（Plugins）</div><div className="small muted" style={{ marginTop: 2 }}>插件的安装、卸载、启停与重载已统一迁移到「插件管理」页面。</div></div>
          <Link className="btn btn-sm btn-primary" to="/plugins">前往插件管理</Link>
        </div>
        {listOf(pluginsQ.data).length === 0 ? <div className="empty">当前租户没有已启用的插件</div> : (
          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
            {listOf(pluginsQ.data).map((p) => (
              <Link key={p.key} className="btn btn-sm" to={`/plugins/${p.key}`}>{p.title} <span className="muted">v{p.version}</span></Link>
            ))}
          </div>
        )}
      </div>

      <div className="grid grid-2">
        <div className="card">
          <div className="card-title">告警规则</div>
          <div className="form-row">
            <Field label="名称"><input className="input" value={rule.name} onChange={(e) => setRule({ ...rule, name: e.target.value })} placeholder="如 错误率告警" /></Field>
            <Field label="指标"><Select className="input" value={rule.metric} onChange={(e) => setRule({ ...rule, metric: e.target.value })}><option value="error_rate">错误率</option><option value="p95_latency_ms">P95 延迟(ms)</option><option value="pu">Token 用量</option></Select></Field>
            <Field label="比较"><Select className="input" value={rule.comparator} onChange={(e) => setRule({ ...rule, comparator: e.target.value })}><option value="gt">&gt;</option><option value="gte">&ge;</option><option value="lt">&lt;</option><option value="lte">&le;</option></Select></Field>
            <Field label="阈值"><input className="input" type="number" step="0.01" value={rule.threshold} onChange={(e) => setRule({ ...rule, threshold: Number(e.target.value) })} /></Field>
            <Field label="窗口(秒)"><input className="input" type="number" value={rule.window_seconds} onChange={(e) => setRule({ ...rule, window_seconds: Number(e.target.value) })} /></Field>
          </div>
          <button className="btn btn-primary" onClick={createRule}>创建规则</button>
          <div style={{ marginTop: 12 }}>
            {listOf(rules.data).map((r) => (
              <div key={r.id} className="row-between" style={{ padding: '6px 0', borderBottom: '1px solid var(--border-light)' }}>
                <span><b>{r.name}</b> <span className="small muted">{r.metric} {r.comparator} {r.threshold} · 窗口 {r.window_seconds}s</span></span>
                <Badge tone={r.enabled ? 'ok' : 'muted'}>{r.enabled ? '启用' : '停用'}</Badge>
              </div>
            ))}
            {listOf(rules.data).length === 0 && <div className="small muted">暂无告警规则</div>}
          </div>
          <div className="section-title" style={{ marginTop: 16 }}>告警历史</div>
          {listOf(alerts.data).length === 0 ? <div className="small muted">暂无告警</div> : listOf(alerts.data).map((a) => (
            <div key={a.id} className="row-between" style={{ padding: '5px 0' }}>
              <span className="row" style={{ gap: 6 }}><span className={`dot ${a.status === 'firing' ? 'danger' : 'ok'}`} />{a.message}</span>
              <span className="small muted">值 {Number(a.value).toFixed(3)} · {fmtTime(a.triggered_at)}</span>
            </div>
          ))}
        </div>

        <div className="stack">
          <div className="card">
            <div className="card-title">许可证</div>
            <div className="row" style={{ marginBottom: 8 }}>
              <Badge tone={lic.data?.valid ? 'ok' : 'danger'}>{lic.data?.mode || '-'}</Badge>
              <span className="small muted">{lic.data?.licensee || ''} {lic.data?.expires_at ? `· 到期 ${fmtTime(lic.data.expires_at)}` : ''}</span>
            </div>
            {lic.data?.reason && <Alert kind="warn">{lic.data.reason}</Alert>}
            <Field label="粘贴许可证（ed25519 离线签名，无外网校验）"><textarea className="input mono" rows={3} value={licStr} onChange={(e) => setLicStr(e.target.value)} placeholder="payload.signature" /></Field>
            <button className="btn btn-primary" onClick={activate} disabled={!licStr.trim()}>激活许可证</button>
            <div className="small muted" style={{ marginTop: 8 }}>签发工具：<code>swlic gen-keypair</code> → <code>swlic issue</code> → <code>swlic verify</code></div>
          </div>
          <div className="card">
            <div className="card-title">系统自检</div>
            <div className="kv">
              <dt>平台版本</dt><dd>v{info.data?.version || '1.0.0'}</dd>
              <dt>中文全文</dt><dd><Badge tone="info">{info.data?.text_search === 'zhparser' ? 'zhparser' : 'bigram 回退（simple）'}</Badge></dd>
              <dt>运行 / 就绪</dt><dd><a href="/readyz" target="_blank" rel="noreferrer">/readyz</a> · <a href="/healthz" target="_blank" rel="noreferrer">/healthz</a></dd>
              <dt>Prometheus</dt><dd><code>http://127.0.0.1:9090/metrics</code></dd>
              <dt>已注册插件</dt><dd>{listOf(pluginsQ.data).map((p) => <span key={p.key} className="tag">{p.key} v{p.version}</span>)}</dd>
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}

export function Audit() {
  const [verify, setVerify] = useState(null)
  const [report, setReport] = useState(null)
  const [q, setQ] = useState('')
  const [downloading, setDownloading] = useState('')
  const list = useQuery({ queryKey: ['audit'], queryFn: () => api('/audit?limit=300'), refetchInterval: 5000 })
  const check = async () => { try { setVerify(await api('/audit/verify')) } catch (e) { toast(e.message, 'error') } }
  const loadReport = async () => { try { setReport(await api('/audit/report')) } catch (e) { toast(e.message, 'error') } }
  const exportAudit = async (format) => {
    setDownloading(format)
    try { await downloadFile(`/audit/export?format=${format}`, `superwork-audit.${format}`); toast(`已导出 ${format.toUpperCase()}`) } catch (e) { toast(e.message, 'error') } finally { setDownloading('') }
  }
  const rows = listOf(list.data).filter((a) => !q.trim() || [a.action, a.actor, a.resource, a.resource_id, a.run_id].join(' ').toLowerCase().includes(q.trim().toLowerCase()))

  return (
    <div className="stack">
      <div className="page-head">
        <div><h1>操作日志</h1><p>审计只追加写 + 每租户哈希链（evidence_hash / prev_hash）；支持完整性校验、30 天审计报表与 CSV/JSON 导出（等保留痕）。</p></div>
        <div className="actions">
          <button className="btn" onClick={check}><Icon name="safety" size={14} />验证哈希链</button>
          <button className="btn" onClick={loadReport}><Icon name="usage" size={14} />生成 30 天报表</button>
          <button className="btn" onClick={() => exportAudit('csv')} disabled={downloading === 'csv'}><Icon name="download" size={14} />导出 CSV</button>
          <button className="btn" onClick={() => exportAudit('json')} disabled={downloading === 'json'}><Icon name="download" size={14} />导出 JSON</button>
        </div>
      </div>

      {verify && <Alert kind={verify.ok ? 'ok' : 'error'}>{verify.ok ? '哈希链完整：所有审计记录未被篡改，且追加顺序连续。' : `哈希链断裂于记录 #${verify.first_broken_id}，请立即排查。`}</Alert>}
      {report && (
        <div className="card">
          <div className="row-between" style={{ marginBottom: 10 }}>
            <div className="card-title" style={{ margin: 0 }}>近 30 天审计报表</div>
            <div className="row"><Badge tone={report.chain_ok ? 'ok' : 'danger'}>{report.chain_ok ? '哈希链完整' : '哈希链异常'}</Badge><span className="small muted">累计日志 {fmtNum(report.total_logs)} · 生成于 {fmtTime(report.generated_at)}</span></div>
          </div>
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>动作</th><th>结果</th><th>次数</th></tr></thead>
              <tbody>{(report.by_action || []).map((r, i) => <tr key={i}><td>{r.action}</td><td><Badge tone={r.result === 'ok' ? 'ok' : r.result === 'denied' || r.result === 'error' ? 'danger' : 'warn'}>{r.result}</Badge></td><td className="fw600">{fmtNum(r.count)}</td></tr>)}</tbody>
            </table>
          </div>
        </div>
      )}

      <div className="card">
        <div className="filters">
          <div className="search-box"><Icon name="search" size={14} /><input className="input" placeholder="搜索动作 / 操作者 / 资源 / 运行 ID" value={q} onChange={(e) => setQ(e.target.value)} /></div>
          <div className="spacer" />
          <span className="small muted">显示 {rows.length} / {listOf(list.data).length} 条（最近 300 条）</span>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead><tr><th>时间</th><th>操作者</th><th>动作</th><th>资源</th><th>结果</th><th>运行</th><th>证据哈希</th></tr></thead>
            <tbody>
              {rows.map((a) => (
                <tr key={a.id}>
                  <td className="small muted nowrap">{fmtTime(a.created_at)}</td>
                  <td className="small">{a.actor}</td>
                  <td><span className="mono small">{a.action}</span></td>
                  <td className="small">{a.resource} {a.resource_id ? <span className="mono muted">{String(a.resource_id).slice(0, 10)}</span> : ''}</td>
                  <td><Badge tone={a.result === 'ok' ? 'ok' : a.result === 'denied' || a.result === 'error' ? 'danger' : 'warn'}>{a.result}</Badge></td>
                  <td>{a.run_id ? <Link className="mono small" to={`/runs/${a.run_id}`}>{String(a.run_id).slice(0, 8)}</Link> : '-'}</td>
                  <td className="mono small muted">{String(a.evidence_hash).slice(0, 16)}…</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {rows.length === 0 && <div className="empty">暂无日志</div>}
      </div>
    </div>
  )
}
