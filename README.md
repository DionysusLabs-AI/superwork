# SuperWork

> 可离线交付、开源的企业级 Agent 平台 —— 内核只认契约，能力、流程与行业都做成可安装的包。

**状态**：P0 + P1 内核闭环 + P2 扩展 + 渐进式能力分层与隔离代码沙箱（ADR-012）已实现；WSL 单机 Docker compose 上端到端验收通过（`e2e/run_e2e.sh`，含 `e2e/e2e_code.sh`）；控制台按腾讯云 ADP / TDesign 风格重构并通过 Chrome 无头截图走查（`web/scripts/ui_shots.mjs`）
**开源许可证**：Apache-2.0（企业版功能放 `ee/`，另行授权，不混入核心）
**仓库定位**：与旧 `Documents/sorastack` 完全隔离，零代码复用
**部署基线**：单机离线，`docker compose up`，默认不依赖任何外部网络

---

## 架构（5 容器 core profile）

```
Browser ──▶ superwork (Go 单体, :8080 API + 内嵌 Web + SSE ; :9090 /healthz /readyz /metrics)
              ├── docengine (Python FastAPI, :8000)   解析 PDF/DOCX/XLSX/PPTX/HTML/MD + 渲染 docx/pptx/xlsx/公文
              ├── PostgreSQL 16 + pgvector (pgvector/pgvector:pg16)
              ├── Valkey 8                             缓存/限流预留（BSD-3，替代 Redis）
              └── SeaweedFS                             S3 兼容对象存储（Apache-2.0）
可选: --profile code 启动 code-sandboxd（隔离代码沙箱：仅内网、无外网、只读根文件系统、资源限额）
可选: --profile model 启动 vLLM（不打包权重）；模型统一走 OpenAI 兼容协议或内置 mock（仅离线测试）
```

## 已实现功能（对照技术方案 §11）

