# ADR-005 治理内建：Invoke 管道强制 authz / 审批 / 审计 / 配额

- 状态：已接受
- 决策：所有嵌套调用（工具、子工作流、Agent、Skill）必须经 `callable.Invoker.Invoke`：解析已发布版本 → 授权检查（`authz.Check`）→ 入参 schema 校验 → 深度/循环检测 → 审批门（write 强制 `risk_based` 且 100% 挂起）→ 执行 → 出参 schema 校验 → 事件/用量/审计。
- 审批：`approvals(run_id, tool_call_id)` 唯一，批准后 `run.resume` 从检查点恢复；同一调用重入时命中已批准记录直接执行，保证幂等。
- 审计：`audit_logs` 追加写（触发器禁止 UPDATE/DELETE），按租户 advisory lock 串行形成 `prev_hash → evidence_hash` 哈希链，`/audit/verify` 可验完整性。
- 授权实现：v1 使用内嵌 OpenFGA 等价关系检查器（`internal/authz`：租户/空间/数据集/文档/callable/app + `data_scope` + 密级上限 + 30s 本地缓存），`fga_tuples` 表镜像关系用于审计/导出；不引入独立 OpenFGA 容器以保持 5 容器单机部署。外部 OpenFGA 适配器可替换 `authz.Check`。
