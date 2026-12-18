# ADR-006 场景以 Pack 表达，禁止内核分支；SPI 6 个扩展点

- 状态：已接受
- 决策：行业差异只能落在 Pack（数据/流程 DSL/提示词/模板/评测/migrations）；内核仅暴露 6 个 SPI（CallableType、ToolProvider、NodeType、ParserProvider、RetrieverProvider、Renderer/Page）。客户特需三步走：配置 → 场景包 → 新增 SPI，禁止 fork 内核。
- 后果：Pack 安装校验 `requires.core` 与签名（ed25519，`SUPERWORK_PACK_PUBKEY` / `SUPERWORK_REQUIRE_PACK_SIGNATURE`）；升级保留历史版本可回滚。
