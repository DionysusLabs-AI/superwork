import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api, fmtNum, fmtTime, listOf } from '../api'
import { Alert, Badge, Field, toast, Select } from '../ui'
import Icon from '../icons'

const PERIOD_LABEL = { day: '按日', month: '按月' }

export default function Billing() {
  const qc = useQueryClient()
  const totalsQ = useQuery({ queryKey: ['usage'], queryFn: () => api('/usage'), refetchInterval: 8000 })
  const [by, setBy] = useState('model')
  const summaryQ = useQuery({ queryKey: ['usage-summary', by], queryFn: () => api(`/usage/summary?by=${by}`) })
  const policiesQ = useQuery({ queryKey: ['quota-policies'], queryFn: () => api('/quota-policies') })
  const provQ = useQuery({ queryKey: ['providers'], queryFn: () => api('/model-providers') })
  const [period, setPeriod] = useState('month')
  const [limits, setLimits] = useState({ max_tokens: '', max_runs: '' })
  const [msg, setMsg] = useState(''); const [err, setErr] = useState('')

  const t = totalsQ.data?.totals || {}
  const pu = totalsQ.data?.pu_equivalent || 0
  const policies = listOf(policiesQ.data)
  const savePolicy = async () => {
    setErr(''); setMsg('')
    const lim = {}
    if (limits.max_tokens !== '' && Number(limits.max_tokens) > 0) lim.max_tokens = Number(limits.max_tokens)
    if (limits.max_runs !== '' && Number(limits.max_runs) > 0) lim.max_runs = Number(limits.max_runs)
    if (Object.keys(lim).length === 0) { setErr('请至少填写一个大于 0 的限额'); return }
    try {
      await api('/quota-policies', { method: 'PUT', body: { scope: 'tenant', period, limits: lim } })
      setMsg('配额策略已保存并立即生效')
      qc.invalidateQueries({ queryKey: ['quota-policies'] })
    } catch (e) { setErr(e.message) }
  }

  const providers = listOf(provQ.data)

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>计费资源</h1>
          <p>用量与配额：PU 等价 = Token/1000 + 工具调用×2 + 步骤；租户配额在创建运行时强制校验（超额返回 E_QUOTA_EXCEEDED）。</p>
        </div>
      </div>

      <div className="grid grid-4">
        <div className="stat"><div className="label"><Icon name="models" size={14} />模型 Token 用量</div><div className="value">{fmtNum(t.model_tokens)}</div></div>
        <div className="stat"><div className="label"><Icon name="tools" size={14} />工具调用</div><div className="value">{fmtNum(t.tool_calls)}</div></div>
        <div className="stat"><div className="label"><Icon name="runs" size={14} />执行步骤</div><div className="value">{fmtNum(t.steps)}</div></div>
        <div className="stat"><div className="label"><Icon name="billing" size={14} />PU 等价用量</div><div className="value">{fmtNum(pu)}</div></div>
      </div>

      <div className="grid grid-2">
        <div className="card">
          <div className="row-between" style={{ marginBottom: 10 }}>
            <div className="card-title" style={{ margin: 0 }}>用量明细</div>
            <Select className="input" style={{ width: 140, height: 28 }} value={by} onChange={(e) => setBy(e.target.value)}>
              <option value="kind">按类型</option><option value="space">按空间</option><option value="app">按应用</option><option value="model">按模型</option><option value="user">按用户</option><option value="day">按日期</option>
            </Select>
          </div>
          {listOf(summaryQ.data).length === 0 ? <div className="empty">暂无用量数据</div> : (
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>维度</th><th>类型</th><th>数量</th><th>记录数</th></tr></thead>
                <tbody>
                  {listOf(summaryQ.data).map((r, i) => (
                    <tr key={i}><td className="mono small">{r.key || '-'}</td><td><Badge tone="muted">{r.kind}</Badge></td><td className="fw600">{fmtNum(r.qty)}</td><td className="small muted">{r.entries}</td></tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>

        <div className="stack">
          <div className="card">
            <div className="card-title">租户配额策略</div>
            {msg && <Alert kind="ok">{msg}</Alert>}{err && <Alert kind="error">{err}</Alert>}
            <div className="table-wrap" style={{ marginBottom: 12 }}>
              <table className="table">
                <thead><tr><th>作用域</th><th>周期</th><th>限额</th><th>创建时间</th></tr></thead>
                <tbody>
                  {policies.map((p) => (
                    <tr key={p.id}>
                      <td><Badge tone="info">{p.scope}</Badge></td>
                      <td>{PERIOD_LABEL[p.period] || p.period}</td>
                      <td className="mono small">{JSON.stringify(p.limits)}</td>
                      <td className="small muted">{fmtTime(p.created_at)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {policies.length === 0 && <div className="empty">尚未设置配额策略（当前不限量）</div>}
            </div>
            <div className="section-title">新增 / 更新月度或日度限额</div>
            <div className="form-row">
              <Field label="周期"><Select className="input" value={period} onChange={(e) => setPeriod(e.target.value)}><option value="month">按月</option><option value="day">按日</option></Select></Field>
              <Field label="Token 上限（max_tokens）"><input className="input" type="number" value={limits.max_tokens} onChange={(e) => setLimits({ ...limits, max_tokens: e.target.value })} placeholder="如 5000000" /></Field>
              <Field label="运行次数上限（max_runs）"><input className="input" type="number" value={limits.max_runs} onChange={(e) => setLimits({ ...limits, max_runs: e.target.value })} placeholder="如 10000" /></Field>
            </div>
            <div className="row" style={{ marginTop: 12 }}>
              <button className="btn btn-primary" onClick={savePolicy}>保存配额策略</button>
              <span className="small muted">保存后新建运行立即校验；模型 Token 超限时模型调用返回 E_QUOTA_EXCEEDED</span>
            </div>
          </div>

          <div className="card">
            <div className="card-title">模型限频（RPM）</div>
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>模型</th><th>类型</th><th>RPM 限制</th><th>状态</th></tr></thead>
                <tbody>
                  {providers.map((p) => (
                    <tr key={p.id}>
                      <td><b>{p.key}</b><div className="cell-sub">{p.name}</div></td>
                      <td><Badge tone="muted">{p.model_type}</Badge></td>
                      <td className="mono small">{p.rate_limits?.rpm ? `${p.rate_limits.rpm} RPM` : '不限'}</td>
                      <td><Badge tone={p.status === 'active' ? 'ok' : 'muted'}>{p.status}</Badge></td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {providers.length === 0 && <div className="empty">暂无模型配置</div>}
            </div>
            <div className="small muted" style={{ marginTop: 8 }}>限频由 Valkey 固定窗口计数（多实例共享），缓存不可用时自动回退进程内计数。</div>
          </div>
        </div>
      </div>
    </div>
  )
}
