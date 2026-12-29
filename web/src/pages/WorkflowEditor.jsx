import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useParams } from 'react-router-dom'
import { ReactFlow, ReactFlowProvider, Background, Controls, MiniMap, Handle, Position, useNodesState, useEdgesState, addEdge, MarkerType, useReactFlow } from '@xyflow/react'
import '@xyflow/react/dist/style.css'
import { api, listOf, waitRun } from '../api'
import { Alert, Badge, Field, JsonEditor, Select } from '../ui'
import Icon from '../icons'

// 节点元数据（图标 / 配色 / 描述），与后端 workflow.NodeTypes 的 21 类节点对齐
const NODE_META = {
  start: { label: '开始', icon: 'start', color: '#0f9f6e', bg: '#e8f8f2', desc: '流程入口，接收运行输入参数' },
  end: { label: '结束', icon: 'end', color: '#64748b', bg: '#eef2f7', desc: '流程出口，按配置汇总输出' },
  llm: { label: '大模型', icon: 'llm', color: '#2563eb', bg: '#eaf1ff', desc: '调用大模型生成文本或结构化 JSON' },
  llm_intent: { label: '意图识别', icon: 'branch', color: '#2563eb', bg: '#eaf1ff', desc: '从候选意图中识别用户意图' },
  llm_qa: { label: '知识问答', icon: 'retrieve', color: '#0f766e', bg: '#e6f6f2', desc: '检索知识库并生成带引用的回答' },
  llm_tag: { label: '标签提取', icon: 'filter', color: '#2563eb', bg: '#eaf1ff', desc: '从候选标签中提取内容标签' },
  param_extract: { label: '参数提取', icon: 'edit', color: '#7c3aed', bg: '#f2eeff', desc: '按 JSON Schema 从文本中抽取结构化参数' },
  human_input: { label: '人工交互', icon: 'human', color: '#d97706', bg: '#fff1e9', desc: '暂停流程，等待人工输入 / 选择 / 上传文件' },
  knowledge_retrieve: { label: '知识检索', icon: 'retrieve', color: '#0f766e', bg: '#e6f6f2', desc: '从知识库检索相关片段（可混合 / 向量 / 关键词）' },
  tool: { label: '连接器与工具', icon: 'tool', color: '#0891b2', bg: '#e6f7fb', desc: '调用已接入的工具 / OpenAPI / MCP' },
  workflow: { label: '工作流', icon: 'workflow', color: '#0891b2', bg: '#e6f7fb', desc: '调用另一个已发布工作流' },
  agent: { label: 'Agent', icon: 'agents', color: '#0891b2', bg: '#e6f7fb', desc: '调用已发布 Agent 完成子任务' },
  http: { label: 'HTTP 请求', icon: 'http', color: '#64748b', bg: '#eef2f7', desc: '向白名单内网地址发起 HTTP 请求' },
  code: { label: '代码', icon: 'code', color: '#475569', bg: '#eef2f7', desc: 'Python 隔离沙箱或纯算术表达式' },
  condition: { label: '条件判断', icon: 'branch', color: '#dc2626', bg: '#fff0ed', desc: '按表达式结果走「是 / 否」分支' },
  reply: { label: '回复', icon: 'reply', color: '#0f9f6e', bg: '#e8f8f2', desc: '向用户输出回复文本，支持变量引用' },
  variable_aggregate: { label: '变量聚合', icon: 'variable', color: '#7c3aed', bg: '#f2eeff', desc: '把多个变量聚合为数组 / 拼接 / 取第一个' },
  variable_assign: { label: '变量赋值', icon: 'variable', color: '#7c3aed', bg: '#f2eeff', desc: '批量给变量赋值' },
  variable_transform: { label: '变量转换', icon: 'variable', color: '#7c3aed', bg: '#f2eeff', desc: '把变量转换为字符串 / 数字 / JSON 等' },
  message_queue: { label: '消息队列', icon: 'queue', color: '#64748b', bg: '#eef2f7', desc: '向队列主题投递消息事件' },
  database: { label: '数据库', icon: 'database', color: '#64748b', bg: '#eef2f7', desc: '只读查询（需管理员开启）' },
  loop: { label: '循环', icon: 'loop', color: '#9333ea', bg: '#f5edff', desc: '遍历列表并逐项调用子工作流' },
  batch: { label: '批处理', icon: 'loop', color: '#9333ea', bg: '#f5edff', desc: '批量处理列表（上限 50 / 可配）' },
}
const COMMON_TYPES = ['llm', 'knowledge_retrieve', 'tool', 'condition', 'human_input', 'param_extract', 'reply', 'code']

const OUTPUT_HINTS = {
  start: ['输入参数（原样透传）'],
  end: ['outputs（按配置解析）'],
  llm: ['text', 'content', '（JSON 模式下的 schema 字段）'],
  llm_intent: ['intent', 'text'],
  llm_qa: ['answer', 'text', 'citations'],
  llm_tag: ['tags', 'text'],
  param_extract: ['schema 字段', 'text'],
  knowledge_retrieve: ['hits', 'query', 'count'],
  tool: ['工具返回结果'],
  workflow: ['子工作流输出'],
  agent: ['Agent 输出'],
  http: ['status', 'body'],
  code: ['value / Python stdout JSON'],
  condition: ['result', 'branch（true / false）'],
  reply: ['reply', 'content', 'text'],
  human_input: ['value'],
  variable_aggregate: ['value', 'items'],
  variable_assign: ['各赋值变量'],
  variable_transform: ['value'],
  message_queue: ['queued', 'topic'],
  database: ['rows', 'count'],
  loop: ['items', 'count'],
  batch: ['items', 'count'],
}

const PY_SAMPLE = `import sys, json
ctx = json.load(sys.stdin)
# 输入来自「输入 JSON」：可用 {{节点.字段}} 引用上游结果
total = sum(ctx.get("items", []))
print(json.dumps({"total": total, "count": len(ctx.get("items", []))}, ensure_ascii=False))`

function metaOf(type) {
  return NODE_META[type] || { label: type, icon: 'settings', color: '#475569', bg: '#eef2f7', desc: '' }
}

