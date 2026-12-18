import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, fmtNum, fmtTime, listOf } from '../api'
import { Alert, Badge, Field, StatusBadge, toast } from '../ui'

export function Usage() {
  const [by, setBy] = useState('kind')
  const totals = useQuery({ queryKey: ['usage'], queryFn: () => api('/usage') })
  const summary = useQuery({ queryKey: ['usage-summary', by], queryFn: () => api(`/usage/summary?by=${by}`) })
  const t = totals.data?.totals || {}
  return (
    <div className="stack">
      <div className="page-head"><div><h1>数据报表</h1><p>按空间 / 应用 / 模型 / 用户 / 日期聚合用量；PU 等价 = Token/1000 + 工具调用×2 + 步骤。</p></div></div>
      <div className="grid grid-4">
        <div className="stat"><div className="label">模型 Token</div><div className="value">{fmtNum(t.model_tokens)}</div></div>
        <div className="stat"><div className="label">工具调用</div><div className="value">{fmtNum(t.tool_calls)}</div></div>
        <div className="stat"><div className="label">执行步骤</div><div className="value">{fmtNum(t.steps)}</div></div>
        <div className="stat"><div className="label">PU 等价</div><div className="value">{fmtNum(totals.data?.pu_equivalent)}</div></div>
      </div>
      <div className="card">
        <div className="row-between" style={{ marginBottom: 10 }}>
          <div className="card-title" style={{ margin: 0 }}>用量明细</div>
          <select className="input" style={{ width: 160 }} value={by} onChange={(e) => setBy(e.target.value)}>
            <option value="kind">按类型</option><option value="space">按空间</option><option value="app">按应用</option><option value="model">按模型</option><option value="user">按用户</option><option value="day">按日期</option>
          </select>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead><tr><th>维度</th><th>类型</th><th>数量</th><th>记录数</th></tr></thead>
            <tbody>{listOf(summary.data).map((r, i) => <tr key={i}><td className="mono small">{r.key || '-'}</td><td>{r.kind}</td><td>{fmtNum(r.qty)}</td><td>{r.entries}</td></tr>)}</tbody>
          </table>
        </div>
        {listOf(summary.data).length === 0 && <div className="empty">暂无用量数据</div>}
      </div>
    </div>
  )
}

export function Permissions() {
  const qc = useQueryClient()
  const users = useQuery({ queryKey: ['users'], queryFn: () => api('/users') })
  const spaces = useQuery({ queryKey: ['spaces'], queryFn: () => api('/spaces') })
  const [userForm, setUserForm] = useState({ email: '', display_name: '', password: '', role: 'member' })
  const [spaceForm, setSpaceForm] = useState({ name: '', slug: '' })
  const [member, setMember] = useState({ space_id: '', email: '', role: 'editor' })
  const [msg, setMsg] = useState(''); const [err, setErr] = useState('')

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
    try { await api(`/spaces/${member.space_id}/members`, { method: 'POST', body: { email: member.email, role: member.role } }); setMsg('空间成员已添加'); } catch (e) { setErr(e.message) }
  }
  return (
    <div className="stack">
      <div className="page-head"><div><h1>权限管理</h1><p>用户 / 角色 / 权限点 + 空间成员；数据权限按租户 → 空间 → 资源三级 + 数据集密级过滤。</p></div></div>
      {msg && <Alert kind="ok">{msg}</Alert>}{err && <Alert kind="error">{err}</Alert>}
      <div className="grid grid-2">
        <div className="card">
          <div className="card-title">用户（{listOf(users.data).length}）</div>
          <table className="table"><thead><tr><th>邮箱</th><th>姓名</th><th>状态</th></tr></thead><tbody>{listOf(users.data).map((u) => <tr key={u.id}><td>{u.email}</td><td>{u.display_name}</td><td><StatusBadge status={u.status} /></td></tr>)}</tbody></table>
          <div style={{ height: 10 }} />
          <div className="form-row">
            <Field label="邮箱"><input className="input" value={userForm.email} onChange={(e) => setUserForm({ ...userForm, email: e.target.value })} /></Field>
            <Field label="姓名"><input className="input" value={userForm.display_name} onChange={(e) => setUserForm({ ...userForm, display_name: e.target.value })} /></Field>
            <Field label="初始密码（≥8 位）"><input className="input" type="password" value={userForm.password} onChange={(e) => setUserForm({ ...userForm, password: e.target.value })} /></Field>
            <Field label="租户角色"><select className="input" value={userForm.role} onChange={(e) => setUserForm({ ...userForm, role: e.target.value })}><option value="member">member</option><option value="admin">admin</option></select></Field>
          </div>
          <button className="btn btn-primary" onClick={createUser}>创建用户</button>
        </div>
        <div className="card">
          <div className="card-title">空间（{listOf(spaces.data).length}）</div>
          {listOf(spaces.data).map((s) => <div key={s.id} className="row-between" style={{ padding: '5px 0', borderBottom: '1px solid #eef2f7' }}><span><b>{s.name}</b> <span className="small muted">({s.slug})</span></span><span className="mono small muted">{String(s.id).slice(0, 8)}</span></div>)}
          <div className="form-row" style={{ marginTop: 10 }}>
            <Field label="新空间名称"><input className="input" value={spaceForm.name} onChange={(e) => setSpaceForm({ ...spaceForm, name: e.target.value })} /></Field>
            <Field label="slug（可选）"><input className="input" value={spaceForm.slug} onChange={(e) => setSpaceForm({ ...spaceForm, slug: e.target.value })} /></Field>
          </div>
          <button className="btn" onClick={createSpace}>创建空间</button>
          <div className="card-title" style={{ marginTop: 16 }}>添加空间成员</div>
          <div className="form-row">
            <Field label="空间"><select className="input" value={member.space_id} onChange={(e) => setMember({ ...member, space_id: e.target.value })}><option value="">选择空间</option>{listOf(spaces.data).map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}</select></Field>
            <Field label="用户邮箱"><input className="input" value={member.email} onChange={(e) => setMember({ ...member, email: e.target.value })} /></Field>
            <Field label="空间角色"><select className="input" value={member.role} onChange={(e) => setMember({ ...member, role: e.target.value })}><option value="admin">admin</option><option value="editor">editor</option><option value="viewer">viewer</option></select></Field>
          </div>
          <button className="btn" onClick={addMember} disabled={!member.space_id || !member.email}>添加成员</button>
        </div>
      </div>
    </div>
  )
}

