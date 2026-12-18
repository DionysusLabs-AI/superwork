import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'
import { api, fmtNum, listOf, fmtTime } from '../api'
import { StatusBadge } from '../ui'
import Icon from '../icons'

const QUICK = [
  { to: '/apps', icon: 'apps', title: '应用开发', desc: '标准 / 工作流 / Agent / 多 Agent / Claw' },
  { to: '/agents', icon: 'agents', title: 'Agent 管理', desc: '指令、工具白名单、子 Agent、沙箱内置工具' },
  { to: '/knowledge', icon: 'knowledge', title: '知识库', desc: '上传解析、分块、混合检索召回测试' },
  { to: '/approvals', icon: 'approvals', title: '审批中心', desc: '写操作与发布审批，批准后自动续跑' },
]

export default function Dashboard() {
  const nav = useNavigate()
  const info = useQuery({ queryKey: ['sysinfo'], queryFn: () => api('/system/info') })
  const usage = useQuery({ queryKey: ['usage'], queryFn: () => api('/usage') })
  const runs = useQuery({ queryKey: ['runs', 'recent'], queryFn: () => api('/runs?limit=8') })
  const pending = useQuery({ queryKey: ['approvals', 'pending'], queryFn: () => api('/approvals?status=pending'), refetchInterval: 10000 })
  const alerts = useQuery({ queryKey: ['alerts'], queryFn: () => api('/alerts') })
  const c = info.data?.counts || {}
  const totals = usage.data?.totals || {}
  const pendingList = listOf(pending.data)
  const firingAlerts = listOf(alerts.data).filter((a) => a.status === 'firing')

  return (
    <div className="stack">
      <div className="card" style={{ padding: '22px 24px', background: 'linear-gradient(120deg, #eef4ff 0%, #ffffff 55%)', borderColor: '#d6e4ff' }}>
        <div className="row-between" style={{ alignItems: 'flex-start' }}>
          <div>
            <h1 style={{ fontSize: 20, marginBottom: 6 }}>欢迎使用 SuperWork 智能体开发平台</h1>
            <div className="muted" style={{ fontSize: 13, maxWidth: 720, lineHeight: '21px' }}>
              离线私有化部署的企业级 Agent 平台：单机 5 容器交付、断网可运行；Workflow × Agent 双向互调，写操作 100% 审批，审计哈希链与运行断点续跑内建。
            </div>
            <div className="row" style={{ marginTop: 14 }}>
              <button className="btn btn-primary" onClick={() => nav('/apps')}><Icon name="plus" size={15} />新建应用</button>
              <button className="btn" onClick={() => nav('/portal')}><Icon name="portal" size={15} />打开 AgentPortal</button>
              <button className="btn" onClick={() => nav('/templates')}><Icon name="template" size={15} />从模板创建</button>
            </div>
          </div>
          <div className="row" style={{ gap: 8 }}>
            <span className="tag"><span className="dot ok" style={{ marginRight: 5 }} />{info.data?.text_search === 'zhparser' ? 'zhparser 中文分词' : '中文全文 bigram 索引'}</span>
            <span className="tag">v{info.data?.version || '1.0.0'}</span>
          </div>
        </div>
      </div>

      <div className="grid grid-4">
        <div className="stat"><div className="ico"><Icon name="apps" size={18} /></div><div className="label">应用总数</div><div className="value">{c.apps ?? '-'}</div></div>
        <div className="stat"><div className="ico"><Icon name="knowledge" size={18} /></div><div className="label">知识库</div><div className="value">{c.datasets ?? '-'}</div></div>
        <div className="stat"><div className="ico"><Icon name="runs" size={18} /></div><div className="label">累计运行</div><div className="value">{fmtNum(c.runs)}</div></div>
        <div className="stat"><div className="ico" style={pendingList.length ? { background: 'var(--warning-bg)', color: 'var(--warning)' } : undefined}><Icon name="approvals" size={18} /></div><div className="label">待审批</div><div className="value" style={{ color: pendingList.length ? 'var(--warning)' : 'inherit' }}>{pendingList.length}</div></div>
      </div>

      <div className="grid grid-4">
        {QUICK.map((q) => (
          <Link key={q.to} to={q.to} className="card hover" style={{ padding: 16, textDecoration: 'none', color: 'inherit' }}>
            <div className="row" style={{ gap: 10 }}>
              <span style={{ width: 34, height: 34, borderRadius: 8, background: 'var(--brand-light)', color: 'var(--brand)', display: 'inline-flex', alignItems: 'center', justifyContent: 'center' }}><Icon name={q.icon} size={18} /></span>
              <div className="flex1">
                <div className="fw600">{q.title}</div>
                <div className="small muted">{q.desc}</div>
              </div>
              <Icon name="chevronRight" size={14} style={{ color: 'var(--ink-3)' }} />
            </div>
          </Link>
        ))}
      </div>

      <div className="grid" style={{ gridTemplateColumns: 'minmax(0, 1.7fr) minmax(300px, 1fr)', alignItems: 'start' }}>
        <div className="card">
          <div className="row-between" style={{ marginBottom: 10 }}>
            <div className="card-title" style={{ margin: 0 }}>最近运行</div>
            <Link to="/runs" className="small">查看全部 →</Link>
          </div>
          {listOf(runs.data).length === 0 ? (
            <div className="empty"><Icon name="runs" size={28} /><div>还没有运行记录，创建一个应用并试运行吧</div></div>
          ) : (
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>运行 ID</th><th>入口</th><th>状态</th><th>创建时间</th><th></th></tr></thead>
                <tbody>
                  {listOf(runs.data).map((r) => (
                    <tr key={r.id}>
                      <td><Link to={`/runs/${r.id}`} className="mono">{String(r.id).slice(0, 8)}</Link></td>
                      <td className="mono small">{r.root_ref}</td>
                      <td><StatusBadge status={r.status} /></td>
                      <td className="small muted">{fmtTime(r.created_at)}</td>
                      <td><Link className="btn btn-sm" to={`/runs/${r.id}`}>详情</Link></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
        <div className="stack">
          <div className="card">
            <div className="row-between" style={{ marginBottom: 10 }}>
              <div className="card-title" style={{ margin: 0 }}>待处理事项</div>
              <Link to="/approvals" className="small">审批中心 →</Link>
            </div>
            {pendingList.length === 0 && firingAlerts.length === 0 && <div className="small muted">暂无待审批或告警</div>}
            {pendingList.slice(0, 4).map((a) => (
              <Link key={a.id} to={a.run_id ? `/runs/${a.run_id}` : '/approvals'} style={{ display: 'block', padding: '7px 0', borderBottom: '1px solid var(--border-light)', color: 'inherit' }}>
                <div className="row" style={{ gap: 6 }}><span className="dot warn" /><span className="fs13 fw600 flex1 ellipsis">{a.summary}</span><span className="small muted">{fmtTime(a.created_at).slice(5, 16)}</span></div>
              </Link>
            ))}
            {firingAlerts.slice(0, 3).map((a) => (
              <div key={a.id} style={{ padding: '7px 0', borderBottom: '1px solid var(--border-light)' }}>
                <div className="row" style={{ gap: 6 }}><span className="dot danger" /><span className="fs13 flex1 ellipsis">{a.message}</span></div>
              </div>
            ))}
          </div>
          <div className="card">
            <div className="card-title">平台用量</div>
            <div className="row-between" style={{ padding: '5px 0' }}><span className="muted fs13">模型 Token</span><b>{fmtNum(totals.model_tokens)}</b></div>
            <div className="row-between" style={{ padding: '5px 0' }}><span className="muted fs13">工具调用</span><b>{fmtNum(totals.tool_calls)}</b></div>
            <div className="row-between" style={{ padding: '5px 0' }}><span className="muted fs13">执行步骤</span><b>{fmtNum(totals.steps)}</b></div>
            <div className="row-between" style={{ padding: '5px 0' }}><span className="muted fs13">PU 等价用量</span><b>{fmtNum(usage.data?.pu_equivalent)}</b></div>
            <div className="divider" style={{ margin: '8px 0' }} />
            <Link to="/billing" className="small">计费资源与配额设置 →</Link>
          </div>
        </div>
      </div>
    </div>
  )
}
