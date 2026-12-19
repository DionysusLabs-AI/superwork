import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, fmtTime } from '../api'
import { Alert, Badge, StatusBadge } from '../ui'
import Icon from '../icons'

const CODE_SAMPLE = `import sys, json
data = json.loads(sys.stdin.read() or "{}")
rows = data.get("input", {}).get("rows", [])
print(json.dumps({"count": len(rows), "sum": sum(r.get("amount", 0) for r in rows)}))`

const INTERP_SAMPLE = `import json, os
os.makedirs("out", exist_ok=True)
with open("out/report.csv", "w", encoding="utf-8") as f:
    f.write("item,amount\\nA,100\\nB,200\\n")
print(json.dumps({"rows": 2, "artifact": "out/report.csv"}))`

export default function CodeSandbox() {
  const statusQ = useQuery({ queryKey: ['code-status'], queryFn: () => api('/code/status'), refetchInterval: 8000 })
  const s = statusQ.data || {}
  const limits = s.limits || {}
  const recent = s.recent || []
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>代码沙箱</h1>
          <p>独立 code-sandboxd 服务：无外网出口、只读根文件系统、非 root、资源与输出限额；工作流代码节点、Agent 代码解释器与 Claw 工具共同使用。</p>
        </div>
        <div className="actions">
          {s.can_manage && <Link className="btn" to="/ops">能力开关与运维 →</Link>}
        </div>
      </div>

      <div className="code-page-stat">
        <div className="stat">
          <div className="ico"><Icon name="server" size={18} /></div>
          <div className="label">沙箱服务</div>
          <div className="value" style={{ fontSize: 22 }}>{s.sandbox_configured ? '已部署' : '未部署'}</div>
          <div className="small muted" style={{ marginTop: 4 }}>{s.sandbox_configured ? 'SANDBOX_URL 已配置，服务位于 internal 网络' : 'compose 需启用 --profile code 并填写 SANDBOX_URL'}</div>
        </div>
        <div className="stat">
          <div className="ico"><Icon name="check" size={18} /></div>
          <div className="label">代码执行（专业能力）</div>
          <div className="value" style={{ fontSize: 22 }}>{s.code_enabled ? '已开启' : '未开启'}</div>
          <div className="small muted" style={{ marginTop: 4 }}>{s.available ? '当前账号可用（需在专业模式下使用）' : '管理员可在运维管理开启'}</div>
        </div>
        <div className="stat">
          <div className="ico"><Icon name="safety" size={18} /></div>
          <div className="label">执行隔离</div>
          <div className="value" style={{ fontSize: 22 }}>无外网 · 只读根</div>
          <div className="small muted" style={{ marginTop: 4 }}>cap_drop ALL · no-new-privileges · pids {limits.pids ?? 64} · 内存 {limits.mem_mb ?? 512}MB</div>
        </div>
        <div className="stat">
          <div className="ico"><Icon name="runs" size={18} /></div>
          <div className="label">默认限制</div>
          <div className="value" style={{ fontSize: 22 }}>{(limits.timeout_ms_max ?? 30000) / 1000}s<span style={{ fontSize: 13, fontWeight: 400 }}> 上限</span></div>
          <div className="small muted" style={{ marginTop: 4 }}>输出 {(limits.output_bytes ?? 65536) / 1024}KB · 产物 {(limits.artifact_bytes ?? 20971520) / 1024 / 1024}MB</div>
        </div>
      </div>

      {!s.sandbox_configured && (
        <Alert kind="warn">代码沙箱尚未部署：在服务器 <code>distro/compose/.env</code> 设置 <code>SANDBOX_URL=http://code-sandboxd:8000</code> 与 <code>COMPOSE_PROFILES=code</code>，执行 docker compose up -d 后，管理员在「运维管理 → 专业能力开关」开启代码执行。</Alert>
      )}
      {s.sandbox_configured && !s.code_enabled && (
        <Alert kind="info">沙箱服务已部署，但租户尚未开启代码执行开关；{s.can_manage ? <>请前往 <Link to="/ops">运维管理</Link> 开启。</> : '请联系租户管理员开启。'}</Alert>
      )}

      <div className="grid grid-2">
        <div className="card">
          <div className="card-title">工作流 · Python 代码节点</div>
          <div className="small muted" style={{ marginBottom: 8 }}>用于算分、算钱、清洗与格式转换；输入为 JSON（stdin），将结果 JSON 打印到 stdout；写入 <code>out/</code> 的文件作为产物保存。代码随应用发布审批固定版本。</div>
          <pre className="code">{CODE_SAMPLE}</pre>
          <div className="small muted" style={{ marginTop: 8 }}>入口：工作流画布 → 展开全部节点 → 「代码」节点；需专业模式 + 代码执行权限；<code>expression</code> 旧算术节点继续兼容。</div>
        </div>
        <div className="card">
          <div className="card-title">Agent · 代码解释器</div>
          <div className="small muted" style={{ marginBottom: 8 }}>在 Agent / Claw 应用编辑器的「高级能力」中开启「代码解释器」，模型即可调用 <code>builtin__python</code>；每次执行默认走写操作审批，产物可在运行详情下载。</div>
          <pre className="code">{INTERP_SAMPLE}</pre>
          <div className="small muted" style={{ marginTop: 8 }}>产物存放 S3 并登记 run_artifacts；每次执行写审计 <code>code.execute</code>（代码哈希、耗时、退出码、产物数）。</div>
        </div>
      </div>

      <div className="card">
        <div className="card-title">最近代码执行（审计）</div>
        {recent.length === 0 ? <div className="empty">暂无代码执行记录</div> : (
          <div className="table-wrap">
            <table className="table">
              <thead><tr><th>时间</th><th>结果</th><th>运行</th><th>详情</th></tr></thead>
              <tbody>
                {recent.map((r, i) => (
                  <tr key={i}>
                    <td className="small muted nowrap">{fmtTime(r.time)}</td>
                    <td><Badge tone={r.result === 'ok' ? 'ok' : 'danger'}>{r.result}</Badge></td>
                    <td>{r.run_id && r.run_id !== '00000000-0000-0000-0000-000000000000' ? <Link className="mono small" to={`/runs/${r.run_id}`}>{String(r.run_id).slice(0, 8)}</Link> : '-'}</td>
                    <td className="mono small muted" style={{ wordBreak: 'break-all' }}>{JSON.stringify(r.meta)}</td>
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
