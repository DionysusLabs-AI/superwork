import { useState } from 'react'
import { NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import { useAuth } from './auth'
import { api } from './api'

const NAV = [
  { group: '开发与部署', items: [
    { to: '/', label: '总览', end: true },
    { to: '/apps', label: '应用开发' },
    { to: '/templates', label: '应用模板' },
    { to: '/eval', label: '应用评测' },
    { to: '/runs', label: '运行台' },
    { to: '/approvals', label: '审批中心' },
  ]},
  { group: '资源中心', items: [
    { to: '/knowledge', label: '知识库' },
    { to: '/skills', label: 'Skills' },
    { to: '/tools', label: '连接器与工具' },
    { to: '/models', label: '模型' },
    { to: '/memory', label: '记忆库' },
    { to: '/credentials', label: '授权凭证' },
    { to: '/prompts', label: '提示词' },
  ]},
  { group: '空间管理', items: [
    { to: '/usage', label: '数据报表' },
    { to: '/permissions', label: '权限管理' },
    { to: '/ops', label: '运维管理' },
    { to: '/audit', label: '操作日志' },
  ]},
  { group: '使用入口', items: [
    { to: '/portal', label: 'AgentPortal' },
  ]},
]

const TITLES = {
  '/': '总览', '/apps': '应用开发', '/templates': '应用模板', '/eval': '应用评测', '/runs': '运行台',
  '/approvals': '审批中心', '/knowledge': '知识库', '/skills': 'Skills', '/tools': '连接器与工具',
  '/models': '模型', '/memory': '记忆库', '/credentials': '授权凭证', '/prompts': '提示词',
  '/usage': '数据报表', '/permissions': '权限管理', '/ops': '运维管理', '/audit': '操作日志', '/portal': 'AgentPortal',
}

export default function Layout() {
  const { session, logout } = useAuth()
  const loc = useLocation()
  const nav = useNavigate()
  const [open, setOpen] = useState(false)

  const title = () => {
    if (loc.pathname.startsWith('/apps/')) return '应用编辑器'
    if (loc.pathname.startsWith('/workflows/')) return '工作流编排'
    if (loc.pathname.startsWith('/runs/')) return '运行详情'
    return TITLES[loc.pathname] || 'SuperWork'
  }

  const createTenant = async () => {
    const name = prompt('租户名称')
    if (!name) return
    try { await api('/tenants', { method: 'POST', body: { name } }); setOpen(false) } catch (e) { alert(e.message) }
  }

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <div className="brand">SuperWork<small>离线企业智能体平台</small></div>
        {NAV.map((g) => (
          <div key={g.group} className="nav-group">
            <div className="nav-group-title">{g.group}</div>
            {g.items.map((it) => (
              <NavLink key={it.to} to={it.to} end={it.end} className={({ isActive }) => `nav-item ${isActive ? 'active' : ''}`}>
                <span className="nav-dot" /><span className="label">{it.label}</span>
              </NavLink>
            ))}
          </div>
        ))}
        <div style={{ padding: '14px 18px', fontSize: 12, color: '#64748b' }}>v1.0.0 · Apache-2.0</div>
      </aside>
      <div className="main">
        <header className="topbar">
          <div className="crumb">{title()}</div>
          <div className="right">
            <span className="badge badge-info">{session?.tenant?.name || '默认工作空间'}</span>
            <span>{session?.user?.display_name || session?.user?.email}</span>
            <button className="btn btn-sm" onClick={() => nav('/portal')}>AgentPortal</button>
            <button className="btn btn-sm" onClick={() => { logout(); nav('/login') }}>退出</button>
          </div>
        </header>
        <main className="content">
          <Outlet />
        </main>
      </div>
    </div>
  )
}
