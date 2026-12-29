import { Children, Fragment, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { fmtTime, shortId } from './api'
import Icon from './icons'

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
    ready: '就绪', indexing: '索引中', parsing: '解析中', active: '正常', disabled: '已禁用',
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


function collectOptions(children, out = []) {
  Children.forEach(children, (n) => {
    if (n === null || n === undefined || typeof n === 'boolean') return
    if (Array.isArray(n)) { collectOptions(n, out); return }
    if (n.type === Fragment) { collectOptions(n.props.children, out); return }
    if (n.type === 'option') {
      const label = Children.toArray(n.props.children)
        .map((c) => (typeof c === 'string' || typeof c === 'number' ? String(c) : (c?.props?.children ?? '')))
        .join('')
      out.push({ value: n.props.value !== undefined ? String(n.props.value) : label, label, disabled: !!n.props.disabled })
    } else if (n.type === 'optgroup') {
      collectOptions(n.props.children, out)
    }
  })
  return out
}

/**
 * 自定义下拉选择组件：与原生 <select> 用法兼容（onChange 接收 {target:{value}}），
 * 弹出面板带圆角、阴影、hover / 选中态、勾选标记；选项超过 7 个自动出现搜索框，支持键盘上下与回车。
 */
export function Select({ value, onChange, children, className = 'input', style, disabled, placeholder = '请选择', onClear, clearTitle = '清除' }) {
  const [open, setOpen] = useState(false)
  const [pos, setPos] = useState({ left: 0, top: 0, bottom: 0, minWidth: 120, up: false })
  const [q, setQ] = useState('')
  const [hi, setHi] = useState(-1)
  const rootRef = useRef(null)
  const menuRef = useRef(null)
  const triggerRef = useRef(null)
  const options = useMemo(() => collectOptions(children), [children])
  const curVal = value === undefined || value === null ? '' : String(value)
  const cur = options.find((o) => o.value === curVal)
  const filtered = useMemo(() => {
    const kw = q.trim().toLowerCase()
    return kw ? options.filter((o) => o.label.toLowerCase().includes(kw) || o.value.toLowerCase().includes(kw)) : options
  }, [options, q])
  const searchable = options.length > 7

  const place = () => {
    const r = triggerRef.current?.getBoundingClientRect()
    if (!r) return
    const maxW = Math.min(420, window.innerWidth - 16)
    // Clamp using the menu's real rendered width when available (fallback to trigger width),
    // so narrow menus near the right edge stay aligned under their trigger instead of jumping left.
    const menuW = menuRef.current?.getBoundingClientRect().width || Math.min(r.width, maxW)
    const left = Math.max(8, Math.min(r.left, window.innerWidth - menuW - 8))
    const spaceBelow = window.innerHeight - r.bottom
    const up = spaceBelow < 280 && r.top > spaceBelow
    setPos({ left, top: r.bottom + 5, bottom: window.innerHeight - r.top + 5, minWidth: Math.min(r.width, maxW), up })
  }

  // After the portal menu mounts (or its content changes), re-clamp against its actual width.
  useLayoutEffect(() => {
    if (!open) return
    const el = menuRef.current
    const tr = triggerRef.current
    if (!el || !tr) return
    const t = tr.getBoundingClientRect()
    const w = el.getBoundingClientRect().width
    const left = Math.max(8, Math.min(t.left, window.innerWidth - w - 8))
    if (Math.abs(left - pos.left) > 0.5) setPos((p) => ({ ...p, left }))
  })

  useEffect(() => {
    if (!open) return
    const onDoc = (e) => {
      if (rootRef.current?.contains(e.target) || menuRef.current?.contains(e.target)) return
      setOpen(false); setQ('')
    }
    const onMove = () => place()
    document.addEventListener('mousedown', onDoc)
    window.addEventListener('resize', onMove)
    window.addEventListener('scroll', onMove, true)
    return () => {
      document.removeEventListener('mousedown', onDoc)
      window.removeEventListener('resize', onMove)
      window.removeEventListener('scroll', onMove, true)
    }
  }, [open])

  const openMenu = () => {
    if (disabled) return
    if (open) { setOpen(false); setQ(''); return }
    place()
    setQ('')
    setHi(Math.max(0, options.findIndex((o) => o.value === curVal)))
    setOpen(true)
  }
  const choose = (opt) => {
    if (!opt || opt.disabled) return
    onChange?.({ target: { value: opt.value } })
    setOpen(false); setQ('')
  }
  const onKeyDown = (e) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (!open) { openMenu(); return }
      const dir = e.key === 'ArrowDown' ? 1 : -1
      setHi((i) => {
        if (filtered.length === 0) return -1
        let n = i
        for (let k = 0; k < filtered.length; k++) {
          n = (n + dir + filtered.length) % filtered.length
          if (!filtered[n]?.disabled) break
        }
        return n
      })
    } else if (e.key === 'Enter' && open) {
      e.preventDefault()
      choose(filtered[hi])
    } else if (e.key === 'Escape' && open) {
      e.preventDefault(); setOpen(false); setQ('')
    } else if (e.key === ' ' && !open) {
      e.preventDefault(); openMenu()
    }
  }
  const triggerStyle = style?.height !== undefined ? { height: style.height } : undefined
  const hasClear = typeof onClear === 'function' && curVal !== ''
  return (
    <div className={`sw-select-root ${hasClear ? 'has-clear' : ''} ${open ? 'open' : ''}`} style={style} ref={rootRef}>
      <button
        type="button" ref={triggerRef} className={`${className || 'input'} sw-select ${open ? 'open' : ''}`}
        style={triggerStyle} disabled={disabled} onClick={openMenu} onKeyDown={onKeyDown}
        aria-haspopup="listbox" aria-expanded={open}
      >
        <span className={`sw-select-label ellipsis ${cur ? '' : 'placeholder'}`}>{cur ? cur.label : placeholder}</span>
        <span className="sw-select-trail">
          <Icon name="chevron" size={14} className="sw-select-caret" />
          {hasClear && (
            <span
              role="button" tabIndex={-1} className="sw-select-x" title={clearTitle} aria-label={clearTitle}
              onMouseDown={(e) => { e.preventDefault(); e.stopPropagation() }}
              onClick={(e) => { e.preventDefault(); e.stopPropagation(); setOpen(false); setQ(''); onClear() }}
            >
              <Icon name="close" size={12} />
            </span>
          )}
        </span>
      </button>
      {open && createPortal(
        <div
          ref={menuRef} className="sw-select-menu" role="listbox"
          style={{
            left: pos.left, minWidth: pos.minWidth, maxWidth: Math.min(420, window.innerWidth - 16),
            ...(pos.up ? { bottom: pos.bottom, top: 'auto' } : { top: pos.top, bottom: 'auto' }),
          }}
        >
          {searchable && (
            <div className="sw-select-search">
              <Icon name="search" size={13} />
              <input autoFocus value={q} onChange={(e) => { setQ(e.target.value); setHi(0) }} placeholder="搜索选项" onKeyDown={onKeyDown} />
            </div>
          )}
          <div className="sw-select-list">
            {filtered.map((o, i) => (
              <div
                key={`${o.value}-${i}`} role="option" aria-selected={o.value === curVal}
                className={`sw-select-opt ${o.value === curVal ? 'selected' : ''} ${i === hi ? 'hi' : ''} ${o.disabled ? 'disabled' : ''}`}
                onMouseEnter={() => setHi(i)} onMouseDown={(e) => { e.preventDefault(); choose(o) }}
              >
                <span className="ellipsis">{o.label}</span>
                {o.value === curVal && <Icon name="check" size={14} />}
              </div>
            ))}
            {filtered.length === 0 && <div className="sw-select-empty">无匹配项</div>}
          </div>
        </div>,
        document.body
      )}
    </div>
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


// MoreMenu is a compact "更多" dropdown rendered in a portal (so table/card overflow never clips it).
export function MoreMenu({ items = [], label = '更多' }) {
  const [pos, setPos] = useState(null)
  const btnRef = useRef(null)
  const popRef = useRef(null)
  useEffect(() => {
    if (!pos) return
    const onDoc = (e) => {
      if (btnRef.current?.contains(e.target) || popRef.current?.contains(e.target)) return
      setPos(null)
    }
    const onKey = (e) => { if (e.key === 'Escape') setPos(null) }
    document.addEventListener('mousedown', onDoc)
    document.addEventListener('keydown', onKey)
    return () => { document.removeEventListener('mousedown', onDoc); document.removeEventListener('keydown', onKey) }
  }, [pos])
  const toggle = (e) => {
    e.stopPropagation()
    if (pos) { setPos(null); return }
    const r = btnRef.current?.getBoundingClientRect()
    if (!r) return
    const width = 136
    const left = Math.max(8, Math.min(r.right - width, window.innerWidth - width - 8))
    setPos({ left, top: r.bottom + 4, width })
  }
  const visible = items.filter(Boolean)
  if (visible.length === 0) return null
  return (
    <span className="more-menu">
      <button type="button" ref={btnRef} className="more-menu-btn" onClick={toggle} title={label} aria-label={label} aria-haspopup="menu">⋯</button>
      {pos && createPortal(
        <div ref={popRef} className="more-menu-pop" role="menu" style={{ left: pos.left, top: pos.top, width: pos.width }}>
          {visible.map((it, i) => (
            <button key={i} type="button" role="menuitem" disabled={it.disabled} className={`more-menu-item ${it.danger ? 'danger' : ''}`} onClick={(e) => { e.stopPropagation(); setPos(null); it.onClick?.() }}>{it.label}</button>
          ))}
        </div>,
        document.body,
      )}
    </span>
  )
}