const SAMPLE_PACK = `id: contract-review
version: 1.0.0
title: 合同审查比对
license: commercial-pack
requires:
  core: ">=1.0 <2.0"
  contracts: [callable/v1, run/v1, event/v1, authz/v1]
  capabilities: [tool:doc.parse, node:diff, node:human_input, tool:llm.structured]
callables:
  - kind: agent
    key: contract.analyst
    title: 合同审查助手
    description: 识别合同条款差异与风险
    spec:
      instruction: 你是合同审查助手，识别实质性与非实质性变更并标注风险。
      allowed_callables: []
`

export function Ops() {
  const qc = useQueryClient()
  const rules = useQuery({ queryKey: ['alert-rules'], queryFn: () => api('/alert-rules') })
  const alerts = useQuery({ queryKey: ['alerts'], queryFn: () => api('/alerts') })
  const packs = useQuery({ queryKey: ['packs'], queryFn: () => api('/packs') })
  const lic = useQuery({ queryKey: ['license'], queryFn: () => api('/license/status') })
  const [rule, setRule] = useState({ name: '', metric: 'error_rate', comparator: 'gt', threshold: 0.2, window_seconds: 300 })
  const [packYaml, setPackYaml] = useState(SAMPLE_PACK)
  const [licStr, setLicStr] = useState('')
  const [msg, setMsg] = useState(''); const [err, setErr] = useState('')

  const createRule = async () => {
    setErr(''); setMsg('')
    try { await api('/alert-rules', { method: 'POST', body: rule }); setMsg('告警规则已创建'); qc.invalidateQueries({ queryKey: ['alert-rules'] }) } catch (e) { setErr(e.message) }
  }
  const installPack = async () => {
    setErr(''); setMsg('')
    try { const r = await api('/packs/install', { method: 'POST', body: { manifest_yaml: packYaml } }); setMsg(`场景包 ${r.key}@${r.version} 已安装，导入 ${r.callables.length} 个 callable`); qc.invalidateQueries({ queryKey: ['packs'] }); qc.invalidateQueries({ queryKey: ['callables', 'agent'] }) } catch (e) { setErr(e.message) }
  }
  const rollbackPack = async (key) => {
    setErr(''); setMsg('')
    try { const r = await api(`/packs/${key}/rollback`, { method: 'POST' }); setMsg(`已回滚到 ${r.version}`); qc.invalidateQueries({ queryKey: ['packs'] }) } catch (e) { setErr(e.message) }
  }
  const activate = async () => {
    setErr(''); setMsg('')
    try { await api('/license/activate', { method: 'POST', body: { license: licStr } }); setMsg('许可证已激活'); setLicStr(''); qc.invalidateQueries({ queryKey: ['license'] }) } catch (e) { setErr(e.message) }
  }
  return (
    <div className="stack">
      <div className="page-head"><div><h1>运维管理</h1><p>配额、限频、告警规则/历史、场景包、许可证；Prometheus 指标在 :9090/metrics。</p></div></div>
      {msg && <Alert kind="ok">{msg}</Alert>}{err && <Alert kind="error">{err}</Alert>}
      <div className="grid grid-2">
        <div className="card">
          <div className="card-title">告警规则</div>
          <div className="form-row">
            <Field label="名称"><input className="input" value={rule.name} onChange={(e) => setRule({ ...rule, name: e.target.value })} /></Field>
            <Field label="指标"><select className="input" value={rule.metric} onChange={(e) => setRule({ ...rule, metric: e.target.value })}><option value="error_rate">错误率</option><option value="p95_latency_ms">P95 延迟(ms)</option><option value="pu">Token 用量</option></select></Field>
            <Field label="阈值"><input className="input" type="number" step="0.01" value={rule.threshold} onChange={(e) => setRule({ ...rule, threshold: Number(e.target.value) })} /></Field>
            <Field label="窗口(秒)"><input className="input" type="number" value={rule.window_seconds} onChange={(e) => setRule({ ...rule, window_seconds: Number(e.target.value) })} /></Field>
          </div>
          <button className="btn btn-primary" onClick={createRule}>创建规则</button>
          <div style={{ marginTop: 12 }}>
            {listOf(rules.data).map((r) => <div key={r.id} className="row-between" style={{ padding: '4px 0' }}><span><b>{r.name}</b> <span className="small muted">{r.metric} {r.comparator} {r.threshold} / {r.window_seconds}s</span></span><StatusBadge status={r.enabled ? 'active' : 'disabled'} /></div>)}
          </div>
          <div className="card-title" style={{ marginTop: 14 }}>告警历史</div>
          {listOf(alerts.data).length === 0 ? <div className="small muted">暂无告警</div> : listOf(alerts.data).map((a) => <div key={a.id} className="row-between" style={{ padding: '4px 0' }}><span>{a.message}</span><span className="small muted">值 {Number(a.value).toFixed(3)} · {fmtTime(a.triggered_at)}</span></div>)}
        </div>

        <div className="card">
          <div className="card-title">许可证</div>
          <div className="row"><Badge tone={lic.data?.valid ? 'ok' : 'danger'}>{lic.data?.mode || '-'}</Badge><span className="small">{lic.data?.licensee || ''} {lic.data?.expires_at ? `· 到期 ${fmtTime(lic.data.expires_at)}` : ''}</span></div>
          {lic.data?.reason && <Alert kind="warn">{lic.data.reason}</Alert>}
          <div style={{ marginTop: 10 }}>
            <Field label="粘贴许可证（ed25519 离线签名）"><textarea className="input mono" rows={3} value={licStr} onChange={(e) => setLicStr(e.target.value)} /></Field>
            <button className="btn btn-primary" onClick={activate} disabled={!licStr.trim()}>激活许可证</button>
          </div>
          <div className="card-title" style={{ marginTop: 16 }}>场景包（Pack）</div>
          <Field label="pack.yaml" hint="校验签名与 requires.core 后导入 callables（v1 支持内联 callables 声明）"><textarea className="input mono" rows={8} value={packYaml} onChange={(e) => setPackYaml(e.target.value)} /></Field>
          <button className="btn btn-primary" onClick={installPack}>安装场景包</button>
          <div style={{ marginTop: 12 }}>
            {listOf(packs.data).map((p) => (
              <div key={p.id} className="row-between" style={{ padding: '5px 0' }}>
                <span><b>{p.title || p.key}</b> <span className="small muted">v{p.version} · {p.signed ? '已签名' : '未签名'}</span></span>
                <button className="btn btn-sm" onClick={() => rollbackPack(p.key)}>回滚</button>
              </div>
            ))}
          </div>
        </div>
      </div>
    </div>
  )
}

