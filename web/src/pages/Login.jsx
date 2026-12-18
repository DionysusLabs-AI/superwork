import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api } from '../api'
import { useAuth } from '../auth'
import { Alert } from '../ui'
import Icon from '../icons'

export default function Login() {
  const { login } = useAuth()
  const nav = useNavigate()
  const [email, setEmail] = useState('admin@superwork.local')
  const [password, setPassword] = useState('Admin@12345')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  const submit = async (e) => {
    e.preventDefault()
    setBusy(true); setErr('')
    try {
      const data = await api('/auth/login', { method: 'POST', body: { email, password } })
      login(data)
      nav('/')
    } catch (e2) { setErr(e2.message) } finally { setBusy(false) }
  }

  return (
    <div className="login-wrap">
      <div className="login-brand">
        <div className="lb-logo">
          <span style={{ width: 36, height: 36, borderRadius: 8, background: 'rgba(255,255,255,.16)', display: 'inline-flex', alignItems: 'center', justifyContent: 'center' }}><Icon name="sparkles" size={22} /></span>
          SuperWork 智能体开发平台
        </div>
        <h2>可离线交付的<br />企业级 Agent 平台</h2>
        <p>内核只认契约，能力、流程与行业都做成可安装的包。授权、审批、审计、配额由运行时强制产生，断网可跑、可升级回滚。</p>
        <div className="lb-points">
          <div className="lb-point"><span className="ic"><Icon name="apps" size={13} /></span>Workflow · Agent · 多 Agent · Claw 五种应用模式</div>
          <div className="lb-point"><span className="ic"><Icon name="knowledge" size={13} /></span>PG 单栈知识库：pgvector + 中文全文混合检索 + ACL 前置过滤</div>
          <div className="lb-point"><span className="ic"><Icon name="approvals" size={13} /></span>写操作 100% 审批 · 审计哈希链 · 运行断点续跑与回放</div>
          <div className="lb-point"><span className="ic"><Icon name="server" size={13} /></span>单机 5 容器交付 · 零外部网络依赖 · Apache-2.0 可分发</div>
        </div>
      </div>
      <div className="login-side">
        <form className="login-card" onSubmit={submit}>
          <h1>登录控制台</h1>
          <p className="sub">使用租户账号登录 SuperWork 智能体开发平台</p>
          {err && <><Alert kind="error">{err}</Alert><div style={{ height: 12 }} /></>}
          <div className="field">
            <label>邮箱</label>
            <input className="input" value={email} onChange={(e) => setEmail(e.target.value)} autoFocus placeholder="name@company.com" />
          </div>
          <div className="field">
            <label>密码</label>
            <input className="input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder="请输入密码" />
          </div>
          <button className="btn btn-primary btn-lg" disabled={busy}>{busy ? '登录中...' : '登录'}</button>
          <div className="login-hint">
            初始账号：<b>admin@superwork.local</b> / <b>Admin@12345</b><br />
            由部署脚本写入 <code>distro/compose/.env</code>，首次登录后请及时修改密码。
          </div>
        </form>
      </div>
    </div>
  )
}
