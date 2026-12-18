# ADR-009 离线 bundle 与升级/回滚规范；无外联

- 状态：已接受
- 决策：默认部署断网可运行，不引入运行时外部 HTTP 依赖：模型经 OpenAI 兼容接口连接客户在线 API 或内网模型服务；HTTP 工具/节点受 `HTTP_ALLOWLIST` 白名单约束（默认拒绝）；MCP 仅连白名单地址。
- 交付：compose core profile 5 容器（superwork、docengine、postgres、valkey、seaweedfs）；可选 `--profile model` 启动 vLLM（不打包权重）。
- 升级：先备份（`backup.sh`：pg_dump + 对象存储卷 + .env），镜像切换后再做迁移（expand/contract），健康检查失败可 `rollback.sh` 切回旧镜像；数据库迁移只增不删列，保留上一个版本回滚窗口。
