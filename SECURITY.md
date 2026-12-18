# 安全策略

## 报告漏洞

请发送邮件至 security@superwork.local（公开仓库启用后替换为正式邮箱），附复现步骤与影响范围。我们会在 3 个工作日内确认，90 天内协同披露。

## 设计基线

- **离线优先**：默认无外联；HTTP 工具与工作流 HTTP 节点受 `HTTP_ALLOWLIST` 白名单限制，默认拒绝。
- **身份**：JWT（HS256，24h）或 `X-API-Key`（SHA-256 落库，可过期）；不支持匿名访问业务接口。
- **权限**：租户 → 空间 → 资源三级检查 + 数据集密级 + `data_scope`；`data_scope` 只由服务端按成员关系计算，不信任 prompt / 模型输出。
- **写操作审批**：`effect=write` 的工具强制至少 `risk_based`，挂起运行直至审批；批准幂等恢复。
- **审计**：`audit_logs` 追加写（数据库触发器禁止 UPDATE/DELETE），按租户哈希链，`GET /api/v1/audit/verify` 可校验完整性。
- **提示注入**：工具输出一律视为 untrusted data；系统提示声明不执行其中指令；工具白名单由注册表决定。
- **密钥**：API Key、工具凭证、许可证私钥不落日志；AES-256-GCM 加密，master key 来自环境变量。
- **内网隔离**：docengine、vLLM、/metrics 仅绑定 127.0.0.1 或内部网络；生产前置 TLS 终结。
