import { useEffect, useMemo, useRef, useState } from 'react'
import { NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useAuth } from './auth'
import { api, fmtTime, listOf, setActiveSpaceId, getActiveSpaceId } from './api'
import Icon from './icons'
import { SwMark } from './AppIcon'
import { Alert, Badge, Modal, ToastHost, toast } from './ui'

const TITLES = {
  '/': '工作台', '/apps': '应用开发', '/agents': 'Agent 管理', '/templates': '应用模板', '/eval': '应用评测', '/runs': '运行台',
  '/approvals': '审批中心', '/knowledge': '知识库', '/skills': 'Skills', '/tools': '连接器与工具',
  '/models': '模型', '/memory': '记忆库', '/drive': '文档管理', '/credentials': '授权凭证', '/prompts': '提示词',
  '/usage': '数据报表', '/billing': '计费资源', '/permissions': '权限管理', '/safety': '内容安全',
  '/ops': '运维管理', '/audit': '操作日志', '/code': '代码沙箱', '/plugins': '插件管理',
}

function pageTitle(path) {
  if (path.startsWith('/apps/')) return '应用编辑器'
  if (path.startsWith('/plugins/')) return '业务插件'
  if (path.startsWith('/workflows/')) return '工作流编排'
  if (path.startsWith('/runs/')) return '运行详情'
  return TITLES[path] || '工作台'
}

function useClickOutside(onOutside) {
  const ref = useRef(null)
  useEffect(() => {
    const h = (e) => { if (ref.current && !ref.current.contains(e.target)) onOutside() }
    document.addEventListener('mousedown', h)
    return () => document.removeEventListener('mousedown', h)
  }, [onOutside])
  return ref
}

