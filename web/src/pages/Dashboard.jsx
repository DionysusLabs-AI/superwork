import { useEffect, useMemo, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, Navigate, useNavigate } from 'react-router-dom'
import { api, downloadFile, fmtTime, getToken, listOf, sleep, waitRun, asObj, streamRun } from '../api'
import { Alert, Badge, Field, Modal, MoreMenu, Select, toast } from '../ui'
import Icon from '../icons'
import { SwMark, AppIcon } from '../AppIcon'

const SUGGESTIONS = [
  { icon: 'knowledge', title: '制度问答', text: '公司差旅报销制度通常有哪些关键控制点？' },
  { icon: 'approvals', title: '合同审查', text: '帮我梳理一份合同审查清单，按风险等级排序' },
  { icon: 'eval', title: '招投标复核', text: '对比两份投标报价，列出需要重点核实的异常项' },
  { icon: 'agents', title: '任务拆解', text: '把「上线新审批系统」拆成 5 步实施计划' },
]

function failureOf(done) {
  const err = asObj(done.error, null)
  const code = err?.code || ''
  if (code === 'E_MODEL_UNAVAILABLE') {
    return { text: '当前还没有可用的模型服务，请先到「模型」页面添加并启用一个 chat 模型，然后再试一次。', link: '/models', linkLabel: '去配置模型 →' }
  }
  return { text: `这次没有处理成功${code ? `（${code}）` : ''}：${err?.message || '运行失败'}`, link: `/runs/${done.id}`, linkLabel: '查看运行详情 →' }
}

