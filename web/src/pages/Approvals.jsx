import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, fmtTime, listOf } from '../api'
import { Badge, Json, StatusBadge, toast } from '../ui'

const KIND_LABEL = { tool_write: '工具写操作', app_publish: '应用发布', app_archive: '应用下架', pack_install: '场景包安装' }

export default function Approvals() {
  const qc = useQueryClient()
  const [status, setStatus] = useState('pending')
  const list = useQuery({ queryKey: ['approvals', status], queryFn: () => api(`/approvals${status ? '?status=' + status : ''}`), refetchInterval: 3000 })
  const [busy, setBusy] = useState(false)
  const decide = async (a, approve) => {
    setBusy(true)
    try {
      await api(`/approvals/${a.id}/decide`, { method: 'POST', body: { approve, comment: approve ? '同意' : '驳回' } })
      toast(approve ? '已批准' : '已驳回')
      qc.invalidateQueries({ queryKey: ['approvals'] })
      qc.invalidateQueries({ queryKey: ['apps'] })
      qc.invalidateQueries({ queryKey: ['run'] })
    } catch (e) { toast(e.message, 'error') } finally { setBusy(false) }
  }
  return (
    <div>
      <div className="page-head">
        <div><h1>审批中心</h1><p>写操作 100% 经审批；发布 / 下架 / 场景包安装走审批；批准后自动恢复挂起的运行。</p></div>
        <select className="input" style={{ width: 180 }} value={status} onChange={(e) => setStatus(e.target.value)}>
          <option value="pending">待处理</option><option value="approved">已批准</option><option value="rejected">已驳回</option><option value="expired">已过期</option><option value="">全部</option>
        </select>
      </div>
      {listOf(list.data).length === 0 ? <div className="card"><div className="empty">没有符合条件的审批</div></div> : (
        <div className="stack">
          {listOf(list.data).map((a) => (
            <div key={a.id} className="card">
              <div className="row-between">
                <div className="row">
                  <Badge tone={a.kind === 'tool_write' ? 'warn' : 'info'}>{KIND_LABEL[a.kind] || a.kind}</Badge>
                  <b>{a.summary}</b>
                  <StatusBadge status={a.status} />
                </div>
                <span className="small muted">{fmtTime(a.created_at)}</span>
              </div>
              <div className="small muted" style={{ margin: '6px 0' }}>
                审批单 <span className="mono">{a.id}</span> · 策略 {a.policy}
                {a.run_id && <> · 运行 <Link to={`/runs/${a.run_id}`} className="mono">{String(a.run_id).slice(0, 8)}</Link></>}
                {a.expires_at && <> · 过期 {fmtTime(a.expires_at)}</>}
                {a.decide_comment && <> · 意见：{a.decide_comment}</>}
              </div>
              <Json value={JSON.parse(a.payload || '{}')} light />
              {a.status === 'pending' && (
                <div className="row" style={{ marginTop: 10 }}>
                  <button className="btn btn-ok" disabled={busy} onClick={() => decide(a, true)}>批准</button>
                  <button className="btn btn-danger" disabled={busy} onClick={() => decide(a, false)}>驳回</button>
                </div>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