| 模块 | 实现 |
|---|---|
| 身份与租户 | JWT(HS256) / API Key、租户/用户/空间/成员、初始管理员 bootstrap |
| 授权 | `internal/authz` OpenFGA 等价关系检查（tenant/space/dataset/document/callable/app）+ `data_scope` + 密级上限 + 30s 缓存 + `fga_tuples` 镜像（ADR-005） |
| Callable 注册中心 | agent/workflow/tool/skill 不可变版本、草稿/发布/废弃；引用格式 `kind://key[@version]` |
| Workflow 引擎 | DAG 拓扑执行、条件分支、变量引用/聚合/赋值/转换、人工输入挂起、循环/批处理(≤50)；节点：start/end/llm/llm_intent/llm_qa/llm_tag/param_extract/human_input/knowledge_retrieve/tool/http/code/database/workflow/agent/reply/message_queue/loop/batch（21 类，画布节点面板对齐 ADP） |
| Agent 运行时 | Go 薄循环：工具调用、上下文压缩、最大步数/工具次数/Token/时长预算、重复调用检测、输出 JSON Schema 校验重试、审批挂起恢复 |
| 双向互调 | `workflow → agent` 节点；`agent → workflow://` 工具；`max_depth=3` 深度与循环检测 |
| Run 状态机 | queued/running/waiting_approval/waiting_input/succeeded/failed/cancelled；PG 队列 `FOR UPDATE SKIP LOCKED`；检查点；启动回收（kill -9 续跑）；SSE（Last-Event-ID 续传） |
| 审批 | always/risk_based/never；write 强制审批（100%）；批准/驳回/过期；批准幂等恢复 |
| 审计 | `audit_logs` 追加写（触发器禁改删）+ 每租户哈希链 + `/audit/verify` + 回放接口 |
| 知识库 | 数据集（空间边界/密级/共享/分块策略）、S3 上传、docengine 解析、去重、4 种分块、pgvector(1024 HNSW) + 中文全文（zhparser 存在则用 `chinese`，否则 bigram 回退）+ RRF + 可选 rerank + ACL 前置过滤 + 引用；ADP 风格两级页面：列表（搜索/规模/嵌入模型/空间/更新时间）→ 详情（统计卡 + 文档 Tab：文档表/分块弹窗预览/上传 → 召回测试 Tab：检索模式分段 + 命中卡片与分数） |
| 模型网关 | provider CRUD + 加密 API Key + OpenAI 兼容 chat/embedding/rerank + 结构校验 + 超时/限频 + `E_MODEL_UNAVAILABLE` 显式报错 + mock provider（仅测试） |
| 工具中心 | OpenAPI 3 导入、MCP(HTTP JSON-RPC) tools/list 接入、MCP 声明生成、限流/熔断/人工深链、凭证 AES-256-GCM |
| 应用与发布 | 5 种模式、五页编辑器、自动保存草稿、发布前校验、待发布差异（结构化 + YAML）、发布/下架审批、发布历史、渠道、触发器、应用内工作流启用开关、应用级配额、引用关系 |
| AgentPortal | 已发布应用目录（按权限过滤）、会话/消息、与 API 共用 Invoke 管线 |
| 资源中心 | 记忆库、授权凭证、提示词、模板 |
| 评测 | 评测集/用例、评估器、评测任务、断言 contains/not_contains/equals/json_path_equals/cited_doc/tool_called/no_forbidden_tool/latency_lt/llm_judge、Badcase |
| 运营 | 用量账本、用量聚合、配额策略、告警规则/历史、操作日志、Prometheus `/metrics` |
| 场景包 | manifest 解析、`requires.core` 校验、ed25519 签名校验（可配强制）、导入 callables、升级、回滚；内置 `packs/contract-review`、`packs/bidding` |
| 许可 | ed25519 离线许可证签发/验签/激活/状态（community/licensed/restricted） |
| 离线交付 | compose、install/preflight/health/backup/upgrade/rollback 脚本、`.env` 密钥生成、Windows/WSL 部署验证 |
| 契约 / SPI / ADR | `pkg/contracts/*.v1.json`、`spi/spi.go`（6 个接口）、`docs/adr/0001~0011` |
| 多 Agent（P2） | `sub_agents`（≤20）主控 Agent 委派、`subagent.delegated` 事件、沿用深度/循环保护，`multi_agent` 应用模式 |
| Claw 等价（P2） | `internal/sandbox` 每租户/应用受限工作区：Read/Write/Edit/Glob/Grep/Bash（路径逃逸/符号链接拒绝、Bash 超时与进程组隔离、离线禁用 WebSearch/WebFetch）；Write/Edit/Bash 强制审批 |
| 内容安全（P2） | 租户敏感词库 block/mask/audit，模型网关输入输出双向生效，`E_SAFETY_BLOCKED`，内容安全页面 + 策略测试 |
| 触发器 / 配额 / 限频 | Webhook 公开触发（可选令牌）、Schedule sweeper（≤每 10s）、租户月度 `max_runs/max_tokens` 强制、Valkey 固定窗口 RPM（模型+工具）、`superwork_valkey_up` 指标 |
| 治理增强 | 审批批量批准/驳回、超时升级（`escalated_at` + 告警 + 审计）、审计 30 天报表与 CSV/JSON 导出、角色权限矩阵、通知中心、API Key 管理、新手任务 |
| 资源与运营 | 云盘（S3，上传/下载/删除）、Agent 管理页（多 Agent/Claw/记忆库/输出 Schema）、提示词一键优化（智能协作）、Pack 目录一键安装、离线 bundle 脚本（SBOM/manifest/checksums） |
| 能力分层（ADR-012） | `capabilities` 下发（专业模式/代码/Claw/多 Agent/沙箱可用）、顶栏专业模式开关、用户偏好 `PATCH /auth/preferences`、租户开关 `GET/PUT /admin/features`；新建应用常用 3 模式 + 折叠高级模式、编辑器高级资源折叠、画布常用/全部节点折叠、运行详情摘要 + 技术详情折叠 |
| 代码执行沙箱（ADR-012） | `code-sandboxd` sidecar（仅内网 `internal` 网络、无外网、只读根文件系统、非 root、cap_drop ALL、512MB/1CPU/64 pids）；Workflow `code` 节点 Python 代码（JSON stdout 合并、`out/` 产物）、Agent 代码解释器 `builtin://python`（审批挂起）、`code.execute` 审计、`code_seconds` 用量、产物 S3 存储与下载、含代码应用发布强制审批 |
| 智能工作台 | ADP 风格双栏 Agent 工作台：左侧会话栏（+ 新对话 / 最近对话列表 / 从场景创建应用），右侧主区（顶部助手标题与「保存为应用」；空态居中问候 + 大输入框 + 2×2 任务建议卡；对话态消息流 + 底部输入框）；`POST /workbench/chat`（首次自动建并发布内置 `agent://workbench.assistant`、会话落库与多轮上下文）、`GET /workbench/sessions`、审批/输入/失败/产物下载引导；品牌文案仅保留 SuperWork |
| 控制台（ADP 风格） | TDesign 风格控件（#0052D9 主色 / 3px 控件圆角 / 白顶栏白侧栏 / 灰底卡片）、统一自定义下拉箭头与表单按钮间距、顶部空间切换·通知中心·API 接入·新手任务、应用编辑器五页 + 右栏对话预览、工作流网格画布 |