export function Audit() {
  const [verify, setVerify] = useState(null)
  const list = useQuery({ queryKey: ['audit'], queryFn: () => api('/audit?limit=200'), refetchInterval: 5000 })
  const check = async () => { try { setVerify(await api('/audit/verify')) } catch (e) { toast(e.message, 'error') } }
  return (
    <div>
      <div className="page-head">
        <div><h1>操作日志</h1><p>审计追加写 + 每租户哈希链；可验证完整性。运维操作日志同源查询。</p></div>
        <div className="row">{verify && <Badge tone={verify.ok ? 'ok' : 'danger'}>{verify.ok ? '哈希链完整' : `断链于 #${verify.first_broken_id}`}</Badge>}<button className="btn" onClick={check}>验证哈希链</button></div>
      </div>
      <div className="card">
        <div className="table-wrap">
          <table className="table">
            <thead><tr><th>时间</th><th>操作者</th><th>动作</th><th>资源</th><th>结果</th><th>运行</th><th>证据哈希</th></tr></thead>
            <tbody>
              {listOf(list.data).map((a) => (
                <tr key={a.id}>
                  <td className="small muted">{fmtTime(a.created_at)}</td>
                  <td className="small">{a.actor}</td>
                  <td>{a.action}</td>
                  <td className="small">{a.resource} {a.resource_id ? <span className="mono">{String(a.resource_id).slice(0, 12)}</span> : ''}</td>
                  <td><Badge tone={a.result === 'ok' ? 'ok' : a.result === 'denied' || a.result === 'error' ? 'danger' : 'warn'}>{a.result}</Badge></td>
                  <td>{a.run_id ? <Link className="mono small" to={`/runs/${a.run_id}`}>{String(a.run_id).slice(0, 8)}</Link> : '-'}</td>
                  <td className="mono small muted">{String(a.evidence_hash).slice(0, 16)}...</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {listOf(list.data).length === 0 && <div className="empty">暂无日志</div>}
      </div>
    </div>
  )
}
