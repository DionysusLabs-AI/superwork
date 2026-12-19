import { useCallback, useEffect, useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useParams } from 'react-router-dom'
import { ReactFlow, Background, Controls, MiniMap, useNodesState, useEdgesState, addEdge, MarkerType } from '@xyflow/react'
import '@xyflow/react/dist/style.css'
import { api, listOf, waitRun } from '../api'
import { Alert, Badge, Field, Json, JsonEditor, toast } from '../ui'
import Icon from '../icons'

const GROUP_COLOR = {
  start: '#0f9f6e', end: '#64748b', llm: '#2563eb', llm_intent: '#2563eb', llm_qa: '#2563eb', llm_tag: '#2563eb', param_extract: '#7c3aed',
  human_input: '#d97706', conditions: '#dc2626', condition: '#dc2626', tool: '#0891b2', workflow: '#0891b2', agent: '#0891b2',
  knowledge_retrieve: '#0f766e', http: '#64748b', code: '#64748b', reply: '#0f9f6e', loop: '#9333ea', batch: '#9333ea',
}
// 常用节点：80% 场景够用；其余在「全部节点」里按需展开
const COMMON_TYPES = ['start', 'llm', 'knowledge_retrieve', 'tool', 'condition', 'human_input', 'reply', 'code', 'end']

function nodeColor(t) { return GROUP_COLOR[t] || '#475569' }

const PY_SAMPLE = `import sys, json
ctx = json.load(sys.stdin)
# 输入来自「输入 JSON」：可用 {{节点.字段}} 引用上游结果
total = sum(ctx.get("items", []))
print(json.dumps({"total": total, "count": len(ctx.get("items", []))}, ensure_ascii=False))`