export default function Layout() {
  const { session, logout } = useAuth()
  const loc = useLocation()
  const nav = useNavigate()
  const qc = useQueryClient()
  const [pop, setPop] = useState('')
  const [selectedSpace, setSelectedSpace] = useState(getActiveSpaceId() || '')
  const [apiKeyRaw, setApiKeyRaw] = useState('')
  const [keyName, setKeyName] = useState('')
  const [creating, setCreating] = useState(false)
  const [resOpen, setResOpen] = useState(false)
  const [navCollapsed, setNavCollapsed] = useState(() => { try { return localStorage.getItem('sw_nav_collapsed') === '1' } catch { return false } })
  const [pwdOpen, setPwdOpen] = useState(false)
  const toggleNav = () => setNavCollapsed((v) => { const n = !v; try { localStorage.setItem('sw_nav_collapsed', n ? '1' : '0') } catch { /* ignore */ } return n })

  const meQ = useQuery({ queryKey: ['me'], queryFn: () => api('/auth/me') })
  const caps = meQ.data?.capabilities
  const proMode = !!caps?.pro_mode
  const pro = !!caps?.pro_mode_allowed && proMode
  const admin = !!caps?.admin
  const builder = !!caps?.builder

  const spacesQ = useQuery({ queryKey: ['spaces'], queryFn: () => api('/spaces') })
  const notifQ = useQuery({ queryKey: ['notifications'], queryFn: () => api('/notifications'), refetchInterval: 20000 })
  const approvalsQ = useQuery({ queryKey: ['approvals', 'pending'], queryFn: () => api('/approvals?status=pending'), refetchInterval: 15000 })
  const keysQ = useQuery({ queryKey: ['api-keys'], queryFn: () => api('/api-keys'), enabled: pop === 'api' })
  const providersQ = useQuery({ queryKey: ['providers'], queryFn: () => api('/model-providers'), enabled: pop === 'onboard' })
  const datasetsQ = useQuery({ queryKey: ['datasets'], queryFn: () => api('/datasets'), enabled: pop === 'onboard' })
  const appsQ = useQuery({ queryKey: ['apps'], queryFn: () => api('/apps'), enabled: pop === 'onboard' })
  const pluginsQ = useQuery({ queryKey: ['plugins'], queryFn: () => api('/plugins') })
  const runsQ = useQuery({ queryKey: ['runs', 'recent'], queryFn: () => api('/runs?limit=1'), enabled: pop === 'onboard' })

  const notifCount = notifQ.data?.count || 0
  const pendingCount = listOf(approvalsQ.data).length
  const spaces = listOf(spacesQ.data)
  const activeSpaceName = spaces.find((s) => s.id === selectedSpace)?.name || session?.tenant?.name || '默认工作空间'
  const me = session?.user || {}
  const initial = (me.display_name || me.email || 'U').slice(0, 1).toUpperCase()

  const spaceRef = useClickOutside(() => setPop((p) => (p === 'space' ? '' : p)))
  const notifRef = useClickOutside(() => setPop((p) => (p === 'notif' ? '' : p)))
  const userRef = useClickOutside(() => setPop((p) => (p === 'user' ? '' : p)))

  useEffect(() => {
    document.title = `${pageTitle(loc.pathname)} · SuperWork`
  }, [loc.pathname])

  const togglePro = async () => {
    const next = !proMode
    try {
      await api('/auth/preferences', { method: 'PATCH', body: { pro_mode: next } })
      qc.setQueryData(['me'], (old) => old ? { ...old, capabilities: { ...(old.capabilities || {}), pro_mode: next } } : old)
      if (next) { setResOpen(false); toast('已开启专业模式') } else { toast('已关闭专业模式'); setResOpen(false) }
    } catch (e) { toast(e.message, 'error') }
  }

  const groups = useMemo(() => {
    const out = []
    const pluginItems = listOf(pluginsQ.data).filter((p) => p.enabled).map((p) => ({ to: '/plugins/' + p.key, label: p.title, icon: 'apps' }))
    if (!builder) {
      out.push({ group: '', items: [
        { to: '/', label: '工作台', icon: 'home', end: true },
      ] })
      if (pluginItems.length) out.push({ group: '业务插件', items: pluginItems })
      return out
    }
    out.push({ group: '', items: [{ to: '/', label: '工作台', icon: 'home', end: true }] })
    if (pluginItems.length) out.push({ group: '业务插件', items: pluginItems })
    const dev = [
      { to: '/apps', label: '应用开发', icon: 'apps' },
      { to: '/templates', label: '应用模板', icon: 'template' },
      { to: '/knowledge', label: '知识库', icon: 'knowledge' },
      { to: '/runs', label: '运行台', icon: 'runs' },
      { to: '/approvals', label: '审批中心', icon: 'approvals', badgeKey: 'approvals' },
    ]
    if (pro) {
      dev.push({ to: '/agents', label: 'Agent 管理', icon: 'agents' })
      dev.push({ to: '/eval', label: '应用评测', icon: 'eval' })
      if (!admin) dev.push({ to: '/usage', label: '数据报表', icon: 'usage' })
      if (caps?.code || caps?.admin) dev.push({ to: '/code', label: '代码沙箱', icon: 'server' })
    }
    out.push({ group: '开发与部署', items: dev })

    const res = [
      { to: '/models', label: '模型', icon: 'models' },
      { to: '/tools', label: '连接器与工具', icon: 'tools' },
      { to: '/credentials', label: '授权凭证', icon: 'credentials' },
    ]
    if (pro) {
      res.push({ to: '/skills', label: 'Skills', icon: 'skills' })
      res.push({ to: '/memory', label: '记忆库', icon: 'memory' })
      res.push({ to: '/drive', label: '文档管理', icon: 'drive' })
      res.push({ to: '/prompts', label: '提示词', icon: 'prompts' })
    }
    out.push({ group: '资源配置', foldable: true, items: res })

    if (admin) {
      out.push({ group: '空间管理', items: [
        { to: '/permissions', label: '权限管理', icon: 'permissions' },
        { to: '/usage', label: '数据报表', icon: 'usage' },
        { to: '/billing', label: '计费资源', icon: 'billing' },
        { to: '/safety', label: '内容安全', icon: 'safety' },
        { to: '/plugins', label: '插件管理', icon: 'apps', end: true },
        { to: '/ops', label: '运维管理', icon: 'ops' },
        { to: '/audit', label: '操作日志', icon: 'audit' },
      ] })
    }
    return out
  }, [builder, pro, admin, caps, pluginsQ.data])

  const chooseSpace = (id) => {
    setSelectedSpace(id); setActiveSpaceId(id); setPop('')
    toast(`已切换工作空间：${spaces.find((s) => s.id === id)?.name || ''}`)
    qc.invalidateQueries()
  }
  const createKey = async () => {
    if (!keyName.trim()) { toast('请输入密钥名称', 'error'); return }
    setCreating(true)
    try {
      const r = await api('/api-keys', { method: 'POST', body: { name: keyName.trim(), scopes: ['*'] } })
      setApiKeyRaw(r.key); setKeyName(''); keysQ.refetch(); toast('API Key 已创建，请立即保存')
    } catch (e) { toast(e.message, 'error') } finally { setCreating(false) }
  }
  const revokeKey = async (id) => {
    if (!confirm('确认撤销该 API Key？撤销后立即失效。')) return
    try { await api(`/api-keys/${id}`, { method: 'DELETE' }); keysQ.refetch(); toast('已撤销') } catch (e) { toast(e.message, 'error') }
  }
  const copyText = (text) => {
    if (navigator.clipboard) navigator.clipboard.writeText(text).then(() => toast('已复制到剪贴板')).catch(() => toast('复制失败，请手动复制', 'error'))
    else toast('当前环境不支持一键复制，请手动选择复制', 'error')
  }
  const go = (to) => { setPop(''); setApiKeyRaw(''); nav(to) }

  const steps = useMemo(() => {
    const hasModel = listOf(providersQ.data).length > 0
    const hasDs = listOf(datasetsQ.data).length > 0
    const hasApp = listOf(appsQ.data).some((a) => a.status === 'published')
    const hasRun = listOf(runsQ.data).length > 0
    return [
      { done: hasModel, title: '配置模型服务', desc: '添加 OpenAI 兼容模型或内网 vLLM；离线测试可用 mock 模型', to: '/models' },
      { done: hasDs, title: '创建知识库并上传文档', desc: '上传 PDF / DOCX / XLSX / Markdown，自动解析、分块与索引', to: '/knowledge' },
      { done: hasApp, title: '在工作台生成应用并发布', desc: '选择场景模板或输入描述，自动创建草稿，校验后发布', to: '/' },
      { done: hasRun, title: '在工作台对话并查看运行记录', desc: '每次执行都会进入运行台，可回溯步骤、产物与审批', to: '/runs' },
    ]
  }, [providersQ.data, datasetsQ.data, appsQ.data, runsQ.data])

  return (
    <>
      <ToastHost />
      <div className="app-shell">
        <header className="top-header">
          <div className="header-left">
            <div className="header-brand" onClick={() => nav('/')} title="SuperWork">
              <SwMark size={30} />
              <span className="brand-text">SuperWork</span>
            </div>
            <div style={{ position: 'relative' }} ref={spaceRef}>
              <div className="space-switch" onClick={() => setPop(pop === 'space' ? '' : 'space')}>
                <Icon name="home" size={15} />
                <span className="name">{activeSpaceName}</span>
                <Icon name="chevron" size={13} />
              </div>
              {pop === 'space' && (
                <div className="popover left" style={{ minWidth: 260 }}>
                  <div className="popover-title">切换工作空间<span className="small muted">共 {spaces.length} 个</span></div>
                  {spaces.map((s) => (
                    <button key={s.id} className={`pop-item ${selectedSpace === s.id || (!selectedSpace && spaces[0]?.id === s.id) ? 'active' : ''}`} onClick={() => chooseSpace(s.id)}>
                      <Icon name="home" size={14} />
                      <span className="flex1 ellipsis">{s.name}</span>
                      {s.id === spaces[0]?.id && <Badge tone="muted">默认</Badge>}
                    </button>
                  ))}
                  <div className="pop-divider" />
                  <button className="pop-item" onClick={() => go('/permissions')}><Icon name="permissions" size={14} />空间与成员管理</button>
                </div>
              )}
            </div>
          </div>

          <div className="header-right">
            {caps?.pro_mode_allowed && (
              <button className={`pro-toggle ${proMode ? 'on' : ''}`} onClick={togglePro} title="显示专业能力：Agent 管理 / 评测 / 代码沙箱 / 高级资源">
                <Icon name="sparkles" size={14} /><span>专业模式</span><span className="switch"><i /></span>
              </button>
            )}
            <div ref={notifRef} style={{ position: 'relative' }}>
              <button className="icon-btn" onClick={() => setPop(pop === 'notif' ? '' : 'notif')} title="通知中心">
                <Icon name="bell" size={17} />
                {notifCount > 0 && <span className="dot-badge">{notifCount > 99 ? '99+' : notifCount}</span>}
              </button>
              {pop === 'notif' && (
                <div className="popover wide">
                  <div className="popover-title">通知中心<span className="small muted">{notifCount} 条待处理</span></div>
                  {listOf(notifQ.data).length === 0 && <div className="pop-empty">暂无新通知</div>}
                  {listOf(notifQ.data).map((n) => (
                    <button key={n.id} className="notif-item" onClick={() => go(n.link)}>
                      <div className="ntitle"><span className={`dot ${n.level === 'danger' ? 'danger' : 'warn'}`} />{n.title}</div>
                      <div className="ndesc">{n.desc || '点击查看详情'}</div>
                      <div className="ntime">{fmtTime(n.time)}</div>
                    </button>
                  ))}
                </div>
              )}
            </div>
            <button className="icon-btn" onClick={() => { setApiKeyRaw(''); setPop('api') }} title="API 接入"><Icon name="api" size={17} /><span>API 接入</span></button>
            <button className="icon-btn" onClick={() => setPop('onboard')} title="新手任务"><Icon name="help" size={17} /><span>新手任务</span></button>
            <div className="header-divider" />
            <div ref={userRef} style={{ position: 'relative' }}>
              <div className="user-chip" onClick={() => setPop(pop === 'user' ? '' : 'user')}>
                <span className="avatar">{initial}</span>
                <span className="uname">{me.display_name || me.email}</span>
                <Icon name="chevron" size={13} />
              </div>
              {pop === 'user' && (
                <div className="popover" style={{ minWidth: 240 }}>
                  <div style={{ padding: '8px 10px' }}>
                    <div style={{ fontWeight: 600 }}>{me.display_name || '用户'}</div>
                    <div className="small muted">{me.email}</div>
                    <div style={{ marginTop: 6 }}><Badge tone="info">{session?.role === 'owner' ? '租户拥有者' : session?.role || '成员'}</Badge> <Badge tone="muted">{session?.tenant?.name}</Badge></div>
                  </div>
                  <div className="pop-divider" />
                  <button className="pop-item" onClick={() => { setPop(''); setPwdOpen(true) }}><Icon name="lock" size={14} />修改密码</button>
                  <button className="pop-item" onClick={() => go('/permissions')}><Icon name="permissions" size={14} />账号与权限管理</button>
                  <button className="pop-item" onClick={() => go('/audit')}><Icon name="audit" size={14} />操作日志</button>
                  <div className="pop-divider" />
                  <button className="pop-item" style={{ color: 'var(--danger)' }} onClick={() => { setPop(''); logout(); nav('/login') }}><Icon name="close" size={14} />退出登录</button>
                </div>
              )}
            </div>
          </div>
        </header>

        <div className="app-body">
          <aside className={`sidebar ${navCollapsed ? 'collapsed' : ''}`}>
            <div className="sidebar-nav">
              {groups.map((g) => (
                <div key={g.group || 'top'} className="nav-group">
                  {g.foldable ? (
                    <>
                      {!navCollapsed && (
                        <button className="nav-fold" onClick={() => setResOpen((v) => !v)}>
                          <span>{g.group}</span><Icon name={resOpen ? 'chevron' : 'chevronRight'} size={12} />
                        </button>
                      )}
                      {(resOpen || navCollapsed) && g.items.map((it) => (
                        <NavLink key={it.to} to={it.to} className={({ isActive }) => `nav-item ${isActive ? 'active' : ''}`} title={it.label}>
                          <Icon name={it.icon} size={17} /><span className="label">{it.label}</span>
                        </NavLink>
                      ))}
                    </>
                  ) : (
                    <>
                      {g.group && <div className="nav-group-title">{g.group}</div>}
                      {g.items.map((it) => (
                        <NavLink key={it.to + it.label} to={it.to} end={it.end} className={({ isActive }) => `nav-item ${isActive ? 'active' : ''}`} title={it.label}>
                          <Icon name={it.icon} size={17} />
                          <span className="label">{it.label}</span>
                          {it.badgeKey === 'approvals' && pendingCount > 0 && <span className="nav-count">{pendingCount}</span>}
                        </NavLink>
                      ))}
                    </>
                  )}
                </div>
              ))}
            </div>
            <div className="sidebar-foot">
              <button type="button" className="nav-collapse-btn" onClick={toggleNav} title={navCollapsed ? '展开菜单' : '收起菜单'} aria-label={navCollapsed ? '展开菜单' : '收起菜单'}>
                <Icon name="collapseMenu" size={17} style={{ transform: navCollapsed ? 'scaleX(-1)' : 'none' }} />
                <span>{navCollapsed ? '' : '收起'}</span>
              </button>
              {!navCollapsed && <span className="sidebar-ver">v1.0.0</span>}
            </div>
          </aside>

          <div className="main">
            <main className="content">
              <Outlet />
            </main>
          </div>
        </div>
      </div>

      {pop === 'api' && (
        <Modal title="API 接入" onClose={() => setPop('')} wide>
          <Alert kind="info">所有接口统一前缀 <code>/api/v1</code>；支持 Bearer JWT 或 <code>X-API-Key</code> 认证。</Alert>
          <div className="section-title" style={{ marginTop: 16 }}>调用示例</div>
          <pre className="code">{`# 1. 登录获取 JWT
curl -s -X POST ${window.location.origin}/api/v1/auth/login \\
  -H 'Content-Type: application/json' \\
  -d '{"email":"admin@superwork.local","password":"<password>"}'

# 2. 创建运行
curl -s -X POST ${window.location.origin}/api/v1/runs \\
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \\
  -d '{"callable_ref":"workflow://demo.order","input":{"input":"查询订单 SO-1001"}}'

# 3. 查询运行状态 / SSE 订阅事件
curl -s ${window.location.origin}/api/v1/runs/<run_id> -H "Authorization: Bearer $TOKEN"
curl -N ${window.location.origin}/api/v1/runs/<run_id>/events -H "Authorization: Bearer $TOKEN"`}</pre>
          <div className="section-title" style={{ marginTop: 16 }}>API Key 管理</div>
          <div className="row" style={{ marginBottom: 10 }}>
            <input className="input" style={{ maxWidth: 280 }} placeholder="密钥名称，如 生产集成" value={keyName} onChange={(e) => setKeyName(e.target.value)} />
            <button className="btn btn-primary" onClick={createKey} disabled={creating}>{creating ? '创建中...' : '创建 API Key'}</button>
          </div>
          {apiKeyRaw && (
            <Alert kind="ok">
              <div><b>请立即保存，该 Key 只显示一次：</b></div>
              <div className="row" style={{ marginTop: 6 }}>
                <code style={{ wordBreak: 'break-all' }}>{apiKeyRaw}</code>
                <button className="btn btn-sm" onClick={() => copyText(apiKeyRaw)}>复制</button>
              </div>
            </Alert>
          )}
          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead><tr><th>名称</th><th>归属用户</th><th>作用域</th><th>最近使用</th><th>创建时间</th><th></th></tr></thead>
              <tbody>
                {listOf(keysQ.data).map((k) => (
                  <tr key={k.id}>
                    <td><b>{k.name}</b></td><td>{k.user_email}</td><td className="mono small">{(k.scopes || []).join(', ')}</td>
                    <td className="small muted nowrap">{k.last_used_at ? fmtTime(k.last_used_at) : '未使用'}</td>
                    <td className="small muted nowrap">{fmtTime(k.created_at)}</td>
                    <td><button className="btn btn-sm btn-danger" onClick={() => revokeKey(k.id)}>撤销</button></td>
                  </tr>
                ))}
              </tbody>
            </table>
            {listOf(keysQ.data).length === 0 && <div className="empty">暂无 API Key</div>}
          </div>
        </Modal>
      )}

      {pwdOpen && <ChangePasswordModal onClose={() => setPwdOpen(false)} />}

      {pop === 'onboard' && (
        <Modal title="新手任务" onClose={() => setPop('')} wide>
          <div className="small muted" style={{ marginBottom: 12 }}>按步骤完成首次上手，全部离线完成。</div>
          <div className="guide-steps">
            {steps.map((s, i) => (
              <div key={s.title} className={`guide-step ${s.done ? 'done' : ''}`}>
                <div className="gs-no">{s.done ? '✓' : i + 1}</div>
                <div className="flex1">
                  <div className="row-between">
                    <b>{s.title}</b>
                    <button className="btn btn-sm" onClick={() => go(s.to)}>{s.done ? '查看' : '去完成'}</button>
                  </div>
                  <div className="small muted" style={{ marginTop: 2 }}>{s.desc}</div>
                </div>
              </div>
            ))}
          </div>
        </Modal>
      )}
    </>
  )
}