function nodeSummary(ntype, cfg = {}) {
  const c = cfg || {}
  const trunc = (s, n = 34) => { s = String(s || ''); return s.length > n ? s.slice(0, n) + '…' : s }
  switch (ntype) {
    case 'start': return Object.keys(c.defaults || {}).length ? `默认参数: ${Object.keys(c.defaults).join(', ')}` : '输入: input'
    case 'end': return Object.keys(c.outputs || {}).length ? `输出: ${Object.keys(c.outputs).join(', ')}` : '输出: reply'
    case 'llm': return trunc(c.prompt || c.system || '使用默认提示词')
    case 'llm_intent': return `意图: ${(c.intents || c.categories || []).join(' / ') || '未设置'}`
    case 'llm_qa': return `数据集 ${(c.dataset_ids || c.knowledge || []).length} 个 · Top ${c.top_k || 6}`
    case 'llm_tag': return `标签: ${(c.tags || c.categories || []).join(' / ') || '未设置'}`
    case 'param_extract': return `字段: ${Object.keys(c.schema?.properties || {}).join(', ') || '未设置 schema'}`
    case 'knowledge_retrieve': return `Top ${c.top_k || 8} · ${c.mode || 'hybrid'}${c.query ? ' · ' + trunc(c.query, 16) : ''}`
    case 'tool': case 'workflow': case 'agent': return c.ref || '未绑定引用'
    case 'http': return `${(c.method || 'GET').toUpperCase()} ${trunc(c.url || '未设置 url')}`
    case 'code': return c.language === 'python' || c.code ? 'Python 隔离沙箱' : (c.expression ? `表达式: ${trunc(c.expression)}` : '表达式（未设置）')
    case 'condition': return trunc(c.expression || c.condition || '未设置条件表达式')
    case 'reply': return trunc(c.text || '未设置回复内容')
    case 'human_input': return `${c.kind || 'text'} · ${trunc(c.prompt || '等待人工输入', 20)}`
    case 'variable_aggregate': return `${c.mode || 'array'} · ${(c.sources || []).length} 个来源`
    case 'variable_assign': return `赋值 ${Object.keys(c.assignments || {}).length} 项`
    case 'variable_transform': return `${c.type || 'string'} · ${trunc(c.value || '', 18)}`
    case 'message_queue': return `topic: ${c.topic || '未设置'}`
    case 'database': return trunc(c.query || '只读 SELECT')
    case 'loop': case 'batch': return `遍历 ${trunc(c.over || '未设置', 16)} · 上限 ${c.max || 50}`
    default: return metaOf(ntype).desc
  }
}

function WfNode({ data, selected }) {
  const meta = metaOf(data.ntype)
  const st = data.runStatus
  const isCond = data.ntype === 'condition'
  return (
    <div className={`wf-node ${selected ? 'selected' : ''} ${st ? 'is-' + st : ''}`}>
      {data.ntype !== 'start' && <Handle type="target" position={Position.Left} className="wf-handle" />}
      <div className="wf-node-head">
        <span className="wf-node-ico" style={{ background: meta.bg, color: meta.color }}><Icon name={meta.icon} size={16} /></span>
        <div className="wf-node-title-wrap">
          <div className="wf-node-title">{data.name || meta.label}</div>
          <div className="wf-node-type">{meta.label}</div>
        </div>
        {st === 'running' && <span className="wf-node-spin" title="运行中" />}
        {st === 'succeeded' && <span className="wf-node-status ok" title="运行成功"><Icon name="check" size={11} /></span>}
        {st === 'failed' && <span className="wf-node-status fail" title="运行失败"><Icon name="close" size={11} /></span>}
      </div>
      <div className="wf-node-summary">{nodeSummary(data.ntype, data.config)}</div>
      {isCond ? (
        <>
          <Handle type="source" id="true" position={Position.Right} className="wf-handle wf-handle-yes" style={{ top: '40%' }} />
          <span className="wf-branch-tag yes">是</span>
          <Handle type="source" id="false" position={Position.Right} className="wf-handle wf-handle-no" style={{ top: '76%' }} />
          <span className="wf-branch-tag no">否</span>
        </>
      ) : data.ntype !== 'end' ? (
        <Handle type="source" position={Position.Right} className="wf-handle" />
      ) : null}
    </div>
  )
}

const nodeTypes = { wf: WfNode }

export default function WorkflowEditor() {
  return <ReactFlowProvider><WorkflowEditorInner /></ReactFlowProvider>
}

