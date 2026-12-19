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
        <div className="lb-logo" style={{ fontSize: 34 }}>
          <span style={{ width: 44, height: 44, borderRadius: 10, background: 'rgba(255,255,255,.16)', display: 'inline-flex', alignItems: 'center', justifyContent: 'center' }}><Icon name="sparkles" size={24} /></span>
          SuperWork
        </div>
      </div>
      <div className="login-side">
        <form className="login-card" onSubmit={submit}>
          <h1>登录</h1>
          <div style={{ height: 14 }} />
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
        </form>
      </div>
    </div>
  )
}
