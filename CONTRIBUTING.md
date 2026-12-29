# 贡献指南（DCO 1.1）

核心原则：**只接受以 Pack / SPI 方式扩展内核**；内核 PR 需先开 RFC Issue 评审。

1. 提交必须包含 `Signed-off-by: Name <email>`（`git commit -s`），遵循 DCO 1.1，不要求 CLA。
2. 新依赖必须符合许可证红线（MIT/BSD/Apache-2.0/ISC/PostgreSQL/MPL-2.0 独立进程），禁止 AGPL/GPL/SSPL/RSAL；不复制第三方项目代码。
3. 契约 `callable/v1`、`run/v1`、`event/v1`、`authz/v1`、`pack/v1` 只增不破；破坏性变更必须并行发布 v2。
4. 运行 `make verify`（单测 + 构建 + 前端构建）与 `bash e2e/run_e2e.sh` 通过后再提交。
5. 禁止 fork 内核做客户定制：配置 → 场景包 → 新增 SPI 三步走。
