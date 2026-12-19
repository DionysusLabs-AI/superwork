import { useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, Navigate, useNavigate } from 'react-router-dom'
import { api, downloadFile, fmtNum, fmtTime, listOf, waitRun, asObj } from '../api'
import { Alert, Badge, StatusBadge, toast } from '../ui'
import Icon from '../icons'

const EXAMPLES = [
  '帮我梳理一份合同审查清单，按风险等级排序',
  '公司差旅报销制度通常有哪些关键控制点？',
  '把「上线新审批系统」拆成 5 步实施计划',
  '对比两份投标报价，列出需要重点核实的异常项',
]
const SCENES = [
  { key: 'kb_qa', name: '制度问答助手', desc: '提示词 + 知识库，回答带引用', icon: 'knowledge' },
  { key: 'contract_review', name: '合同审查助手', desc: '条款比对、风险标注、留痕', icon: 'approvals' },
  { key: 'bidding', name: '招投标复核助手', desc: '文件审查、独立复算、线索', icon: 'eval' },
  { key: 'agent', name: '跨系统业务助手', desc: 'Agent 循环 + 工具 + 审批', icon: 'agents' },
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
  const appsQ = useQuery({ queryKey: ['apps'], queryFn: () => api('/apps') })
  const runsQ = useQuery({ queryKey: ['runs', 'recent'], queryFn: () => api('/runs?limit=6') })
  const pendingQ = useQuery({ queryKey: ['approvals', 'pending'], queryFn: () => api('/approvals?status=pending'), refetchInterval: 10000 })
  const usageQ = useQuery({ queryKey: ['usage'], queryFn: () => api('/usage') })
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
  }, [msgs, busy])

  const providers = listOf(providersQ.data)
  const hasChatModel = providers.some((p) => p.model_type === 'chat' && (!p.status || p.status === 'active'))

  const sessions = listOf(sessionsQ.data)
  const apps = listOf(appsQ.data)
  const recentApps = apps.slice(0, 5)
  const totals = usageQ.data?.totals || {}
  const pending = listOf(pendingQ.data)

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
      qc.invalidateQueries({ queryKey: ['runs', 'recent'] })
      qc.invalidateQueries({ queryKey: ['usage'] })
      qc.invalidateQueries({ queryKey: ['approvals', 'pending'] })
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

  if (activeId) {
    return (
      <div className="stack">
        <div className="row-between wb-chat-head">
          <div className="row" style={{ gap: 12, alignItems: 'flex-start' }}>
            <button className="btn btn-sm" onClick={newChat}><Icon name="plus" size={13} />新对话</button>
            <div style={{ minWidth: 0 }}>
              <h1 style={{ margin: 0, fontSize: 19, lineHeight: '26px' }}>{sessionTitle || '新对话'}</h1>
              <div className="small muted" style={{ marginTop: 2 }}>SuperWork 助手 · 每轮对话都生成可追溯的运行记录</div>
            </div>
          </div>
          <div className="row">
            <button className="btn" onClick={saveAsApp} disabled={savingApp || !msgs.some((m) => m.role === 'user')} title="把这次解决的问题沉淀为可复用的应用草稿">
              <Icon name="apps" size={14} />{savingApp ? '生成中...' : '保存为应用'}
            </button>
            <button className="btn" onClick={newChat}><Icon name="close" size={13} />返回工作台</button>
          </div>
        </div>

        <div className="card wb-chat-card">
          <div className="wb-chat-msgs" ref={msgsRef}>
            {loadingSession && <div className="muted" style={{ padding: 12 }}>加载会话...</div>}
            {!loadingSession && msgs.length === 0 && (
              <div className="empty" style={{ padding: '40px 12px' }}>
                <Icon name="sparkles" size={30} />
                <div style={{ marginTop: 8 }}>直接说出你要解决的问题，我会给出拆解与结果</div>
              </div>
            )}
            {msgs.map((m, i) => m.role === 'user' ? (
              <div key={i} className="wb-row user"><div className="bubble">{m.text}</div></div>
            ) : (
              <div key={i} className="wb-row assistant">
                <div className="wb-ava"><Icon name="sparkles" size={14} /></div>
                <div className="wb-ans">
                  <div className="bubble">
                    {m.pending ? <span className="muted">正在思考与处理…</span> : m.text}
                  </div>
                  {!m.pending && (m.artifacts?.length > 0 || m.runId) && (
                    <div className="wb-msg-meta">
                      {m.meta && <Badge tone="warn">{m.meta}</Badge>}
                      {m.runId && (
                        m.link
                          ? <Link to={m.link}>{m.linkLabel || '查看详情 →'}</Link>
                          : <Link to={`/runs/${m.runId}`}>运行 {String(m.runId).slice(0, 8)} →</Link>
                      )}
                      {m.citations?.length > 0 && <span>引用 {m.citations.length} 条</span>}
                    </div>
                  )}
                  {m.artifacts?.length > 0 && (
                    <div className="wb-artifacts">
                      {m.artifacts.map((a) => (
                        <button key={a.id} className="wb-artifact-chip" onClick={() => downloadArtifact(m, a)} title={`下载 ${a.name}`}>
                          <Icon name="download" size={12} />{a.name}
                        </button>
                      ))}
                    </div>
                  )}
                </div>
              </div>
            ))}
          </div>
          {!hasChatModel && (
            <div style={{ padding: '0 16px' }}>
              <Alert kind="warn">尚未配置可用的 chat 模型，发送后可能无法得到回复。<Link to="/models" style={{ marginLeft: 6 }}>去配置模型 →</Link></Alert>
            </div>
          )}
          <div className="wb-composer wb-chat-composer">
            <textarea
              ref={taRef} rows={2} value={text} disabled={busy}
              placeholder={busy ? '正在处理，请稍候…' : '继续提问，或补充你的要求…（Enter 发送，Shift + Enter 换行）'}
              onChange={(e) => setText(e.target.value)}
              onKeyDown={(e) => { if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); send() } }}
            />
            <div className="wb-composer-foot">
              <span className="small muted">Enter 发送 · Shift + Enter 换行</span>
              <button className="btn btn-primary wb-send" onClick={() => send()} disabled={busy || !text.trim()}>
                <Icon name="play" size={13} />{busy ? '处理中...' : '发送'}
              </button>
            </div>
          </div>
        </div>
      </div>
    )
  }

  return (
    <div className="stack">
      <div className="wb-home">
        <div className="wb-hero">
          <div className="wb-hero-badge"><Icon name="sparkles" size={13} />SuperWork 助手</div>
          <h2>{greet}，{name}</h2>
          <div className="wb-sub">直接说出你要解决的问题，我来理解、拆解并给出结果。</div>
          <div className="wb-composer wb-composer-lg">
            <textarea
              ref={taRef} autoFocus rows={3} value={text}
              placeholder="输入你要解决的问题，例如：帮我梳理一份合同审查清单，按风险等级排序…"
              onChange={(e) => setText(e.target.value)}
              onKeyDown={(e) => { if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); send() } }}
            />
            <div className="wb-composer-foot">
              <span className="small muted">Enter 发送 · Shift + Enter 换行</span>
              <button className="btn btn-primary wb-send" onClick={() => send()} disabled={busy || !text.trim()}>
                <Icon name="play" size={13} />{busy ? '处理中...' : '发送'}
              </button>
            </div>
          </div>
          {error && <div style={{ marginTop: 10, textAlign: 'left' }}><Alert kind="error">{error}</Alert></div>}
          {!hasChatModel && (
            <div style={{ marginTop: 10, textAlign: 'left' }}>
              <Alert kind="warn">尚未配置可用的 chat 模型，发送前请先到 <Link to="/models">模型</Link> 添加并启用模型服务。</Alert>
            </div>
          )}
          <div className="wb-examples">
            {EXAMPLES.map((ex) => (
              <button key={ex} className="wb-example" onClick={() => { setText(ex); taRef.current?.focus() }}>{ex}</button>
            ))}
          </div>
          <div className="wb-home-note small muted">对话解决过一次的问题，可在会话里点「保存为应用」沉淀成可复用助手。</div>
        </div>
      </div>

      <div className="wb-home-grid">
        <div className="stack">
          <div className="card">
            <div className="row-between" style={{ marginBottom: 6 }}>
              <div className="card-title" style={{ margin: 0 }}>最近对话</div>
              <button className="btn btn-sm btn-ghost" onClick={newChat}><Icon name="plus" size={13} />新对话</button>
            </div>
            {sessions.length === 0 ? (
              <div className="empty" style={{ padding: '22px 10px' }}>
                <div>还没有对话记录，在上方输入你的问题开始第一次任务</div>
              </div>
            ) : sessions.slice(0, 8).map((s) => (
              <div key={s.id} className="wb-session-row">
                <button className="wb-session-title" onClick={() => openSession(s)} title={s.title || '新对话'}>
                  <Icon name="sparkles" size={13} style={{ marginRight: 6, color: 'var(--brand)' }} />{s.title || '新对话'}
                </button>
                <span className="row" style={{ gap: 8, flexShrink: 0 }}>
                  <span className="small muted nowrap">{fmtTime(s.updated_at)}</span>
                  <button className="btn btn-sm" onClick={() => openSession(s)}>继续</button>
                </span>
              </div>
            ))}
          </div>

          <div className="card">
            <div className="row-between" style={{ marginBottom: 10 }}>
              <div className="card-title" style={{ margin: 0 }}>最近应用</div>
              <Link to="/apps" className="small">全部应用 →</Link>
            </div>
            {recentApps.length === 0 ? (
              <div className="empty" style={{ padding: '20px 12px' }}>
                <Icon name="apps" size={26} />
                <div style={{ marginTop: 4 }}>还没有应用，可以继续对话后「保存为应用」</div>
              </div>
            ) : (
              <div className="table-wrap">
                <table className="table">
                  <thead><tr><th>应用</th><th>模式</th><th>状态</th><th>更新时间</th><th></th></tr></thead>
                  <tbody>
                    {recentApps.map((a) => (
                      <tr key={a.id}>
                        <td><Link to={`/apps/${a.id}`} style={{ fontWeight: 500 }}>{a.name}</Link><div className="cell-sub mono">{a.key}</div></td>
                        <td><Badge tone="muted">{({ standard: '问答', workflow: '流程', agent: 'Agent', multi_agent: '多 Agent', claw: '工作区' })[a.kind] || a.kind}</Badge></td>
                        <td><StatusBadge status={a.status} /></td>
                        <td className="small muted nowrap">{fmtTime(a.updated_at)}</td>
                        <td className="actions-cell"><Link className="btn btn-sm" to={`/apps/${a.id}`}>打开</Link></td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </div>

        <div>
          <div className="wb-side-card">
            <div className="row-between" style={{ marginBottom: 8 }}>
              <div className="card-title" style={{ margin: 0, fontSize: 14 }}>待办</div>
              <Link to="/approvals" className="small">审批中心 →</Link>
            </div>
            {pending.length === 0 ? <div className="small muted">暂无待审批</div> : pending.slice(0, 4).map((a) => (
              <Link key={a.id} to={a.run_id ? `/runs/${a.run_id}` : '/approvals'} className="wb-todo">
                <span className="row" style={{ gap: 6, minWidth: 0, flexWrap: 'nowrap' }}><span className="dot warn" /><span className="fs13 ellipsis">{a.summary}</span></span>
                <span className="small muted nowrap">{fmtTime(a.created_at).slice(5, 16)}</span>
              </Link>
            ))}
          </div>

          <div className="wb-side-card">
            <div className="row-between" style={{ marginBottom: 8 }}>
              <div className="card-title" style={{ margin: 0, fontSize: 14 }}>最近运行</div>
              <Link to="/runs" className="small">运行台 →</Link>
            </div>
            {listOf(runsQ.data).length === 0 ? <div className="small muted">暂无运行</div> : listOf(runsQ.data).slice(0, 5).map((r) => (
              <Link key={r.id} to={`/runs/${r.id}`} className="wb-todo">
                <span className="row" style={{ gap: 6, minWidth: 0, flexWrap: 'nowrap' }}><StatusBadge status={r.status} /><span className="mono small ellipsis">{r.root_ref}</span></span>
                <span className="small muted nowrap">{fmtTime(r.created_at).slice(5, 16)}</span>
              </Link>
            ))}
          </div>

          <div className="wb-side-card">
            <div className="row-between" style={{ marginBottom: 8 }}>
              <div className="card-title" style={{ margin: 0, fontSize: 14 }}>从场景创建应用</div>
              <Link to="/templates" className="small">更多模板 →</Link>
            </div>
            {SCENES.map((s) => (
              <button key={s.key} className="wb-side-link" onClick={() => quickStart(s.key)} title={s.desc}>
                <span className="ico"><Icon name={s.icon} size={12} /></span>
                <span style={{ minWidth: 0, flex: 1 }}>
                  <span style={{ fontWeight: 500, color: 'var(--ink)' }}>{s.name}</span>
                  <span className="small muted" style={{ marginLeft: 6 }}>{s.desc}</span>
                </span>
                <Icon name="chevronRight" size={12} />
              </button>
            ))}
          </div>

          <div className="wb-side-card">
            <div className="row-between" style={{ marginBottom: 8 }}>
              <div className="card-title" style={{ margin: 0, fontSize: 14 }}>用量</div>
              <Link to="/billing" className="small">计费资源 →</Link>
            </div>
            <div className="row-between" style={{ padding: '3px 0' }}><span className="small muted">模型 Token</span><b className="fs13">{fmtNum(totals.model_tokens)}</b></div>
            <div className="row-between" style={{ padding: '3px 0' }}><span className="small muted">工具调用</span><b className="fs13">{fmtNum(totals.tool_calls)}</b></div>
            <div className="quota-bar" style={{ marginTop: 8 }}><i style={{ width: `${Math.min(100, Math.round(((usageQ.data?.pu_equivalent || 0) % 1000) / 10))}%` }} /></div>
            <div className="small muted" style={{ marginTop: 4 }}>PU 等价用量 {fmtNum(usageQ.data?.pu_equivalent)}</div>
          </div>
        </div>
      </div>
    </div>
  )
}
