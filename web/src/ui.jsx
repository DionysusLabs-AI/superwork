import { useEffect, useState } from 'react'
import { fmtTime, shortId } from './api'

export function Badge({ children, tone = 'muted' }) {
  return <span className={`badge badge-${tone}`}>{children}</span>
}

export function statusTone(status) {
  switch (status) {
    case 'succeeded': case 'published': case 'ready': case 'approved': case 'active': case 'ok': return 'ok'
    case 'failed': case 'rejected': case 'expired': case 'error': return 'danger'
    case 'running': case 'queued': case 'waiting_approval': case 'waiting_input': case 'pending': case 'draft': case 'pending_approval': return 'warn'
    case 'archived': case 'cancelled': return 'muted'
    default: return 'info'
  }
}

export function StatusBadge({ status }) {
  const labels = {
    succeeded: '成功', failed: '失败', cancelled: '已取消', running: '运行中', queued: '排队中',
    waiting_approval: '待审批', waiting_input: '待输入', published: '已发布', draft: '草稿', archived: '已下架',
    pending_approval: '待审批', pending: '待处理', approved: '已通过', rejected: '已驳回', expired: '已过期',
    ready: '就绪', indexing: '索引中', parsing: '解析中',
  }
  return <Badge tone={statusTone(status)}>{labels[status] || status}</Badge>
}

export function Modal({ title, onClose, children, wide, narrow }) {
  if (!title) return null
  return (
    <div className="modal-backdrop" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose?.() }}>
      <div className={`modal ${wide ? 'wide' : ''} ${narrow ? 'narrow' : ''}`}>
        <div className="modal-head">
          <h3>{title}</h3>
          <button className="btn btn-ghost btn-sm btn-icon" onClick={onClose} aria-label="关闭">✕</button>
        </div>
        {children}
      </div>
    </div>
  )
}

export function Field({ label, hint, children }) {
  return (
    <div className="field">
      <label>{label}</label>
      {children}
      {hint && <span className="hint">{hint}</span>}
    </div>
  )
}

export function Alert({ kind = 'info', children }) {
  if (!children) return null
  return <div className={`alert alert-${kind}`}>{children}</div>
}

export function Json({ value, light }) {
  if (value === undefined || value === null) return <span className="muted">-</span>
  return <pre className={light ? 'code-light' : 'code'}>{typeof value === 'string' ? value : JSON.stringify(value, null, 2)}</pre>
}

export function Empty({ children }) {
  return <div className="empty">{children || '暂无数据'}</div>
}

export function KV({ items }) {
  return (
    <dl className="kv">
      {items.filter(Boolean).map(([k, v], i) => (
        <div key={i} style={{ display: 'contents' }}>
          <dt>{k}</dt><dd>{v}</dd>
        </div>
      ))}
    </dl>
  )
}

let toastListener = null

export function toast(msg, kind = 'ok') {
  if (toastListener) toastListener({ msg, kind, id: Date.now() + Math.random() })
}

export function ToastHost() {
  const [items, setItems] = useState([])
  useEffect(() => {
    toastListener = (t) => {
      setItems((prev) => [...prev.slice(-2), t])
      setTimeout(() => setItems((prev) => prev.filter((x) => x.id !== t.id)), 3600)
    }
    return () => { toastListener = null }
  }, [])
  return (
    <>
      {items.map((t) => (
        <div key={t.id} className={`toast ${t.kind === 'error' ? 'error' : t.kind === 'ok' ? 'ok' : ''}`}>{t.msg}</div>
      ))}
    </>
  )
}

export function JsonEditor({ value, onChange, rows = 8, placeholder }) {
  const [text, setText] = useState(() => (value === undefined ? '' : typeof value === 'string' ? value : JSON.stringify(value, null, 2)))
  const [err, setErr] = useState('')
  const change = (v) => {
    setText(v)
    if (!v.trim()) { setErr(''); onChange?.(''); return }
    try { onChange?.(JSON.parse(v)); setErr('') } catch (e) { setErr('JSON 格式错误: ' + e.message) }
  }
  return (
    <>
      <textarea className="input mono" rows={rows} value={text} placeholder={placeholder} onChange={(e) => change(e.target.value)} />
      {err && <span className="small" style={{ color: 'var(--danger)' }}>{err}</span>}
    </>
  )
}

export function DiffView({ diff }) {
  if (!diff) return null
  return (
    <div className="stack">
      <div className="row">
        <Badge tone={diff.pending ? 'warn' : 'ok'}>{diff.pending ? '有未发布变更' : '与已发布版本一致'}</Badge>
        <span className="small muted">已发布版本 v{diff.published_version} · 草稿 hash {shortId(diff.draft_hash)}</span>
      </div>
      {diff.categories.length === 0 && <Alert kind="info">暂无差异</Alert>}
      {diff.categories.map((cat) => (
        <div key={cat.category} className="card" style={{ padding: 14 }}>
          <div className="card-title" style={{ marginBottom: 8 }}>{cat.category}（{cat.changes.length}）</div>
          {cat.changes.map((ch) => (
            <div key={ch.field} className="small" style={{ marginBottom: 8 }}>
              <b>{ch.field}</b>
              <div className="code-light">- {JSON.stringify(ch.from)}</div>
              <div className="code-light" style={{ marginTop: 4, borderColor: '#86efac', background: '#f0fdf4' }}>+ {JSON.stringify(ch.to)}</div>
            </div>
          ))}
        </div>
      ))}
      <details>
        <summary style={{ cursor: 'pointer', fontWeight: 600 }}>YAML 视图</summary>
        <pre className="code" style={{ marginTop: 8 }}>{diff.yaml}</pre>
      </details>
    </div>
  )
}

export function EventList({ events }) {
  const tone = (t) => t.startsWith('error') || t.includes('failed') || t === 'run.finished' ? 'danger'
    : t.includes('approval') || t.includes('waiting') ? 'warn'
    : t.includes('started') || t === 'tool.result' || t === 'run.started' ? 'info' : 'ok'
  return (
    <div className="events">
      {events.map((ev) => (
        <div key={ev.seq} className={`event ${tone(ev.type)}`}>
          <div className="row-between">
            <span className="etype">#{ev.seq} {ev.type}</span>
            <span className="small muted">{fmtTime(ev.ts || ev.created_at)}</span>
          </div>
          <div className="edata">{JSON.stringify(ev.data, null, 2)}</div>
        </div>
      ))}
    </div>
  )
}