function WorkflowEditorInner() {
  const { id } = useParams()
  const qc = useQueryClient()
  const rf = useReactFlow()
  const canvasRef = useRef(null)
  const callQ = useQuery({ queryKey: ['callable', id], queryFn: () => api(`/callables/${id}`) })
  const typesQ = useQuery({ queryKey: ['node-types'], queryFn: () => api('/workflow-node-types') })
  const meQ = useQuery({ queryKey: ['me'], queryFn: () => api('/auth/me') })
  const providersQ = useQuery({ queryKey: ['providers'], queryFn: () => api('/model-providers') })
  const datasetsQ = useQuery({ queryKey: ['datasets'], queryFn: () => api('/datasets') })
  const toolsQ = useQuery({ queryKey: ['tools'], queryFn: () => api('/tools') })
  const wfsQ = useQuery({ queryKey: ['callables', 'workflow'], queryFn: () => api('/callables?kind=workflow') })
  const agentsQ = useQuery({ queryKey: ['callables', 'agent'], queryFn: () => api('/callables?kind=agent') })
  const caps = meQ.data?.capabilities || {}
  const pro = !!(caps.pro_mode_allowed && caps.pro_mode)

  const [nodes, setNodes, onNodesChange] = useNodesState([])
  const [edges, setEdges, onEdgesChange] = useEdgesState([])
  const [selected, setSelected] = useState(null)
  const [loaded, setLoaded] = useState(false)
  const [dirty, setDirty] = useState(false)
  const [savedAt, setSavedAt] = useState('')
  const [msg, setMsg] = useState('')
  const [err, setErr] = useState('')
  const [showAll, setShowAll] = useState(false)
  const [search, setSearch] = useState('')
  const [debugOpen, setDebugOpen] = useState(false)
  const [debugInput, setDebugInput] = useState('{\n  "input": "试用流程"\n}')
  const [debugResult, setDebugResult] = useState(null)
  const [debugRunId, setDebugRunId] = useState('')
  const [debugRunning, setDebugRunning] = useState(false)
  const [debugErr, setDebugErr] = useState('')
  const [runStates, setRunStates] = useState({})

  useEffect(() => { if (pro) setShowAll(true) }, [pro])

  const makeEdge = (params, idx = 0) => {
    const isCond = params.sourceHandle === 'true' || params.sourceHandle === 'false'
    return {
      ...params,
      id: params.id || `e${idx}-${params.source}-${params.target}-${params.sourceHandle || 'out'}`,
      type: 'smoothstep',
      label: isCond ? (params.sourceHandle === 'true' ? '是' : '否') : undefined,
      labelStyle: isCond ? { fontSize: 11, fill: params.sourceHandle === 'true' ? '#0f9f6e' : '#d54941', fontWeight: 600 } : undefined,
      labelBgStyle: isCond ? { fill: '#ffffff' } : undefined,
      style: { stroke: isCond ? (params.sourceHandle === 'true' ? '#34b98a' : '#e8837c') : '#94a3b8', strokeWidth: 1.6 },
      markerEnd: { type: MarkerType.ArrowClosed, color: isCond ? (params.sourceHandle === 'true' ? '#34b98a' : '#e8837c') : '#94a3b8' },
    }
  }

  useEffect(() => {
    if (!callQ.data || loaded) return
    const { callable, versions } = callQ.data
    const latest = versions?.[0]
    const spec = latest?.spec || {}
    const ns = (spec.nodes || []).map((n, i) => ({
      id: n.id, type: 'wf',
      position: n.position || { x: 120 + (i % 4) * 240, y: 80 + Math.floor(i / 4) * 140 },
      data: { name: n.name || metaOf(n.type).label, ntype: n.type, config: n.config || {} },
    }))
    if (ns.length === 0) {
      ns.push({ id: 'start', type: 'wf', position: { x: 100, y: 140 }, data: { name: '开始', ntype: 'start', config: {} } })
      ns.push({ id: 'end', type: 'wf', position: { x: 560, y: 140 }, data: { name: '结束', ntype: 'end', config: {} } })
    }
    const es = (spec.edges || []).map((e, i) => makeEdge({
      source: e.source, target: e.target, sourceHandle: e.source_handle || undefined,
    }, i))
    setNodes(ns); setEdges(es); setLoaded(true)
    if (callable?.updated_at) setSavedAt('')
  }, [callQ.data, loaded, setNodes, setEdges])

  const onConnect = useCallback((params) => {
    setEdges((eds) => addEdge(makeEdge({ ...params, id: undefined }, Date.now()), eds))
    setDirty(true)
  }, [setEdges])

  const handleNodesChange = useCallback((changes) => {
    onNodesChange(changes)
    if (changes.some((c) => c.type === 'position' || c.type === 'remove' || c.type === 'add')) setDirty(true)
  }, [onNodesChange])

  const addNodeAt = (ntype, screenPos) => {
    const meta = metaOf(ntype)
    const W = 208, H = 104, GAP = 22
    let pos
    if (screenPos) {
      const p = rf.screenToFlowPosition(screenPos)
      pos = { x: p.x - W / 2, y: p.y - 34 }
    } else {
      const r = canvasRef.current?.getBoundingClientRect()
      const p = r ? rf.screenToFlowPosition({ x: r.left + r.width / 2, y: r.top + r.height * 0.42 }) : { x: 300, y: 160 }
      pos = { x: p.x - W / 2, y: p.y - H / 2 }
      const collides = (q) => nodes.some((n) => Math.abs(n.position.x - q.x) < W + GAP && Math.abs(n.position.y - q.y) < H + GAP)
      if (collides(pos)) {
        const dirs = [[1, 0], [0, 1], [-1, 0], [0, -1], [1, 1], [-1, 1], [1, -1], [-1, -1]]
        outer: for (let ring = 1; ring <= 4; ring++) {
          for (const [dx, dy] of dirs) {
            const q = { x: pos.x + dx * ring * (W + GAP), y: pos.y + dy * ring * (H + GAP) }
            if (!collides(q)) { pos = q; break outer }
          }
        }
      }
    }
    const n = {
      id: `${ntype}_${Date.now().toString(36)}`, type: 'wf', position: pos,
      data: { name: meta.label, ntype, config: {} },
    }
    setNodes((ns) => [...ns, n])
    setSelected(n.id)
    setDirty(true)
    setMsg('')
    if (!screenPos) setTimeout(() => rf.fitView({ padding: 0.25, duration: 260 }), 90)
  }

  const onDragStart = (e, ntype) => {
    e.dataTransfer.setData('application/superwork-node', ntype)
    e.dataTransfer.effectAllowed = 'copy'
  }
  const onDragOver = (e) => { e.preventDefault(); e.dataTransfer.dropEffect = 'copy' }
  const onDrop = (e) => {
    e.preventDefault()
    const ntype = e.dataTransfer.getData('application/superwork-node')
    if (ntype) addNodeAt(ntype, { x: e.clientX, y: e.clientY })
  }

  const buildSpec = () => ({
    nodes: nodes.map((n) => ({ id: n.id, type: n.data.ntype, name: n.data.name, config: n.data.config || {}, position: n.position })),
    edges: edges.map((e) => ({ source: e.source, target: e.target, ...(e.sourceHandle && e.sourceHandle !== 'null' ? { source_handle: e.sourceHandle } : {}) })),
  })

  const saveVersion = async (publish) => {
    setErr(''); setMsg('')
    try {
      const spec = buildSpec()
      await api(`/callables/${id}/versions`, { method: 'POST', body: { spec, publish } })
      setMsg(publish ? '已保存并发布新版本' : '已保存为草稿版本')
      setDirty(false)
      setSavedAt(new Date().toLocaleTimeString('zh-CN', { hour12: false }))
      qc.invalidateQueries({ queryKey: ['callable', id] })
      qc.invalidateQueries({ queryKey: ['callables', 'workflow'] })
    } catch (e) { setErr(e.message) }
  }

  const updateSelected = (patch) => {
    if (!selected) return
    setNodes((ns) => ns.map((n) => n.id === selected ? { ...n, data: { ...n.data, ...patch } } : n))
    setDirty(true); setMsg('')
  }

  const deleteSelected = () => {
    if (!selected) return
    setNodes((ns) => ns.filter((n) => n.id !== selected))
    setEdges((es) => es.filter((e) => e.source !== selected && e.target !== selected))
    setSelected(null); setDirty(true)
  }

  const runDebug = async () => {
    setErr(''); setDebugErr(''); setDebugResult(null); setDebugRunning(true); setRunStates({})
    try {
      const input = JSON.parse(debugInput || '{}')
      const c = callQ.data.callable
      const run = await api('/runs', { method: 'POST', body: { callable_ref: c.ref, input } })
      setDebugRunId(run.id)
      const done = await waitRun(run.id, 60000)
      setDebugResult(done)
      let evs = []
      try { evs = listOf(await api(`/runs/${run.id}/events.json`)) } catch { /* ignore */ }
      const st = {}
      for (const ev of evs) {
        const nid = ev.data?.node_id
        if (!nid) continue
        if (ev.type === 'workflow.node.started') st[nid] = { ...(st[nid] || {}), status: 'running' }
        else if (ev.type === 'workflow.node.completed') st[nid] = { status: 'succeeded', output: ev.data?.output }
        else if (ev.type === 'workflow.node.failed') st[nid] = { status: 'failed', error: ev.data?.error }
      }
      // 运行结束后仍未收到完成事件的节点（例如失败中断）标记为失败
      for (const nid of Object.keys(st)) if (st[nid].status === 'running') st[nid].status = done.status === 'failed' ? 'failed' : 'succeeded'
      setRunStates(st)
    } catch (e) { setDebugErr(e.message) } finally { setDebugRunning(false) }
  }

  const allTypes = listOf(typesQ.data).map((t) => ({ ...t, meta: metaOf(t.type) }))
  const groups = useMemo(() => {
    const q = search.trim().toLowerCase()
    const base = q ? allTypes : allTypes.filter((t) => showAll || COMMON_TYPES.includes(t.type))
    const filtered = q ? base.filter((t) => (t.name + t.type + (t.meta.label || '')).toLowerCase().includes(q)) : base
    const g = {}
    for (const it of filtered) { (g[it.group] = g[it.group] || []).push(it) }
    return g
  }, [typesQ.data, showAll, search])

  const displayNodes = useMemo(() => nodes.map((n) => ({
    ...n, data: { ...n.data, runStatus: runStates[n.id]?.status },
  })), [nodes, runStates])

  const selNode = nodes.find((n) => n.id === selected)
  const selCfg = selNode?.data.config || {}
  const patchCfg = (patch) => updateSelected({ config: { ...selCfg, ...patch } })
  const replaceCfg = (cfg) => updateSelected({ config: cfg || {} })

  if (callQ.isLoading) return <div className="muted" style={{ padding: 20 }}>加载中...</div>
  if (callQ.error) return <Alert kind="error">{callQ.error.message}</Alert>
  const c = callQ.data.callable
  const published = c.current_version > 0
  const providers = listOf(providersQ.data).filter((p) => p.model_type === 'chat')
  const datasets = listOf(datasetsQ.data)
  const tools = listOf(toolsQ.data)
  const workflows = listOf(wfsQ.data).filter((w) => w.id !== id)
  const agents = listOf(agentsQ.data)
  const selMeta = selNode ? metaOf(selNode.data.ntype) : null

  return (
    <div className="wf-page">
      <div className="wf-topbar">
        <div className="wf-topbar-left">
          <Link to="/apps" className="wf-back" title="返回应用开发"><Icon name="arrowLeft" size={18} /></Link>
          <span className="wf-top-ico" style={{ background: '#eaf1ff', color: '#2b6bf3' }}><Icon name="workflow" size={18} /></span>
          <div style={{ minWidth: 0 }}>
            <div className="wf-top-title-row">
              <h1 className="wf-top-title">{c.title || c.key}</h1>
              <Badge tone="info">工作流</Badge>
              <Badge tone={published ? 'ok' : 'warn'}>{published ? `已发布 v${c.current_version}` : '未发布'}</Badge>
              {dirty ? <span className="wf-save-state dirty">有未保存修改</span> : <span className="wf-save-state">{savedAt ? `草稿已保存 ${savedAt}` : '草稿已加载'}</span>}
            </div>
            <div className="wf-top-sub"><span className="mono">{c.ref}</span> · 拖拽左侧节点到画布编排，点击节点在右侧配置；调试后可保存并发布</div>
          </div>
        </div>
        <div className="wf-topbar-actions">
          <button className={`btn ${debugOpen ? 'btn-active' : ''}`} onClick={() => setDebugOpen((v) => !v)}><Icon name="bug" size={15} />调试</button>
          <button className="btn" onClick={() => saveVersion(false)}><Icon name="save" size={14} />保存草稿</button>
          <button className="btn btn-primary" onClick={() => saveVersion(true)}><Icon name="upload" size={14} />保存并发布</button>
        </div>
      </div>

      {(msg || err) && <div className="wf-alerts">{msg && <Alert kind="ok">{msg}</Alert>}{err && <Alert kind="error">{err}</Alert>}</div>}

      <div className="wf-body">
        <aside className="wf-palette">
          <div className="wf-palette-head">
            <div className="wf-palette-title">节点</div>
            <button className="btn btn-sm btn-ghost" onClick={() => setShowAll((v) => !v)} title="切换常用 / 全部节点">
              {showAll ? '收起常用' : `全部 ${allTypes.length} 类`}
            </button>
          </div>
          <div className="wf-search">
            <Icon name="search" size={14} />
            <input className="input" placeholder="搜索节点" value={search} onChange={(e) => setSearch(e.target.value)} />
          </div>
          <div className="wf-palette-hint">点击添加节点，或拖拽到画布</div>
          <div className="wf-palette-list">
            {Object.entries(groups).map(([gname, items]) => (
              <div key={gname} className="wf-group">
                <div className="wf-group-title">{gname}</div>
                {items.map((it) => (
                  <button
                    key={it.type} className="wf-pal-item" title={it.meta.desc}
                    draggable onDragStart={(e) => onDragStart(e, it.type)} onClick={() => addNodeAt(it.type)}
                  >
                    <span className="wf-pal-ico" style={{ background: it.meta.bg, color: it.meta.color }}><Icon name={it.meta.icon} size={15} /></span>
                    <span className="wf-pal-label">{it.meta.label || it.name}</span>
                  </button>
                ))}
              </div>
            ))}
            {Object.keys(groups).length === 0 && <div className="small muted" style={{ padding: '12px 4px' }}>没有匹配的节点</div>}
          </div>
        </aside>

        <div className="wf-canvas-area" ref={canvasRef} onDrop={onDrop} onDragOver={onDragOver}>
          <ReactFlow
            nodes={displayNodes} edges={edges} nodeTypes={nodeTypes}
            onNodesChange={handleNodesChange} onEdgesChange={onEdgesChange} onConnect={onConnect}
            onNodeClick={(_, n) => setSelected(n.id)} onPaneClick={() => setSelected(null)}
            fitView fitViewOptions={{ padding: 0.28 }} minZoom={0.3} maxZoom={1.8}
            deleteKeyCode={['Backspace', 'Delete']} proOptions={{ hideAttribution: true }}
            defaultEdgeOptions={{ type: 'smoothstep' }}
          >
            <Background variant="dots" gap={18} size={1.4} color="#c7d2e0" />
            <Controls showInteractive={false} position="bottom-left" />
            <MiniMap pannable zoomable position="bottom-right" style={{ width: 148, height: 96 }} nodeColor={(n) => metaOf(n.data?.ntype).color} nodeStrokeWidth={2} />
          </ReactFlow>
          <div className="wf-canvas-meta">
            <span className="chip">{nodes.length} 个节点</span>
            <span className="chip">{edges.length} 条连线</span>
          </div>

          {debugOpen && (
            <div className="wf-debug">
              <div className="wf-debug-head">
                <div className="row" style={{ gap: 8 }}>
                  <span className="wf-debug-ico"><Icon name="bug" size={15} /></span>
                  <b>调试运行</b>
                  {debugResult && <Badge tone={debugResult.status === 'succeeded' ? 'ok' : debugResult.status === 'failed' ? 'danger' : 'warn'}>{debugResult.status === 'succeeded' ? '运行成功' : debugResult.status === 'failed' ? '运行失败' : debugResult.status}</Badge>}
                </div>
                <div className="row" style={{ gap: 6 }}>
                  {debugRunId && <Link to={`/runs/${debugRunId}`} className="small">运行详情 →</Link>}
                  {Object.keys(runStates).length > 0 && <button className="btn btn-sm btn-ghost" onClick={() => setRunStates({})}>清除节点状态</button>}
                  <button className="btn btn-sm btn-ghost btn-icon" onClick={() => setDebugOpen(false)} title="收起调试面板"><Icon name="close" size={14} /></button>
                </div>
              </div>
              <div className="wf-debug-body">
                <div className="wf-debug-input">
                  <div className="wf-debug-label">输入 JSON（开始节点参数）</div>
                  <textarea className="input mono" rows={4} value={debugInput} onChange={(e) => setDebugInput(e.target.value)} />
                  <div className="row" style={{ marginTop: 8 }}>
                    <button className="btn btn-primary" onClick={runDebug} disabled={debugRunning}><Icon name="play" size={13} />{debugRunning ? '运行中...' : '运行流程'}</button>
                    <span className="small muted">使用当前草稿直接运行，不要求已发布</span>
                  </div>
                  {debugErr && <div style={{ marginTop: 8 }}><Alert kind="error">{debugErr}</Alert></div>}
                </div>
                <div className="wf-debug-result">
                  {!debugResult && !debugRunning && <div className="wf-debug-empty">点击「运行流程」查看每个节点的输入输出与最终结果</div>}
                  {debugRunning && <div className="wf-debug-empty">正在运行，画布节点会实时显示执行状态...</div>}
                  {debugResult && (
                    <div className="wf-debug-output">
                      {debugResult.status === 'succeeded' && (() => {
                        const out = debugResult.output || {}
                        const text = typeof out === 'string' ? out : (out.reply || out.content || out.text || '')
                        return (
                          <>
                            {text && <div className="wf-result-card"><div className="wf-debug-label">最终回复</div><div className="wf-result-text">{text}</div></div>}
                            <div className="wf-debug-label" style={{ marginTop: 10 }}>节点输出（{Object.keys(runStates).length}）</div>
                            <div className="wf-node-outputs">
                              {Object.entries(runStates).map(([nid, st]) => {
                                const n = nodes.find((x) => x.id === nid)
                                return (
                                  <div key={nid} className={`wf-output-row ${st.status}`}>
                                    <span className={`wf-output-dot ${st.status}`} />
                                    <div className="flex1" style={{ minWidth: 0 }}>
                                      <div className="wf-output-name">{n?.data?.name || nid} <span className="mono small muted">{nid}</span></div>
                                      {st.output !== undefined && <pre className="wf-output-json">{typeof st.output === 'string' ? st.output : JSON.stringify(st.output, null, 2)}</pre>}
                                    </div>
                                  </div>
                                )
                              })}
                            </div>
                          </>
                        )
                      })()}
                      {debugResult.status !== 'succeeded' && (
                        <>
                          <Alert kind={debugResult.status === 'failed' ? 'error' : 'warn'}>{debugResult.error?.message || `运行状态：${debugResult.status}`}</Alert>
                          {debugResult.status === 'waiting_approval' && <div className="small muted" style={{ marginTop: 8 }}>写操作等待审批，请前往运行详情或审批中心批准后自动续跑。</div>}
                          {debugResult.status === 'waiting_input' && <div className="small muted" style={{ marginTop: 8 }}>流程等待人工输入，请前往运行详情提交。</div>}
                          {debugRunId && <div style={{ marginTop: 8 }}><Link className="btn btn-sm" to={`/runs/${debugRunId}`}>前往运行详情处理 →</Link></div>}
                        </>
                      )}
                    </div>
                  )}
                </div>
              </div>
            </div>
          )}
        </div>

        {selNode && (
          <aside className="wf-inspector">
            <div className="wf-insp-head">
              <span className="wf-top-ico" style={{ background: selMeta.bg, color: selMeta.color }}><Icon name={selMeta.icon} size={17} /></span>
              <input className="wf-insp-name" value={selNode.data.name || ''} placeholder={selMeta.label} onChange={(e) => updateSelected({ name: e.target.value })} />
              <button className="btn btn-sm btn-ghost btn-icon" onClick={() => setSelected(null)} title="关闭配置"><Icon name="close" size={15} /></button>
            </div>
            <div className="wf-insp-body">
              <div className="wf-insp-desc">{selMeta.desc}</div>
              <div className="wf-insp-meta">
                <span className="mono ellipsis flex1" title={selNode.id}>{selNode.id}</span>
                <Select className="input wf-insp-type" style={{ width: 188, flexShrink: 0 }} value={selNode.data.ntype} onChange={(e) => updateSelected({ ntype: e.target.value })}>
                  {allTypes.map((t) => <option key={t.type} value={t.type}>{t.meta.label || t.name}（{t.type}）</option>)}
                </Select>
              </div>

              <div className="wf-insp-section">节点配置</div>
              <NodeConfigForm
                node={selNode} cfg={selCfg} patch={patchCfg} replace={replaceCfg}
                providers={providers} datasets={datasets} tools={tools} workflows={workflows} agents={agents}
              />

              <div className="wf-insp-section">输出变量</div>
              <div className="wf-output-hints">
                {(OUTPUT_HINTS[selNode.data.ntype] || ['调用结果']).map((h) => <span key={h} className="tag mono">{h}</span>)}
              </div>

              <details className="tech-details">
                <summary>高级：原始 config（JSON）</summary>
                <div style={{ marginTop: 8 }}>
                  <JsonEditor key={`raw-${selNode.id}-${selNode.data.ntype}`} value={selCfg} rows={8} onChange={(v) => replace(v || {})} />
                </div>
              </details>

              <div className="wf-insp-foot">
                <button className="btn btn-danger btn-sm" onClick={deleteSelected}><Icon name="trash" size={13} />删除节点</button>
              </div>
            </div>
          </aside>
        )}
      </div>
    </div>
  )
}

