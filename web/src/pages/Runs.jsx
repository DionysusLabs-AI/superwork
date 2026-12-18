import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, fmtTime, listOf } from '../api'
import { Badge, StatusBadge } from '../ui'

export default function Runs() {
  const [status, setStatus] = useState('')
  const runs = useQuery({ queryKey: ['runs', status], queryFn: () => api(`/runs?limit=100${status ? '&status=' + status : ''}`), refetchInterval: 3000 })
  return (
    <div>
      <div className="page-head">
        <div><h1>运行台</h1><p>每次运行固定 callable 版本，事件流哈希链、检查点可恢复、可回放；写操作 100% 经审批。</p></div>
        <select className="input" style={{ width: 180 }} value={status} onChange={(e) => setStatus(e.target.value)}>
          <option value="">全部状态</option>
          {['queued', 'running', 'waiting_approval', 'waiting_input', 'succeeded', 'failed', 'cancelled'].map((s) => <option key={s} value={s}>{s}</option>)}
        </select>
      </div>
      <div className="card">
        {listOf(runs.data).length === 0 ? <div className="empty">暂无运行记录</div> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>运行 ID</th><th>入口</th><th>状态</th><th>用量</th><th>开始</th><th>结束</th><th></th></tr></thead>
              <tbody>
                {listOf(runs.data).map((r) => {
                  let usage = {}
                  try { usage = JSON.parse(r.usage || '{}') } catch {}
                  return (
                    <tr key={r.id}>
                      <td><Link className="mono" to={`/runs/${r.id}`}>{String(r.id).slice(0, 8)}</Link></td>
                      <td className="mono small">{r.root_ref}</td>
                      <td><StatusBadge status={r.status} /></td>
                      <td className="small muted">步数 {usage.steps || 0} · 工具 {usage.tool_calls || 0} · Token {usage.tokens || 0}</td>
                      <td className="small muted">{fmtTime(r.created_at)}</td>
                      <td className="small muted">{fmtTime(r.ended_at)}</td>
                      <td><Link className="btn btn-sm" to={`/runs/${r.id}`}>详情</Link></td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  )
}
