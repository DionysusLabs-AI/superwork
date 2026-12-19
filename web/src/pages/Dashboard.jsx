import { useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, Navigate, useNavigate } from 'react-router-dom'
import { api, downloadFile, fmtTime, listOf, waitRun, asObj } from '../api'
import { Alert, Badge, toast } from '../ui'
import Icon from '../icons'

const SUGGESTIONS = [
  { icon: 'knowledge', title: '制度问答', text: '公司差旅报销制度通常有哪些关键控制点？' },
  { icon: 'approvals', title: '合同审查', text: '帮我梳理一份合同审查清单，按风险等级排序' },
  { icon: 'eval', title: '招投标复核', text: '对比两份投标报价，列出需要重点核实的异常项' },
  { icon: 'agents', title: '任务拆解', text: '把「上线新审批系统」拆成 5 步实施计划' },
]
const SCENES = [
  { key: 'kb_qa', name: '制度问答助手', icon: 'knowledge' },
  { key: 'contract_review', name: '合同审查助手', icon: 'approvals' },
  { key: 'bidding', name: '招投标复核助手', icon: 'eval' },
  { key: 'agent', name: '跨系统业务助手', icon: 'agents' },
]

function failureOf(done) {
  const err = asObj(done.error, null)
  const code = err?.code || ''
  if (code === 'E_MODEL_UNAVAILABLE') {
    return { text: '当前还没有可用的模型服务，请先到「模型」页面添加并启用一个 chat 模型，然后再试一次。', link: '/models', linkLabel: '去配置模型 →' }
  }
  return { text: `这次没有处理成功${code ? `（${code}）` : ''}：${err?.message || '运行失败'}`, link: `/runs/${done.id}`, linkLabel: '查看运行详情 →' }
}

