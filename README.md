<div align="center">

<img src="site/assets/superwork-logo.svg" width="88" height="88" alt="SuperWork logo">

# SuperWork

**开放的企业级 Agent 平台** —— 开源自托管，把模型、知识、工具、流程和权限收进一个你完全掌控的系统。

[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white)](go.mod)
[![React](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=white)](web/package.json)
[![Docker Compose](https://img.shields.io/badge/deploy-docker%20compose-2496ED?logo=docker&logoColor=white)](distro/compose/docker-compose.yml)
[![GitHub](https://img.shields.io/badge/GitHub-DionysusLabs--AI%2Fsuperwork-181717?logo=github)](https://github.com/DionysusLabs-AI/superwork)

</div>

---

SuperWork（超级工坊）是一个**完全开源、可离线部署的企业级 Agent 平台**。它不是聊天套壳，而是一套让企业员工真正把 AI 用起来的系统：员工在智能工作台里直接对话干活，Agent 会调用知识库、工具、代码沙箱和文档引擎产出真实交付物；平台层面提供多租户、权限、审批、审计和模型网关，让管理员敢把控制权交出去。

**全部功能都在这个仓库里，Apache-2.0 协议，没有商业版，没有付费墙，没有功能阉割。**

## 为什么是 SuperWork

| | |
|---|---|
| **完全开源** | 全部代码 Apache-2.0 发布，无商业授权、无功能锁定，可自由自托管、二次开发、商用部署 |
| **数据不出门** | 默认单机离线部署，`docker compose up` 即用，不依赖任何外部网络；模型可接任意 OpenAI 兼容服务或本地 vLLM |
| **企业级治理** | 多租户、空间/部门/角色三级权限、写操作强制审批、审计日志按租户哈希链可校验 |
| **开放可扩展** | 契约优先（`pkg/contracts`）+ 6 个 SPI + 代码优先插件包 `.swpkg`，业务场景以插件形式安装，不改内核 |
| **多 Agent 协作** | 子 Agent 委派、并行扇出（`parallel_sub_agents`）、Agent 与 Workflow 双向互调，深度与循环保护 |
| **开箱即用** | 知识库、工作流画布、应用编辑器、评测集、运营看板、智能工作台，一套控制台全包 |

## 核心能力

### 智能工作台
- 员工登录直达的个人项目空间：会话管理、模型切换、运行中追加指令（steer）。
- 上传文档、表格、图片、音视频，或引用知识库；附件自动进入会话级沙箱 `input/`。
- Agent 用 **pandas / matplotlib / openpyxl** 做真实数据计算与出图，产物内联预览（图片 / PDF / HTML）并下载。
- 6 个内置技能：表格分析、Word 报告、PPT、网页看板、周报月报、数据清洗；支持安装第三方技能。

### Agent 运行时
- 工具调用、流式输出（SSE）、Skills 注入、记忆库读写闭环、token 预算与摘要式上下文压缩。
- 多 Agent：`sub_agents` 主控委派 + 并行扇出；与工作流互相调用（深度 ≤3，带循环检测）。
- 输出 JSON Schema 校验重试、重复调用检测、审批挂起与恢复、运行检查点与 `kill -9` 续跑。
- 内置通用执行助理 SuperWork 助手，默认装备 python / 沙箱文件 / bash / docgen。

### 工作流引擎
- DAG 拓扑执行，条件分支、变量引用/聚合/转换、人工输入挂起、循环与批处理（≤50）。
- 21 类节点：start / end / llm / llm_intent / llm_qa / llm_tag / param_extract / human_input / knowledge_retrieve / tool / http / code / database / workflow / agent / reply / message_queue / loop / batch 等。
- 可视化画布编辑：节点面板可搜索拖拽、自定义节点卡片、右侧配置抽屉、底部调试面板。

### 知识库与文档
- 数据集支持空间边界、密级、可见范围（space / tenant / dept / private）+ 部门/角色/用户授权。
- 分块策略：general / parent_child / table / qa；检索支持向量（pgvector HNSW）+ 中文全文 + RRF + 可选 rerank。
- 文档引擎 `docengine`（Python FastAPI）：解析 PDF / DOCX / XLSX / PPTX / HTML / MD，渲染 docx / pptx / xlsx / 公文，可选 PaddleOCR。
- 文档管理：目录树、标签密级、版本历史、全文预览与检索下载；作为唯一文件来源，上传新版本自动同步关联知识库文档（共享同一 S3 对象，不重复存储）。
- 知识库与文档管理联动：上传自动归档、从文档管理选择关联（1 个文档可被多个知识库引用）、停用与密级联动、删除引用检查与级联。

### 企业治理
- 身份：JWT / API Key，租户 / 用户 / 空间 / 成员，内网 SMTP 自助找回密码。
- 授权：等价 OpenFGA 关系检查 + `data_scope` + 密级上限；空间四级角色 admin / editor / member / viewer。
- 审批：always / risk_based / never，写操作强制审批，支持批量审批、超时升级、批准幂等恢复。
- 审计：追加写（触发器禁改删）+ 每租户哈希链 + `/audit/verify` 完整性校验 + CSV/JSON 导出。
- 模型网关：多 provider、OpenAI 兼容 chat / embedding / rerank / 多模态，密钥 AES-256-GCM 加密。
- 内容安全：租户敏感词库 block / mask / audit，输入输出双向生效。
- 运营：用量账本、配额策略、告警、Prometheus `/metrics`、触发器（Webhook + Schedule）与限频。

### 插件生态
- 代码优先插件 + `plugin-daemon` 守护进程：管理员在网页上传 `.swpkg`，按需启动隔离工作进程，统一路由 `/rt/<key>/...`。
- 内核提供插件数据网关、同源 iframe 托管、Plugin SDK（模型、文档、对象存储、报告渲染、审计）。
- 市场插件：`install.sh` 默认信任 SuperWork 市场签名公钥（自动追加进 `PLUGIN_SIGNING_PUBKEY`，`PLUGIN_TRUST_MARKET=0` 可关闭），下载 `.swpkg` 后在控制台「插件管理 → 安装插件」上传即可。
- 内置官方插件：
  - **contract-review（合同审查）**：9 维度并行审查、证据锚定、逐项处置、Word 报告。
  - **bidding（招投标）**：招标 7 维度 / 投标 5 维度审查、清标评分确定性复算、Excel 导出。

### 代码沙箱
- `code-sandboxd` 可选 sidecar：仅内网、无外网、只读根文件系统、非 root、512MB / 1CPU / 64 pids。
- Workflow `code` 节点 Python 执行、Agent 代码解释器 `builtin://python`，产物存 S3 可下载。

## 架构

```
Browser ──▶ superwork (Go 单体, :8080 API + 内嵌 Web + SSE ; :9090 /healthz /readyz /metrics)
              ├── docengine (Python FastAPI, :8000)   文档解析 / 渲染 / 可选 OCR
              ├── PostgreSQL 16 + pgvector            唯一数据源 + 向量检索
              ├── Valkey 8                            缓存 / 限流
              └── SeaweedFS                           S3 兼容对象存储
plugin-daemon          插件守护进程（.swpkg 安装 / 启停 / 升级 / 路由；内置官方插件）
可选: --profile code    code-sandboxd（隔离代码沙箱）
可选: --profile model   vLLM（不打包权重，模型统一走 OpenAI 兼容协议）
```

技术栈：Go 1.25（Gin + pgx + goose）、React 19 + Vite + Tailwind + XYFlow、Python FastAPI、PostgreSQL 16 + pgvector、Valkey 8、SeaweedFS。设计决策见 `docs/adr/`（ADR-0001 ~ 0012）。

## 快速开始

环境要求：Docker 29+、compose v2、≥4 核 / 7GB 内存 / 20GB 磁盘、8080/9090 端口空闲。

```bash
# 1) 环境检查
bash distro/scripts/preflight.sh

# 2) 构建并启动 core profile（自动生成 distro/compose/.env 随机密钥）
bash distro/scripts/install.sh

# 3) 健康检查
bash distro/scripts/health.sh
# 控制台  http://127.0.0.1:8080
# 初始管理员  admin@superwork.local / Admin@12345（可在 .env 修改）
# 指标    http://127.0.0.1:9090/metrics

# 4) 端到端验收（127 项断言，含 kill -9 故障恢复验证）
bash e2e/run_e2e.sh
```

首次登录后请立即修改初始密码。模型在控制台「模型」页配置，指向任意 OpenAI 兼容服务即可；纯离线测试可使用内置 mock provider。

## 本地开发

```bash
# Go 单测
go test ./...

# 前端开发（代理 /api → 127.0.0.1:8080）
cd web && npm install && npm run dev

# 构建二进制与前端
make build && make web-build
```

## 目录结构

```
cmd/superwork/        控制面入口（单二进制，内嵌 web）
cmd/swlic/            许可证工具
cmd/plugin-daemon/    插件守护进程（.swpkg 安装/启停/升级/路由）
cmd/plugin-*/         官方插件后端（contract-review / bidding）
internal/             内核：identity authz callable workflow agent run approval toolcenter
                      knowledge modelgw plugins audit quota eval sandbox ...
pkg/contracts/        契约 JSON Schema v1（callable / run / event / authz / pack）
spi/                  6 个扩展接口
docengine/            Python 文档引擎（解析 / 渲染 / 可选 OCR）
web/                  React 19 + Vite + Tailwind + XYFlow 控制台
plugins/              官方插件（plugin.yaml + UI）与共享前端
distro/               compose / 部署运维脚本 / 离线交付
docs/                 产品方案、技术方案、ADR、路线图
e2e/                  端到端验收脚本
```

## 文档

- [产品方案](docs/01-产品方案.md) · [技术方案](docs/02-技术方案.md) · [界面分层与代码执行](docs/03-界面分层与代码执行能力方案.md)
- [插件方案](docs/05-代码优先插件方案.md) · [Agent 能力现状与路线图](docs/agent-status-and-roadmap.md)
- [架构决策记录 ADR](docs/adr/README.md)
- [贡献指南](CONTRIBUTING.md) · [安全策略](SECURITY.md) · [商标政策](TRADEMARK.md)

## 参与贡献

欢迎 Issue、RFC 和 PR。原则：**内核只认契约，能力通过 Pack / SPI 扩展**；内核改动请先开 RFC Issue 评审。

- 提交带 `Signed-off-by`（`git commit -s`），遵循 DCO 1.1，不需要 CLA。
- 新依赖需符合许可证红线（MIT / BSD / Apache-2.0 / ISC / PostgreSQL / MPL-2.0），禁止 AGPL / GPL / SSPL / RSAL。
- 提交前运行 `make verify` 和 `bash e2e/run_e2e.sh`。

## 许可证

本项目全部代码以 [Apache-2.0](LICENSE) 发布。**没有商业版与开源版之分，没有商业授权，也没有任何功能被锁在付费墙后**——包括全部内核能力、官方插件和部署脚本在内，任何人都可以免费使用、修改和分发，包括商业用途。

SuperWork 名称与 Logo 的使用遵循 [TRADEMARK.md](TRADEMARK.md)。安全问题请按 [SECURITY.md](SECURITY.md) 披露。
