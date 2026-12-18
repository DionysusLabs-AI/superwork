# ADR-008 许可：Apache-2.0 核心 + ee/ 商业；AGPL 不进核心；DCO

- 状态：已接受
- 决策：核心（cmd、internal、pkg、spi、docengine、web、packs 基础包、distro）采用 Apache-2.0；企业版功能放 `ee/`（独立仓库或目录），核心不 link；提交需 `Signed-off-by`（DCO 1.1）。
- 依赖红线：MIT/BSD/Apache-2.0/ISC/PostgreSQL/MPL-2.0（独立进程）可用；AGPL/GPL/SSPL/RSAL 不进入核心（MinerU 仅作可选外部服务；MinIO 不默认使用；Redis 由 Valkey 替代；零 Dify 代码）。
- 当前依赖：Gin(MIT)、pgx(MIT)、goose(MIT)、minio-go(Apache-2.0)、go-redis(BSD-2)、jsonschema(Apache-2.0)、golang-jwt(MIT)、yaml.v3(MIT/Apache-2.0)、x/crypto(BSD-3)；前端 React(MIT)、Vite(MIT)、TanStack Query(MIT)、XYFlow(MIT)、Tailwind(MIT)。
