import { useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, downloadFile, fmtNum, fmtTime, listOf } from '../api'
import { Alert, Badge, Field, StatusBadge, toast } from '../ui'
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
          <select className="input" style={{ width: 160 }} value={by} onChange={(e) => setBy(e.target.value)}>
            <option value="kind">按类型</option><option value="space">按空间</option><option value="app">按应用</option><option value="model">按模型</option><option value="user">按用户</option><option value="day">按日期</option>
          </select>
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
  const [userForm, setUserForm] = useState({ email: '', display_name: '', password: '', role: 'member' })
  const [spaceForm, setSpaceForm] = useState({ name: '', slug: '' })
  const [member, setMember] = useState({ space_id: '', email: '', role: 'editor' })
  const [msg, setMsg] = useState(''); const [err, setErr] = useState('')
  const [members, setMembers] = useState(null)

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
  return (
    <div className="stack">
      <div className="page-head"><div><h1>权限管理</h1><p>用户 / 角色 / 权限点 + 空间成员；数据权限按租户 → 空间 → 资源三级 + 数据集密级过滤（data_scope 由服务端计算，不信任模型输出）。</p></div></div>
      {msg && <Alert kind="ok">{msg}</Alert>}{err && <Alert kind="error">{err}</Alert>}
      <div className="grid grid-2">
        <div className="card">
          <div className="card-title">用户（{listOf(users.data).length}）</div>
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>邮箱</th><th>姓名</th><th>状态</th></tr></thead>
              <tbody>{listOf(users.data).map((u) => <tr key={u.id}><td>{u.email}</td><td>{u.display_name}</td><td><StatusBadge status={u.status} /></td></tr>)}</tbody>
            </table>
          </div>
          <div className="divider" style={{ margin: '14px 0' }} />
          <div className="section-title">新建用户</div>
          <div className="form-row">
            <Field label="邮箱"><input className="input" value={userForm.email} onChange={(e) => setUserForm({ ...userForm, email: e.target.value })} placeholder="user@company.com" /></Field>
            <Field label="姓名"><input className="input" value={userForm.display_name} onChange={(e) => setUserForm({ ...userForm, display_name: e.target.value })} /></Field>
            <Field label="初始密码（≥8 位）"><input className="input" type="password" value={userForm.password} onChange={(e) => setUserForm({ ...userForm, password: e.target.value })} /></Field>
            <Field label="租户角色"><select className="input" value={userForm.role} onChange={(e) => setUserForm({ ...userForm, role: e.target.value })}><option value="member">member（成员）</option><option value="admin">admin（管理员）</option></select></Field>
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
            <Field label="空间"><select className="input" value={member.space_id} onChange={(e) => setMember({ ...member, space_id: e.target.value })}><option value="">选择空间</option>{listOf(spaces.data).map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}</select></Field>
            <Field label="用户邮箱"><input className="input" value={member.email} onChange={(e) => setMember({ ...member, email: e.target.value })} /></Field>
            <Field label="空间角色"><select className="input" value={member.role} onChange={(e) => setMember({ ...member, role: e.target.value })}><option value="admin">admin</option><option value="editor">editor</option><option value="viewer">viewer（只读）</option></select></Field>
          </div>
          <button className="btn" onClick={addMember} disabled={!member.space_id || !member.email}>添加成员</button>
        </div>
      </div>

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
    </div>
  )
}

