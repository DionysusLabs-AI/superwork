# ADR-007 知识库 PG-only：pgvector + 全文 + RRF + rerank；ACL 前置过滤

- 状态：已接受
- 决策：chunks 表统一承载文本与元数据；`chunk_embeddings` 使用 `vector(1024)` + HNSW cosine；全文使用 PostgreSQL tsvector：若 PG 存在 zhparser 扩展则自动创建 `chinese` 配置，否则应用层将中文切分为 bigram 并使用 `simple` 配置（功能等价、召回可用）。
- 检索：单次检索在 SQL 中先按 ACL 过滤（租户 + 空间共享 + `data_scope.classification_max` + 可选 dataset_ids），分别取向量/全文 top100，在应用层做 RRF(k=60) 融合，可选 rerank，输出带 `page_from/to/bbox/sha256` 的引用。
- 分块：`general` / `parent_child` / `table` / `qa` 四种策略，可在数据集 `chunk_policy` 配置。
- 降级：未配置 embedding provider 时向量分支关闭，混合检索自动降级为全文并返回 `degraded` 标记；显式 `vector` 模式返回 `E_MODEL_UNAVAILABLE`。
