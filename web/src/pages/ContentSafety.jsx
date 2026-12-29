import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api, fmtTime, listOf } from '../api'
import { Alert, Badge, Field, StatusBadge, toast, Select } from '../ui'
import Icon from '../icons'

const ACTIONS = { block: ['拦截', 'danger'], mask: ['脱敏', 'warn'], audit: ['仅审计', 'info'] }

export default function ContentSafety() {
  const qc = useQueryClient()
  const wordsQ = useQuery({ queryKey: ['safety-words'], queryFn: () => api('/safety/words') })
  const [form, setForm] = useState({ word: '', category: 'general', action: 'block' })
  const [test, setTest] = useState('')
  const [testRes, setTestRes] = useState(null)
  const [err, setErr] = useState('')

  const add = async () => {
    setErr('')
    if (!form.word.trim()) { setErr('请输入敏感词'); return }
    try {
      await api('/safety/words', { method: 'POST', body: form })
      setForm({ word: '', category: form.category, action: form.action })
      qc.invalidateQueries({ queryKey: ['safety-words'] })
      toast('敏感词已保存')
    } catch (e) { setErr(e.message) }
  }
  const del = async (w) => {
    if (!confirm(`确认删除敏感词「${w.word}」？`)) return
    try { await api(`/safety/words/${w.id}`, { method: 'DELETE' }); qc.invalidateQueries({ queryKey: ['safety-words'] }); toast('已删除') } catch (e) { toast(e.message, 'error') }
  }
  const check = async () => {
    try { setTestRes(await api('/safety/check', { method: 'POST', body: { text: test } })) } catch (e) { toast(e.message, 'error') }
  }

  const words = listOf(wordsQ.data)
  const count = (a) => words.filter((w) => w.action === a).length

  return (
    <div>
      <div className="page-head">
        <div>
          <h1>内容安全</h1>
          <p>离线敏感词库，无外网依赖：对模型输入与输出双向生效。拦截（block）直接阻断并返回 E_SAFETY_BLOCKED；脱敏（mask）替换为 *；仅审计（audit）记录不改写。</p>
        </div>
      </div>

      <div className="grid grid-4">
        <div className="stat"><div className="label"><Icon name="safety" size={14} />敏感词总数</div><div className="value">{words.length}</div></div>
        <div className="stat"><div className="label">拦截 block</div><div className="value" style={{ color: 'var(--danger)' }}>{count('block')}</div></div>
        <div className="stat"><div className="label">脱敏 mask</div><div className="value" style={{ color: 'var(--warning)' }}>{count('mask')}</div></div>
        <div className="stat"><div className="label">仅审计 audit</div><div className="value" style={{ color: 'var(--brand)' }}>{count('audit')}</div></div>
      </div>

      <div className="grid grid-2" style={{ marginTop: 16 }}>
        <div className="card">
          <div className="card-title">敏感词库</div>
          {err && <Alert kind="error">{err}</Alert>}
          <div className="row" style={{ alignItems: 'flex-end', marginBottom: 14 }}>
            <div style={{ flex: 2, minWidth: 160 }}><Field label="敏感词"><input className="input" value={form.word} onChange={(e) => setForm({ ...form, word: e.target.value })} placeholder="如 机密项目代号" onKeyDown={(e) => e.key === 'Enter' && add()} /></Field></div>
            <div style={{ flex: 1, minWidth: 110 }}><Field label="分类">
              <Select className="input" value={form.category} onChange={(e) => setForm({ ...form, category: e.target.value })}>
                <option value="general">通用</option><option value="political">涉政</option><option value="porn">涉黄</option><option value="violence">暴恐</option><option value="ad">广告</option><option value="custom">自定义</option>
              </Select>
            </Field></div>
            <div style={{ flex: 1, minWidth: 110 }}><Field label="处置动作">
              <Select className="input" value={form.action} onChange={(e) => setForm({ ...form, action: e.target.value })}>
                <option value="block">拦截 block</option><option value="mask">脱敏 mask</option><option value="audit">仅审计 audit</option>
              </Select>
            </Field></div>
            <button className="btn btn-primary" onClick={add} style={{ marginBottom: 14 }}>添加敏感词</button>
          </div>
          {words.length === 0 ? <div className="empty">暂无敏感词策略；未配置时内容安全放行全部文本</div> : (
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>敏感词</th><th>分类</th><th>动作</th><th>创建时间</th><th></th></tr></thead>
                <tbody>
                  {words.map((w) => (
                    <tr key={w.id}>
                      <td><b>{w.word}</b></td><td><Badge tone="muted">{w.category}</Badge></td>
                      <td><Badge tone={ACTIONS[w.action]?.[1] || 'muted'}>{ACTIONS[w.action]?.[0] || w.action}</Badge></td>
                      <td className="small muted">{fmtTime(w.created_at)}</td>
                      <td><button className="btn btn-sm btn-danger" onClick={() => del(w)}>删除</button></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>

        <div className="card">
          <div className="card-title">策略测试</div>
          <div className="small muted" style={{ marginBottom: 10 }}>模拟用户输入或模型输出经过内容安全策略后的结果。</div>
          <Field label="待检测文本"><textarea className="input" rows={6} value={test} onChange={(e) => setTest(e.target.value)} placeholder="输入一段文本，例如包含已配置的敏感词" /></Field>
          <button className="btn btn-primary" onClick={check} disabled={!test.trim()}>检测</button>
          {testRes && (
            <div style={{ marginTop: 12 }}>
              {testRes.allowed ? (
                <Alert kind="ok">放行{testRes.masked !== test ? `（已脱敏）` : '（未命中策略）'}{testRes.masked !== test ? `\n输出：${testRes.masked}` : ''}</Alert>
              ) : (
                <Alert kind="error">已拦截 [{testRes.code}]：{testRes.message}</Alert>
              )}
            </div>
          )}
          <div className="divider" style={{ margin: '16px 0' }} />
          <div className="section-title">生效范围</div>
          <div className="small muted" style={{ lineHeight: 22 }}>
            · 模型输入：Agent 循环、Workflow 大模型节点、标准应用对话（经模型网关统一过滤）<br />
            · 模型输出：模型响应内容（block 拦截 / mask 脱敏）<br />
            · 不拦截：工具原始返回值（视为不可信数据处理并受输出 Schema 约束）<br />
            · 配置变更记入审计日志（safety.word.add / delete）
          </div>
        </div>
      </div>
    </div>
  )
}
