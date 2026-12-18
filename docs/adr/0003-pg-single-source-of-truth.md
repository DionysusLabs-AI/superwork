# ADR-003 PostgreSQL 单一真相源；PG 队列；Valkey 非持久职责

- 状态：已接受
- 决策：业务表、pgvector 向量、全文索引、审计哈希链、事件流、任务队列（`jobs` + `FOR UPDATE SKIP LOCKED`）全部在 PostgreSQL 16；Valkey 仅缓存/限流/锁。
- 队列：`internal/jobs` 单 worker 池消费 `run.execute / run.resume / doc.ingest`；启动时 `ResetStale` 回收上一次进程遗留的 running 任务，`RecoverOrphans` 为孤立 run 补建任务。
- 后果：无 Kafka；备份只需 pg_dump + 对象存储；多实例 HA 需将 job 认领改为租约心跳（P4）。
