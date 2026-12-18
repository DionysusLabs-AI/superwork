import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, fmtNum, listOf, fmtTime } from '../api'
import { StatusBadge } from '../ui'

export default function Dashboard() {
  const info = useQuery({ queryKey: ['sysinfo'], queryFn: () => api('/system/info') })
  const usage = useQuery({ queryKey: ['usage'], queryFn: () => api('/usage') })
  const runs = useQuery({ queryKey: ['runs', 'recent'], queryFn: () => api('/runs?limit=6') })
  const pending = useQuery({ queryKey: ['approvals', 'pending'], queryFn: () => api('/approvals?status=pending') })
  const c = info.data?.counts || {}
  const totals = usage.data?.totals || {}
  const pendingCount = listOf(pending.data).length

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>总览</h1>
          <p>离线企业智能体平台 · 治理内建 · 一切版本化 · 单机可交付</p>
        </div>
        <div className="row">
          <Link className="btn btn-primary" to="/apps">进入应用开发</Link>
          <Link className="btn" to="/portal">打开 AgentPortal</Link>
        </div>
      </div>

      <div className="grid grid-4">
        <div className="stat"><div className="label">应用</div><div className="value">{c.apps ?? '-'}</div></div>
        <div className="stat"><div className="label">知识库</div><div className="value">{c.datasets ?? '-'}</div></div>
        <div className="stat"><div className="label">累计运行</div><div className="value">{fmtNum(c.runs)}</div></div>
        <div className="stat"><div className="label">待审批</div><div className="value" style={{ color: pendingCount > 0 ? 'var(--warn)' : 'inherit' }}>{pendingCount}</div></div>
      </div>

      <div className="grid grid-3">
        <div className="stat"><div className="label">模型 Token 用量</div><div className="value">{fmtNum(totals.model_tokens)}</div></div>
        <div className="stat"><div className="label">工具调用</div><div className="value">{fmtNum(totals.tool_calls)}</div></div>
        <div className="stat"><div className="label">PU 等价用量</div><div className="value">{fmtNum(usage.data?.pu_equivalent)}</div></div>
      </div>

      <div className="grid grid-2">
        <div className="card">
          <div className="card-title">最近运行</div>
          {listOf(runs.data).length === 0 && <div className="muted">还没有运行记录</div>}
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>运行</th><th>入口</th><th>状态</th><th>时间</th></tr></thead>
              <tbody>
                {listOf(runs.data).map((r) => (
                  <tr key={r.id}>
                    <td><Link to={`/runs/${r.id}`}>{String(r.id).slice(0, 8)}</Link></td>
                    <td className="mono small">{r.root_ref}</td>
                    <td><StatusBadge status={r.status} /></td>
                    <td className="small muted">{fmtTime(r.created_at)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
        <div className="card">
          <div className="card-title">平台能力</div>
          <div className="stack" style={{ gap: 10 }}>
            <div className="row-between"><span>Workflow DAG（21 类节点）</span><Link to="/apps">应用编辑器</Link></div>
            <div className="row-between"><span>Agent 循环 + 工具审批</span><Link to="/models">配置模型</Link></div>
            <div className="row-between"><span>知识库（pgvector + 全文 + RRF）</span><Link to="/knowledge">知识库</Link></div>
            <div className="row-between"><span>审计哈希链 + 回放</span><Link to="/audit">操作日志</Link></div>
            <div className="row-between"><span>评测集 / 评估器 / 评测任务</span><Link to="/eval">应用评测</Link></div>
            <div className="row-between"><span>场景包 Pack 安装/升级/回滚</span><Link to="/ops">运维管理</Link></div>
          </div>
        </div>
      </div>
    </div>
  )
}
