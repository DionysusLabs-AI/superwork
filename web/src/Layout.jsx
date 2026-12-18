import { useEffect, useMemo, useRef, useState } from 'react'
import { NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useAuth } from './auth'
import { api, fmtTime, listOf, setActiveSpaceId, getActiveSpaceId } from './api'
import Icon from './icons'
import { Alert, Badge, Modal, ToastHost, toast } from './ui'

const NAV = [
  { group: '', items: [
    { to: '/', label: '总览', icon: 'home', end: true },
  ]},
  { group: '开发与部署', items: [
    { to: '/apps', label: '应用开发', icon: 'apps' },
    { to: '/agents', label: 'Agent 管理', icon: 'agents' },
    { to: '/templates', label: '应用模板', icon: 'template' },
    { to: '/eval', label: '应用评测', icon: 'eval' },
    { to: '/runs', label: '运行台', icon: 'runs' },
    { to: '/approvals', label: '审批中心', icon: 'approvals', badgeKey: 'approvals' },
  ]},
  { group: '资源中心', items: [
    { to: '/knowledge', label: '知识库', icon: 'knowledge' },
    { to: '/skills', label: 'Skills', icon: 'skills' },
    { to: '/tools', label: '连接器与工具', icon: 'tools' },
    { to: '/models', label: '模型', icon: 'models' },
    { to: '/memory', label: '记忆库', icon: 'memory' },
    { to: '/drive', label: '云盘', icon: 'drive' },
    { to: '/credentials', label: '授权凭证', icon: 'credentials' },
    { to: '/prompts', label: '提示词', icon: 'prompts' },
  ]},
  { group: '空间管理', items: [
    { to: '/usage', label: '数据报表', icon: 'usage' },
    { to: '/billing', label: '计费资源', icon: 'billing' },
    { to: '/permissions', label: '权限管理', icon: 'permissions' },
    { to: '/safety', label: '内容安全', icon: 'safety' },
    { to: '/ops', label: '运维管理', icon: 'ops' },
    { to: '/audit', label: '操作日志', icon: 'audit' },
  ]},
  { group: '使用入口', items: [
    { to: '/portal', label: 'AgentPortal', icon: 'portal' },
  ]},
]

const TITLES = {
  '/': '总览', '/apps': '应用开发', '/agents': 'Agent 管理', '/templates': '应用模板', '/eval': '应用评测', '/runs': '运行台',
  '/approvals': '审批中心', '/knowledge': '知识库', '/skills': 'Skills', '/tools': '连接器与工具',
  '/models': '模型', '/memory': '记忆库', '/drive': '云盘', '/credentials': '授权凭证', '/prompts': '提示词',
  '/usage': '数据报表', '/billing': '计费资源', '/permissions': '权限管理', '/safety': '内容安全',
  '/ops': '运维管理', '/audit': '操作日志', '/portal': 'AgentPortal',
}

