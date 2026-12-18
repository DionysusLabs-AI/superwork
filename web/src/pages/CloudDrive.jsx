import { useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api, downloadFile, fmtTime, listOf } from '../api'
import { Alert, Badge, toast } from '../ui'
import Icon from '../icons'

function fmtSize(n) {
  if (!n) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(2)} MB`
}

export default function CloudDrive() {
  const qc = useQueryClient()
  const filesQ = useQuery({ queryKey: ['drive-files'], queryFn: () => api('/drive/files') })
  const fileRef = useRef(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')

  const upload = async (file) => {
    if (!file) return
    if (file.size > 20 * 1024 * 1024) { setErr('单文件不超过 20MB'); return }
    setBusy(true); setErr('')
    const fd = new FormData()
    fd.append('file', file)
    try {
      await api('/drive/files', { method: 'POST', form: true, body: fd })
      toast('文件已上传到云盘')
      qc.invalidateQueries({ queryKey: ['drive-files'] })
    } catch (e) { setErr(e.message) } finally { setBusy(false) }
  }
  const del = async (f) => {
    if (!confirm(`确认删除云盘文件「${f.filename}」？`)) return
    try { await api(`/drive/files/${f.id}`, { method: 'DELETE' }); qc.invalidateQueries({ queryKey: ['drive-files'] }); toast('已删除') } catch (e) { toast(e.message, 'error') }
  }
  const download = async (f) => {
    try { await downloadFile(`/drive/files/${f.id}/download`, f.filename) } catch (e) { toast(e.message, 'error') }
  }

  const files = listOf(filesQ.data)
  const totalSize = files.reduce((s, f) => s + (f.size || 0), 0)

  return (
    <div>
      <div className="page-head">
        <div>
          <h1>云盘</h1>
          <p>应用附件与企业文件（S3 对象存储 SeaweedFS），受空间权限控制；文件可下载并记录上传/删除审计。</p>
        </div>
        <div className="actions">
          <input ref={fileRef} type="file" style={{ display: 'none' }} onChange={(e) => { upload(e.target.files?.[0]); e.target.value = '' }} />
          <button className="btn btn-primary" onClick={() => fileRef.current?.click()} disabled={busy}><Icon name="upload" size={15} />{busy ? '上传中...' : '上传文件'}</button>
        </div>
      </div>

      <div className="grid grid-3">
        <div className="stat"><div className="label"><Icon name="drive" size={14} />文件总数</div><div className="value">{files.length}</div></div>
        <div className="stat"><div className="label"><Icon name="server" size={14} />占用空间</div><div className="value">{fmtSize(totalSize)}</div></div>
        <div className="stat"><div className="label"><Icon name="safety" size={14} />单文件上限</div><div className="value">20<small>MB</small></div></div>
      </div>

      <div className="card" style={{ marginTop: 16 }}>
        <div className="card-title">文件列表</div>
        {err && <Alert kind="error">{err}</Alert>}
        <div
          className="upload-zone"
          style={{ marginBottom: 14 }}
          onClick={() => fileRef.current?.click()}
          onDragOver={(e) => e.preventDefault()}
          onDrop={(e) => { e.preventDefault(); upload(e.dataTransfer.files?.[0]) }}
        >
          <Icon name="upload" size={20} />
          <div style={{ marginTop: 4 }}>点击或拖拽文件到此处上传（≤ 20MB）</div>
        </div>
        {files.length === 0 ? <div className="empty">云盘为空</div> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>文件名</th><th>大小</th><th>类型</th><th>SHA-256</th><th>上传时间</th><th style={{ width: 150 }}>操作</th></tr></thead>
              <tbody>
                {files.map((f) => (
                  <tr key={f.id}>
                    <td><b>{f.filename}</b></td>
                    <td className="small">{fmtSize(f.size)}</td>
                    <td><Badge tone="muted">{f.mime || 'application/octet-stream'}</Badge></td>
                    <td className="mono small muted">{String(f.sha256 || '').slice(0, 16)}…</td>
                    <td className="small muted">{fmtTime(f.created_at)}</td>
                    <td className="actions-cell">
                      <button className="btn btn-sm" onClick={() => download(f)}><Icon name="download" size={13} />下载</button>{' '}
                      <button className="btn btn-sm btn-danger" onClick={() => del(f)}>删除</button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  )
}