export default function WorkflowEditor() {
  const { id } = useParams()
  const qc = useQueryClient()
  const callQ = useQuery({ queryKey: ['callable', id], queryFn: () => api(`/callables/${id}`) })
  const typesQ = useQuery({ queryKey: ['node-types'], queryFn: () => api('/workflow-node-types') })
  const meQ = useQuery({ queryKey: ['me'], queryFn: () => api('/auth/me') })
  const caps = meQ.data?.capabilities || {}
  const pro = !!(caps.pro_mode_allowed && caps.pro_mode)
  const [nodes, setNodes, onNodesChange] = useNodesState([])
  const [edges, setEdges, onEdgesChange] = useEdgesState([])
  const [selected, setSelected] = useState(null)
  const [loaded, setLoaded] = useState(false)
  const [msg, setMsg] = useState('')
  const [err, setErr] = useState('')
  const [showAll, setShowAll] = useState(false)
  useEffect(() => { if (pro) setShowAll(true) }, [pro])
  const [runInput, setRunInput] = useState('{\n  "input": "试用流程"\n}')
  const [runResult, setRunResult] = useState(null)
  const [running, setRunning] = useState(false)

  useEffect(() => {
    if (!callQ.data || loaded) return
    const { callable, versions } = callQ.data
    const latest = versions?.[0]
    const spec = latest?.spec || {}
    const ns = (spec.nodes || []).map((n, i) => ({
      id: n.id, type: 'default', position: n.position || { x: 280 + (i % 3) * 260, y: 60 + Math.floor(i / 3) * 150 },
      data: { label: `${n.name || n.type}\n[${n.type}]`, name: n.name || '', ntype: n.type, config: n.config || {} },
      style: { borderLeft: `6px solid ${nodeColor(n.type)}`, borderRadius: 8, fontSize: 13, padding: 8, minWidth: 150 },
    }))
    if (ns.length === 0) {
      ns.push({ id: 'start', type: 'default', position: { x: 60, y: 80 }, data: { label: '开始\n[start]', name: '开始', ntype: 'start', config: {} }, style: { borderLeft: '6px solid #0f9f6e', borderRadius: 8, padding: 8 } })
      ns.push({ id: 'end', type: 'default', position: { x: 460, y: 80 }, data: { label: '结束\n[end]', name: '结束', ntype: 'end', config: {} }, style: { borderLeft: '6px solid #64748b', borderRadius: 8, padding: 8 } })
    }
    const es = (spec.edges || []).map((e, i) => ({ id: `e${i}-${e.source}-${e.target}`, source: e.source, target: e.target, sourceHandle: e.source_handle || undefined, markerEnd: { type: MarkerType.ArrowClosed } }))
    setNodes(ns); setEdges(es); setLoaded(true)
  }, [callQ.data, loaded, setNodes, setEdges])

  const onConnect = useCallback((params) => {
    setEdges((eds) => addEdge({ ...params, markerEnd: { type: MarkerType.ArrowClosed } }, eds))
  }, [setEdges])

  const addNode = (nt) => {
    const n = { id: `${nt.type}_${Date.now().toString(36)}`, type: 'default', position: { x: 120 + Math.random() * 300, y: 80 + Math.random() * 260 }, data: { label: `${nt.name}\n[${nt.type}]`, name: nt.name, ntype: nt.type, config: {} }, style: { borderLeft: `6px solid ${nodeColor(nt.type)}`, borderRadius: 8, fontSize: 13, padding: 8, minWidth: 150 } }
    setNodes((ns) => [...ns, n])
  }

  const buildSpec = () => {
    const spec = {
      nodes: nodes.map((n) => ({ id: n.id, type: n.data.ntype, name: n.data.name, config: n.data.config || {}, position: n.position })),
      edges: edges.map((e) => ({ source: e.source, target: e.target, ...(e.sourceHandle ? { source_handle: e.sourceHandle } : {}) })),
    }
    if (selected) {
      // selected edits are applied immediately to node data, nothing extra needed
    }
    return spec
  }

  const saveVersion = async (publish) => {
    setErr(''); setMsg('')
    try {
      const spec = buildSpec()
      await api(`/callables/${id}/versions`, { method: 'POST', body: { spec, publish } })
      setMsg(publish ? '已保存并发布新版本' : '已保存为草稿版本')
      qc.invalidateQueries({ queryKey: ['callable', id] })
      qc.invalidateQueries({ queryKey: ['callables', 'workflow'] })
    } catch (e) { setErr(e.message) }
  }

  const updateSelected = (patch) => {
    if (!selected) return
    setNodes((ns) => ns.map((n) => n.id === selected ? {
      ...n,
      data: { ...n.data, ...patch },
      style: { ...n.style, borderLeft: `6px solid ${nodeColor(patch.ntype || n.data.ntype)}` },
    } : n))
  }

  const deleteSelected = () => {
    if (!selected) return
    setNodes((ns) => ns.filter((n) => n.id !== selected))
    setEdges((es) => es.filter((e) => e.source !== selected && e.target !== selected))
    setSelected(null)
  }

  const debugRun = async () => {
    setErr(''); setRunResult(null); setRunning(true)
    try {
      const input = JSON.parse(runInput || '{}')
      const c = callQ.data.callable
      const run = await api('/runs', { method: 'POST', body: { callable_ref: c.ref, input } })
      const done = await waitRun(run.id, 45000)
      setRunResult(done)
    } catch (e) { setErr(e.message) } finally { setRunning(false) }
  }

  const allTypes = listOf(typesQ.data)
  const commonTypes = allTypes.filter((t) => COMMON_TYPES.includes(t.type))
  const extraTypes = allTypes.filter((t) => !COMMON_TYPES.includes(t.type))
  const groups = useMemo(() => {
    const g = {}
    for (const it of (showAll ? allTypes : commonTypes)) { (g[it.group] = g[it.group] || []).push(it) }
    return g
  }, [typesQ.data, showAll])

  const selNode = nodes.find((n) => n.id === selected)
  const selCfg = selNode?.data.config || {}
  const isCode = selNode?.data.ntype === 'code'
  const codeMode = selCfg.code || selCfg.language === 'python' ? 'python' : 'expression'
  const setCodeCfg = (patch) => updateSelected({ config: { ...selCfg, ...patch } })

  if (callQ.isLoading) return <div className="muted">加载中...</div>
  if (callQ.error) return <Alert kind="error">{callQ.error.message}</Alert>
  const c = callQ.data.callable
  const published = c.current_version > 0

  return (
    <div className="stack">
      <div className="row-between">
        <div>
          <div className="row">
            <h1 style={{ margin: 0, fontSize: 22 }}>{c.title || c.key}</h1>
            <Badge tone="info">workflow</Badge>
            <Badge tone={published ? 'ok' : 'warn'}>当前发布版本 v{c.current_version}</Badge>
          </div>
          <div className="small muted" style={{ marginTop: 4 }}><span className="mono">{c.ref}</span> · <Link to="/apps">返回应用</Link></div>
        </div>
        <div className="row">
          <button className="btn" onClick={() => saveVersion(false)}>保存草稿版本</button>
          <button className="btn btn-primary" onClick={() => saveVersion(true)}>保存并发布</button>
        </div>
      </div>
      {msg && <Alert kind="ok">{msg}</Alert>}
      {err && <Alert kind="error">{err}</Alert>}

      <div className="wf-layout">
          <div className="wf-panel">
            <div className="row-between" style={{ marginBottom: 8 }}>
              <div className="section-title" style={{ margin: 0 }}>节点面板</div>
              <button className="btn btn-sm btn-ghost" onClick={() => setShowAll((v) => !v)} title="展开或收起全部 21 类节点">
                {showAll ? '常用节点' : `全部 ${allTypes.length} 类`}
              </button>
            </div>
            {Object.entries(groups).map(([gname, items]) => (
              <div key={gname} style={{ marginBottom: 8 }}>
                <div className="small muted" style={{ marginBottom: 3 }}>{gname}</div>
                <div className="palette">
                  {items.map((it) => <button key={it.type} className="btn btn-sm" title={it.type} onClick={() => addNode(it)}>{it.name.split('（')[0]}</button>)}
                </div>
              </div>
            ))}
            {!showAll && extraTypes.length > 0 && (
              <button className="nav-fold" onClick={() => setShowAll(true)} style={{ marginTop: 4 }}>
                <span>更多节点：{extraTypes.map((t) => t.name.split('（')[0]).slice(0, 4).join(' / ')}…</span>
                <Icon name="chevron" size={12} />
              </button>
            )}
          </div>
          <div>
            <div className="canvas-wrap">
              <ReactFlow nodes={nodes} edges={edges} onNodesChange={onNodesChange} onEdgesChange={onEdgesChange} onConnect={onConnect} onNodeClick={(_, n) => setSelected(n.id)} onPaneClick={() => setSelected(null)} fitView>
                <Background /><Controls /><MiniMap style={{ width: 130, height: 84 }} />
              </ReactFlow>
            </div>
          </div>
          <div className="wf-panel wf-config">
            <div className="section-title">节点配置</div>
            {!selNode ? <div className="small muted">点击画布节点进行编辑。拖拽节点调整位置，从节点边缘拖到另一节点连线。</div> : (
              <div className="stack" style={{ gap: 10 }}>
                <Field label="节点 ID"><input className="input" value={selNode.id} disabled /></Field>
                <Field label="名称"><input className="input" value={selNode.data.name || ''} onChange={(e) => updateSelected({ name: e.target.value })} /></Field>
                <Field label="类型">
                  <select className="input" value={selNode.data.ntype} onChange={(e) => updateSelected({ ntype: e.target.value })}>
                    {allTypes.map((t) => <option key={t.type} value={t.type}>{t.type} · {t.name.split('（')[0]}</option>)}
                  </select>
                </Field>
                {isCode ? (
                  <>
                    <Field label="执行方式" hint="Python 代码在隔离沙箱执行（需专业模式 + 管理员开启代码执行）；表达式为旧版纯算术">
                      <select className="input" value={codeMode} onChange={(e) => {
                        if (e.target.value === 'python') setCodeCfg({ language: 'python', code: selCfg.code || '', output_mode: selCfg.output_mode || 'json' })
                        else setCodeCfg({ language: '', code: '', enabled: true, expression: selCfg.expression || '' })
                      }}>
                        <option value="python">Python 代码（隔离沙箱）</option>
                        <option value="expression">表达式（纯算术，旧版）</option>
                      </select>
                    </Field>
                    {codeMode === 'python' ? (
                      <>
                        <Field label="Python 代码" hint="从 stdin 读取 JSON 输入，向 stdout 打印 JSON（output_mode=json 时自动合并到节点输出）；写入 out/ 目录的文件作为产物保存">
                          <textarea className="input mono" rows={12} value={selCfg.code || ''} onChange={(e) => setCodeCfg({ language: 'python', code: e.target.value })} placeholder={PY_SAMPLE} />
                        </Field>
                        <Field label="输入 JSON（可用 {{节点.字段}}）" hint="默认传入上游完整上下文">
                          <JsonEditor key={`in-${selNode.id}`} value={selCfg.input ?? {}} rows={4} onChange={(v) => setCodeCfg({ input: v ?? {} })} />
                        </Field>
                        <div className="form-row">
                          <Field label="超时 (ms)" hint="上限 30000"><input className="input" type="number" min="1000" max="30000" value={selCfg.timeout_ms || 10000} onChange={(e) => setCodeCfg({ timeout_ms: Number(e.target.value) || 10000 })} /></Field>
                          <Field label="输出解析"><select className="input" value={selCfg.output_mode || 'json'} onChange={(e) => setCodeCfg({ output_mode: e.target.value })}><option value="json">JSON（合并到输出）</option><option value="text">纯文本</option></select></Field>
                        </div>
                      </>
                    ) : (
                      <>
                        <Field label="表达式" hint="例如 {{price}} * {{qty}}"><input className="input mono" value={selCfg.expression || ''} onChange={(e) => setCodeCfg({ expression: e.target.value, enabled: true })} /></Field>
                        <label className="checkbox"><input type="checkbox" checked={!!selCfg.enabled} onChange={(e) => setCodeCfg({ enabled: e.target.checked })} />启用表达式节点</label>
                      </>
                    )}
                    <details className="tech-details">
                      <summary>原始 config（JSON）</summary>
                      <div style={{ marginTop: 8 }}><JsonEditor key={`raw-${selNode.id}-${selNode.data.ntype}`} value={selCfg} rows={8} onChange={(v) => updateSelected({ config: v || {} })} /></div>
                    </details>
                  </>
                ) : (
                  <Field label="config（JSON）" hint="支持 {{节点.字段}} 变量引用；条件节点表达式示例：{{intent}} == &quot;refund&quot;">
                    <JsonEditor key={selNode.id + selNode.data.ntype} value={selCfg} rows={12} onChange={(v) => updateSelected({ config: v || {} })} />
                  </Field>
                )}
                <button className="btn btn-danger btn-sm" onClick={deleteSelected}>删除节点</button>
              </div>
            )}
          </div>
      </div>

      <div className="grid grid-2">
        <div className="card">
          <div className="card-title">试运行</div>
          <Field label="输入（JSON）"><textarea className="input mono" rows={4} value={runInput} onChange={(e) => setRunInput(e.target.value)} /></Field>
          <button className="btn btn-primary" onClick={debugRun} disabled={running}>{running ? '运行中...' : '试运行流程'}</button>
          {runResult && (
            <div style={{ marginTop: 12 }}>
              <div className="row"><Badge tone={runResult.status === 'succeeded' ? 'ok' : 'warn'}>{runResult.status}</Badge><Link to={`/runs/${runResult.id}`}>查看事件流</Link></div>
              <div style={{ marginTop: 8 }}><Json key={JSON.stringify(runResult)} value={runResult.output || runResult.error || {}} light /></div>
            </div>
          )}
        </div>
        <div className="card">
          <div className="card-title">节点配置速查</div>
          <div className="small" style={{ lineHeight: 1.9 }}>
            <div><b>llm</b>：{`{prompt, system, model, json, output_schema}`}</div>
            <div><b>llm_intent / llm_qa / llm_tag</b>：{`{prompt, intents / dataset_ids, top_k}`}</div>
            <div><b>param_extract</b>：{`{prompt, schema:{...}}`}</div>
            <div><b>human_input</b>：{`{kind:"text|options|file", prompt, options:[]}`}</div>
            <div><b>tool / workflow / agent</b>：{`{ref:"tool://erp.query", args:{...}}`}</div>
            <div><b>condition</b>：{`{expression:'{{intent}} == "退款"'}`}（连线 source_handle 填 true/false）</div>
            <div><b>reply</b>：{`{text:"答复 {{llm.text}}"}`}</div>
            <div><b>loop / batch</b>：{`{over:"{{node.items}}", workflow:"workflow://x", max:50}`}</div>
            <div><b>http</b>：{`{url, method, headers, body}`}（仅白名单域名）</div>
            <div><b>code（Python）</b>：{`{language:"python", code:"...", input:{}, timeout_ms:10000, output_mode:"json"}`}</div>
            <div><b>code（表达式）</b>：{`{enabled:true, expression:"1+2"}`}（旧版纯算术）</div>
            <div><b>end</b>：{`{outputs:{reply:"{{reply.reply}}"}}`}</div>
          </div>
        </div>
      </div>
    </div>
  )
}