function LinesField({ label, hint, value, onChange, rows = 3, placeholder }) {
  return (
    <Field label={label} hint={hint}>
      <textarea
        className="input" rows={rows} placeholder={placeholder}
        value={(value || []).join('\n')}
        onChange={(e) => onChange(e.target.value.split('\n').map((s) => s.trim()).filter(Boolean))}
      />
    </Field>
  )
}

function DatasetPicker({ datasets, value, onChange }) {
  const cur = new Set(value || [])
  const toggle = (id) => {
    if (cur.has(id)) cur.delete(id); else cur.add(id)
    onChange([...cur])
  }
  if (!datasets.length) return <div className="small muted" style={{ padding: '8px 10px', border: '1px dashed var(--border)', borderRadius: 4 }}>暂无知识库，请先到「知识库」创建并上传文档</div>
  return (
    <div className="wf-pick-list">
      {datasets.map((d) => (
        <label key={d.id} className="checkbox">
          <input type="checkbox" checked={cur.has(d.id)} onChange={() => toggle(d.id)} />
          <span className="flex1 ellipsis">{d.name}</span>
          <span className="small muted nowrap">{d.doc_count} 文档</span>
        </label>
      ))}
    </div>
  )
}

function NodeConfigForm({ node, cfg, patch, replace, providers, datasets, tools, workflows, agents }) {
  const t = node.data.ntype
  const modelSelect = (
    <Field label="模型" hint="留空使用工作流 / 租户默认 chat 模型">
      <Select className="input" value={cfg.model || ''} onChange={(e) => patch({ model: e.target.value })}>
        <option value="">默认 chat 模型</option>
        {providers.map((p) => <option key={p.id} value={p.key}>{p.key} · {p.model || p.kind}</option>)}
      </Select>
    </Field>
  )

  if (t === 'start') {
    return (
      <Field label="默认输入参数（JSON）" hint="运行时传入的同名参数优先；可用 {{input}} 或 {{字段}} 引用">
        <JsonEditor key={`start-${node.id}`} value={cfg.defaults || {}} rows={6} onChange={(v) => patch({ defaults: v || {} })} />
      </Field>
    )
  }
  if (t === 'end') {
    return (
      <Field label="输出映射（JSON）" hint='例如 {"reply":"{{reply.reply}}","answer":"{{llm.text}}"}' >
        <JsonEditor key={`end-${node.id}`} value={cfg.outputs || {}} rows={6} onChange={(v) => patch({ outputs: v || {} })} />
      </Field>
    )
  }
  if (t === 'llm') {
    return (
      <>
        {modelSelect}
        <Field label="系统提示词（可选）" hint="设定角色、边界与输出格式"><textarea className="input" rows={3} value={cfg.system || ''} onChange={(e) => patch({ system: e.target.value })} placeholder="你是一名专业的企业助手…" /></Field>
        <Field label="用户提示词" hint="支持 {{节点.字段}} 引用上游输出；留空时使用 {{input}}"><textarea className="input" rows={5} value={cfg.prompt || ''} onChange={(e) => patch({ prompt: e.target.value })} placeholder="请总结以下内容：{{input}}" /></Field>
        <label className="checkbox" style={{ marginBottom: 10 }}><input type="checkbox" checked={!!(cfg.json || cfg.output_schema)} onChange={(e) => patch({ json: e.target.checked, ...(e.target.checked ? {} : { output_schema: undefined }) })} />要求输出 JSON</label>
        {cfg.json && (
          <Field label="输出 JSON Schema（可选）" hint="填写后按 Schema 校验，失败自动重试一次">
            <JsonEditor key={`schema-${node.id}`} value={cfg.output_schema || {}} rows={6} onChange={(v) => patch({ output_schema: v || {} })} />
          </Field>
        )}
      </>
    )
  }
  if (t === 'llm_intent') {
    return (
      <>
        {modelSelect}
        <Field label="识别提示词 / 待识别文本" hint="留空时使用 {{input}}"><textarea className="input" rows={4} value={cfg.prompt || ''} onChange={(e) => patch({ prompt: e.target.value })} placeholder="{{input}}" /></Field>
        <LinesField label="候选意图（每行一个）" hint="输出字段 intent；条件节点可用 {{节点.intent}} 判断" value={cfg.intents || cfg.categories || []} onChange={(v) => patch({ intents: v })} placeholder={'咨询价格\n申请退款\n查询订单'} />
      </>
    )
  }
  if (t === 'llm_qa') {
    return (
      <>
        {modelSelect}
        <Field label="问题 / 查询语句" hint="支持 {{input}} 等变量引用"><textarea className="input" rows={3} value={cfg.prompt || ''} onChange={(e) => patch({ prompt: e.target.value })} placeholder="{{input}}" /></Field>
        <Field label="知识库数据集" hint="不选则在授权范围内检索全部数据集"><DatasetPicker datasets={datasets} value={cfg.dataset_ids || cfg.knowledge} onChange={(v) => patch({ dataset_ids: v })} /></Field>
        <Field label="Top K"><input className="input" type="number" min="1" max="30" value={cfg.top_k || 6} onChange={(e) => patch({ top_k: Number(e.target.value) || 6 })} /></Field>
      </>
    )
  }
  if (t === 'llm_tag') {
    return (
      <>
        {modelSelect}
        <Field label="待标注文本"><textarea className="input" rows={4} value={cfg.prompt || ''} onChange={(e) => patch({ prompt: e.target.value })} placeholder="{{input}}" /></Field>
        <LinesField label="候选标签（每行一个）" value={cfg.tags || cfg.categories || []} onChange={(v) => patch({ tags: v })} placeholder={'合同\n财务\n人事'} />
      </>
    )
  }
  if (t === 'param_extract') {
    return (
      <>
        {modelSelect}
        <Field label="抽取提示词" hint="留空时使用 {{input}}"><textarea className="input" rows={3} value={cfg.prompt || ''} onChange={(e) => patch({ prompt: e.target.value })} placeholder="从用户输入中提取以下参数" /></Field>
        <Field label="参数 Schema（JSON Schema）" hint='例如 {"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}'>
          <JsonEditor key={`pe-${node.id}`} value={cfg.schema || { type: 'object', properties: {} }} rows={7} onChange={(v) => patch({ schema: v || {} })} />
        </Field>
      </>
    )
  }
  if (t === 'knowledge_retrieve') {
    return (
      <>
        <Field label="检索查询语句" hint="支持 {{input}} / {{节点.字段}}；留空时取运行入参 query"><textarea className="input" rows={3} value={cfg.query || ''} onChange={(e) => patch({ query: e.target.value })} placeholder="{{input}}" /></Field>
        <Field label="知识库数据集"><DatasetPicker datasets={datasets} value={cfg.dataset_ids} onChange={(v) => patch({ dataset_ids: v })} /></Field>
        <div className="form-row">
          <Field label="检索模式">
            <Select className="input" value={cfg.mode || 'hybrid'} onChange={(e) => patch({ mode: e.target.value })}>
              <option value="hybrid">混合（向量 + 关键词）</option>
              <option value="vector">向量检索</option>
              <option value="keyword">关键词检索</option>
            </Select>
          </Field>
          <Field label="Top K"><input className="input" type="number" min="1" max="30" value={cfg.top_k || 8} onChange={(e) => patch({ top_k: Number(e.target.value) || 8 })} /></Field>
        </div>
        <label className="checkbox"><input type="checkbox" checked={!!cfg.rerank} onChange={(e) => patch({ rerank: e.target.checked })} />启用重排（Rerank）</label>
      </>
    )
  }
  if (t === 'tool') {
    return (
      <>
        <Field label="工具引用" hint="从「连接器与工具」导入的工具中选择">
          <Select className="input" value={cfg.ref || cfg.callable || ''} onChange={(e) => patch({ ref: e.target.value })}>
            <option value="">请选择工具</option>
            {tools.map((x) => <option key={x.id || x.ref} value={x.ref}>{x.ref} · {x.name || x.title || ''}</option>)}
            {cfg.ref && !tools.some((x) => x.ref === cfg.ref) && <option value={cfg.ref}>{cfg.ref}</option>}
          </Select>
        </Field>
        <Field label="调用参数（JSON）" hint="支持 {{节点.字段}}；留空时透传流程入参">
          <JsonEditor key={`tool-${node.id}`} value={cfg.args || {}} rows={5} onChange={(v) => patch({ args: v ?? {} })} />
        </Field>
      </>
    )
  }
  if (t === 'workflow') {
    return (
      <>
        <Field label="子工作流" hint="需为已发布工作流">
          <Select className="input" value={cfg.ref || cfg.callable || ''} onChange={(e) => patch({ ref: e.target.value })}>
            <option value="">请选择工作流</option>
            {workflows.map((w) => <option key={w.id} value={w.ref}>{w.ref} · {w.title || w.key}（v{w.current_version}）</option>)}
            {cfg.ref && !workflows.some((w) => w.ref === cfg.ref) && <option value={cfg.ref}>{cfg.ref}</option>}
          </Select>
        </Field>
        <Field label="调用参数（JSON）"><JsonEditor key={`wf-${node.id}`} value={cfg.args || {}} rows={5} onChange={(v) => patch({ args: v ?? {} })} /></Field>
      </>
    )
  }
  if (t === 'agent') {
    return (
      <>
        <Field label="目标 Agent" hint="需为已发布 Agent">
          <Select className="input" value={cfg.ref || cfg.callable || ''} onChange={(e) => patch({ ref: e.target.value })}>
            <option value="">请选择 Agent</option>
            {agents.map((a) => <option key={a.id} value={a.ref}>{a.ref} · {a.title || a.key}（v{a.current_version}）</option>)}
            {cfg.ref && !agents.some((a) => a.ref === cfg.ref) && <option value={cfg.ref}>{cfg.ref}</option>}
          </Select>
        </Field>
        <Field label="调用参数（JSON）"><JsonEditor key={`ag-${node.id}`} value={cfg.args || {}} rows={5} onChange={(v) => patch({ args: v ?? {} })} /></Field>
      </>
    )
  }
  if (t === 'condition') {
    return (
      <>
        <Field label="条件表达式" hint='支持 == != > >= < <= 与 contains，例如 {{intent}} == "退款"'>
          <textarea className="input mono" rows={3} value={cfg.expression || cfg.condition || ''} onChange={(e) => patch({ expression: e.target.value })} placeholder='{{intent}} == "退款"' />
        </Field>
        <div className="wf-cond-note"><span className="wf-branch-tag yes" style={{ position: 'static', transform: 'none' }}>是</span> 走右侧上方绿色连线；<span className="wf-branch-tag no" style={{ position: 'static', transform: 'none' }}>否</span> 走下方红色连线。从节点右侧对应圆点拖出连线即可。</div>
      </>
    )
  }
  if (t === 'reply') {
    return (
      <Field label="回复内容" hint="支持 {{节点.字段}} 引用上游输出，例如 {{llm.text}}">
        <textarea className="input" rows={5} value={cfg.text || ''} onChange={(e) => patch({ text: e.target.value })} placeholder="感谢咨询：{{llm.text}}" />
      </Field>
    )
  }
  if (t === 'human_input') {
    return (
      <>
        <Field label="交互类型">
          <Select className="input" value={cfg.kind || 'text'} onChange={(e) => patch({ kind: e.target.value })}>
            <option value="text">文本输入</option>
            <option value="options">选项卡选择</option>
            <option value="file">文件收集</option>
          </Select>
        </Field>
        <Field label="提示文案"><textarea className="input" rows={3} value={cfg.prompt || ''} onChange={(e) => patch({ prompt: e.target.value })} placeholder="请补充以下信息…" /></Field>
        {(cfg.kind === 'options') && <LinesField label="选项列表（每行一个）" value={cfg.options || []} onChange={(v) => patch({ options: v })} placeholder={'选项 A\n选项 B'} />}
      </>
    )
  }
  if (t === 'http') {
    return (
      <>
        <div className="form-row">
          <Field label="方法">
            <Select className="input" value={(cfg.method || 'GET').toUpperCase()} onChange={(e) => patch({ method: e.target.value })}>
              {['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].map((m) => <option key={m}>{m}</option>)}
            </Select>
          </Field>
          <Field label="超时说明" hint="内置 20 秒"><input className="input" value="20s" disabled /></Field>
        </div>
        <Field label="URL（仅白名单内网域名）" hint="支持 {{变量}} 引用"><input className="input mono" value={cfg.url || ''} onChange={(e) => patch({ url: e.target.value })} placeholder="http://erp.internal/api/query" /></Field>
        <Field label="请求头（JSON）"><JsonEditor key={`hdr-${node.id}`} value={cfg.headers || {}} rows={3} onChange={(v) => patch({ headers: v || {} })} /></Field>
        <Field label="请求体（JSON）"><JsonEditor key={`body-${node.id}`} value={cfg.body || {}} rows={4} onChange={(v) => patch({ body: v || {} })} /></Field>
      </>
    )
  }
  if (t === 'code') {
    const codeMode = (cfg.code || cfg.language === 'python') ? 'python' : 'expression'
    return (
      <>
        <Field label="执行方式" hint="Python 代码在隔离沙箱执行（需专业模式 + 管理员开启代码执行）；表达式为旧版纯算术">
          <Select className="input" value={codeMode} onChange={(e) => {
            if (e.target.value === 'python') patch({ language: 'python', code: cfg.code || '', output_mode: cfg.output_mode || 'json' })
            else patch({ language: '', code: '', enabled: true, expression: cfg.expression || '' })
          }}>
            <option value="python">Python 代码（隔离沙箱）</option>
            <option value="expression">表达式（纯算术，旧版）</option>
          </Select>
        </Field>
        {codeMode === 'python' ? (
          <>
            <Field label="Python 代码" hint="从 stdin 读取 JSON 输入，向 stdout 打印 JSON；写入 out/ 目录的文件作为产物保存">
              <textarea className="input mono" rows={11} value={cfg.code || ''} onChange={(e) => patch({ language: 'python', code: e.target.value })} placeholder={PY_SAMPLE} />
            </Field>
            <Field label="输入 JSON（可用 {{节点.字段}}）" hint="默认传入上游完整上下文">
              <JsonEditor key={`in-${node.id}`} value={cfg.input ?? {}} rows={4} onChange={(v) => patch({ input: v ?? {} })} />
            </Field>
            <div className="form-row">
              <Field label="超时 (ms)" hint="上限 30000"><input className="input" type="number" min="1000" max="30000" value={cfg.timeout_ms || 10000} onChange={(e) => patch({ timeout_ms: Number(e.target.value) || 10000 })} /></Field>
              <Field label="输出解析"><Select className="input" value={cfg.output_mode || 'json'} onChange={(e) => patch({ output_mode: e.target.value })}><option value="json">JSON（合并到输出）</option><option value="text">纯文本</option></Select></Field>
            </div>
          </>
        ) : (
          <>
            <Field label="表达式" hint="例如 {{price}} * {{qty}}"><input className="input mono" value={cfg.expression || ''} onChange={(e) => patch({ expression: e.target.value, enabled: true })} /></Field>
            <label className="checkbox"><input type="checkbox" checked={!!cfg.enabled} onChange={(e) => patch({ enabled: e.target.checked })} />启用表达式节点</label>
          </>
        )}
      </>
    )
  }
  if (t === 'loop' || t === 'batch') {
    return (
      <>
        <Field label="遍历对象" hint="支持 {{节点.字段}} 引用数组，例如 {{llm.items}}"><input className="input mono" value={cfg.over || ''} onChange={(e) => patch({ over: e.target.value })} placeholder="{{node.items}}" /></Field>
        <Field label="子工作流（可选）" hint="对每一项调用该工作流">
          <Select className="input" value={cfg.workflow || cfg.callable || ''} onChange={(e) => patch({ workflow: e.target.value })}>
            <option value="">不调用，仅返回列表</option>
            {workflows.map((w) => <option key={w.id} value={w.ref}>{w.ref} · {w.title || w.key}</option>)}
          </Select>
        </Field>
        <div className="form-row">
          <Field label="循环变量名"><input className="input" value={cfg.item_key || 'item'} onChange={(e) => patch({ item_key: e.target.value })} placeholder="item" /></Field>
          <Field label="最大次数" hint="默认 50，上限 200"><input className="input" type="number" min="1" max="200" value={cfg.max || 50} onChange={(e) => patch({ max: Number(e.target.value) || 50 })} /></Field>
        </div>
        <Field label="子工作流调用参数（JSON）"><JsonEditor key={`loop-${node.id}`} value={cfg.args || {}} rows={4} onChange={(v) => patch({ args: v ?? {} })} /></Field>
      </>
    )
  }
  if (t === 'variable_aggregate') {
    return (
      <>
        <Field label="聚合方式">
          <Select className="input" value={cfg.mode || 'array'} onChange={(e) => patch({ mode: e.target.value })}>
            <option value="array">数组（默认）</option><option value="concat">字符串拼接</option><option value="first">取第一个</option>
          </Select>
        </Field>
        <LinesField label="变量来源（每行一个）" hint="如 {{llm.text}}、{{input}}" value={cfg.sources || []} onChange={(v) => patch({ sources: v })} />
      </>
    )
  }
  if (t === 'variable_assign') {
    return <Field label="赋值映射（JSON）" hint='例如 {"summary":"{{llm.text}}"}'><JsonEditor key={`va-${node.id}`} value={cfg.assignments || {}} rows={5} onChange={(v) => patch({ assignments: v || {} })} /></Field>
  }
  if (t === 'variable_transform') {
    return (
      <>
        <Field label="转换类型">
          <Select className="input" value={cfg.type || 'string'} onChange={(e) => patch({ type: e.target.value })}>
            <option value="string">字符串</option><option value="number">数字</option><option value="json">JSON 解析</option><option value="upper">转大写</option><option value="lower">转小写</option>
          </Select>
        </Field>
        <Field label="输入值" hint="支持 {{变量}} 引用"><input className="input mono" value={cfg.value || ''} onChange={(e) => patch({ value: e.target.value })} placeholder="{{input.count}}" /></Field>
      </>
    )
  }
  if (t === 'message_queue') {
    return (
      <>
        <Field label="主题（topic）"><input className="input mono" value={cfg.topic || ''} onChange={(e) => patch({ topic: e.target.value })} placeholder="orders.created" /></Field>
        <Field label="消息内容（JSON）"><JsonEditor key={`mq-${node.id}`} value={cfg.payload || {}} rows={4} onChange={(v) => patch({ payload: v || {} })} /></Field>
      </>
    )
  }
  if (t === 'database') {
    return (
      <Field label="只读查询 SQL" hint="仅允许 SELECT；数据库节点需管理员在运维管理开启">
        <textarea className="input mono" rows={5} value={cfg.query || ''} onChange={(e) => patch({ query: e.target.value })} placeholder="SELECT id, status FROM orders WHERE id = $1" />
      </Field>
    )
  }
  return (
    <Field label="config（JSON）" hint="支持 {{节点.字段}} 变量引用">
      <JsonEditor key={node.id + t} value={cfg} rows={10} onChange={(v) => replace(v || {})} />
    </Field>
  )
}