function ChangePasswordModal({ onClose }) {
  const [form, setForm] = useState({ old_password: '', new_password: '', confirm: '' })
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const submit = async (e) => {
    e.preventDefault(); setErr('')
    if (!form.old_password || !form.new_password) { setErr('请填写当前密码与新密码'); return }
    if (form.new_password.length < 8) { setErr('新密码至少 8 位'); return }
    if (form.new_password !== form.confirm) { setErr('两次输入的新密码不一致'); return }
    setBusy(true)
    try {
      await api('/auth/password/change', { method: 'POST', body: { old_password: form.old_password, new_password: form.new_password } })
      toast('密码已修改，下次登录请使用新密码')
      onClose()
    } catch (e2) { setErr(e2.message) } finally { setBusy(false) }
  }
  return (
    <Modal title="修改密码" onClose={onClose} narrow>
      <form onSubmit={submit}>
        {err && <><Alert kind="error">{err}</Alert><div style={{ height: 12 }} /></>}
        <div className="field"><label>当前密码</label><input className="input" type="password" autoFocus value={form.old_password} onChange={(e) => setForm({ ...form, old_password: e.target.value })} autoComplete="current-password" /></div>
        <div className="field"><label>新密码（至少 8 位）</label><input className="input" type="password" value={form.new_password} onChange={(e) => setForm({ ...form, new_password: e.target.value })} autoComplete="new-password" /></div>
        <div className="field"><label>确认新密码</label><input className="input" type="password" value={form.confirm} onChange={(e) => setForm({ ...form, confirm: e.target.value })} autoComplete="new-password" /></div>
        <div className="modal-actions">
          <button type="button" className="btn" onClick={onClose}>取消</button>
          <button className="btn btn-primary" disabled={busy}>{busy ? '保存中...' : '确认修改'}</button>
        </div>
      </form>
    </Modal>
  )
}