export default function Dashboard() {
  const nav = useNavigate()
  const qc = useQueryClient()
  const [activeId, setActiveId] = useState(null)
  const [sessionTitle, setSessionTitle] = useState('')
  const [msgs, setMsgs] = useState([])
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const [loadingSession, setLoadingSession] = useState(false)
  const [savingApp, setSavingApp] = useState(false)
  const [error, setError] = useState('')
  const [attachments, setAttachments] = useState([])
  const [kbRefs, setKbRefs] = useState([])
  const [menuOpen, setMenuOpen] = useState(false)
  const [driveOpen, setDriveOpen] = useState(false)
  const [kbOpen, setKbOpen] = useState(false)
  const [driveQ, setDriveQ] = useState('')
  const [driveBusy, setDriveBusy] = useState('')
  const [dragOver, setDragOver] = useState(false)
  const [activeProject, setActiveProject] = useState(null)
  const [railCollapsed, setRailCollapsed] = useState(() => { try { return localStorage.getItem('sw_rail_collapsed') === '1' } catch { return false } })
  const [expandedProjects, setExpandedProjects] = useState(() => { try { return JSON.parse(localStorage.getItem('sw_exp_projects') || '[]') } catch { return [] } })
  const [newProjName, setNewProjName] = useState('')
  const [projModalOpen, setProjModalOpen] = useState(false)
  const [renameProj, setRenameProj] = useState(null)
  const [renameTask, setRenameTask] = useState(null)
  const [skillsOpen, setSkillsOpen] = useState(false)
  const [skillQ, setSkillQ] = useState('')
  const [skillRefs, setSkillRefs] = useState([])
  const [modelKey, setModelKey] = useState(() => localStorage.getItem('sw_wb_model') || '')
  const fileRef = useRef(null)
  const taRef = useRef(null)
  const msgsRef = useRef(null)
  const seqRef = useRef(0)
  const runIdRef = useRef('')

  const meQ = useQuery({ queryKey: ['me'], queryFn: () => api('/auth/me') })
  const providersQ = useQuery({ queryKey: ['providers'], queryFn: () => api('/model-providers') })
  const sessionsQ = useQuery({ queryKey: ['workbench-sessions'], queryFn: () => api('/workbench/sessions'), refetchInterval: 15000 })
  const pluginsQ = useQuery({ queryKey: ['plugins'], queryFn: () => api('/plugins') })
  const driveFilesQ = useQuery({ queryKey: ['drive-files'], queryFn: () => api('/drive/files'), enabled: driveOpen })
  const datasetsQ = useQuery({ queryKey: ['datasets'], queryFn: () => api('/datasets'), enabled: kbOpen })
  const projectsQ = useQuery({ queryKey: ['workbench-projects'], queryFn: () => api('/workbench/projects') })
  const skillsQ = useQuery({ queryKey: ['workbench-skills'], queryFn: () => api('/workbench/skills') })

  const caps = meQ.data?.capabilities
  const user = meQ.data?.user || {}
  const name = user.display_name || user.email || ''
  const hour = new Date().getHours()
  const greet = hour < 12 ? '上午好' : hour < 18 ? '下午好' : '晚上好'

  useEffect(() => {
    const el = msgsRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [msgs, busy, activeId])

  const hasChatModel = listOf(providersQ.data).some((p) => p.model_type === 'chat' && (!p.status || p.status === 'active'))
  const recommendedPlugins = useMemo(() => {
    return listOf(pluginsQ.data).filter((p) => p.enabled).slice(0, 4)
  }, [pluginsQ.data])
  const sessions = listOf(sessionsQ.data)
  const projects = listOf(projectsQ.data)
  const skillCatalog = listOf(skillsQ.data)
  const activeProjectObj = projects.find((p) => p.id === activeProject) || null
  const chatModels = listOf(providersQ.data).filter((p) => p.model_type === 'chat' && (!p.status || p.status === 'active'))
  const projectSessions = useMemo(() => (activeProject ? sessions.filter((s) => s.project_id === activeProject) : sessions.filter((s) => !s.project_id)), [sessions, activeProject])
  const filteredSkills = useMemo(() => {
    const q = skillQ.trim().toLowerCase()
    return q ? skillCatalog.filter((sk) => `${sk.title || ''} ${sk.key || ''} ${sk.description || ''}`.toLowerCase().includes(q)) : skillCatalog
  }, [skillCatalog, skillQ])

  const patchPending = (patch) => {
    setMsgs((m) => {
      const cp = [...m]
      for (let i = cp.length - 1; i >= 0; i--) {
        if (cp[i].pending) { cp[i] = { ...cp[i], pending: false, ...patch }; break }
      }
      return cp
    })
  }
  // patchStream updates the pending assistant bubble without clearing its pending flag
  // (used for incremental token output and tool-step hints while the run is in flight).
  const patchStream = (fn) => {
    setMsgs((m) => {
      const cp = [...m]
      for (let i = cp.length - 1; i >= 0; i--) {
        if (cp[i].pending) { cp[i] = typeof fn === 'function' ? fn(cp[i]) : { ...cp[i], ...fn }; break }
      }
      return cp
    })
  }

  const newChat = () => {
    seqRef.current += 1
    setActiveId(null); setSessionTitle(''); setMsgs([]); setText(''); setError(''); setBusy(false); setAttachments([]); setKbRefs([]); setSkillRefs([]); setMenuOpen(false)
    setTimeout(() => taRef.current?.focus(), 0)
  }
  // newTask starts an unfiled conversation; openProject starts a new task inside that project.
  const newTask = () => { setActiveProject(null); newChat() }
  const openProject = (pid) => { setActiveProject(pid); newChat() }
  const createProject = async () => {
    const nm = newProjName.trim()
    if (!nm) { toast('请输入项目名称', 'error'); return }
    try {
      const r = await api('/workbench/projects', { method: 'POST', body: { name: nm } })
      setNewProjName(''); setProjModalOpen(false)
      qc.invalidateQueries({ queryKey: ['workbench-projects'] })
      setActiveProject(r.id)
      setExpandedProjects((cur) => {
        const n = cur.includes(r.id) ? cur : [...cur, r.id]
        try { localStorage.setItem('sw_exp_projects', JSON.stringify(n)) } catch { /* ignore */ }
        return n
      })
      toast(`项目「${nm}」已创建`)
    } catch (e) { toast(e.message, 'error') }
  }
  const updateProjectName = async () => {
    if (!renameProj) return
    const nm = (renameProj.name || '').trim()
    if (!nm) { toast('请输入项目名称', 'error'); return }
    try {
      await api(`/workbench/projects/${renameProj.id}`, { method: 'PATCH', body: { name: nm } })
      setRenameProj(null)
      qc.invalidateQueries({ queryKey: ['workbench-projects'] })
      toast('项目已重命名')
    } catch (e) { toast(e.message, 'error') }
  }
  const saveTaskTitle = async () => {
    if (!renameTask) return
    const title = (renameTask.title || '').trim()
    if (!title) { toast('请输入任务名称', 'error'); return }
    try {
      await api(`/workbench/sessions/${renameTask.id}`, { method: 'PATCH', body: { title } })
      if (activeId === renameTask.id) setSessionTitle(title)
      setRenameTask(null)
      qc.invalidateQueries({ queryKey: ['workbench-sessions'] })
      toast('任务已重命名')
    } catch (e) { toast(e.message, 'error') }
  }
  const deleteTask = async (t) => {
    if (!confirm(`删除任务「${t.title || '新任务'}」？对话记录将一并删除，不可恢复。`)) return
    try {
      await api(`/workbench/sessions/${t.id}`, { method: 'DELETE' })
      if (activeId === t.id) newChat()
      qc.invalidateQueries({ queryKey: ['workbench-sessions'] })
      qc.invalidateQueries({ queryKey: ['workbench-projects'] })
      toast('任务已删除')
    } catch (e) { toast(e.message, 'error') }
  }
  const taskToProject = async (t) => {
    const name = (t.title || '').trim().slice(0, 50) || '新项目'
    try {
      const pj = await api('/workbench/projects', { method: 'POST', body: { name } })
      await api(`/workbench/sessions/${t.id}`, { method: 'PATCH', body: { project_id: pj.id } })
      setExpandedProjects((cur) => {
        const n = cur.includes(pj.id) ? cur : [...cur, pj.id]
        try { localStorage.setItem('sw_exp_projects', JSON.stringify(n)) } catch { /* ignore */ }
        return n
      })
      if (activeId === t.id) setActiveProject(pj.id)
      qc.invalidateQueries({ queryKey: ['workbench-sessions'] })
      qc.invalidateQueries({ queryKey: ['workbench-projects'] })
      toast(`已创建项目「${name}」并移入该任务`)
    } catch (e) { toast(e.message, 'error') }
  }
  const renderTaskRow = (t, sub = false) => (
    <div key={t.id} className={`wk-task-row ${sub ? 'sub' : ''} ${activeId === t.id ? 'active' : ''}`}>
      <button type="button" className="wk-task-main" onClick={() => openSession(t)} title={t.title || '新任务'}>
        <Icon name="sparkles" size={sub ? 12 : 13} />
        <span className="flex1 ellipsis">{t.title || '新任务'}</span>
        <span className="wk-conv-time">{fmtTime(t.updated_at).slice(5, 16)}</span>
      </button>
      <MoreMenu label="任务操作" items={[
        { label: '重命名', onClick: () => setRenameTask({ id: t.id, title: t.title || '' }) },
        { label: '创建为新项目', onClick: () => taskToProject(t) },
        { label: '删除', danger: true, onClick: () => deleteTask(t) },
      ]} />
    </div>
  )
  const deleteProject = async (p) => {
    if (!confirm(`删除项目「${p.name}」？项目内会话会回到未归档列表，不会被删除。`)) return
    try {
      await api(`/workbench/projects/${p.id}`, { method: 'DELETE' })
      if (activeProject === p.id) { setActiveProject(null); newChat() }
      qc.invalidateQueries({ queryKey: ['workbench-projects'] })
      qc.invalidateQueries({ queryKey: ['workbench-sessions'] })
    } catch (e) { toast(e.message, 'error') }
  }
  const toggleSkill = (sk) => {
    setSkillRefs((cur) => (cur.some((x) => x.ref === sk.ref) ? cur.filter((x) => x.ref !== sk.ref) : [...cur, { ref: sk.ref, name: sk.title || sk.key }]))
  }
  const changeModel = (v) => { setModelKey(v); try { localStorage.setItem('sw_wb_model', v) } catch { /* ignore */ } }
  const toggleRail = () => setRailCollapsed((v) => { const n = !v; try { localStorage.setItem('sw_rail_collapsed', n ? '1' : '0') } catch { /* ignore */ } return n })
  const toggleExpand = (pid) => setExpandedProjects((cur) => { const n = cur.includes(pid) ? cur.filter((x) => x !== pid) : [...cur, pid]; try { localStorage.setItem('sw_exp_projects', JSON.stringify(n)) } catch { /* ignore */ } return n })
  const changeProject = (val) => {
    const pid = val || null
    if (pid !== activeProject) {
      setActiveProject(pid)
      if (activeId) newChat()
    }
  }

  const openSession = async (s) => {
    if (busy) return
    seqRef.current += 1
    setActiveId(s.id); setSessionTitle(s.title || '新对话'); setText(''); setError(''); setMsgs([]); setLoadingSession(true)
    try {
      const d = await api(`/sessions/${s.id}`)
      const loaded = await Promise.all(listOf(d.messages).map(async (m) => {
        let artifacts = []
        if (m.run_id) {
          try { artifacts = listOf(await api(`/runs/${m.run_id}/artifacts`)) } catch { /* ignore */ }
        }
        return { role: m.role, text: asObj(m.content)?.text || '', runId: m.run_id, citations: m.citations, artifacts }
      }))
      setMsgs(loaded)
    } catch (e) { toast(e.message, 'error') } finally { setLoadingSession(false) }
  }

  const uploadFile = async (file) => {
    const tempId = 'tmp_' + Date.now().toString(36) + Math.random().toString(36).slice(2, 6)
    setAttachments((list) => [...list, { id: tempId, filename: file.name, size: file.size, uploading: true }])
    const fd = new FormData()
    fd.append('file', file)
    try {
      const r = await api('/workbench/attachments', { method: 'POST', form: true, body: fd })
      setAttachments((list) => list.map((a) => a.id === tempId ? { ...a, id: r.id, filename: r.filename, chars: r.chars, size: r.size, truncated: r.truncated, media_kind: r.media_kind || '', ocr: !!r.ocr, multimodal: !!r.multimodal, uploading: false } : a))
      if (r.truncated) toast(`附件较长，已截取前 ${r.chars} 字符参与分析`, 'info')
    } catch (e) {
      setAttachments((list) => list.filter((a) => a.id !== tempId))
      toast(`上传失败（${file.name}）：${e.message}`, 'error')
    }
  }
  const onPickFiles = (e) => {
    const files = Array.from(e.target.files || [])
    e.target.value = ''
    if (!files.length) return
    const room = 5 - attachments.filter((a) => !a.uploading).length
    if (room <= 0) { toast('单条消息最多 5 个附件', 'error'); return }
    files.slice(0, room).forEach((f) => uploadFile(f))
    if (files.length > room) toast(`单条消息最多 5 个附件，已忽略其余 ${files.length - room} 个文件`, 'error')
  }
  const removeAttachment = (id) => setAttachments((list) => list.filter((a) => a.id !== id))
  const removeKbRef = (id) => setKbRefs((list) => list.filter((k) => k.id !== id))
  const importFromDrive = async (f) => {
    setDriveBusy(f.id)
    try {
      const r = await api('/workbench/attachments/from-drive', { method: 'POST', body: { file_id: f.id } })
      setAttachments((list) => [...list, { id: r.id, filename: r.filename, chars: r.chars, size: r.size, truncated: r.truncated, media_kind: r.media_kind || '', ocr: !!r.ocr, multimodal: !!r.multimodal, uploading: false }])
      setDriveOpen(false); setMenuOpen(false)
      toast(`已引用文档：${r.filename}`)
    } catch (e) { toast(e.message, 'error') } finally { setDriveBusy('') }
  }
  const toggleKbRef = (d) => {
    setKbRefs((list) => {
      if (list.some((k) => k.id === d.id)) return list.filter((k) => k.id !== d.id)
      if (list.length >= 5) { toast('单条消息最多引用 5 个知识库', 'error'); return list }
      return [...list, { id: d.id, name: d.name }]
    })
  }
  const onDropFiles = (e) => {
    e.preventDefault(); setDragOver(false)
    const files = Array.from(e.dataTransfer?.files || [])
    if (!files.length) return
    const room = 5 - attachments.filter((a) => !a.uploading).length
    if (room <= 0) { toast('单条消息最多 5 个附件', 'error'); return }
    files.slice(0, room).forEach((f) => uploadFile(f))
  }

  const send = async (override) => {
    const ready = attachments.filter((a) => !a.uploading)
    const uploading = attachments.some((a) => a.uploading)
    const kbReady = kbRefs
    const rawText = (typeof override === 'string' ? override : text).trim()
    if (busy) {
      // While a run is in flight, sending text appends a steering instruction for the next step.
      const rid = runIdRef.current
      if (!rid || !rawText) return
      if (rawText.length > 2000) { toast('追加指令不能超过 2000 字', 'error'); return }
      try {
        await api(`/runs/${rid}/steer`, { method: 'POST', body: { text: rawText } })
        setText(''); toast('已追加指令，将在下一步生效')
        patchStream((m) => ({ ...m, steps: [...(m.steps || []), '追加指令：' + rawText.slice(0, 18)].slice(-4) }))
      } catch (e) { toast(e.message, 'error') }
      return
    }
    if (uploading) return
    if (!rawText && ready.length === 0 && kbReady.length === 0) return
    let q = rawText
    if (!q) {
      if (ready.length > 0) q = `请分析我上传的附件：${ready.map((a) => a.filename).join('、')}`
      else q = `请结合知识库回答：${kbReady.map((k) => k.name).join('、')}`
    }
    const seq = seqRef.current
    const sid0 = activeId
    const chosenSkills = skillRefs
    setError(''); setText(''); setAttachments([]); setKbRefs([]); setSkillRefs([]); setMenuOpen(false)
    setMsgs((m) => [...m, { role: 'user', text: q, attachments: ready.map((a) => ({ id: a.id, filename: a.filename, media_kind: a.media_kind })), kbRefs: kbReady.map((k) => ({ id: k.id, name: k.name })), skills: chosenSkills.map((k) => ({ ref: k.ref, name: k.name })) }, { role: 'assistant', text: '', pending: true }])
    if (!sid0) setSessionTitle(q.slice(0, 30))
    setBusy(true)
    try {
      const body = {
        text: q,
        ...(sid0 ? { session_id: sid0 } : {}),
        ...(!sid0 && activeProject ? { project_id: activeProject } : {}),
        ...(modelKey ? { model: modelKey } : {}),
        ...(chosenSkills.length ? { skills: chosenSkills.map((k) => k.ref) } : {}),
        ...(ready.length ? { attachments: ready.map((a) => a.id) } : {}),
        ...(kbReady.length ? { datasets: kbReady.map((k) => k.id) } : {}),
      }
      const r = await api('/workbench/chat', { method: 'POST', body })
      if (seqRef.current !== seq) return
      if (!sid0) setActiveId(r.session_id)
      runIdRef.current = r.run.id
      let streamed = ''
      let curStep = -1
      const streamP = streamRun(r.run.id, {
        onDelta: (d, meta) => {
          if (seqRef.current !== seq) return
          if (meta?.step !== undefined && meta.step !== curStep) { curStep = meta.step; streamed = '' }
          streamed += d
          patchStream({ stream: streamed })
        },
        onEvent: (ev, data) => {
          if (seqRef.current !== seq) return
          if (ev === 'tool.requested') {
            const label = data.builtin ? `内置工具 ${String(data.callable || '').replace('builtin://', '')}` : `调用 ${data.callable}`
            patchStream((m) => ({ ...m, steps: [...(m.steps || []), label].slice(-4) }))
          } else if (ev === 'approval.required') {
            patchStream((m) => ({ ...m, steps: [...(m.steps || []), '等待审批'].slice(-4) }))
          } else if (ev === 'plan.updated') {
            patchStream({ plan: Array.isArray(data.items) ? data.items : [] })
          }
        },
      })
      const done = await waitRun(r.run.id, 120000)
      await Promise.race([streamP, sleep(1500)])
      if (seqRef.current !== seq) return
      if (done.status === 'succeeded') {
        const out = asObj(done.output)
        let answer = out.content || out.reply || out.text || ''
        if (typeof answer !== 'string') answer = JSON.stringify(answer)
        let artifacts = []
        try { artifacts = listOf(await api(`/runs/${done.id}/artifacts`)) } catch {}
        patchPending({ text: answer || '已完成。', runId: done.id, artifacts })
      } else if (done.status === 'waiting_approval') {
        patchPending({ text: '这个任务包含需要你审批的操作（例如写数据或写文件）。批准后我会继续完成。', runId: done.id, wait: true, meta: '等待审批' })
      } else if (done.status === 'waiting_input') {
        patchPending({ text: '还需要你补充一点信息才能继续：' + (asObj(done.error, {})?.message || ''), runId: done.id, wait: true, meta: '等待输入' })
      } else if (done.status === 'failed') {
        const f = failureOf(done)
        patchPending({ text: f.text, runId: done.id, link: f.link, linkLabel: f.linkLabel })
      } else if (done.status === 'cancelled') {
        patchPending({ text: '运行已取消。', runId: done.id })
      } else {
        patchPending({ text: '任务仍在处理中，可前往运行详情查看进度。', runId: done.id, link: `/runs/${done.id}`, linkLabel: '查看运行 →' })
      }
    } catch (e) {
      if (seqRef.current === seq) {
        patchPending({ text: `发送失败：${e.message}`, isError: true })
        setError(e.message)
      }
    } finally {
      if (seqRef.current === seq) { setBusy(false); runIdRef.current = '' }
      qc.invalidateQueries({ queryKey: ['workbench-sessions'] })
      qc.invalidateQueries({ queryKey: ['workbench-projects'] })
    }
  }


  const saveAsApp = async () => {
    const lastUser = [...msgs].reverse().find((m) => m.role === 'user')?.text || text
    if (!lastUser.trim()) return
    setSavingApp(true)
    try {
      const r = await api('/workbench/quick-start', { method: 'POST', body: { scenario: 'smart', prompt: lastUser.trim() } })
      toast('已根据对话生成应用草稿')
      nav(r.next || `/apps/${r.app.id}`)
    } catch (e) { toast(e.message, 'error') } finally { setSavingApp(false) }
  }

  const downloadArtifact = async (msg, a) => {
    try { await downloadFile(`/runs/${msg.runId}/artifacts/${a.id}/download`, a.name) } catch (e) { toast(e.message, 'error') }
  }


  const attIcon = (a) => (a.media_kind === 'image' ? 'image' : a.media_kind === 'audio' ? 'audio' : a.media_kind === 'video' ? 'video' : 'file')
  const attTitle = (a) => {
    if (a.media_kind === 'image') return a.ocr ? `${a.filename}（PaddleOCR 已识别 ${a.chars} 字符）` : `${a.filename}（将由多模态模型分析）`
    if (a.media_kind === 'audio' || a.media_kind === 'video') return `${a.filename}（将由多模态模型分析）`
    return a.filename
  }
  const datasetOptions = listOf(datasetsQ.data)
  const driveList = listOf(driveFilesQ.data)
  const driveQuery = driveQ.trim().toLowerCase()
  const visibleDrive = driveQuery ? driveList.filter((f) => (f.filename || '').toLowerCase().includes(driveQuery)) : driveList
  const composer = (placeholder, big) => {
    const uploading = attachments.some((a) => a.uploading)
    const readyCount = attachments.filter((a) => !a.uploading).length
    const canSend = !uploading && (busy ? (!!runIdRef.current && !!text.trim()) : (!!text.trim() || readyCount > 0 || kbRefs.length > 0))
    const datasetList = datasetOptions
    return (
      <div
        className={`wk-composer ${big ? 'lg' : ''} ${dragOver ? 'dragover' : ''}`}
        onDragOver={(e) => { if (Array.from(e.dataTransfer?.types || []).includes('Files')) { e.preventDefault(); setDragOver(true) } }}
        onDragLeave={(e) => { if (e.currentTarget === e.target) setDragOver(false) }}
        onDrop={onDropFiles}
      >
        {(attachments.length > 0 || kbRefs.length > 0 || skillRefs.length > 0) && (
          <div className="wk-attach-row">
            {attachments.map((a) => (
              <span key={a.id} className={`wk-attach-chip ${a.uploading ? 'uploading' : ''} ${a.media_kind ? 'media' : ''}`} title={attTitle(a)}>
                <Icon name={attIcon(a)} size={13} />
                <span className="ellipsis">{a.filename}</span>
                {a.uploading
                  ? <span className="send-spin dark" title="解析中..." />
                  : <button type="button" onClick={() => removeAttachment(a.id)} aria-label={`移除 ${a.filename}`} title="移除"><Icon name="close" size={12} /></button>}
              </span>
            ))}
            {kbRefs.map((k) => (
              <span key={k.id} className="wk-attach-chip kb" title={`引用知识库：${k.name}`}>
                <Icon name="knowledge" size={13} />
                <span className="ellipsis">{k.name}</span>
                <button type="button" onClick={() => removeKbRef(k.id)} aria-label={`移除 ${k.name}`} title="移除"><Icon name="close" size={12} /></button>
              </span>
            ))}
            {skillRefs.map((sk) => (
              <span key={sk.ref} className="wk-attach-chip skill" title={`使用技能：${sk.name}`}>
                <Icon name="skills" size={13} />
                <span className="ellipsis">{sk.name}</span>
                <button type="button" onClick={() => setSkillRefs((cur) => cur.filter((x) => x.ref !== sk.ref))} aria-label={`移除 ${sk.name}`} title="移除"><Icon name="close" size={12} /></button>
              </span>
            ))}
          </div>
        )}
        <textarea
          ref={taRef} autoFocus={!activeId} rows={big ? 3 : 2} value={text} disabled={uploading}
          placeholder={busy ? '处理中… 可继续输入追加指令，Enter 发送（下一步生效）' : placeholder}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => { if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); send() } }}
        />
        <div className="wk-composer-foot">
          <div className="row" style={{ gap: 8, minWidth: 0, position: 'relative' }}>
            <button type="button" className={`wk-plus ${menuOpen ? 'active' : ''}`} onClick={() => setMenuOpen((v) => !v)} disabled={busy} title="添加文件、文档管理、知识库或技能" aria-label="添加">
              <Icon name="plus" size={20} />
            </button>
            {menuOpen && (
              <>
                <div className="wk-plus-backdrop" onClick={() => setMenuOpen(false)} />
                <div className="wk-plus-menu">
                  <button type="button" onClick={() => { setMenuOpen(false); fileRef.current?.click() }}>
                    <span className="wk-plus-menu-ico"><Icon name="upload" size={15} /></span>
                    <span><b>上传文件</b><em>文档 / 表格 / 图片 / 音频 / 视频</em></span>
                  </button>
                  <button type="button" onClick={() => { setMenuOpen(false); setDriveQ(''); setDriveOpen(true) }}>
                    <span className="wk-plus-menu-ico"><Icon name="drive" size={15} /></span>
                    <span><b>从文档管理选择</b><em>引用文档管理中的文件</em></span>
                  </button>
                  <button type="button" onClick={() => { setMenuOpen(false); setKbOpen(true) }}>
                    <span className="wk-plus-menu-ico"><Icon name="knowledge" size={15} /></span>
                    <span><b>引用知识库</b><em>按问题检索所选知识库并引用</em></span>
                  </button>
                  <button type="button" onClick={() => { setMenuOpen(false); setSkillsOpen(true); setSkillQ('') }}>
                    <span className="wk-plus-menu-ico"><Icon name="skills" size={15} /></span>
                    <span><b>添加技能</b><em>表格分析 / Word 报告 / PPT / 网页看板…</em></span>
                  </button>
                </div>
              </>
            )}
            <div className="wk-foot-pick wk-project-pick" title="项目目录：本任务归属的项目">
              <Select className="wk-ghost-select" value={activeProject || ''} onChange={(e) => changeProject(e.target.value)} onClear={() => changeProject('')} clearTitle="取消选择项目">
                <option value="">未归档项目</option>
                {projects.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
              </Select>
            </div>
            {chatModels.length > 0 && (
              <div className="wk-foot-pick" title="选择模型">
                <Select className="wk-ghost-select" value={modelKey} onChange={(e) => changeModel(e.target.value)}>
                  <option value="">默认模型</option>
                  {chatModels.map((m) => <option key={m.id} value={m.key}>{m.key}</option>)}
                </Select>
              </div>
            )}
            <input
              ref={fileRef} type="file" multiple hidden onChange={onPickFiles}
              accept=".pdf,.doc,.docx,.xls,.xlsx,.ppt,.pptx,.txt,.md,.markdown,.csv,.tsv,.json,.log,.yaml,.yml,.xml,.html,.htm,.png,.jpg,.jpeg,.webp,.bmp,.gif,.mp3,.wav,.m4a,.ogg,.flac,.aac,.mp4,.mov,.webm,.mkv"
            />
            
          </div>
          <button className="send-arrow wk-send" onClick={() => send()} disabled={!canSend} aria-label={busy ? '追加指令' : '发送'} title={busy ? '追加指令（Enter）' : '发送（Enter）'}>
            {busy && !(text.trim() && runIdRef.current) ? <span className="send-spin" /> : <Icon name="arrowUp" size={18} />}
          </button>
        </div>
      </div>
    )
  }

  return (
    <div className={`wk-shell ${railCollapsed ? 'no-rail' : ''}`}>
      {!railCollapsed && (
      <aside className="wk-rail">
        <div className="wk-rail-top">
          <button className="btn btn-primary wk-new" onClick={newTask}><Icon name="plus" size={14} />新任务</button>
        </div>
          <div className="wk-rail-scroll">
            <div className="wk-rail-head-row">
              <span className="wk-rail-label">项目</span>
              <button type="button" className="wk-rail-mini" onClick={() => { setNewProjName(''); setProjModalOpen(true) }} title="新建项目"><Icon name="plus" size={13} />新建</button>
            </div>
            <div className="wk-proj-list">
              {projects.map((p) => {
                const open = expandedProjects.includes(p.id)
                const tasks = sessions.filter((x) => x.project_id === p.id)
                return (
                  <div key={p.id} className="wk-proj-node">
                    <div className={`wk-proj-row ${activeProject === p.id ? 'active' : ''}`} onClick={() => { setActiveProject(p.id); toggleExpand(p.id) }} role="button" tabIndex={0} onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setActiveProject(p.id); toggleExpand(p.id) } }} title={open ? '收起任务' : '展开任务'}>
                      <span className="wk-proj-exp" aria-hidden="true">
                        <Icon name="chevronRight" size={13} style={{ transform: open ? 'rotate(90deg)' : 'none', transition: 'transform .15s' }} />
                      </span>
                      <span className="wk-proj-name ellipsis">{p.name}</span>
                      <span className="wk-proj-actions" onClick={(e) => e.stopPropagation()}>
                        <button type="button" className="wk-proj-act" onClick={() => openProject(p.id)} title="在此项目中新建任务" aria-label="新建任务"><Icon name="chatPlus" size={15} /></button>
                        <MoreMenu items={[
                          { label: '在此项目中新建任务', onClick: () => openProject(p.id) },
                          { label: '重命名项目', onClick: () => setRenameProj({ id: p.id, name: p.name }) },
                          { label: '删除项目', danger: true, onClick: () => deleteProject(p) },
                        ]} />
                      </span>
                    </div>
                    {open && (
                      <div className="wk-proj-tasks">
                        {tasks.length === 0 && <div className="wk-proj-empty">暂无任务</div>}
                        {tasks.map((t) => renderTaskRow(t, true))}
                      </div>
                    )}
                  </div>
                )
              })}
              {projects.length === 0 && <div className="wk-rail-empty">把相关任务归到「项目」里，便于回看与续做</div>}
            </div>
            <div className="wk-rail-head-row" style={{ marginTop: 12 }}>
              <span className="wk-rail-label">最近任务</span>
            </div>
            {sessions.filter((x) => !x.project_id).length === 0 && <div className="wk-rail-empty">暂无未归档任务</div>}
            {sessions.filter((x) => !x.project_id).map((x) => renderTaskRow(x, false))}
          </div>
      </aside>
      )}

      <section className="wk-main">
        <header className="wk-top">
          <div className="row wk-top-left">
            <button type="button" className={`wk-iconbtn wk-top-expand ${railCollapsed ? 'collapsed' : ''}`} onClick={toggleRail} title={railCollapsed ? '展开历史' : '收起历史'} aria-label={railCollapsed ? '展开历史' : '收起历史'}>
              <Icon name="panelLeft" size={17} />
            </button>
            <span className="wk-avatar"><SwMark size={22} /></span>
            <div className="wk-top-title ellipsis">{activeId ? (sessionTitle || '新任务') : (activeProjectObj ? `项目 · ${activeProjectObj.name}` : 'SuperWork 助手')}</div>
          </div>
        </header>

        {!activeId ? (
          <div className="wk-empty">
            <div className="wk-empty-inner">
              <div className="wk-greet">{greet}，{name}</div>
              <div className="wk-greet-sub">今天想让我帮你解决什么问题？</div>
              {composer('输入你要解决的问题，例如：帮我梳理一份合同审查清单，按风险等级排序…', true)}
              {error && <div style={{ marginTop: 10 }}><Alert kind="error">{error}</Alert></div>}
              {!hasChatModel && (
                <div style={{ marginTop: 10 }}>
                  <Alert kind="warn">尚未配置可用的 chat 模型，发送前请先到 <Link to="/models">模型</Link> 添加并启用模型服务。</Alert>
                </div>
              )}
              {recommendedPlugins.length > 0 && (
                <>
                  <div className="wk-section-label">业务插件<span>合同审查 / 招投标审核等专业工作台</span></div>
                  <div className="wk-app-grid">
                    {recommendedPlugins.map((p) => (
                      <button key={p.key} className="wk-app-card" onClick={() => nav(`/plugins/${p.key}`)}>
                        <AppIcon size={36} />
                        <span className="wk-app-card-main">
                          <span className="wk-app-card-name ellipsis">{p.title}</span>
                          <span className="wk-app-card-desc">{p.description || '业务插件'}</span>
                        </span>
                        <span className="wk-app-card-go">进入<Icon name="chevronRight" size={12} /></span>
                      </button>
                    ))}
                  </div>
                </>
              )}
              <div className="wk-section-label" style={{ marginTop: 18 }}>或直接问助手<span>自由描述任务，助手帮你拆解与处理</span></div>
              <div className="wk-suggest-grid">
                {SUGGESTIONS.map((s) => (
                  <button key={s.title} className="wk-suggest" onClick={() => send(s.text)} disabled={busy}>
                    <span className="wk-suggest-ico"><Icon name={s.icon} size={16} /></span>
                    <span style={{ minWidth: 0 }}>
                      <span className="wk-suggest-title">{s.title}</span>
                      <span className="wk-suggest-text">{s.text}</span>
                    </span>
                  </button>
                ))}
              </div>
            </div>
          </div>
        ) : (
          <>
            <div className="wk-thread" ref={msgsRef}>
              <div className="wk-thread-inner">
                {loadingSession && <div className="muted" style={{ padding: 12 }}>加载会话...</div>}
                {!loadingSession && msgs.length === 0 && (
                  <div className="wk-thread-empty">
                    <span className="wk-avatar lg"><SwMark size={32} /></span>
                    <div style={{ marginTop: 10 }}>直接说出你要解决的问题，我会给出拆解与结果</div>
                  </div>
                )}
                {msgs.map((m, i) => m.role === 'user' ? (
                  <div key={i} className="wk-msg user">
                    <div className="wk-bubble">
                      {m.text}
                      {(m.attachments?.length > 0 || m.kbRefs?.length > 0 || m.skills?.length > 0) && (
                        <div className="wk-bubble-files">
                          {m.attachments?.map((a) => <span key={a.id} className="wk-bubble-file"><Icon name={attIcon(a)} size={12} />{a.filename}</span>)}
                          {m.kbRefs?.map((k) => <span key={k.id} className="wk-bubble-file"><Icon name="knowledge" size={12} />{k.name}</span>)}
                          {m.skills?.map((k) => <span key={k.ref} className="wk-bubble-file"><Icon name="skills" size={12} />{k.name}</span>)}
                        </div>
                      )}
                    </div>
                  </div>
                ) : (
                  <div key={i} className="wk-msg assistant">
                    <div className="wk-msg-ava"><SwMark size={20} /></div>
                    <div className="wk-msg-body">
                      <div className={`wk-bubble ${m.pending ? 'streaming' : ''}`}>
                        {m.pending
                          ? (m.stream ? <span className="wk-stream">{m.stream}</span> : <span className="wk-thinking"><i /><i /><i /></span>)
                          : m.text}
                      </div>
                      {m.pending && m.steps?.length > 0 && (
                        <div className="wk-steps">
                          {m.steps.map((s, si) => <span key={si} className="wk-step"><i />{s}</span>)}
                        </div>
                      )}
                      {m.plan?.length > 0 && (
                        <div className="wk-plan">
                          {m.plan.map((p, pi) => (
                            <span key={pi} className={`wk-plan-item ${p.status || 'pending'}`}>
                              <i>{p.status === 'done' ? '✓' : p.status === 'doing' ? '●' : '○'}</i>{p.title}
                            </span>
                          ))}
                        </div>
                      )}
                      {!m.pending && (m.artifacts?.length > 0 || m.runId) && (
                        <div className="wk-msg-meta">
                          {m.meta && <Badge tone="warn">{m.meta}</Badge>}
                          {m.runId && (
                            m.link
                              ? <Link to={m.link}>{m.linkLabel || '查看详情 →'}</Link>
                              : <Link to={`/runs/${m.runId}`}>查看运行 {String(m.runId).slice(0, 8)} →</Link>
                          )}
                          {m.citations?.length > 0 && <span>引用 {m.citations.length} 条</span>}
                        </div>
                      )}
                      {m.artifacts?.length > 0 && (
                        <div className="wk-artifacts">
                          {m.artifacts.map((a) => (
                            <ArtifactCard key={a.id} runId={m.runId} a={a} onDownload={(x) => downloadArtifact(m, x)} />
                          ))}
                        </div>
                      )}
                    </div>
                  </div>
                ))}
              </div>
            </div>
            <div className="wk-input-dock">
              <div className="wk-input-inner">
                {error && <div style={{ marginBottom: 8 }}><Alert kind="error">{error}</Alert></div>}
                {!hasChatModel && (
                  <div style={{ marginBottom: 8 }}>
                    <Alert kind="warn">尚未配置可用的 chat 模型，发送后可能无法得到回复。<Link to="/models" style={{ marginLeft: 6 }}>去配置模型 →</Link></Alert>
                  </div>
                )}
                {composer('继续提问，或补充你的要求…', false)}
              </div>
            </div>
          </>
        )}
      </section>
      {driveOpen && (
        <Modal title="从文档管理选择文件" onClose={() => setDriveOpen(false)} wide>
          <div className="row" style={{ marginBottom: 10 }}>
            <input className="input" style={{ flex: 1 }} placeholder="搜索文档管理中的文件" value={driveQ} onChange={(e) => setDriveQ(e.target.value)} autoFocus />
            <span className="small muted">选用后会自动解析文档内容作为对话附件</span>
          </div>
          <div className="wk-drive-list">
            {driveFilesQ.isLoading && <div className="small muted" style={{ padding: 10 }}>加载中...</div>}
            {!driveFilesQ.isLoading && visibleDrive.length === 0 && <div className="empty">{driveList.length === 0 ? '文档管理暂无文件，可先到「文档管理」上传' : '没有匹配的文件'}</div>}
            {visibleDrive.map((f) => (
              <div key={f.id} className="wk-drive-row">
                <span className="wk-drive-ico"><Icon name={/\.(png|jpe?g|webp|bmp|gif)$/i.test(f.filename) ? 'image' : /\.(mp3|wav|m4a|ogg|flac|aac)$/i.test(f.filename) ? 'audio' : /\.(mp4|mov|webm|mkv)$/i.test(f.filename) ? 'video' : 'file'} size={16} /></span>
                <div style={{ minWidth: 0, flex: 1 }}>
                  <div className="ellipsis fw600" style={{ fontSize: 13.5 }}>{f.filename}</div>
                  <div className="small muted">{Math.max(1, Math.round((f.size || 0) / 1024))} KB · {fmtTime(f.created_at)}</div>
                </div>
                <button className="btn btn-sm btn-primary" disabled={driveBusy === f.id} onClick={() => importFromDrive(f)}>{driveBusy === f.id ? '解析中...' : '选用'}</button>
              </div>
            ))}
          </div>
        </Modal>
      )}
      {kbOpen && (
        <Modal title="引用知识库" onClose={() => setKbOpen(false)} wide>
          <div className="small muted" style={{ marginBottom: 10 }}>选择后，发送消息时会按你的问题在所选知识库中检索并引用相关片段；单条消息最多 5 个。</div>
          {datasetsQ.isLoading && <div className="small muted" style={{ padding: 10 }}>加载中...</div>}
          {!datasetsQ.isLoading && datasetOptions.length === 0 && <div className="empty">暂无知识库，请先到「知识库」创建并上传文档</div>}
          <div className="wk-kb-list">
            {datasetOptions.map((d) => {
              const on = kbRefs.some((k) => k.id === d.id)
              return (
                <button type="button" key={d.id} className={`wk-kb-row ${on ? 'on' : ''}`} onClick={() => toggleKbRef(d)}>
                  <span className="wk-kb-check">{on ? <Icon name="check" size={13} /> : null}</span>
                  <span className="wk-kb-ico"><Icon name="knowledge" size={16} /></span>
                  <span style={{ minWidth: 0, flex: 1, textAlign: 'left' }}>
                    <span className="ellipsis fw600" style={{ fontSize: 13.5, display: 'block' }}>{d.name}</span>
                    <span className="small muted ellipsis" style={{ display: 'block' }}>{d.description || '知识库'} · {d.doc_count !== undefined ? `${d.doc_count} 文档` : (d.space_name || '数据集')}</span>
                  </span>
                </button>
              )
            })}
          </div>
          <div className="modal-actions">
            <span className="small muted" style={{ marginRight: 'auto' }}>已选 {kbRefs.length}/5</span>
            <button className="btn" onClick={() => setKbOpen(false)}>取消</button>
            <button className="btn btn-primary" onClick={() => { setKbOpen(false); setMenuOpen(false) }}>完成</button>
          </div>
        </Modal>
      )}
      {renameTask && (
        <Modal title="重命名任务" onClose={() => setRenameTask(null)}>
          <Field label="任务名称">
            <div className="wk-proj-name-wrap">
              <input
                className="input" autoFocus maxLength={60} placeholder="请输入任务名称" value={renameTask.title}
                onChange={(e) => setRenameTask({ ...renameTask, title: e.target.value.slice(0, 60) })}
                onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); saveTaskTitle() } }}
              />
              <span className="wk-proj-name-count">{renameTask.title.length}/60</span>
            </div>
          </Field>
          <div className="modal-actions" style={{ justifyContent: 'center', gap: 10 }}>
            <button type="button" className="btn btn-primary" onClick={saveTaskTitle} disabled={!renameTask.title.trim()}>保存</button>
            <button type="button" className="btn" onClick={() => setRenameTask(null)}>取消</button>
          </div>
        </Modal>
      )}
      {renameProj && (
        <Modal title="重命名项目" onClose={() => setRenameProj(null)}>
          <Field label="项目名称">
            <div className="wk-proj-name-wrap">
              <input
                className="input" autoFocus maxLength={50} placeholder="请输入项目名称" value={renameProj.name}
                onChange={(e) => setRenameProj({ ...renameProj, name: e.target.value.slice(0, 50) })}
                onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); updateProjectName() } }}
              />
              <span className="wk-proj-name-count">{renameProj.name.length}/50</span>
            </div>
          </Field>
          <div className="modal-actions" style={{ justifyContent: 'center', gap: 10 }}>
            <button type="button" className="btn btn-primary" onClick={updateProjectName} disabled={!renameProj.name.trim()}>保存</button>
            <button type="button" className="btn" onClick={() => setRenameProj(null)}>取消</button>
          </div>
        </Modal>
      )}
      {projModalOpen && (
        <Modal title="新建项目" onClose={() => setProjModalOpen(false)}>
          <Field label="项目名称">
            <div className="wk-proj-name-wrap">
              <input
                className="input" autoFocus maxLength={50} placeholder="请输入项目名称" value={newProjName}
                onChange={(e) => setNewProjName(e.target.value.slice(0, 50))}
                onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); createProject() } }}
              />
              <span className="wk-proj-name-count">{newProjName.length}/50</span>
            </div>
          </Field>
          <div className="modal-actions" style={{ justifyContent: 'center', gap: 10 }}>
            <button type="button" className="btn btn-primary" onClick={createProject} disabled={!newProjName.trim()}>确定</button>
            <button type="button" className="btn" onClick={() => { setProjModalOpen(false); setNewProjName('') }}>取消</button>
          </div>
        </Modal>
      )}
      {skillsOpen && (
        <Modal title="添加技能" onClose={() => setSkillsOpen(false)} wide>
          <div className="row" style={{ marginBottom: 10 }}>
            <input className="input" style={{ flex: 1 }} placeholder="搜索技能（表格分析 / 报告 / PPT / 看板…）" value={skillQ} onChange={(e) => setSkillQ(e.target.value)} autoFocus />
            <span className="small muted">已选 {skillRefs.length} 个 · 技能说明随本轮对话注入</span>
          </div>
          {skillsQ.isLoading && <div className="small muted" style={{ padding: 10 }}>加载中...</div>}
          {!skillsQ.isLoading && filteredSkills.length === 0 && <div className="empty">暂无可用技能</div>}
          <div className="wk-kb-list">
            {filteredSkills.map((sk) => {
              const on = skillRefs.some((x) => x.ref === sk.ref)
              return (
                <button type="button" key={sk.ref} className={`wk-kb-row ${on ? 'on' : ''}`} onClick={() => toggleSkill(sk)}>
                  <span className="wk-kb-check">{on ? <Icon name="check" size={13} /> : null}</span>
                  <span className="wk-kb-ico"><Icon name="skills" size={16} /></span>
                  <span style={{ minWidth: 0, flex: 1, textAlign: 'left' }}>
                    <span className="ellipsis fw600" style={{ fontSize: 13.5, display: 'block' }}>{sk.title || sk.key}{sk.category ? ` · ${sk.category}` : ''}</span>
                    <span className="small muted ellipsis" style={{ display: 'block' }}>{sk.description || '技能'}</span>
                  </span>
                </button>
              )
            })}
          </div>
          <div className="modal-actions">
            <span className="small muted" style={{ marginRight: 'auto' }}>最多 10 个</span>
            <button className="btn" onClick={() => setSkillsOpen(false)}>取消</button>
            <button className="btn btn-primary" onClick={() => setSkillsOpen(false)}>完成</button>
          </div>
        </Modal>
      )}
    </div>
  )
}

