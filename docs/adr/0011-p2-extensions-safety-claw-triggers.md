# ADR-011 P2 扩展：Claw 沙箱 / 多 Agent / 内容安全 / 触发器 / 配额 / Pack 目录

- 状态：已接受（2026-12-18）
- 决策：
  - **多 Agent**：`agent` 规格支持 `sub_agents`（≤20），由主控 Agent 通过工具调用委派；每次委派发 `subagent.delegated` 事件；沿用 `max_depth=3` 深度与循环检测（ADR-005），子 Agent 与原 Agent 同样走 Invoke 治理管线。
  - **Claw 等价本地沙箱**：`internal/sandbox` 为每个（租户, 应用）维护受限工作区（命名卷 `/data/sandbox`），内置 Read/Write/Edit/Glob/Grep/Bash；路径解析拒绝绝对路径、`..` 与符号链接逃逸；Bash 进程组隔离、10s 超时、输出截断、可通过 `SUPERWORK_ENABLE_BASH` 关闭；WebSearch/WebFetch 离线直接拒绝。Write/Edit/Bash 走 `risk_based` 审批（内置工具复用 approvals 表与 `tool.requested/approval.required/tool.result` 事件）。
  - **内容安全**：租户级敏感词库（block/mask/audit），在模型网关统一对输入消息与模型输出生效；命中 block 返回 `E_SAFETY_BLOCKED`；词库管理写入审计。纯离线，无需外部风控服务。
  - **限频与缓存**：`internal/cache` 是一个零依赖 RESP 客户端，连接 Valkey（固定窗口 INCR/EXPIRE）；模型 RPM 与工具 `limits.rpm` 共用；Valkey 不可用时回退进程内计数、`/readyz` 标记 valkey=false、`/metrics` 暴露 `superwork_valkey_up`。
  - **审批增强**：批量审批 `POST /approvals/batch-decide`；超过 `SUPERWORK_APPROVAL_ESCALATE_MIN`（默认 30 分钟）未处理标记 `escalated_at`、写入告警与 `approval.escalated` 审计；到期仍由原有 TTL 置 expired 并终止关联运行。
  - **触发器**：`webhook` 公开路由 `POST /api/v1/hooks/{app_key}/{trigger_id}`（可选 `X-Trigger-Token`），以应用创建者系统身份创建运行；`schedule` 由 sweeper 每 10s 扫描到期触发器（`interval_seconds≥10`），支持删除触发器。
  - **配额**：`quota_policies` 租户级周期限额 `max_runs / max_tokens`，创建运行前校验 `max_runs`，模型调用前校验 `max_tokens`；租户策略按周期覆盖（singleton）。
  - **Pack 目录与离线 bundle**：镜像内打包 `packs/`；`GET /packs/catalog` 列内置包，`POST /packs/catalog/{key}/install` 一键安装；`distro/scripts/bundle.sh` 生成镜像 tar.gz、compose、脚本、SBOM（CycloneDX 简化）、manifest 与 checksums，`--manifest-only` 用于 CI 校验。
  - **应用资源**：云盘（S3 + `drive_files`）支持上传/下载/删除与空间权限；提示词一键优化通过模型网关重写并在草稿中确认；记忆库条目按应用注入标准/Agent 系统提示词。
- 后果：容器数仍为 5（+可选 vLLM）；新增 1 个命名卷 sandboxdata；新增迁移 `00002_safety_claw.sql`（敏感词、审批升级、触发器 next_run_at、云盘表）。
- 未覆盖（后续）：OIDC/LDAP/SCIM、HA 多副本、知识图谱增强检索、gVisor 级代码沙箱、Docling/PaddleOCR 默认内置。
