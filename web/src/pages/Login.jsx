import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api } from '../api'
import { useAuth } from '../auth'
import { Alert } from '../ui'
import Icon from '../icons'
import { SwMark } from '../AppIcon'

const LAST_ACCOUNT_KEY = 'sw_last_account'

function readLastAccount() {
  try { return JSON.parse(localStorage.getItem(LAST_ACCOUNT_KEY) || 'null') } catch { return null }
}

export default function Login() {
  const { login } = useAuth()
  const nav = useNavigate()
  const [mode, setMode] = useState('login') // login | forgot | reset | forgot-done | reset-done
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [showPwd, setShowPwd] = useState(false)
  const [remember, setRemember] = useState(true)
  const [lastAccount, setLastAccount] = useState(null)
  const [forgotEmail, setForgotEmail] = useState('')
  const [forgotNote, setForgotNote] = useState('')
  const [forgotMsg, setForgotMsg] = useState('')
  const [resetCode, setResetCode] = useState('')
  const [newPwd, setNewPwd] = useState('')
  const [confirmPwd, setConfirmPwd] = useState('')
  const [showNewPwd, setShowNewPwd] = useState(false)
  const [resending, setResending] = useState(false)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    const acc = readLastAccount()
    if (acc?.email) {
      setLastAccount(acc)
      setEmail(acc.email)
      setRemember(true)
    }
  }, [])

  const submit = async (e) => {
    e.preventDefault()
    if (!email.trim() || !password) { setErr('请输入邮箱和密码'); return }
    setBusy(true); setErr('')
    try {
      const data = await api('/auth/login', { method: 'POST', body: { email: email.trim(), password } })
      if (remember) {
        const acc = { email: email.trim().toLowerCase(), name: data?.user?.display_name || '' }
        localStorage.setItem(LAST_ACCOUNT_KEY, JSON.stringify(acc))
      } else {
        localStorage.removeItem(LAST_ACCOUNT_KEY)
      }
      login(data)
      nav('/')
    } catch (e2) { setErr(e2.message) } finally { setBusy(false) }
  }

  const openForgot = () => {
    setForgotEmail(email.trim())
    setForgotNote('')
    setForgotMsg('')
    setErr('')
    setMode('forgot')
  }

  const submitForgot = async (e) => {
    e.preventDefault()
    if (!forgotEmail.trim()) { setErr('请输入需要找回密码的邮箱'); return }
    setBusy(true); setErr('')
    try {
      const r = await api('/auth/password/forgot', { method: 'POST', body: { email: forgotEmail.trim(), note: forgotNote.trim() } })
      setForgotMsg(r?.message || '如果该邮箱已注册，重置验证码已发送至邮箱。')
      if (r?.delivery === 'email') {
        setResetCode(''); setNewPwd(''); setConfirmPwd('')
        setMode('reset')
      } else {
        setMode('forgot-done')
      }
    } catch (e2) { setErr(e2.message) } finally { setBusy(false) }
  }

  const resendCode = async () => {
    setResending(true); setErr('')
    try {
      const r = await api('/auth/password/forgot', { method: 'POST', body: { email: forgotEmail.trim(), note: '' } })
      setForgotMsg(r?.message || '验证码已重新发送')
      if (r?.delivery !== 'email') { setMode('forgot-done') }
    } catch (e2) { setErr(e2.message) } finally { setResending(false) }
  }

  const submitReset = async (e) => {
    e.preventDefault()
    if (!/^\d{6}$/.test(resetCode.trim())) { setErr('请输入 6 位邮箱验证码'); return }
    if (newPwd.length < 8) { setErr('新密码至少 8 位'); return }
    if (newPwd !== confirmPwd) { setErr('两次输入的新密码不一致'); return }
    setBusy(true); setErr('')
    try {
      await api('/auth/password/reset', { method: 'POST', body: { email: forgotEmail.trim(), code: resetCode.trim(), new_password: newPwd } })
      setEmail(forgotEmail.trim())
      setPassword('')
      setMode('reset-done')
    } catch (e2) { setErr(e2.message) } finally { setBusy(false) }
  }

  const switchAccount = () => {
    localStorage.removeItem(LAST_ACCOUNT_KEY)
    setLastAccount(null)
    setEmail('')
    setPassword('')
    setErr('')
    setMode('login')
  }

  const backToLogin = () => { setMode('login'); setErr(''); setPassword('') }

  return (
    <div className="login-v2">
      <section className="lv-brand">
        <div className="lv-brand-top">
          <div className="lv-logo">
            <SwMark size={46} />
            <div>
              <div className="lv-logo-name">SuperWork</div>
              <div className="lv-logo-sub">企业级智能体平台</div>
            </div>
          </div>
          <h2>让每一个业务流程<br />都有智能体参与</h2>
          <p>可离线交付、开源的企业级 Agent 平台：工作流编排、知识库、工具与模型网关、审批与审计，一个控制台完成从搭建到发布。</p>
          <div className="lv-points">
            <div className="lv-point"><span className="ic"><Icon name="workflow" size={16} /></span><div><b>可视化工作流</b><span>拖拽编排 21 类节点，调试运行逐节点可见</span></div></div>
            <div className="lv-point"><span className="ic"><Icon name="knowledge" size={16} /></span><div><b>企业知识库</b><span>文档解析、混合检索与引用溯源</span></div></div>
            <div className="lv-point"><span className="ic"><Icon name="shield" size={16} /></span><div><b>可控可审计</b><span>写操作强制审批，全链路审计哈希链</span></div></div>
          </div>
        </div>
        <div className="lv-brand-foot">© {new Date().getFullYear()} SuperWork · 私有化部署 · v1.0.0</div>
      </section>

      <section className="lv-main">
        <div className="lv-card">
          {mode === 'login' && (
            <form onSubmit={submit} noValidate>
              <div className="lv-head">
                <h1>登录</h1>
                <p>欢迎回来，登录后继续构建与管理你的应用</p>
              </div>

              {lastAccount && (
                <div className="lv-account">
                  <span className="lv-account-ava">{((lastAccount.name || lastAccount.email || 'U')[0] || 'U').toUpperCase()}</span>
                  <div className="lv-account-info">
                    <div className="lv-account-label">上次登录账号</div>
                    <div className="lv-account-email">{lastAccount.email}</div>
                  </div>
                  <button type="button" className="btn btn-sm btn-ghost" onClick={switchAccount}>切换账号</button>
                </div>
              )}

              {err && <div className="lv-alert"><Alert kind="error">{err}</Alert></div>}

              <div className="lv-field">
                <label htmlFor="login-email">邮箱账号</label>
                <div className="lv-input-wrap">
                  <span className="lv-input-ico"><Icon name="mail" size={18} /></span>
                  <input
                    id="login-email" className="lv-input" type="email" autoComplete="username" autoFocus
                    value={email} onChange={(e) => setEmail(e.target.value)}
                    placeholder="name@company.com"
                  />
                </div>
              </div>

              <div className="lv-field">
                <div className="lv-label-row">
                  <label htmlFor="login-password">密码</label>
                  <button type="button" className="lv-link" onClick={openForgot}>忘记密码？</button>
                </div>
                <div className="lv-input-wrap">
                  <span className="lv-input-ico"><Icon name="lock" size={18} /></span>
                  <input
                    id="login-password" className="lv-input lv-input-pwd" type={showPwd ? 'text' : 'password'}
                    autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)}
                    placeholder="请输入登录密码" onKeyDown={(e) => { if (e.key === 'Enter' && !e.nativeEvent.isComposing) submit(e) }}
                  />
                  <button type="button" className="lv-eye" onClick={() => setShowPwd((v) => !v)} aria-label={showPwd ? '隐藏密码' : '显示密码'} title={showPwd ? '隐藏密码' : '显示密码'}>
                    <Icon name={showPwd ? 'eyeOff' : 'eye'} size={18} />
                  </button>
                </div>
              </div>

              <div className="lv-row">
                <label className="lv-check">
                  <input type="checkbox" checked={remember} onChange={(e) => setRemember(e.target.checked)} />
                  <span>记住账号</span>
                </label>
                <span className="lv-muted">登录即表示同意遵守企业安全规范</span>
              </div>

              <button className="lv-submit" disabled={busy}>
                {busy ? '登录中...' : '登 录'}
              </button>

              <div className="lv-foot">
                <span>还没有账号？请联系租户管理员在「权限管理」中创建</span>
                <button type="button" className="lv-link" onClick={openForgot}>忘记密码 / 账号被禁用？</button>
              </div>
            </form>
          )}

          {mode === 'forgot' && (
            <form onSubmit={submitForgot} noValidate>
              <button type="button" className="lv-back" onClick={backToLogin}><Icon name="arrowLeft" size={15} />返回登录</button>
              <div className="lv-head" style={{ marginTop: 14 }}>
                <h1>忘记密码</h1>
                <p>输入注册邮箱，我们会发送 6 位验证码到你的企业邮箱，验证后即可自行设置新密码。</p>
              </div>
              {err && <div className="lv-alert"><Alert kind="error">{err}</Alert></div>}
              <div className="lv-field">
                <label htmlFor="forgot-email">注册邮箱</label>
                <div className="lv-input-wrap">
                  <span className="lv-input-ico"><Icon name="mail" size={18} /></span>
                  <input id="forgot-email" className="lv-input" type="email" autoFocus value={forgotEmail} onChange={(e) => setForgotEmail(e.target.value)} placeholder="name@company.com" />
                </div>
              </div>
              <div className="lv-field">
                <label htmlFor="forgot-note">补充说明（可选）</label>
                <textarea id="forgot-note" className="lv-textarea" rows={2} value={forgotNote} onChange={(e) => setForgotNote(e.target.value)} placeholder="如果邮件服务未启用，说明将转交管理员核实身份" />
              </div>
              <button className="lv-submit" disabled={busy}>{busy ? '发送中...' : '发送验证码'}</button>
              <div className="lv-foot"><span>若企业未配置邮件服务，将自动转为由租户管理员在「权限管理」中重置密码。</span></div>
            </form>
          )}

          {mode === 'reset' && (
            <form onSubmit={submitReset} noValidate>
              <button type="button" className="lv-back" onClick={backToLogin}><Icon name="arrowLeft" size={15} />返回登录</button>
              <div className="lv-head" style={{ marginTop: 14 }}>
                <h1>重置密码</h1>
                <p>验证码已发送至你的邮箱，10 分钟内有效。输入验证码并设置新密码。</p>
              </div>
              {err && <div className="lv-alert"><Alert kind="error">{err}</Alert></div>}
              <div className="lv-mailto">
                <Icon name="mail" size={15} /><span className="ellipsis">{forgotEmail}</span>
                <button type="button" className="lv-link" onClick={() => { setMode('forgot'); setErr('') }}>更换邮箱</button>
              </div>
              <div className="lv-field">
                <label htmlFor="reset-code">邮箱验证码</label>
                <div className="lv-input-wrap">
                  <span className="lv-input-ico"><Icon name="key" size={18} /></span>
                  <input
                    id="reset-code" className="lv-input lv-code" inputMode="numeric" autoComplete="one-time-code" maxLength={6} autoFocus
                    value={resetCode} onChange={(e) => setResetCode(e.target.value.replace(/\D/g, '').slice(0, 6))}
                    placeholder="请输入 6 位验证码"
                  />
                </div>
              </div>
              <div className="lv-field">
                <label htmlFor="reset-pwd">新密码（至少 8 位）</label>
                <div className="lv-input-wrap">
                  <span className="lv-input-ico"><Icon name="lock" size={18} /></span>
                  <input
                    id="reset-pwd" className="lv-input lv-input-pwd" type={showNewPwd ? 'text' : 'password'} autoComplete="new-password"
                    value={newPwd} onChange={(e) => setNewPwd(e.target.value)} placeholder="设置新的登录密码"
                  />
                  <button type="button" className="lv-eye" onClick={() => setShowNewPwd((v) => !v)} aria-label={showNewPwd ? '隐藏密码' : '显示密码'}>
                    <Icon name={showNewPwd ? 'eyeOff' : 'eye'} size={18} />
                  </button>
                </div>
              </div>
              <div className="lv-field">
                <label htmlFor="reset-pwd2">确认新密码</label>
                <div className="lv-input-wrap">
                  <span className="lv-input-ico"><Icon name="lock" size={18} /></span>
                  <input
                    id="reset-pwd2" className="lv-input" type={showNewPwd ? 'text' : 'password'} autoComplete="new-password"
                    value={confirmPwd} onChange={(e) => setConfirmPwd(e.target.value)} placeholder="再次输入新密码"
                  />
                </div>
              </div>
              <button className="lv-submit" disabled={busy}>{busy ? '提交中...' : '重置密码'}</button>
              <div className="lv-foot">
                <span>没收到邮件？请检查垃圾邮件箱，或</span>
                <button type="button" className="lv-link" onClick={resendCode} disabled={resending}>{resending ? '发送中...' : '重新发送验证码'}</button>
              </div>
            </form>
          )}

          {mode === 'reset-done' && (
            <div>
              <div className="lv-done-ico"><Icon name="check" size={30} /></div>
              <div className="lv-head" style={{ textAlign: 'center' }}>
                <h1>密码已重置</h1>
                <p style={{ margin: '0 auto' }}>账号 <b>{forgotEmail}</b> 的密码已更新，请使用新密码登录。</p>
              </div>
              <button className="lv-submit" onClick={backToLogin}>返回登录</button>
              <div className="lv-foot" style={{ justifyContent: 'center' }}>
                <span>登录后可在右上角头像菜单「修改密码」中随时更换密码。</span>
              </div>
            </div>
          )}

          {mode === 'forgot-done' && (
            <div>
              <div className="lv-done-ico"><Icon name="check" size={30} /></div>
              <div className="lv-head" style={{ textAlign: 'center' }}>
                <h1>申请已提交</h1>
                <p style={{ margin: '0 auto' }}>{forgotMsg}</p>
              </div>
              <div className="lv-steps">
                <div><span>1</span>管理员登录 SuperWork，进入「权限管理 → 密码重置申请」</div>
                <div><span>2</span>核实身份后点击「重置密码」，设置新的临时密码并告知你</div>
                <div><span>3</span>使用新密码登录，建议登录后在右上角头像菜单中修改为自己的密码</div>
              </div>
              <button className="lv-submit" onClick={backToLogin}>返回登录</button>
              <div className="lv-foot" style={{ justifyContent: 'center' }}>
                <button type="button" className="lv-link" onClick={() => { setMode('forgot'); setErr('') }}>重新提交申请</button>
              </div>
            </div>
          )}
        </div>
        <div className="lv-main-foot">遇到登录问题？联系租户管理员或查看部署文档</div>
      </section>
    </div>
  )
}