function pageTitle(path) {
  if (path.startsWith('/apps/')) return '应用开发 / 应用编辑器'
  if (path.startsWith('/workflows/')) return '应用开发 / 工作流编排'
  if (path.startsWith('/runs/')) return '运行台 / 运行详情'
  return TITLES[path] || 'SuperWork'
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
  const [pop, setPop] = useState('') // '' | space | notif | user | api | onboard
  const [selectedSpace, setSelectedSpace] = useState(getActiveSpaceId() || '')
  const [apiKeyRaw, setApiKeyRaw] = useState('')
  const [keyName, setKeyName] = useState('')
  const [creating, setCreating] = useState(false)

  const spacesQ = useQuery({ queryKey: ['spaces'], queryFn: () => api('/spaces') })
  const notifQ = useQuery({ queryKey: ['notifications'], queryFn: () => api('/notifications'), refetchInterval: 20000 })
  const approvalsQ = useQuery({ queryKey: ['approvals', 'pending'], queryFn: () => api('/approvals?status=pending'), refetchInterval: 15000 })
  const keysQ = useQuery({ queryKey: ['api-keys'], queryFn: () => api('/api-keys'), enabled: pop === 'api' })
  const providersQ = useQuery({ queryKey: ['providers'], queryFn: () => api('/model-providers'), enabled: pop === 'onboard' })
  const datasetsQ = useQuery({ queryKey: ['datasets'], queryFn: () => api('/datasets'), enabled: pop === 'onboard' })
  const appsQ = useQuery({ queryKey: ['apps'], queryFn: () => api('/apps'), enabled: pop === 'onboard' })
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
    document.title = `${pageTitle(loc.pathname)} · SuperWork 智能体开发平台`
  }, [loc.pathname])

  const chooseSpace = (id) => {
    setSelectedSpace(id)
    setActiveSpaceId(id)
    setPop('')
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
      { done: hasModel, title: '配置模型服务', desc: '添加 OpenAI 兼容模型或内网 vLLM；离线测试可使用 mock 模型', to: '/models' },
      { done: hasDs, title: '创建知识库并上传文档', desc: '上传 PDF / DOCX / XLSX / Markdown，自动解析、分块与索引', to: '/knowledge' },
      { done: hasApp, title: '创建应用并完成发布审批', desc: '选择标准 / 工作流 / Agent / 多 Agent / Claw 模式，校验通过后发布', to: '/apps' },
      { done: hasRun, title: '在 AgentPortal 对话或试运行', desc: '门户与 API 共用授权、审批、审计与配额管线', to: '/portal' },
    ]
  }, [providersQ.data, datasetsQ.data, appsQ.data, runsQ.data])

  return (
    <>
      <ToastHost />
      <div className="app-shell">
        <header className="top-header">
          <div className="header-left">
            <div className="header-brand" onClick={() => nav('/')} title="SuperWork 智能体开发平台">
              <div className="logo-mark"><Icon name="sparkles" size={17} /></div>
              <div>
                <span className="brand-text">SuperWork 智能体开发平台</span>
                <span className="brand-sub">离线私有化 · 企业级 Agent</span>
              </div>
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
            <span className="header-tag" style={{ marginLeft: 8 }}>私有化离线</span>
          </div>

          <div className="header-right">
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
                  <button className="pop-item" onClick={() => go('/permissions')}><Icon name="permissions" size={14} />权限管理</button>
                  <button className="pop-item" onClick={() => go('/audit')}><Icon name="audit" size={14} />操作日志</button>
                  <div className="pop-divider" />
                  <button className="pop-item" style={{ color: 'var(--danger)' }} onClick={() => { setPop(''); logout(); nav('/login') }}><Icon name="close" size={14} />退出登录</button>
                </div>
              )}
            </div>
          </div>
        </header>

        <div className="app-body">
          <aside className="sidebar">
            {NAV.map((g) => (
              <div key={g.group || 'top'} className="nav-group">
                {g.group && <div className="nav-group-title">{g.group}</div>}
                {g.items.map((it) => (
                  <NavLink key={it.to} to={it.to} end={it.end} className={({ isActive }) => `nav-item ${isActive ? 'active' : ''}`}>
                    <Icon name={it.icon} size={17} />
                    <span className="label">{it.label}</span>
                    {it.badgeKey === 'approvals' && pendingCount > 0 && <span className="nav-count">{pendingCount}</span>}
                  </NavLink>
                ))}
              </div>
            ))}
            <div style={{ padding: '14px 12px 4px', fontSize: 11, color: 'var(--ink-3)', lineHeight: '18px' }}>
              SuperWork v1.0.0<br />Apache-2.0 · 离线可交付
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
          <Alert kind="info">所有接口统一前缀 <code>/api/v1</code>；支持 Bearer JWT 或 <code>X-API-Key</code> 认证。API、控制台与 AgentPortal 共用同一套授权、审批、审计与配额管线。</Alert>
          <div className="section-title" style={{ marginTop: 16 }}>调用示例</div>
          <pre className="code">{`# 1. 登录获取 JWT
curl -s -X POST ${window.location.origin}/api/v1/auth/login \\
  -H 'Content-Type: application/json' \\
  -d '{"email":"admin@superwork.local","password":"<password>"}'

# 2. 创建运行（绑定已发布的 workflow / agent）
curl -s -X POST ${window.location.origin}/api/v1/runs \\
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \\
  -d '{"callable_ref":"workflow://demo.order","input":{"input":"查询订单 SO-1001"}}'

# 3. 查询运行状态 / SSE 订阅事件
curl -s ${window.location.origin}/api/v1/runs/<run_id> -H "Authorization: Bearer $TOKEN"
curl -N ${window.location.origin}/api/v1/runs/<run_id>/events -H "Authorization: Bearer $TOKEN"

# 4. Webhook 触发已发布应用
curl -s -X POST ${window.location.origin}/api/v1/hooks/<app_key>/<trigger_id> \\
  -H 'X-Trigger-Token: <token>' -H 'Content-Type: application/json' -d '{"input":"hello"}'`}</pre>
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
                    <td className="small muted">{k.last_used_at ? fmtTime(k.last_used_at) : '未使用'}</td>
                    <td className="small muted">{fmtTime(k.created_at)}</td>
                    <td><button className="btn btn-sm btn-danger" onClick={() => revokeKey(k.id)}>撤销</button></td>
                  </tr>
                ))}
              </tbody>
            </table>
            {listOf(keysQ.data).length === 0 && <div className="empty">暂无 API Key</div>}
          </div>
        </Modal>
      )}

      {pop === 'onboard' && (
        <Modal title="新手任务" onClose={() => setPop('')} wide>
          <div className="small muted" style={{ marginBottom: 12 }}>按步骤完成首次上手，所有步骤均可离线完成（无外网依赖）。</div>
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
            <div className="guide-step done">
              <div className="gs-no">✓</div>
              <div className="flex1">
                <div className="row-between"><b>了解治理内建能力</b><button className="btn btn-sm" onClick={() => go('/audit')}>审计日志</button></div>
                <div className="small muted" style={{ marginTop: 2 }}>写操作 100% 审批、授权检查、审计哈希链、用量配额与运行回放均已启用</div>
              </div>
            </div>
          </div>
        </Modal>
      )}
    </>
  )
}