**明确未实现 / 后续**：gVisor/Firecracker 级沙箱运行时（当前 code-sandboxd 为共享内核 + 无外网加固，可直接替换镜像运行时）、知识图谱增强检索、OIDC/LDAP/SCIM、多副本 HA、Docling/PaddleOCR 默认内置（镜像预留可选安装说明）。

## 快速开始（单机部署）

```bash
# 1) 环境检查（Docker 29 / compose v2 / ≥4C · 7GB · 20GB 磁盘 / 端口空闲）
bash distro/scripts/preflight.sh

# 2) 构建 + 启动 core profile（自动生成 distro/compose/.env 随机密钥）
bash distro/scripts/install.sh

# 3) 健康检查
bash distro/scripts/health.sh
# 控制台 http://127.0.0.1:8080   初始管理员 admin@superwork.local / Admin@12345（.env 可改）
# 指标   http://127.0.0.1:9090/metrics

# 4) 端到端验收（需 docker 可用，会 kill -9 superwork 验证恢复；共 127 项断言）
bash e2e/run_e2e.sh

# 5) 离线 bundle（加 --manifest-only 仅校验清单/校验和/SBOM 生成）
bash distro/scripts/bundle.sh --manifest-only

# 6) 控制台截图走查（系统 Chrome + playwright-core，无需下载浏览器）
cd web && node scripts/ui_shots.mjs
```

> 首次登录后请修改初始密码；生产环境建议启用 `SUPERWORK_REQUIRE_LICENSE=true` 并用 `swlic gen-keypair/issue` 签发许可证。

## 目录结构

```
cmd/superwork/        控制面入口（单二进制，内嵌 web）
cmd/swlic/            ed25519 离线许可证工具
internal/             config store events identity authz callable registry workflow agent run
                      approval toolcenter knowledge app portal memory credential audit quota eval
                      modelgw jobs objstore license pack resources httpapi schemautil apperr
pkg/contracts/        契约 JSON Schema v1
spi/                  6 个扩展接口
docengine/            Python 文档引擎（解析/渲染/可选 OCR）
web/                  React 19 + Vite + Tailwind + XYFlow 控制台
packs/                contract-review / bidding 场景包
distro/               compose / scripts / 离线交付
docs/                 产品方案、技术方案、ADR
e2e/ test/ benchmark/ 端到端验收与基准
```

## 本地开发

```bash
# Go 单测
go test ./...
# 前端
cd web && npm install && npm run dev   # 代理 /api → 127.0.0.1:8080
# 仅构建二进制
make build && make web-build
```

## 许可

核心代码以 [Apache-2.0](LICENSE) 发布。企业版功能（`ee/`）为商业授权，不链接进开源核心。
第三方组件许可证红线与清单见 `docs/02-技术方案.md` §12 与 `docs/adr/0008-license-apache-core.md`。
贡献遵循 DCO 1.1，见 `CONTRIBUTING.md`；安全披露见 `SECURITY.md`；商标政策见 `TRADEMARK.md`。