export default function Dashboard() {
  const nav = useNavigate()
  const qc = useQueryClient()
  const [activeId, setActiveId] = useState(null)
  const [sessionTitle, setSessionTitle] = useState('')
  const [msgs, setMsgs] = useState([])
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const [loadingSession, setLoadingSession] = useState(false)
  const [savingApp, setSavingApp] = useState(false)
  const [error, setError] = useState('')
  const taRef = useRef(null)
  const msgsRef = useRef(null)
  const seqRef = useRef(0)

  const meQ = useQuery({ queryKey: ['me'], queryFn: () => api('/auth/me') })
  const providersQ = useQuery({ queryKey: ['providers'], queryFn: () => api('/model-providers') })
  const sessionsQ = useQuery({ queryKey: ['workbench-sessions'], queryFn: () => api('/workbench/sessions'), refetchInterval: 15000 })

  const caps = meQ.data?.capabilities
  const user = meQ.data?.user || {}
  const name = user.display_name || user.email || ''
  const hour = new Date().getHours()
  const greet = hour < 12 ? '上午好' : hour < 18 ? '下午好' : '晚上好'

  useEffect(() => {
    const el = msgsRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [msgs, busy, activeId])

  const hasChatModel = listOf(providersQ.data).some((p) => p.model_type === 'chat' && (!p.status || p.status === 'active'))
  const sessions = listOf(sessionsQ.data)

  const patchPending = (patch) => {
    setMsgs((m) => {
      const cp = [...m]
      for (let i = cp.length - 1; i >= 0; i--) {
        if (cp[i].pending) { cp[i] = { ...cp[i], pending: false, ...patch }; break }
      }
      return cp
    })
  }

  const newChat = () => {
    seqRef.current += 1
    setActiveId(null); setSessionTitle(''); setMsgs([]); setText(''); setError(''); setBusy(false)
    setTimeout(() => taRef.current?.focus(), 0)
  }

  const openSession = async (s) => {
    if (busy) return
    seqRef.current += 1
    setActiveId(s.id); setSessionTitle(s.title || '新对话'); setText(''); setError(''); setMsgs([]); setLoadingSession(true)
    try {
      const d = await api(`/sessions/${s.id}`)
      setMsgs(listOf(d.messages).map((m) => ({
        role: m.role,
        text: asObj(m.content)?.text || '',
        runId: m.run_id,
        citations: m.citations,
      })))
    } catch (e) { toast(e.message, 'error') } finally { setLoadingSession(false) }
  }

  const send = async (override) => {
    const q = (typeof override === 'string' ? override : text).trim()
    if (!q || busy) return
    const seq = seqRef.current
    const sid0 = activeId
    setError(''); setText('')
    setMsgs((m) => [...m, { role: 'user', text: q }, { role: 'assistant', text: '', pending: true }])
    if (!sid0) setSessionTitle(q.slice(0, 30))
    setBusy(true)
    try {
      const r = await api('/workbench/chat', { method: 'POST', body: { text: q, ...(sid0 ? { session_id: sid0 } : {}) } })
      if (seqRef.current !== seq) return
      if (!sid0) setActiveId(r.session_id)
      const done = await waitRun(r.run.id, 120000)
      if (seqRef.current !== seq) return
      if (done.status === 'succeeded') {
        const out = asObj(done.output)
        let answer = out.content || out.reply || out.text || ''
        if (typeof answer !== 'string') answer = JSON.stringify(answer)
        let artifacts = []
        try { artifacts = listOf(await api(`/runs/${done.id}/artifacts`)) } catch {}
        patchPending({ text: answer || '已完成。', runId: done.id, artifacts })
      } else if (done.status === 'waiting_approval') {
        patchPending({ text: '这个任务包含需要你审批的操作（例如写数据或写文件）。批准后我会继续完成。', runId: done.id, wait: true, meta: '等待审批' })
      } else if (done.status === 'waiting_input') {
        patchPending({ text: '还需要你补充一点信息才能继续：' + (asObj(done.error, {})?.message || ''), runId: done.id, wait: true, meta: '等待输入' })
      } else if (done.status === 'failed') {
        const f = failureOf(done)
        patchPending({ text: f.text, runId: done.id, link: f.link, linkLabel: f.linkLabel })
      } else if (done.status === 'cancelled') {
        patchPending({ text: '运行已取消。', runId: done.id })
      } else {
        patchPending({ text: '任务仍在处理中，可前往运行详情查看进度。', runId: done.id, link: `/runs/${done.id}`, linkLabel: '查看运行 →' })
      }
    } catch (e) {
      if (seqRef.current === seq) {
        patchPending({ text: `发送失败：${e.message}`, isError: true })
        setError(e.message)
      }
    } finally {
      if (seqRef.current === seq) setBusy(false)
      qc.invalidateQueries({ queryKey: ['workbench-sessions'] })
    }
  }

  const quickStart = async (scenario) => {
    try {
      const r = await api('/workbench/quick-start', { method: 'POST', body: { scenario, prompt: '' } })
      toast('应用草稿已生成')
      qc.invalidateQueries({ queryKey: ['apps'] })
      nav(r.next || `/apps/${r.app.id}`)
    } catch (e) { toast(e.message, 'error') }
  }

  const saveAsApp = async () => {
    const lastUser = [...msgs].reverse().find((m) => m.role === 'user')?.text || text
    if (!lastUser.trim()) return
    setSavingApp(true)
    try {
      const r = await api('/workbench/quick-start', { method: 'POST', body: { scenario: 'smart', prompt: lastUser.trim() } })
      toast('已根据对话生成应用草稿')
      nav(r.next || `/apps/${r.app.id}`)
    } catch (e) { toast(e.message, 'error') } finally { setSavingApp(false) }
  }

  const downloadArtifact = async (msg, a) => {
    try { await downloadFile(`/runs/${msg.runId}/artifacts/${a.id}/download`, a.name) } catch (e) { toast(e.message, 'error') }
  }

  if (meQ.data && caps && !caps.builder) return <Navigate to="/portal" replace />

  const composer = (placeholder, big) => (
    <div className={`wk-composer ${big ? 'lg' : ''}`}>
      <textarea
        ref={taRef} autoFocus={!activeId} rows={big ? 3 : 2} value={text} disabled={busy}
        placeholder={busy ? '正在处理，请稍候…' : placeholder}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => { if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); send() } }}
      />
      <div className="wk-composer-foot">
        <span className="wk-hint">Enter 发送 · Shift + Enter 换行</span>
        <button className="btn btn-primary wk-send" onClick={() => send()} disabled={busy || !text.trim()}>
          <Icon name="play" size={13} />{busy ? '处理中...' : '发送'}
        </button>
      </div>
    </div>
  )

  return (
    <div className="wk-shell">
      <aside className="wk-rail">
        <div className="wk-rail-top">
          <button className="btn btn-primary wk-new" onClick={newChat}><Icon name="plus" size={14} />新对话</button>
        </div>
        <div className="wk-rail-scroll">
          <div className="wk-rail-label">最近对话</div>
          {sessions.length === 0 && <div className="wk-rail-empty">暂无对话记录</div>}
          {sessions.map((s) => (
            <button key={s.id} className={`wk-conv ${activeId === s.id ? 'active' : ''}`} onClick={() => openSession(s)} title={s.title || '新对话'}>
              <Icon name="sparkles" size={13} />
              <span className="flex1 ellipsis">{s.title || '新对话'}</span>
              <span className="wk-conv-time">{fmtTime(s.updated_at).slice(5, 16)}</span>
            </button>
          ))}
        </div>
        <div className="wk-rail-foot">
          <div className="wk-rail-label">从场景创建应用</div>
          {SCENES.map((s) => (
            <button key={s.key} className="wk-scene-link" onClick={() => quickStart(s.key)}>
              <Icon name={s.icon} size={13} />
              <span className="flex1 ellipsis">{s.name}</span>
              <Icon name="chevronRight" size={11} />
            </button>
          ))}
        </div>
      </aside>

      <section className="wk-main">
        <header className="wk-top">
          <div className="row" style={{ gap: 10, minWidth: 0 }}>
            {activeId && (
              <button className="wk-iconbtn" onClick={newChat} title="返回工作台">
                <Icon name="chevronRight" size={16} style={{ transform: 'rotate(180deg)' }} />
              </button>
            )}
            <span className="wk-avatar"><Icon name="sparkles" size={16} /></span>
            <div style={{ minWidth: 0 }}>
              <div className="wk-top-title ellipsis">{activeId ? (sessionTitle || '新对话') : 'SuperWork 助手'}</div>
              <div className="wk-top-sub ellipsis">{activeId ? '对话会话 · 自动保存记录并生成可追溯运行' : '智能工作台 · 直接输入你要解决的问题'}</div>
            </div>
          </div>
          {activeId && (
            <div className="row" style={{ flexShrink: 0 }}>
              <button className="btn btn-sm" onClick={saveAsApp} disabled={savingApp || !msgs.some((m) => m.role === 'user')} title="把这次解决的问题沉淀为可复用的应用草稿">
                <Icon name="apps" size={13} />{savingApp ? '生成中...' : '保存为应用'}
              </button>
            </div>
          )}
        </header>

        {!activeId ? (
          <div className="wk-empty">
            <div className="wk-empty-inner">
              <div className="wk-greet">{greet}，{name}</div>
              <div className="wk-greet-sub">今天想让我帮你解决什么问题？</div>
              {composer('输入你要解决的问题，例如：帮我梳理一份合同审查清单，按风险等级排序…', true)}
              {error && <div style={{ marginTop: 10 }}><Alert kind="error">{error}</Alert></div>}
              {!hasChatModel && (
                <div style={{ marginTop: 10 }}>
                  <Alert kind="warn">尚未配置可用的 chat 模型，发送前请先到 <Link to="/models">模型</Link> 添加并启用模型服务。</Alert>
                </div>
              )}
              <div className="wk-suggest-grid">
                {SUGGESTIONS.map((s) => (
                  <button key={s.title} className="wk-suggest" onClick={() => send(s.text)} disabled={busy}>
                    <span className="wk-suggest-ico"><Icon name={s.icon} size={16} /></span>
                    <span style={{ minWidth: 0 }}>
                      <span className="wk-suggest-title">{s.title}</span>
                      <span className="wk-suggest-text">{s.text}</span>
                    </span>
                  </button>
                ))}
              </div>
              <div className="wk-footnote">对话解决过一次的问题，可在会话右上角「保存为应用」沉淀成可复用助手。</div>
            </div>
          </div>
        ) : (
          <>
            <div className="wk-thread" ref={msgsRef}>
              <div className="wk-thread-inner">
                {loadingSession && <div className="muted" style={{ padding: 12 }}>加载会话...</div>}
                {!loadingSession && msgs.length === 0 && (
                  <div className="wk-thread-empty">
                    <span className="wk-avatar lg"><Icon name="sparkles" size={20} /></span>
                    <div style={{ marginTop: 10 }}>直接说出你要解决的问题，我会给出拆解与结果</div>
                  </div>
                )}
                {msgs.map((m, i) => m.role === 'user' ? (
                  <div key={i} className="wk-msg user"><div className="wk-bubble">{m.text}</div></div>
                ) : (
                  <div key={i} className="wk-msg assistant">
                    <div className="wk-msg-ava"><Icon name="sparkles" size={14} /></div>
                    <div className="wk-msg-body">
                      <div className="wk-bubble">
                        {m.pending ? <span className="wk-thinking"><i /><i /><i /></span> : m.text}
                      </div>
                      {!m.pending && (m.artifacts?.length > 0 || m.runId) && (
                        <div className="wk-msg-meta">
                          {m.meta && <Badge tone="warn">{m.meta}</Badge>}
                          {m.runId && (
                            m.link
                              ? <Link to={m.link}>{m.linkLabel || '查看详情 →'}</Link>
                              : <Link to={`/runs/${m.runId}`}>查看运行 {String(m.runId).slice(0, 8)} →</Link>
                          )}
                          {m.citations?.length > 0 && <span>引用 {m.citations.length} 条</span>}
                        </div>
                      )}
                      {m.artifacts?.length > 0 && (
                        <div className="wk-artifacts">
                          {m.artifacts.map((a) => (
                            <button key={a.id} className="wk-artifact" onClick={() => downloadArtifact(m, a)} title={`下载 ${a.name}`}>
                              <Icon name="download" size={12} />{a.name}
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  </div>
                ))}
              </div>
            </div>
            <div className="wk-input-dock">
              <div className="wk-input-inner">
                {error && <div style={{ marginBottom: 8 }}><Alert kind="error">{error}</Alert></div>}
                {!hasChatModel && (
                  <div style={{ marginBottom: 8 }}>
                    <Alert kind="warn">尚未配置可用的 chat 模型，发送后可能无法得到回复。<Link to="/models" style={{ marginLeft: 6 }}>去配置模型 →</Link></Alert>
                  </div>
                )}
                {composer('继续提问，或补充你的要求…', false)}
              </div>
            </div>
          </>
        )}
      </section>
    </div>
  )
}
