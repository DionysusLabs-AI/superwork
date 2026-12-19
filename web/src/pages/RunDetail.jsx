import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useParams } from 'react-router-dom'
import { api, downloadFile, fmtTime, listOf, asObj } from '../api'
import { Alert, EventList, Json, KV, StatusBadge, toast } from '../ui'
import Icon from '../icons'

const TERMINAL = ['succeeded', 'failed', 'cancelled']

function fmtSize(n) {
  const v = Number(n) || 0
  if (v < 1024) return `${v} B`
  if (v < 1024 * 1024) return `${(v / 1024).toFixed(1)} KB`
  return `${(v / 1024 / 1024).toFixed(1)} MB`
}

function pickSummary(output, errObj, status) {
  if (status === 'succeeded' && output) {
    for (const k of ['content', 'reply', 'text', 'answer']) {
      if (typeof output[k] === 'string' && output[k].trim()) return output[k]
    }
    if (typeof output.result === 'string' && output.result.trim()) return output.result
  }
  if (status === 'failed' && errObj) return `[${errObj.code || 'ERROR'}] ${errObj.message || '运行失败'}`
  return ''
}

export default function RunDetail() {
  const { id } = useParams()
  const qc = useQueryClient()
  const [comment, setComment] = useState('')
  const [inputVal, setInputVal] = useState('')
  const [replay, setReplay] = useState(null)
  const [busy, setBusy] = useState(false)

  const runQ = useQuery({ queryKey: ['run', id], queryFn: () => api(`/runs/${id}`), refetchInterval: (q) => (TERMINAL.includes(q.state.data?.status) ? false : 1200) })
  const eventsQ = useQuery({ queryKey: ['run-events', id], queryFn: () => api(`/runs/${id}/events.json`), refetchInterval: (q) => (TERMINAL.includes(runQ.data?.status) ? false : 1200) })
  const artifactsQ = useQuery({ queryKey: ['run-artifacts', id], queryFn: () => api(`/runs/${id}/artifacts`) })
  const apprQ = useQuery({ queryKey: ['approvals', 'pending'], queryFn: () => api('/approvals?status=pending'), refetchInterval: 3000 })
  const run = runQ.data
  if (runQ.isLoading || !run) return <div className="muted">加载中...</div>
  if (runQ.error) return <Alert kind="error">{runQ.error.message}</Alert>

  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['run', id] })
    qc.invalidateQueries({ queryKey: ['run-events', id] })
    qc.invalidateQueries({ queryKey: ['run-artifacts', id] })
    qc.invalidateQueries({ queryKey: ['approvals', 'pending'] })
  }

  const pending = listOf(apprQ.data).filter((a) => a.run_id === id)
  let output = null, errObj = null, usage = {}, budget = {}, input = {}
  output = asObj(run.output, null)
  errObj = asObj(run.error, null)
  usage = asObj(run.usage)
  budget = asObj(run.budget)
  input = asObj(run.input)
  const artifacts = listOf(artifactsQ.data)
  const summary = pickSummary(output, errObj, run.status)
  const events = listOf(eventsQ.data)

  const act = async (fn, okMsg) => {
    setBusy(true)
    try { await fn(); if (okMsg) toast(okMsg); refresh() } catch (e) { toast(e.message, 'error') } finally { setBusy(false) }
  }
  const approve = (approve) => act(() => api(`/runs/${id}/${approve ? 'approve' : 'reject'}`, { method: 'POST', body: { comment } }), approve ? '已批准，运行将恢复' : '已驳回')
  const submitInput = () => {
    const nodeId = errObj?.details?.node_id || ''
    act(() => api(`/runs/${id}/input`, { method: 'POST', body: { node_id: nodeId, value: inputVal } }), '已提交输入，运行将恢复')
  }
  const cancel = () => act(() => api(`/runs/${id}/cancel`, { method: 'POST' }), '已取消')
  const loadReplay = async () => {
    try { const r = await api(`/runs/${id}/replay`, { method: 'POST' }); setReplay(r) } catch (e) { toast(e.message, 'error') }
  }
  const downloadArtifact = async (a) => {
    try { await downloadFile(`/runs/${id}/artifacts/${a.id}/download`, a.name); toast(`已下载 ${a.name}`) } catch (e) { toast(e.message, 'error') }
  }

  return (
    <div className="stack">
      <div className="row-between">
        <div>
          <div className="row"><h1 style={{ margin: 0, fontSize: 22 }}>运行 {String(run.id).slice(0, 8)}</h1><StatusBadge status={run.status} /></div>
          <div className="small muted" style={{ marginTop: 4 }}><span className="mono">{run.root_ref}</span> · 创建于 {fmtTime(run.created_at)}</div>
        </div>
        <div className="row">
          {!TERMINAL.includes(run.status) && <button className="btn btn-danger" onClick={cancel} disabled={busy}>取消运行</button>}
          <button className="btn" onClick={loadReplay}>加载回放</button>
          <Link className="btn" to="/runs">返回运行台</Link>
        </div>
      </div>

      {run.status === 'waiting_approval' && (
        <div className="card" style={{ borderColor: '#fcd34d', background: '#fffbeb' }}>
          <div className="card-title">⏳ 写操作等待审批</div>
          {pending.length === 0 && <div className="small">正在加载审批单...</div>}
          {pending.map((a) => (
            <div key={a.id} style={{ marginBottom: 10 }}>
              <div><b>{a.summary}</b></div>
              <div className="small muted">审批单 {a.id} · 策略 {a.policy} · 过期时间 {fmtTime(a.expires_at)}</div>
              <div style={{ marginTop: 6 }}><Json value={asObj(a.payload)} light /></div>
            </div>
          ))}
          <div className="row" style={{ marginTop: 8 }}>
            <input className="input" style={{ maxWidth: 320 }} placeholder="审批意见（可选）" value={comment} onChange={(e) => setComment(e.target.value)} />
            <button className="btn btn-ok" onClick={() => approve(true)} disabled={busy || pending.length === 0}>批准并恢复</button>
            <button className="btn btn-danger" onClick={() => approve(false)} disabled={busy || pending.length === 0}>驳回并终止</button>
          </div>
        </div>
      )}

      {run.status === 'waiting_input' && (
        <div className="card" style={{ borderColor: '#93c5fd', background: '#eff6ff' }}>
          <div className="card-title">⏳ 流程等待人工输入</div>
          <div style={{ marginBottom: 8 }}>{errObj?.message || '请输入'}</div>
          <div className="small muted">节点：{errObj?.details?.node_id} · 类型：{errObj?.details?.kind}</div>
          {(errObj?.details?.options || []).length > 0 && (
            <div className="row" style={{ margin: '8px 0' }}>
              {errObj.details.options.map((o) => <button key={o} className="btn btn-sm" onClick={() => setInputVal(o)}>{o}</button>)}
            </div>
          )}
          <div className="row">
            <input className="input" style={{ maxWidth: 420 }} placeholder="输入值" value={inputVal} onChange={(e) => setInputVal(e.target.value)} />
            <button className="btn btn-primary" onClick={submitInput} disabled={busy}>提交并继续</button>
          </div>
        </div>
      )}

      <div className="card">
        <div className="row-between" style={{ marginBottom: 8 }}>
          <div className="card-title" style={{ margin: 0 }}>运行结果</div>
          <span className="small muted">耗时 {usage.wall_ms || 0} ms · {usage.steps || 0} 步</span>
        </div>
        {run.status === 'failed' && <Alert kind="error">运行失败 [{errObj?.code || 'ERROR'}]：{errObj?.message || ''}</Alert>}
        {run.status === 'succeeded' && summary && <div className="run-summary-text">{summary}</div>}
        {run.status === 'succeeded' && !summary && <Alert kind="ok">运行成功（无文本输出，见下方技术详情）</Alert>}
        {(run.status === 'running' || run.status === 'queued') && <div className="run-status-line"><span className="dot warn" />正在执行，页面会自动刷新…</div>}
        {run.status === 'cancelled' && <Alert kind="warn">运行已取消</Alert>}
        {artifacts.length > 0 && (
          <>
            <div className="section-title" style={{ marginTop: 14 }}>产物文件（{artifacts.length}）</div>
            <div className="artifact-list">
              {artifacts.map((a) => (
                <div key={a.id} className="artifact-row">
                  <Icon name="download" size={14} />
                  <span className="name" title={a.name}>{a.name}</span>
                  <span className="small muted nowrap">{a.source} · {fmtSize(a.size)}</span>
                  <button className="btn btn-sm" onClick={() => downloadArtifact(a)}>下载</button>
                </div>
              ))}
            </div>
          </>
        )}
      </div>

      <details className="tech-details">
        <summary>技术详情：输入输出、用量、事件流（{events.length}）</summary>
        <div className="grid grid-2" style={{ marginTop: 8 }}>
          <div className="card">
            <div className="card-title">基本信息</div>
            <KV items={[
              ['运行 ID', <span className="mono">{run.id}</span>],
              ['状态', <StatusBadge status={run.status} />],
              ['入口', <span className="mono">{run.root_ref}</span>],
              ['输入', <Json value={input} light />],
              ['输出', output ? <Json value={output} light /> : <span className="muted">-</span>],
              ['用量', <span className="small">步数 {usage.steps || 0} · 工具 {usage.tool_calls || 0} · Token {usage.tokens || 0} · 耗时 {usage.wall_ms || 0}ms</span>],
              ['预算', <span className="small">max_steps {budget.max_steps} · max_tool_calls {budget.max_tool_calls} · max_tokens {budget.max_tokens} · max_depth {budget.max_depth}</span>],
              ['开始/结束', `${fmtTime(run.started_at)} → ${fmtTime(run.ended_at)}`],
            ]} />
          </div>
          <div className="card">
            <div className="card-title">事件流（{events.length}）</div>
            {events.length === 0 ? <div className="empty">暂无事件</div> : <div style={{ maxHeight: 520, overflowY: 'auto' }}><EventList events={events} /></div>}
          </div>
        </div>
      </details>

      {replay && (
        <div className="card">
          <div className="card-title">审计回放（{listOf(replay.audit).length} 条审计记录）</div>
          <table className="table">
            <thead><tr><th>时间</th><th>动作</th><th>资源</th><th>结果</th><th>证据哈希</th></tr></thead>
            <tbody>{listOf(replay.audit).map((a) => <tr key={a.id}><td className="small muted">{fmtTime(a.created_at)}</td><td>{a.action}</td><td>{a.resource}:{a.resource_id}</td><td>{a.result}</td><td className="mono small">{String(a.evidence_hash).slice(0, 16)}...</td></tr>)}</tbody>
          </table>
        </div>
      )}
    </div>
  )
}
