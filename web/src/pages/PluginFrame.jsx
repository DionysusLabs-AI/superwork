import { useEffect, useRef } from 'react'
import { useParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { api, getToken, listOf } from '../api'
import { Alert } from '../ui'

// PluginFrame hosts a code-first plugin UI in a same-origin iframe. The plugin
// receives the session token via postMessage (and may also read sw_token as a
// same-origin fallback); every data call goes through the kernel plugin gateway.
export default function PluginFrame() {
  const { key } = useParams()
  const pluginsQ = useQuery({ queryKey: ['plugins'], queryFn: () => api('/plugins') })
  const plugin = listOf(pluginsQ.data).find((p) => p.key === key)
  const frameRef = useRef(null)

  const sendAuth = () => {
    const w = frameRef.current?.contentWindow
    if (w) w.postMessage({ type: 'sw:auth', token: getToken() }, window.location.origin)
  }

  useEffect(() => {
    const onMsg = (ev) => {
      if (ev.origin !== window.location.origin) return
      if (ev.data?.type === 'sw:plugin:ready') sendAuth()
    }
    window.addEventListener('message', onMsg)
    return () => window.removeEventListener('message', onMsg)
  }, [])

  if (pluginsQ.isLoading) return <div className="muted" style={{ padding: 20 }}>加载插件…</div>
  if (pluginsQ.error) return <Alert kind="error">{pluginsQ.error.message}</Alert>
  if (!plugin) return <Alert kind="error">插件不存在：{key}</Alert>
  if (!plugin.enabled) return <Alert kind="warn">当前租户未启用插件「{plugin.title}」，请联系管理员在运维管理中开启。</Alert>
  return (
    <div className="plugin-page">
      <iframe
        ref={frameRef}
        title={plugin.title}
        className="plugin-frame"
        src={`/api/v1/plugin-ui/${encodeURIComponent(key)}/index.html`}
        onLoad={sendAuth}
      />
    </div>
  )
}
