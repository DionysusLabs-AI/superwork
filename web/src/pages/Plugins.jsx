import { useMemo, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, fmtTime, listOf } from '../api'
import { Alert, Badge, Modal, MoreMenu, toast } from '../ui'
import Icon from '../icons'

export default function Plugins() {
  const qc = useQueryClient()
  const listQ = useQuery({ queryKey: ['admin-plugins'], queryFn: () => api('/admin/plugins') })
  const [showInstall, setShowInstall] = useState(false)
  const [pkgFile, setPkgFile] = useState(null)
  const [dragOver, setDragOver] = useState(false)
  const fileRef = useRef(null)
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [installErr, setInstallErr] = useState('')
  const items = useMemo(() => listOf(listQ.data), [listQ.data])
  const installable = items.filter((p) => !p.installed && p.package_available)

  const reloadAll = () => {
    qc.invalidateQueries({ queryKey: ['admin-plugins'] })
    qc.invalidateQueries({ queryKey: ['plugins'] })
  }

  const refreshAll = async () => {
    setBusy('refresh'); setErr('')
    try {
      const r = await api('/admin/plugins/refresh', { method: 'POST' })
      const failed = r?.failed || {}
      if (Object.keys(failed).length) setErr('部分插件未连接：' + Object.entries(failed).map(([k, v]) => `${k}（${v}）`).join('；'))
      else toast('已刷新插件状态')
      reloadAll()
    } catch (e) { setErr(e.message); toast(e.message, 'error') } finally { setBusy('') }
  }

  const openInstall = () => {
    setInstallErr(''); setPkgFile(null); setDragOver(false); setShowInstall(true)
  }

  const activate = async (key) => {
    setBusy('install-' + key); setInstallErr('')
    try {
      const r = await api('/admin/plugins/install', { method: 'POST', body: { key } })
      toast(`已安装插件：${r.plugin?.title || key} v${r.plugin?.version || ''}`)
      reloadAll()
      return true
    } catch (e) { setInstallErr(e.message); toast(e.message, 'error'); return false } finally { setBusy('') }
  }

  const uploadPackage = async () => {
    if (!pkgFile) { setInstallErr('请选择 .swpkg 安装包'); return }
    const fd = new FormData()
    fd.append('file', pkgFile)
    setBusy('upload'); setInstallErr('')
    try {
      const r = await api('/admin/plugins/upload', { method: 'POST', form: true, body: fd })
      const p = r.plugin || {}
      toast(r.upgraded ? `已升级：${p.title || p.key} v${r.previous_version} → v${p.version}` : `已安装插件：${p.title || p.key} v${p.version}`)
      setShowInstall(false); setPkgFile(null); setDragOver(false)
      reloadAll()
    } catch (e) { setInstallErr(e.message); toast(e.message, 'error') } finally { setBusy('') }
  }

  const uninstall = async (p) => {
    if (!window.confirm(`确认卸载插件「${p.title}」？卸载后所有租户不可见，安装包与插件数据保留，可随时重新安装。`)) return
    setBusy('uninstall-' + p.key); setErr('')
    try {
      await api(`/admin/plugins/${p.key}/uninstall`, { method: 'POST' })
      toast(`已卸载插件：${p.title}`)
      reloadAll()
    } catch (e) { setErr(e.message); toast(e.message, 'error') } finally { setBusy('') }
  }

  const reload = async (p) => {
    setBusy('reload-' + p.key); setErr('')
    try {
      const r = await api(`/admin/plugins/${p.key}/reload`, { method: 'POST' })
      if (r.upgraded) toast(`已升级：v${r.previous_version} → v${r.plugin?.version}`)
      else toast(`已重新加载（v${r.plugin?.version || p.version}）`)
      reloadAll()
    } catch (e) { setErr(e.message); toast(e.message, 'error') } finally { setBusy('') }
  }

  const toggleTenant = async (p) => {
    setBusy('tenant-' + p.key); setErr('')
    try {
      const r = await api(`/plugins/${p.key}/tenant`, { method: 'PUT', body: { enabled: !p.enabled } })
      toast(`已${r.enabled ? '启用' : '停用'}插件「${p.title}」`)
      reloadAll()
    } catch (e) { setErr(e.message); toast(e.message, 'error') } finally { setBusy('') }
  }

  const sourceLabel = (p) => (p.source === 'uploaded' ? '已上传安装包' : p.source === 'bundled' ? '内置安装包' : '')

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>插件管理</h1>
          <p>通过签名安装包（.swpkg）安装、升级与卸载业务插件。安装包必须通过 ed25519 验签；插件由 plugin-daemon 解包并在隔离工作进程中运行，内核负责网关与治理；卸载不会删除安装包与插件数据。</p>
        </div>
        <div className="actions">
          <button className="btn" onClick={refreshAll} disabled={busy === 'refresh'}><Icon name="refresh" size={14} />{busy === 'refresh' ? '刷新中...' : '刷新状态'}</button>
          <button className="btn btn-primary" onClick={openInstall}><Icon name="plus" size={14} />安装插件</button>
        </div>
      </div>
      {err && <Alert kind="error">{err}</Alert>}
      {listQ.error && <Alert kind="error">{listQ.error.message}</Alert>}

      <div className="card" style={{ padding: '4px 0 0' }}>
        {listQ.isLoading ? <div className="empty">加载插件中...</div> : items.length === 0 ? (
          <div className="empty">
            <Icon name="apps" size={34} />
            <div style={{ marginBottom: 12 }}>还没有已安装的插件</div>
            <button className="btn btn-primary" onClick={openInstall}><Icon name="plus" size={14} />上传安装包安装</button>
          </div>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr><th>插件</th><th>版本</th><th>状态</th><th>当前租户</th><th>权限</th><th>更新时间</th><th style={{ width: 250 }}>操作</th></tr>
              </thead>
              <tbody>
                {items.map((p) => (
                  <tr key={p.key}>
                    <td>
                      <div style={{ minWidth: 0, maxWidth: 400 }}>
                        <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                          <b style={{ fontSize: 14 }}>{p.title}</b>
                          <code className="small muted">{p.key}</code>
                          {p.source && <span className="pack-tag" style={{ marginLeft: 0 }}>{sourceLabel(p)}</span>}
                        </div>
                        <div className="cell-sub" style={{ whiteSpace: 'normal' }}>{p.description || '—'}</div>
                      </div>
                    </td>
                    <td className="mono small">v{p.version}</td>
                    <td>
                      {p.installed
                        ? <Badge tone={p.healthy ? 'ok' : 'danger'}>{p.healthy ? '运行中' : '不可达'}</Badge>
                        : <Badge tone="muted">未安装</Badge>}
                    </td>
                    <td style={{ whiteSpace: 'nowrap' }}>
                      {p.installed ? <Badge tone={p.enabled ? 'ok' : 'muted'}>{p.enabled ? '已启用' : '已停用'}</Badge> : <span className="muted">—</span>}
                    </td>
                    <td className="small muted" style={{ maxWidth: 180 }}>{(p.permissions || []).length ? p.permissions.join(' / ') : '—'}</td>
                    <td className="small muted nowrap">{fmtTime(p.updated_at)}</td>
                    <td>
                      <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                        {p.installed ? (
                          <>
                            {p.enabled && <Link className="btn btn-sm btn-primary" to={`/plugins/${p.key}`}>打开</Link>}
                            <button className="btn btn-sm" onClick={() => reload(p)} disabled={busy === 'reload-' + p.key} title="重新加载插件（有新版本安装包时完成升级）">{busy === 'reload-' + p.key ? '重载中...' : '重载/升级'}</button>
                            <MoreMenu items={[
                              { label: p.enabled ? '停用' : '启用', disabled: busy === 'tenant-' + p.key, onClick: () => toggleTenant(p) },
                              { label: '卸载', danger: true, disabled: busy === 'uninstall-' + p.key, onClick: () => uninstall(p) },
                            ]} />
                          </>
                        ) : p.package_available ? (
                          <button className="btn btn-sm btn-primary" onClick={() => activate(p.key)} disabled={busy === 'install-' + p.key}>
                            <Icon name="download" size={13} />{busy === 'install-' + p.key ? '安装中...' : '安装'}
                          </button>
                        ) : <span className="small muted">需上传安装包</span>}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <div className="small muted">
        安装包（<code>.swpkg</code>）由 <code>swpack</code> 打包并签名，包含 <code>plugin.yaml</code>、插件程序和前端静态文件；仅接受受信任公钥签发的包。默认为两个内置插件（合同审查、招投标审核）。卸载后不会自动重装，可在此重新安装或上传新版本升级。
      </div>

      {showInstall && (
        <Modal title="安装插件" onClose={() => setShowInstall(false)} wide>
          {installErr && <Alert kind="error">{installErr}</Alert>}
          <div className="section-title" style={{ marginTop: 8 }}>上传安装包（.swpkg）</div>
          <div className="small muted" style={{ marginBottom: 10 }}>
            上传后由 plugin-daemon 校验 ed25519 签名与清单、解包到独立目录、启动隔离工作进程并做健康检查；同 key 更高版本会执行升级，失败时自动回滚到原版本。
          </div>
          <div
            className={`pl-upload-box ${dragOver ? 'over' : ''}`}
            onClick={() => { if (busy !== 'upload') fileRef.current?.click() }}
            onDragOver={(e) => { e.preventDefault(); setDragOver(true) }}
            onDragLeave={() => setDragOver(false)}
            onDrop={(e) => {
              e.preventDefault(); setDragOver(false)
              const f = e.dataTransfer?.files?.[0]
              if (f) { setPkgFile(f); setInstallErr('') }
            }}
          >
            <input
              ref={fileRef}
              type="file"
              accept=".swpkg"
              style={{ display: 'none' }}
              onChange={(e) => { const f = e.target.files?.[0] || null; setPkgFile(f); setInstallErr(''); e.target.value = '' }}
            />
            {pkgFile ? (
              <div className="pl-upload-file" onClick={(e) => e.stopPropagation()}>
                <span className="pl-upload-file-ico"><Icon name="file" size={20} /></span>
                <div style={{ minWidth: 0, flex: 1 }}>
                  <div className="fw600 ellipsis" title={pkgFile.name}>{pkgFile.name}</div>
                  <div className="small muted">{Math.max(1, Math.round(pkgFile.size / 1024))} KB · 点击「上传并安装」后由 plugin-daemon 验签并安装</div>
                </div>
                <button type="button" className="btn btn-sm" onClick={(e) => { e.stopPropagation(); fileRef.current?.click() }}>重新选择</button>
                <button type="button" className="btn btn-sm btn-ghost" aria-label="移除文件" onClick={(e) => { e.stopPropagation(); setPkgFile(null) }}>✕</button>
              </div>
            ) : (
              <div className="pl-upload-inner">
                <span className="pl-upload-ico"><Icon name="upload" size={22} /></span>
                <div className="fw600">点击或拖拽 .swpkg 安装包到此处</div>
                <div className="small muted">需通过 ed25519 签名校验；单个安装包最大 300MB</div>
              </div>
            )}
          </div>
          <div className="row" style={{ gap: 10, marginTop: 12, alignItems: 'center' }}>
            <button className="btn btn-primary" onClick={uploadPackage} disabled={!pkgFile || busy === 'upload'}>
              {busy === 'upload' ? '正在验签并安装...' : '上传并安装'}
            </button>
            <span className="small muted">安装/升级会短暂重启该插件工作进程，失败自动回滚到原版本</span>
          </div>

          {installable.length > 0 && (
            <div style={{ marginTop: 18 }}>
              <div className="section-title">已保留安装包但未安装</div>
              <div className="stack" style={{ gap: 8 }}>
                {installable.map((p) => (
                  <div key={p.key} className="row-between" style={{ padding: '10px 12px', border: '1px solid var(--border-light)', borderRadius: 8 }}>
                    <div>
                      <div className="row" style={{ gap: 6 }}><b>{p.title}</b><code className="small muted">{p.key}</code><Badge tone="muted">v{p.version}</Badge></div>
                      <div className="small muted">{p.description || '—'}</div>
                    </div>
                    <button className="btn btn-sm btn-primary" onClick={() => activate(p.key)} disabled={busy === 'install-' + p.key}>
                      {busy === 'install-' + p.key ? '安装中...' : '安装'}
                    </button>
                  </div>
                ))}
              </div>
            </div>
          )}
          <div className="row" style={{ justifyContent: 'flex-end', marginTop: 16 }}>
            <button className="btn" onClick={() => setShowInstall(false)}>关闭</button>
          </div>
        </Modal>
      )}
    </div>
  )
}
