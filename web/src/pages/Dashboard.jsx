import { useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, Navigate, useNavigate } from 'react-router-dom'
import { api, fmtNum, fmtTime, listOf } from '../api'
import { Alert, Badge, StatusBadge, toast } from '../ui'
import Icon from '../icons'

const SCENES = [
  { key: 'kb_qa', name: '制度问答助手', desc: '提示词 + 知识库，回答带引用', icon: 'knowledge' },
  { key: 'contract_review', name: '合同审查助手', desc: '条款比对、风险标注、留痕', icon: 'approvals' },
  { key: 'bidding', name: '招投标复核助手', desc: '文件审查、独立复算、线索', icon: 'eval' },
  { key: 'agent', name: '跨系统业务助手', desc: 'Agent 循环 + 工具 + 审批', icon: 'agents' },
]
const CHIPS = [
  { key: 'smart', label: '自动识别' },
  { key: 'kb_qa', label: '制度问答' },
  { key: 'contract_review', label: '合同审查' },
  { key: 'bidding', label: '招投标复核' },
  { key: 'agent', label: '跨系统助手' },
]

export default function Dashboard() {
  const nav = useNavigate()
  const qc = useQueryClient()
  const [prompt, setPrompt] = useState('')
  const [scenario, setScenario] = useState('smart')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const meQ = useQuery({ queryKey: ['me'], queryFn: () => api('/auth/me') })
  const appsQ = useQuery({ queryKey: ['apps'], queryFn: () => api('/apps') })
  const runsQ = useQuery({ queryKey: ['runs', 'recent'], queryFn: () => api('/runs?limit=6') })
  const pendingQ = useQuery({ queryKey: ['approvals', 'pending'], queryFn: () => api('/approvals?status=pending'), refetchInterval: 10000 })
  const usageQ = useQuery({ queryKey: ['usage'], queryFn: () => api('/usage') })
  const datasetsQ = useQuery({ queryKey: ['datasets'], queryFn: () => api('/datasets') })
  const providersQ = useQuery({ queryKey: ['providers'], queryFn: () => api('/model-providers') })

  const caps = meQ.data?.capabilities
  const user = meQ.data?.user || {}
  const name = user.display_name || user.email || ''
  const hour = new Date().getHours()
  const greet = hour < 12 ? '上午好' : hour < 18 ? '下午好' : '晚上好'

  const start = async (sc, text) => {
    if (busy) return
    setBusy(true); setError('')
    try {
      const r = await api('/workbench/quick-start', { method: 'POST', body: { scenario: sc, prompt: text || '' } })
      toast('应用草稿已生成')
      qc.invalidateQueries({ queryKey: ['apps'] })
      nav(r.next || `/apps/${r.app.id}`)
    } catch (e) { setError(e.message); toast(e.message, 'error') } finally { setBusy(false) }
  }

  const steps = useMemo(() => [
    { done: listOf(providersQ.data).length > 0, text: '配置模型服务', to: '/models' },
    { done: listOf(datasetsQ.data).length > 0, text: '上传知识库文档', to: '/knowledge' },
    { done: listOf(appsQ.data).some((a) => a.status === 'published'), text: '生成应用并发布', to: '/' },
  ], [providersQ.data, datasetsQ.data, appsQ.data])

  if (meQ.data && caps && !caps.builder) return <Navigate to="/portal" replace />

  const apps = listOf(appsQ.data)
  const recentApps = apps.slice(0, 5)
  const totals = usageQ.data?.totals || {}
  const pending = listOf(pendingQ.data)

  return (
    <div className="stack">
      <div className="workbench-hero">
        <h2>{greet}，{name}</h2>
        <div className="wb-sub">描述你要做的事，自动生成应用草稿；也可以从场景模板开始。</div>
        <div className="wb-composer">
          <textarea
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            placeholder="例如：帮我做一个合同审查助手，逐条比对差异并标注风险；或做一个报销制度问答助手"
            onKeyDown={(e) => { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) start(scenario, prompt) }}
          />
          <div className="wb-composer-foot">
            <div className="wb-modes">
              {CHIPS.map((c) => (
                <button key={c.key} className={`wb-chip ${scenario === c.key ? 'active' : ''}`} onClick={() => setScenario(c.key)}>{c.label}</button>
              ))}
            </div>
            <div className="row" style={{ gap: 8 }}>
              <span className="small muted">Ctrl + Enter</span>
              <button className="btn btn-primary" onClick={() => start(scenario, prompt)} disabled={busy}>
                <Icon name="sparkles" size={14} />{busy ? '生成中...' : '生成应用草稿'}
              </button>
            </div>
          </div>
        </div>
        {error && <div style={{ marginTop: 10 }}><Alert kind="error">{error}</Alert></div>}
      </div>

      <div className="wb-grid">
        <div className="stack">
          <div className="card">
            <div className="row-between" style={{ marginBottom: 12 }}>
              <div className="card-title" style={{ margin: 0 }}>从场景开始</div>
              <Link to="/templates" className="small">更多模板 →</Link>
            </div>
            <div className="wb-scene-grid">
              {SCENES.map((s) => (
                <button key={s.key} className="wb-scene" onClick={() => start(s.key, prompt)} disabled={busy}>
                  <span className="sc-ico"><Icon name={s.icon} size={17} /></span>
                  <span style={{ minWidth: 0 }}>
                    <div className="sc-name">{s.name}</div>
                    <div className="sc-desc">{s.desc}</div>
                  </span>
                </button>
              ))}
            </div>
          </div>

          <div className="card">
            <div className="row-between" style={{ marginBottom: 10 }}>
              <div className="card-title" style={{ margin: 0 }}>最近应用</div>
              <Link to="/apps" className="small">全部应用 →</Link>
            </div>
            {recentApps.length === 0 ? (
              <div className="empty" style={{ padding: '22px 12px' }}>
                <Icon name="apps" size={28} />
                <div style={{ marginTop: 4 }}>还没有应用，输入一句话或选择场景开始</div>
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
              <div className="card-title" style={{ margin: 0, fontSize: 14 }}>用量</div>
              <Link to="/billing" className="small">计费资源 →</Link>
            </div>
            <div className="row-between" style={{ padding: '3px 0' }}><span className="small muted">模型 Token</span><b className="fs13">{fmtNum(totals.model_tokens)}</b></div>
            <div className="row-between" style={{ padding: '3px 0' }}><span className="small muted">工具调用</span><b className="fs13">{fmtNum(totals.tool_calls)}</b></div>
            <div className="quota-bar" style={{ marginTop: 8 }}><i style={{ width: `${Math.min(100, Math.round(((usageQ.data?.pu_equivalent || 0) % 1000) / 10))}%` }} /></div>
            <div className="small muted" style={{ marginTop: 4 }}>PU 等价用量 {fmtNum(usageQ.data?.pu_equivalent)}</div>
          </div>

          <div className="wb-side-card">
            <div className="card-title" style={{ margin: 0, fontSize: 14, marginBottom: 8 }}>首次使用</div>
            <div className="wb-guide">
              {steps.map((s) => (
                <Link key={s.text} to={s.to} className={`wb-guide-row ${s.done ? 'done' : ''}`}>
                  <span className="gd">{s.done ? '✓' : ''}</span><span className="flex1">{s.text}</span>
                </Link>
              ))}
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}
