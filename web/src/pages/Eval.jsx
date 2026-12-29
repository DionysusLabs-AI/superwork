import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, listOf } from '../api'
import { Alert, Badge, Field, Json, StatusBadge, toast, Select } from '../ui'

export default function Eval() {
  const qc = useQueryClient()
  const sets = useQuery({ queryKey: ['eval-sets'], queryFn: () => api('/eval-sets') })
  const evaluators = useQuery({ queryKey: ['evaluators'], queryFn: () => api('/evaluators') })
  const tasks = useQuery({ queryKey: ['eval-tasks'], queryFn: () => api('/eval-tasks'), refetchInterval: 4000 })
  const callables = useQuery({ queryKey: ['callables', 'all'], queryFn: async () => [...listOf((await api('/callables?kind=workflow')).items), ...listOf((await api('/callables?kind=agent')).items)] })
  const [setForm, setSetForm] = useState({ name: '', description: '', cases: '[\n  {"input": {"input": "查询订单 SO-1001"}, "assertions": [{"type": "contains", "value": "SO-1001"}]}\n]' })
  const [evForm, setEvForm] = useState({ name: '', kind: 'rule', config: '{"assertions":[{"type":"latency_lt","value":5000}]}' })
  const [taskForm, setTaskForm] = useState({ name: '', set_id: '', target_callable_ref: '' })
  const [result, setResult] = useState(null)
  const [err, setErr] = useState('')

  const createSet = async () => {
    setErr('')
    try {
      const cases = JSON.parse(setForm.cases || '[]')
      await api('/eval-sets', { method: 'POST', body: { name: setForm.name, description: setForm.description, cases } })
      toast('评测集已创建'); setSetForm({ ...setForm, name: '', description: '' }); qc.invalidateQueries({ queryKey: ['eval-sets'] })
    } catch (e) { setErr(e.message) }
  }
  const createEv = async () => {
    setErr('')
    try {
      await api('/evaluators', { method: 'POST', body: { name: evForm.name, kind: evForm.kind, config: JSON.parse(evForm.config || '{}') } })
      toast('评估器已创建'); setEvForm({ ...evForm, name: '' }); qc.invalidateQueries({ queryKey: ['evaluators'] })
    } catch (e) { setErr(e.message) }
  }
  const createTask = async () => {
    setErr('')
    try {
      await api('/eval-tasks', { method: 'POST', body: { ...taskForm } })
      toast('评测任务已创建'); qc.invalidateQueries({ queryKey: ['eval-tasks'] })
    } catch (e) { setErr(e.message) }
  }
  const runTask = async (t) => {
    setErr(''); setResult(null)
    try {
      const r = await api(`/eval-tasks/${t.id}/run`, { method: 'POST' })
      setResult(r); toast('评测完成'); qc.invalidateQueries({ queryKey: ['eval-tasks'] })
    } catch (e) { setErr(e.message) }
  }

  return (
    <div className="stack">
      <div className="page-head"><div><h1>应用评测</h1><p>评测集 + 评估器 + 评测任务：断言驱动，输出通过率、工具成功率与 Badcase（可下钻 run trace）。</p></div></div>
      {err && <Alert kind="error">{err}</Alert>}

      <div className="grid grid-2">
        <div className="card">
          <div className="card-title">新建评测集</div>
          <Field label="名称"><input className="input" value={setForm.name} onChange={(e) => setSetForm({ ...setForm, name: e.target.value })} /></Field>
          <Field label="描述"><input className="input" value={setForm.description} onChange={(e) => setSetForm({ ...setForm, description: e.target.value })} /></Field>
          <Field label="用例（JSON 数组）" hint='支持断言类型：contains / not_contains / equals / json_path_equals / cited_doc / tool_called / tool_sequence（按顺序调用，如 "builtin://knowledge_search,agent://x"）/ no_forbidden_tool / latency_lt / llm_judge'>
            <textarea className="input mono" rows={7} value={setForm.cases} onChange={(e) => setSetForm({ ...setForm, cases: e.target.value })} />
          </Field>
          <button className="btn btn-primary" onClick={createSet}>创建评测集</button>
          <div style={{ marginTop: 12 }}>
            {listOf(sets.data).map((s) => <div key={s.id} className="row-between" style={{ padding: '4px 0' }}><span><b>{s.name}</b> <span className="small muted">· {s.case_count} 用例</span></span><span className="mono small muted">{String(s.id).slice(0, 8)}</span></div>)}
          </div>
        </div>

        <div className="card">
          <div className="card-title">新建评估器</div>
          <Field label="名称"><input className="input" value={evForm.name} onChange={(e) => setEvForm({ ...evForm, name: e.target.value })} /></Field>
          <Field label="类型"><Select className="input" value={evForm.kind} onChange={(e) => setEvForm({ ...evForm, kind: e.target.value })}><option value="rule">规则（rule）</option><option value="llm_judge">LLM 裁判（llm_judge）</option><option value="retrieval">检索（retrieval）</option></Select></Field>
          <Field label="配置（JSON，可带额外 assertions）"><textarea className="input mono" rows={5} value={evForm.config} onChange={(e) => setEvForm({ ...evForm, config: e.target.value })} /></Field>
          <button className="btn btn-primary" onClick={createEv}>创建评估器</button>
          <div style={{ marginTop: 12 }}>
            {listOf(evaluators.data).map((e) => <div key={e.id} className="row-between" style={{ padding: '4px 0' }}><span><b>{e.name}</b> <Badge tone="info">{e.kind}</Badge></span><span className="small muted">v{e.version}</span></div>)}
          </div>
        </div>
      </div>

      <div className="card">
        <div className="card-title">新建评测任务</div>
        <div className="form-row">
          <Field label="任务名称"><input className="input" value={taskForm.name} onChange={(e) => setTaskForm({ ...taskForm, name: e.target.value })} /></Field>
          <Field label="评测集">
            <Select className="input" value={taskForm.set_id} onChange={(e) => setTaskForm({ ...taskForm, set_id: e.target.value })}>
              <option value="">请选择</option>
              {listOf(sets.data).map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
            </Select>
          </Field>
          <Field label="目标 callable">
            <Select className="input" value={taskForm.target_callable_ref} onChange={(e) => setTaskForm({ ...taskForm, target_callable_ref: e.target.value })}>
              <option value="">选择模型/工作流/Agent</option>
              {listOf(callables.data).map((c) => <option key={c.id} value={c.ref}>{c.ref}（v{c.current_version}）</option>)}
            </Select>
          </Field>
          <div style={{ display: 'flex', alignItems: 'flex-end' }}><button className="btn btn-primary" onClick={createTask}>创建任务</button></div>
        </div>
        <div className="table-wrap" style={{ marginTop: 10 }}>
          <table className="table">
            <thead><tr><th>任务</th><th>状态</th><th>通过率</th><th>工具成功率</th><th>平均耗时</th><th></th></tr></thead>
            <tbody>
              {listOf(tasks.data).map((t) => {
                let sum = {}
                try { sum = typeof t.summary === 'string' ? JSON.parse(t.summary) : (t.summary || {}) } catch {}
                return (
                  <tr key={t.id}>
                    <td><b>{t.name}</b><div className="small muted mono">{String(t.id).slice(0, 8)}</div></td>
                    <td><StatusBadge status={t.status} /></td>
                    <td>{sum.total ? `${Math.round((sum.pass_rate || 0) * 100)}%（${sum.passed}/${sum.total}）` : '-'}</td>
                    <td>{sum.total ? `${Math.round((sum.tool_success_rate || 0) * 100)}%` : '-'}</td>
                    <td>{sum.avg_latency_ms ? `${sum.avg_latency_ms} ms` : '-'}</td>
                    <td><button className="btn btn-sm btn-primary" onClick={() => runTask(t)}>运行</button></td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      </div>

      {result && (
        <div className="card">
          <div className="card-title">评测结果</div>
          <div className="grid grid-4">
            <div className="stat"><div className="label">通过率</div><div className="value">{Math.round((result.summary.pass_rate || 0) * 100)}%</div></div>
            <div className="stat"><div className="label">通过 / 总数</div><div className="value">{result.summary.passed}/{result.summary.total}</div></div>
            <div className="stat"><div className="label">工具成功率</div><div className="value">{Math.round((result.summary.tool_success_rate || 0) * 100)}%</div></div>
            <div className="stat"><div className="label">平均耗时</div><div className="value">{result.summary.avg_latency_ms}<span style={{ fontSize: 14 }}> ms</span></div></div>
          </div>
          {result.summary.badcases?.length > 0 && (
            <div style={{ marginTop: 14 }}>
              <div className="card-title">Badcase（{result.summary.badcases.length}）</div>
              {result.summary.badcases.map((b, i) => (
                <div key={i} className="card" style={{ padding: 12, marginBottom: 8 }}>
                  <div className="row-between"><b>用例 {String(b.case_id).slice(0, 8)}</b><Link to={`/runs/${b.run_id}`}>查看 run trace</Link></div>
                  <div className="small" style={{ color: 'var(--danger)', marginTop: 4 }}>{b.failures?.join('；')}</div>
                  <div className="small muted" style={{ marginTop: 4 }}>输出：{String(b.output || '').slice(0, 200)}</div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
