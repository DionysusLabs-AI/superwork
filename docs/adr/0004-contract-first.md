# ADR-004 契约优先：callable/run/event/authz/pack v1 冻结

- 状态：已接受
- 决策：`pkg/contracts/*.v1.json` 定义 5 个契约 JSON Schema；语义只增不破，破坏性变更发布 v2 并行。Go 类型与契约字段一一对应。
- 后果：运行固定 `callable_id + version`；事件带 `schema: event/v1`；Pack manifest 声明 `requires.contracts`。