// ArtifactCard renders run artifacts inline when previewable (images / PDF / HTML) plus a download chip.
function ArtifactCard({ runId, a, onDownload }) {
  const [url, setUrl] = useState('')
  const [text, setText] = useState('')
  const name = a.name || ''
  const mime = a.mime || ''
  const isImg = mime.startsWith('image/') || /\.(png|jpe?g|webp|gif|bmp|svg)$/i.test(name)
  const isHtml = /\.html?$/i.test(name)
  const isPdf = mime.includes('pdf') || /\.pdf$/i.test(name)
  useEffect(() => {
    if (!runId || !a.id || !(isImg || isPdf || isHtml)) return
    let u = ''
    let cancelled = false
    fetch(`/api/v1/runs/${runId}/artifacts/${a.id}/download`, { headers: { Authorization: 'Bearer ' + getToken() } })
      .then((r) => (isHtml ? r.text() : r.blob()))
      .then((buf) => {
        if (cancelled) return
        if (isHtml) setText(String(buf).replace(/<script[\s\S]*?<\/script>/gi, ''))
        else { u = URL.createObjectURL(buf); setUrl(u) }
      })
      .catch(() => {})
    return () => { cancelled = true; if (u) URL.revokeObjectURL(u) }
  }, [runId, a.id, isImg, isPdf, isHtml])
  return (
    <div className={`wk-art-card ${(isImg || isHtml || isPdf) ? 'preview' : ''}`}>
      {isImg && url && <img className="wk-art-img" src={url} alt={name} onClick={() => onDownload(a)} />}
      {isPdf && url && <iframe className="wk-art-frame" title={name} src={url} />}
      {isHtml && text && <iframe className="wk-art-frame" title={name} sandbox="" srcDoc={text} />}
      <button type="button" className="wk-artifact" onClick={() => onDownload(a)} title={`下载 ${name}`}>
        <Icon name="download" size={12} /><span className="ellipsis">{name}</span>
      </button>
    </div>
  )
}
