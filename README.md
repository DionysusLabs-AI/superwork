# WorkFoundry

> 可离线交付、开源的企业级 Agent 平台 —— 内核只认契约，能力、流程与行业都做成可安装的包。

**状态**：立项完成（v1.0 文档已定稿，待进入 P0 实施）
**开源许可证**：Apache-2.0（企业版功能放 `ee/`，另行授权，不混入核心）
**仓库定位**：与旧 `Documents/sorastack` 完全隔离，零代码复用
**部署基线**：单机离线，`docker compose up`，默认不依赖任何外部网络

---

## 名字

**WorkFoundry** = *Work* + *Foundry*（工作铸造厂）：把企业的各项工作，连同技能、流程和行业规则，铸成可安装、可运行的 Agent 包。
- 项目/产品名：WorkFoundry ｜ 仓库目录：`workfoundry`
- 控制面二进制：`workcore` ｜ 命令行：`workctl` ｜ 离线包：`workfoundry-<ver>-offline-<arch>`
- 旧 `sorastack` 仓库仅作历史交付资产，不再作为产品迭代。

---

## 已确定的关键决策（2026-12-18）

| 项 | 决策 |
|---|---|
| 控制面语言 | **Go**（模块化单体 `workcore`）；唯一 Python 进程 `docengine` |
| Agent 内核 | 自建 Go 薄循环，不绑定 DSH / Dify |
| 中文全文 | **zhparser**（编入 PostgreSQL 镜像） |
| embedding / rerank | **不预置默认模型**：经 OpenAI 兼容 API 接在线方案或内网模型服务；未配置时降级为全文检索 |
| 对象存储 | **SeaweedFS**（Apache-2.0，Go，S3 网关）；存储层走 S3 API，保留替换能力 |
| 知识库 | PG 单栈（pgvector + 全文 + RRF + ACL 前置过滤），**不引入 RAGFlow** |
| 扩展方式 | **场景包（Pack）+ 6 个 SPI**；禁止 fork 内核 |
| 许可证 | 核心 Apache-2.0，DCO 贡献；AGPL/GPL/SSPL/RSAL 不进核心；零 Dify 代码 |

---

## 文档

| 文档 | 内容 | 读者 |
|---|---|---|
| [docs/01-产品方案.md](docs/01-产品方案.md) | 定位、功能清单、Pack/SPI、开源许可策略、商业模式、路线图 | 所有人 |
| [docs/02-技术方案.md](docs/02-技术方案.md) | 架构、数据模型、契约（callable/run/event/authz/pack）、API、离线交付、里程碑任务 | 实施 Agent / 开发者 |
| `docs/adr/` | 架构决策记录（待建档：ADR-001 ~ 010） | 开发者 |

---

## 目录结构（P0 已建骨架）

```
cmd/workcore/        控制面入口（单二进制，内嵌 web）
internal/            内核模块：identity authz callable registry workflow agent run
                     approval toolcenter knowledge audit quota eval modelgw store httpapi
pkg/contracts/       契约 JSON Schema（callable/run/event/authz/pack v1）
spi/                 6 个扩展接口
docengine/           Python 文档引擎：解析（Docling+OCR+VLM 兜底）+ 渲染（docx/pptx/xlsx/公文）
web/                 React 控制台（ADP 式信息架构）
packs/               场景包：contract-review / bidding
distro/              compose / scripts / 离线 bundle
docs/                产品方案、技术方案、ADR
test/ e2e/ benchmark/ 单测/端到端/基准（50 文档 + 60 query）
```

---

## 快速开始（P0 完成后）

```bash
# 待 P0 骨架落地后更新
docker compose -f distro/compose/docker-compose.yml --profile core up -d
# 安装：见 distro/scripts/install.sh（离线 bundle 场景）
```

---

## 许可

核心代码以 [Apache-2.0](LICENSE) 发布。企业版功能（`ee/`）为商业授权，不链接进开源核心。
第三方组件许可证红线与清单见 `docs/02-技术方案.md` §12 与 `THIRD-PARTY-LICENSES/`（待 P0 生成）。
