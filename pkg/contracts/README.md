# SuperWork 契约 v1（只增不破）

| 契约 | 文件 | 说明 |
|---|---|---|
| `callable/v1` | `callable.v1.json` | 统一可调用体（agent / workflow / tool / skill）定义 |
| `run/v1` | `run.v1.json` | 运行实例、状态机、预算与用量 |
| `event/v1` | `event.v1.json` | 运行事件（SSE + run_events 落库，哈希链） |
| `authz/v1` | `authz.v1.json` | 授权请求/数据范围（data_scope） |
| `pack/v1` | `pack.v1.json` | 场景包 manifest 与签名 |

破坏性变更必须发布 v2 并行，v1 只做向后兼容的字段追加。
Go 侧类型定义与 JSON Schema 字段一一对应：
`internal/registry`（callable）、`internal/run`（run）、`internal/events`（event）、`internal/authz`（authz）、`internal/pack`（pack）。