export function Ops() {
  const qc = useQueryClient()
  const rules = useQuery({ queryKey: ['alert-rules'], queryFn: () => api('/alert-rules') })
  const alerts = useQuery({ queryKey: ['alerts'], queryFn: () => api('/alerts') })
  const packs = useQuery({ queryKey: ['packs'], queryFn: () => api('/packs') })
  const catalog = useQuery({ queryKey: ['pack-catalog'], queryFn: () => api('/packs/catalog') })
  const lic = useQuery({ queryKey: ['license'], queryFn: () => api('/license/status') })
  const info = useQuery({ queryKey: ['sysinfo'], queryFn: () => api('/system/info') })
  const featQ = useQuery({ queryKey: ['admin-features'], queryFn: () => api('/admin/features') })
  const [featSaving, setFeatSaving] = useState('')
  const feat = featQ.data?.features || {}
  const sandboxReady = !!featQ.data?.sandbox_configured
  const toggleFeature = async (key, val) => {
    setFeatSaving(key); setErr(''); setMsg('')
    try {
      const r = await api('/admin/features', { method: 'PUT', body: { features: { [key]: val } } })
      qc.setQueryData(['admin-features'], r)
      qc.invalidateQueries({ queryKey: ['me'] })
      setMsg(`${val ? '已开启' : '已关闭'}：${{ code_enabled: '代码执行', claw_enabled: '本地隔离工作区', multi_agent_enabled: '多 Agent 协同' }[key]}`)
    } catch (e) { setErr(e.message) } finally { setFeatSaving('') }
  }
  const [rule, setRule] = useState({ name: '', metric: 'error_rate', comparator: 'gt', threshold: 0.2, window_seconds: 300 })
  const [licStr, setLicStr] = useState('')
  const [msg, setMsg] = useState(''); const [err, setErr] = useState('')
  const [installing, setInstalling] = useState('')

  const createRule = async () => {
    setErr(''); setMsg('')
    if (!rule.name.trim()) { setErr('请输入告警规则名称'); return }
    try { await api('/alert-rules', { method: 'POST', body: rule }); setMsg('告警规则已创建'); setRule({ ...rule, name: '' }); qc.invalidateQueries({ queryKey: ['alert-rules'] }) } catch (e) { setErr(e.message) }
  }
  const installCatalog = async (key) => {
    setErr(''); setMsg(''); setInstalling(key)
    try {
      const r = await api(`/packs/catalog/${key}/install`, { method: 'POST' })
      setMsg(`场景包 ${r.key}@${r.version} 已安装，导入 ${r.callables.length} 个 callable`)
      qc.invalidateQueries({ queryKey: ['packs'] }); qc.invalidateQueries({ queryKey: ['callables'] })
    } catch (e) { setErr(e.message) } finally { setInstalling('') }
  }
  const rollbackPack = async (key) => {
    if (!confirm(`确认回滚场景包 ${key} 到上一版本？`)) return
    setErr(''); setMsg('')
    try { const r = await api(`/packs/${key}/rollback`, { method: 'POST' }); setMsg(`已回滚 ${key} 到 v${r.version}`); qc.invalidateQueries({ queryKey: ['packs'] }) } catch (e) { setErr(e.message) }
  }
  const activate = async () => {
    setErr(''); setMsg('')
    try { await api('/license/activate', { method: 'POST', body: { license: licStr } }); setMsg('许可证已激活'); setLicStr(''); qc.invalidateQueries({ queryKey: ['license'] }) } catch (e) { setErr(e.message) }
  }

  const installed = Object.fromEntries(listOf(packs.data).map((p) => [p.key, p]))
  const catalogItems = listOf(catalog.data)

  return (
    <div className="stack">
      <div className="page-head">
        <div><h1>运维管理</h1><p>告警规则与历史、场景包安装/升级/回滚、离线许可证、系统自检。Prometheus 指标暴露于内网 :9090/metrics。</p></div>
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
        {['code_enabled', 'claw_enabled', 'multi_agent_enabled'].map((key) => {
          const meta = {
            code_enabled: ['代码执行（Python 沙箱）', 'Workflow 代码节点与 Agent 代码解释器；独立无外网容器、只读根文件系统、512MB 内存、单次 ≤30s，产物可下载；相关应用发布强制审批。关闭后代码节点/代码解释器/本地工作区（Claw）均不可用。'],
            claw_enabled: ['本地隔离工作区（Claw）', 'Agent 在隔离工作区内使用 Read/Write/Edit/Glob/Grep/Bash 内置工具；写操作与 Bash 走审批，离线禁用联网。'],
            multi_agent_enabled: ['多 Agent 协同', '主控 Agent 可委派子 Agent（≤20）并行/串联完成子任务，带深度与预算限制。'],
          }[key]
          const on = !!feat[key]
          return (
            <div key={key} className="cap-switch-row">
              <div style={{ minWidth: 0 }}>
                <div className="fw600">{meta[0]} <span className="mono small muted">{key}</span></div>
                <div className="small muted" style={{ marginTop: 2 }}>{meta[1]}</div>
              </div>
              <button type="button" className={`pro-toggle ${on ? 'on' : ''}`} disabled={featSaving === key || (key === 'code_enabled' && !sandboxReady && !on)} onClick={() => toggleFeature(key, !on)} title={key === 'code_enabled' && !sandboxReady ? '代码沙箱未部署，无法开启' : ''}>
                <span>{featSaving === key ? '保存中...' : on ? '已开启' : '未开启'}</span><span className="switch"><i /></span>
              </button>
            </div>
          )
        })}
        <div className="small muted" style={{ marginTop: 10 }}>代码能力仅对专业模式用户暴露入口；<Link to="/code">查看代码沙箱状态与审计 →</Link></div>
      </div>

      <div className="card">
        <div className="row-between" style={{ marginBottom: 12 }}>
          <div><div className="card-title" style={{ margin: 0 }}>场景包（Pack）</div><div className="small muted" style={{ marginTop: 2 }}>行业能力以可安装包交付：manifest 声明 requires.core/contracts/capabilities，导入 callables 并记录版本；支持升级与回滚。</div></div>
          <Badge tone="info">已安装 {listOf(packs.data).length}</Badge>
        </div>
        {catalogItems.length === 0 ? <div className="empty">未发现内置场景包目录</div> : (
          <div className="grid grid-2">
            {catalogItems.map((c) => (
              <div key={c.key} className="pack-card">
                <div className="pk-head">
                  <div className="row"><b style={{ fontSize: 15 }}>{c.title || c.key}</b><code className="small muted">{c.key}</code></div>
                  <Badge tone={installed[c.key] ? 'ok' : 'muted'}>{installed[c.key] ? `已安装 v${installed[c.key].version}` : `v${c.version}`}</Badge>
                </div>
                <div className="small muted">要求内核 {c.requires_core || '—'} · 包含 {c.callable_cnt} 个 callable{c.license ? ` · 授权 ${c.license}` : ''}</div>
                <div className="row" style={{ marginTop: 4 }}>
                  {installed[c.key]
                    ? <button className="btn btn-sm" onClick={() => rollbackPack(c.key)} disabled={!installed[c.key].version}>回滚上一版本</button>
                    : <button className="btn btn-sm btn-primary" onClick={() => installCatalog(c.key)} disabled={installing === c.key}>{installing === c.key ? '安装中...' : '一键安装'}</button>}
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      <div className="grid grid-2">
        <div className="card">
          <div className="card-title">告警规则</div>
          <div className="form-row">
            <Field label="名称"><input className="input" value={rule.name} onChange={(e) => setRule({ ...rule, name: e.target.value })} placeholder="如 错误率告警" /></Field>
            <Field label="指标"><select className="input" value={rule.metric} onChange={(e) => setRule({ ...rule, metric: e.target.value })}><option value="error_rate">错误率</option><option value="p95_latency_ms">P95 延迟(ms)</option><option value="pu">Token 用量</option></select></Field>
            <Field label="比较"><select className="input" value={rule.comparator} onChange={(e) => setRule({ ...rule, comparator: e.target.value })}><option value="gt">&gt;</option><option value="gte">&ge;</option><option value="lt">&lt;</option><option value="lte">&le;</option></select></Field>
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
              <dt>已安装场景包</dt><dd>{listOf(packs.data).map((p) => <span key={p.id} className="tag">{p.key} v{p.version}</span>)}</dd>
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
