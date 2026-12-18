import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, fmtTime, listOf, waitRun, asObj } from '../api'
import { Alert, Badge, Empty, toast } from '../ui'

const KIND_LABEL = { standard: '标准', workflow: '单工作流', agent: 'Agent', multi_agent: '多 Agent', claw: 'Claw 等价' }

export default function Portal() {
  const qc = useQueryClient()
  const apps = useQuery({ queryKey: ['portal-apps'], queryFn: () => api('/portal/apps') })
  const sessions = useQuery({ queryKey: ['sessions'], queryFn: () => api('/sessions') })
  const [app, setApp] = useState(null)
  const [session, setSession] = useState(null)
  const [msgs, setMsgs] = useState([])
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState(null)

  const openSession = async (s) => {
    setSession(s); setNotice(null)
    try {
      const d = await api(`/sessions/${s.id}`)
      setMsgs((d.messages || []).map((m) => ({ role: m.role, text: m.content?.text || '', citations: m.citations })))
    } catch (e) { toast(e.message, 'error') }
  }
  const startChat = async (a) => {
    setApp(a); setMsgs([]); setNotice(null)
    try {
      const s = await api(`/portal/apps/${a.id}/sessions`, { method: 'POST', body: { title: a.name } })
      setSession(s); qc.invalidateQueries({ queryKey: ['sessions'] })
    } catch (e) { toast(e.message, 'error') }
  }
  const send = async () => {
    if (!text.trim() || busy || !session) return
    const q = text.trim(); setText(''); setNotice(null)
    setMsgs((m) => [...m, { role: 'user', text: q }])
    setBusy(true)
    try {
      const r = await api(`/portal/sessions/${session.id}/messages`, { method: 'POST', body: { text: q } })
      const done = await waitRun(r.run.id, 60000)
      if (done.status === 'succeeded') {
        const out = asObj(done.output)
        setMsgs((m) => [...m, { role: 'assistant', text: out.content || out.reply || out.text || JSON.stringify(out), citations: out.citations }])
      } else if (done.status === 'waiting_approval' || done.status === 'waiting_input') {
        setNotice({ runId: done.id, status: done.status })
        setMsgs((m) => [...m, { role: 'assistant', text: done.status === 'waiting_approval' ? '⏳ 写操作等待审批，请前往运行页处理。' : '⏳ 流程等待你补充输入：' + (done.error?.message || '') }])
      } else {
        setMsgs((m) => [...m, { role: 'assistant', text: `运行${done.status}：${done.error?.message || ''}` }])
      }
    } catch (e) { setMsgs((m) => [...m, { role: 'assistant', text: '错误：' + e.message }]) } finally { setBusy(false) }
  }

  return (
    <div>
      <div className="page-head">
        <div><h1>AgentPortal</h1><p>员工统一使用入口：只展示当前用户可见的已发布应用；对话与 API 共用同一管线（授权/审批/审计/配额一致）。</p></div>
      </div>

      {!app ? (
        <div className="grid grid-3">
          {listOf(apps.data).map((a) => (
            <div key={a.id} className="card">
              <div className="row-between"><b style={{ fontSize: 17 }}>{a.name}</b><Badge tone="info">{KIND_LABEL[a.kind] || a.kind}</Badge></div>
              <div className="small muted" style={{ margin: '6px 0 10px' }}>{a.description || '已发布应用'}</div>
              <div className="small muted">v{a.version} · {a.welcome || '你好'}</div>
              <button className="btn btn-primary" style={{ marginTop: 12 }} onClick={() => startChat(a)}>开始对话</button>
            </div>
          ))}
          {listOf(apps.data).length === 0 && <div className="card" style={{ gridColumn: '1/-1' }}><Empty>暂无已发布应用。请先在「应用开发」中完成校验并发布（发布需审批）。</Empty></div>}
          {listOf(sessions.data).length > 0 && (
            <div className="card" style={{ gridColumn: '1/-1' }}>
              <div className="card-title">历史会话</div>
              {listOf(sessions.data).map((s) => <div key={s.id} className="row-between" style={{ padding: '5px 0', borderBottom: '1px solid #eef2f7' }}><span>{s.title || '未命名会话'}</span><button className="btn btn-sm" onClick={() => { setApp({ name: '会话' }); openSession(s) }}>继续</button></div>)}
            </div>
          )}
        </div>
      ) : (
        <div className="split" style={{ gridTemplateColumns: '260px minmax(0, 1fr)' }}>
          <div className="card">
            <button className="btn btn-sm" onClick={() => { setApp(null); setSession(null) }}>← 返回应用目录</button>
            <div className="card-title" style={{ marginTop: 14 }}>历史会话</div>
            {listOf(sessions.data).map((s) => <button key={s.id} className="btn btn-sm" style={{ width: '100%', justifyContent: 'flex-start', marginBottom: 6 }} onClick={() => { setApp({ name: s.title }); openSession(s) }}>{s.title || '未命名会话'}</button>)}
          </div>
          <div className="card">
            <div className="row-between"><div className="card-title" style={{ margin: 0 }}>{app.name}</div>{session && <span className="small muted">会话 {String(session.id).slice(0, 8)}</span>}</div>
            <div className="chat" style={{ marginTop: 10 }}>
              <div className="msgs">
                {msgs.length === 0 && <Empty>{app.welcome || '输入消息开始对话'}</Empty>}
                {msgs.map((m, i) => (
                  <div key={i} className={`bubble ${m.role}`}>
                    {m.text}
                    {m.citations?.length > 0 && <div className="small" style={{ marginTop: 6 }}>引用：{m.citations.map((c) => `${c.filename} 第${c.page_from}页`).join('；')}</div>}
                  </div>
                ))}
              </div>
              <div className="composer">
                <input className="input" placeholder="请输入问题..." value={text} onChange={(e) => setText(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') send() }} disabled={!session} />
                <button className="btn btn-primary" onClick={send} disabled={busy || !session}>{busy ? '...' : '发送'}</button>
              </div>
            </div>
            {app.examples?.length > 0 && msgs.length === 0 && (
              <div className="row" style={{ marginTop: 10 }}>{app.examples.map((ex) => <button key={ex} className="btn btn-sm" onClick={() => setText(ex)}>{ex}</button>)}</div>
            )}
            {notice && <Alert kind="warn">运行 {notice.status}，<Link to={`/runs/${notice.runId}`}>前往运行详情处理</Link></Alert>}
          </div>
        </div>
      )}
    </div>
  )
}
