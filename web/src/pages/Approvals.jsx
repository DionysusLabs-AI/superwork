import { useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, fmtTime, listOf, asObj } from '../api'
import { Alert, Badge, Json, StatusBadge, toast } from '../ui'
import Icon from '../icons'

const KIND_LABEL = { tool_write: '工具写操作', app_publish: '应用发布', app_archive: '应用下架' }

export default function Approvals() {
  const qc = useQueryClient()
  const [status, setStatus] = useState('pending')
  const [selected, setSelected] = useState([])
  const [comment, setComment] = useState('')
  const [busy, setBusy] = useState(false)
  const list = useQuery({ queryKey: ['approvals', status], queryFn: () => api(`/approvals${status ? '?status=' + status : ''}`), refetchInterval: 3000 })
  const items = listOf(list.data)
  const pendingIds = useMemo(() => items.filter((a) => a.status === 'pending').map((a) => a.id), [items])
  const allChecked = pendingIds.length > 0 && pendingIds.every((id) => selected.includes(id))

  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['approvals'] })
    qc.invalidateQueries({ queryKey: ['apps'] })
    qc.invalidateQueries({ queryKey: ['run'] })
    qc.invalidateQueries({ queryKey: ['notifications'] })
    setSelected([])
  }
  const decide = async (a, approve) => {
    setBusy(true)
    try {
      await api(`/approvals/${a.id}/decide`, { method: 'POST', body: { approve, comment: comment || (approve ? '同意' : '驳回') } })
      toast(approve ? '已批准' : '已驳回'); refresh()
    } catch (e) { toast(e.message, 'error') } finally { setBusy(false) }
  }
  const batch = async (approve) => {
    if (selected.length === 0) { toast('请先勾选待审批项', 'error'); return }
    setBusy(true)
    try {
      const r = await api('/approvals/batch-decide', { method: 'POST', body: { ids: selected, approve, comment: comment || (approve ? '批量同意' : '批量驳回') } })
      toast(`批量${approve ? '批准' : '驳回'}完成：成功 ${r.succeeded}/${r.total}`)
      if (r.succeeded !== r.total) {
        const bad = (r.results || []).filter((x) => !x.ok).map((x) => x.error).join('；')
        toast(`部分失败：${bad}`, 'error')
      }
      refresh()
    } catch (e) { toast(e.message, 'error') } finally { setBusy(false) }
  }
  const toggle = (id) => setSelected((s) => (s.includes(id) ? s.filter((x) => x !== id) : [...s, id]))
  const toggleAll = () => setSelected(allChecked ? [] : pendingIds)

  return (
    <div>
      <div className="page-head">
        <div>
          <h1>审批中心</h1>
          <p>写操作 100% 经审批；应用发布 / 下架同样走审批；批准后自动恢复挂起运行。超过升级时限未处理的审批会标记升级并触发告警。</p>
        </div>
        <div className="actions">
          <div className="seg">
            {[['pending', '待处理'], ['approved', '已批准'], ['rejected', '已驳回'], ['expired', '已过期'], ['', '全部']].map(([v, l]) => (
              <button key={v} className={status === v ? 'active' : ''} onClick={() => { setStatus(v); setSelected([]) }}>{l}</button>
            ))}
          </div>
        </div>
      </div>

      {items.length === 0 ? (
        <div className="card"><div className="empty"><Icon name="approvals" size={30} /><div>没有符合条件的审批</div></div></div>
      ) : (
        <div className="stack">
          <div className="card" style={{ padding: '12px 16px' }}>
            <div className="row-between">
              <div className="row">
                <label className="checkbox"><input type="checkbox" checked={allChecked} onChange={toggleAll} disabled={pendingIds.length === 0} />全选待处理（{pendingIds.length}）</label>
                <span className="small muted">已选 {selected.length} 项</span>
              </div>
              <div className="row">
                <input className="input" style={{ width: 220 }} placeholder="批量审批意见（可选）" value={comment} onChange={(e) => setComment(e.target.value)} />
                <button className="btn btn-ok" onClick={() => batch(true)} disabled={busy || selected.length === 0}><Icon name="check" size={14} />批量批准</button>
                <button className="btn btn-danger" onClick={() => batch(false)} disabled={busy || selected.length === 0}>批量驳回</button>
              </div>
            </div>
          </div>

          {items.map((a) => (
            <div key={a.id} className="card" style={{ padding: 16 }}>
              <div className="row-between">
                <div className="row" style={{ gap: 8 }}>
                  {a.status === 'pending' && <input type="checkbox" checked={selected.includes(a.id)} onChange={() => toggle(a.id)} />}
                  <Badge tone={a.kind === 'tool_write' ? 'warn' : 'info'}>{KIND_LABEL[a.kind] || a.kind}</Badge>
                  <b>{a.summary}</b>
                  <StatusBadge status={a.status} />
                  {a.escalated_at && <Badge tone="danger">已超时升级</Badge>}
                </div>
                <span className="small muted">{fmtTime(a.created_at)}</span>
              </div>
              <div className="small muted" style={{ margin: '6px 0 8px' }}>
                审批单 <span className="mono">{a.id}</span> · 策略 {a.policy}
                {a.run_id && <> · 运行 <Link to={`/runs/${a.run_id}`} className="mono">{String(a.run_id).slice(0, 8)}</Link></>}
                {a.expires_at && <> · 过期时间 {fmtTime(a.expires_at)}</>}
                {a.decided_at && <> · 处理时间 {fmtTime(a.decided_at)}</>}
                {a.decide_comment && <> · 意见：{a.decide_comment}</>}
              </div>
              <details>
                <summary className="small" style={{ cursor: 'pointer', color: 'var(--brand)' }}>查看调用载荷（payload）</summary>
                <div style={{ marginTop: 8 }}><Json value={asObj(a.payload)} light /></div>
              </details>
              {a.status === 'pending' && (
                <div className="row" style={{ marginTop: 12 }}>
                  <input className="input" style={{ width: 240 }} placeholder="审批意见（可选）" value={comment} onChange={(e) => setComment(e.target.value)} />
                  <button className="btn btn-ok" disabled={busy} onClick={() => decide(a, true)}><Icon name="check" size={14} />批准并恢复</button>
                  <button className="btn btn-danger" disabled={busy} onClick={() => decide(a, false)}>驳回并终止</button>
                </div>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
