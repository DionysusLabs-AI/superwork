import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api } from '../api'
import { useAuth } from '../auth'
import { Alert } from '../ui'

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
      <form className="login-card" onSubmit={submit}>
        <h1>SuperWork</h1>
        <p className="sub">可离线交付的企业级 Agent 平台</p>
        {err && <Alert kind="error">{err}</Alert>}
        <div style={{ height: 12 }} />
        <div className="field">
          <label>邮箱</label>
          <input className="input" value={email} onChange={(e) => setEmail(e.target.value)} autoFocus />
        </div>
        <div className="field">
          <label>密码</label>
          <input className="input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </div>
        <button className="btn btn-primary" style={{ width: '100%', padding: '10px' }} disabled={busy}>{busy ? '登录中...' : '登录'}</button>
        <p className="small muted" style={{ marginTop: 14, marginBottom: 0 }}>初始账号由部署脚本生成，首次登录后请修改密码。</p>
      </form>
    </div>
  )
}
