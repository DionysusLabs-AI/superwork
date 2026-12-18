import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from 'react-router-dom'
import { api, listOf } from '../api'
import { Badge, toast } from '../ui'

const KIND_LABEL = { standard: '标准', workflow: '单工作流', agent: 'Agent', multi_agent: '多 Agent', claw: 'Claw 等价' }

export default function Templates() {
  const qc = useQueryClient()
  const nav = useNavigate()
  const tpl = useQuery({ queryKey: ['templates'], queryFn: () => api('/templates') })
  const install = async (t) => {
    try {
      const app = await api(`/templates/${t.key}/install`, { method: 'POST', body: {} })
      toast(`已从模板创建应用「${app.name}」`)
      qc.invalidateQueries({ queryKey: ['apps'] })
      nav(`/apps/${app.id}`)
    } catch (e) { toast(e.message, 'error') }
  }
  return (
    <div>
      <div className="page-head">
        <div><h1>应用模板</h1><p>模板 = 预置应用包（提示词 / 工作流 / 工具 / 知识库引用）。安装后生成草稿应用，不自动发布。</p></div>
      </div>
      <div className="grid grid-2">
        {listOf(tpl.data).map((t) => (
          <div key={t.key} className="card">
            <div className="row-between">
              <div style={{ fontSize: 18, fontWeight: 700 }}>{t.name}</div>
              <Badge tone="info">{KIND_LABEL[t.kind] || t.kind}</Badge>
            </div>
            <div className="small muted" style={{ margin: '6px 0 10px' }}>{t.description}</div>
            <div className="row">
              <span className="tag">{t.category}</span>
              <span className="tag mono">{t.key}</span>
              {t.builtin && <span className="tag">内置</span>}
            </div>
            <div style={{ marginTop: 14 }}>
              <button className="btn btn-primary btn-sm" onClick={() => install(t)}>使用模板创建草稿</button>
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}
