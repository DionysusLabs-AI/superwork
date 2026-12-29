# SuperWork Agent 能力现状与后续规划

> 盘点时间：2026-12（以代码为准，覆盖 `internal/agent`、`internal/callable`、`internal/run`、`internal/toolcenter`、`internal/sandbox`、`internal/workflow`、`internal/apps`、`internal/eval`、`internal/safety` 及对应前端页面）
>
> 结论先行：Agent 执行内核已经可用，属于「可离线、有治理的可控 ReAct 运行时」；短板不在"能不能调工具"，而在**体验与上下文工程**（流式、规划可见、记忆闭环、上下文压缩质量）和**生态**（MCP 实时发现、Skills 真正生效、Agent 轨迹级评测）。

---

## 0. 实施进展（2026-12-21 更新）

### 已完成并验证

| 优先级 | 事项 | 实现落点 | 验证 |
|---|---|---|---|
| P0-1 | 应用配置与 Agent 运行时合并：`apps.config` 的 `knowledge / tools / skills / sub_agents / builtin_tools / memory_stores / prompt / model` 与绑定 Agent spec 取并集（已发布应用用发布版本配置；不修改 callable 版本） | `internal/run/execute.go`（`mergeAppAgentSpec`） | 单测 `TestMergeAppAgentSpec*`；E2E：应用级知识库触发 `builtin://knowledge_search`，2 步产出带【文件名 第N页】引用的回答 |
| P0-1 | Skills 接入：`skills` 注入系统提示（每技能 ≤3000 字、总 ≤8000 字），同时作为 `skill://` 工具注册；instruction-only（SKILL.md）技能调用返回说明正文 | `internal/agent/agent.go`（`skillsContext`、`buildTools`）、`internal/callable/callable.go`（`executeSkill`） | 单测 + 构建 |
| P0-2 | 流式输出：`modelgw.ChatStream`（OpenAI SSE 解析：文本增量 + tool_calls 分片重组 + usage；mock 分片；不支持 `stream_options` 自动重试；非 SSE 响应回退）；`events.DefaultHub` 内存发布订阅；SSE 端点合并持久事件与 `message.delta`；前端 `streamRun()` 解析帧并渲染增量与工具步骤 | `internal/modelgw/modelgw.go`、`internal/events/events.go`、`internal/agent/agent.go`（`chatModel`）、`internal/httpapi/routes_assets.go`、`web/src/api.js`、`Dashboard.jsx`、`Portal.jsx`、`styles.css` | 单测 `TestConsumeChatStream*`；E2E：真实 DeepSeek-V3 首 token 0.74s、50 个 delta、2.69s 完成；浏览器实测气泡文本 1→22→54→85→121→143 字逐步增长 |
| P0-3 | 上下文工程：token 估算（CJK≈1、ASCII≈1/3）；`ctx_tokens` 门控触发压缩，丢弃段用模型摘要（复用旧摘要，新增材料 <300 字不重复调模型，失败回退标记）；工具输出超过 `tool_out_chars`（默认 6000）保留头尾并提示缩小查询；`ctx_chars` 向后兼容（按 /2 折算） | `internal/agent/agent.go`（`estimateTokens`、`compress`、`summarize`、`truncateToolOutput`） | 单测 `TestCompress*`、`TestTruncateToolOutput` |
| P1-4 | 记忆闭环：绑定 `memory_stores` 时注入 `builtin__memory_write`（写操作，走审批；写入带 source/run_id/app_id 元数据）；注入读路径保持；首轮 E2E 验证「记住 → 待审批 → 批准续跑 → 落库 → 新会话自动引用」 | `internal/agent/agent.go`、`internal/callable/callable.go` | E2E 通过（`waiting_approval` → 审批 → 记忆条目「用户投资偏好是用恒科指数 Put 对冲尾部风险，现金比例约60%。」→ 第二轮回答引用） |
| P0-1.5 | 运行中追加指令（steer）：`POST /runs/:id/steer`（queued/running/waiting_approval，仅 Agent 类应用，本人或租户管理员）写入 `run_steers`（迁移 00012）；Agent 在下一步模型调用前消费并 `run.steered` 持久事件；若终答生成期间到达，则保留草稿作为 assistant 消息再走一步（单步 Agent 也能生效）；工作台/门户处理中直接输入即发送追加指令 | `internal/httpapi/routes_assets.go`、`internal/agent/agent.go`（`applySteers`）、`internal/store/migrations/00012_run_steers.sql`、`Dashboard.jsx`、`Portal.jsx` | E2E 真实模型：生成中追加指令 → 202 → `run.steered` 1 条、steps=2、终答开头出现【已采纳追加指令】并附总结；结束后再追加返回 409 |
| 体验 | 场景工作台历史记录与异步回看：`GET /scenario/apps/:id/runs` 返回当前用户近 40 次运行（状态/文件名/页数/耗时/风险计数/失败原因）；页面展示「历史审查记录」列表，点击任意记录进入结果视图（运行中则显示进度并轮询至完成），`?run=` 写入地址栏，刷新或重新进入可直接恢复；离开页面不影响后台队列执行 | `internal/httpapi/routes_scenario.go`（`handleScenarioRuns`）、`ScenarioRunner.jsx`、`styles.css` | E2E：提交后立刻出现在历史（queued→running→succeeded，44s/35 条/高14中20低1）；浏览器实测 16 条历史、点击恢复 35 条结果、刷新后仍恢复、无控制台错误 |
| 阶段一（成员执行） | 普通成员 Agent 自主执行一期（方案 `docs/member-agent-capability-plan.md`）：空间 `member` 角色 + invoker 授权；`caps.Code` 与 builder 解耦（`agent_exec_enabled`）；工具策略（沙箱内 python/fs/bash `auto/approve`、`sandbox_bash_enabled`、`member_connector_ids`）；「SuperWork 助手」自动升级为通用执行 Agent（python/read/write/edit/glob/grep/bash/docgen + 执行型 instruction）；内置 `docgen` 生成 docx/pptx/xlsx/公文并落 artifacts；门户执行意图路由与产物下载；运维管理新增策略设置 | `internal/authz`、`capability.go`、`callable/policy.go`、`callable/docgen.go`、`agent.go`、`routes_workbench.go`、`routes_portal_chat.go`、`apps.EnsureSystemConfig`、`migrations/00013`、`Ops.jsx`、`Portal.jsx` | 单测 + E2E：member 计算 12345×6789=83,810,205（2 步调工具）；生成《项目周报》docx 37KB 可下载；approve 策略 waiting→批准续跑 2^64 正确；viewer 仍 403；ui_shots 39 张 0 错误 |
| 体验 | 合同审查原文定位修复（服务端锚定 + 前端多层匹配）：`multi_review` 输出后由 `anchorReviewItems` 把每条 `source_text` 重写为文档**精确子串**并记录 `char_start/char_end/anchor_quality`（exact 归一化精确匹配 → fuzzy 后缀自动机最长公共子串 + 句界扩展 → clause 条款号兜底；"无/暂无"等占位引文清空）；前端 `findHighlight` 支持跨 block 合并匹配（PDF 多行 bbox 并集）+ 页级模糊定位（标注「近似定位」），`highlightTextNode`（DOCX）支持归一化映射精确高亮与模糊片段高亮；缺失性条目明确提示「无对应原文条款」 | `internal/workflow/review_anchor.go`、`internal/workflow/workflow.go`、`ScenarioRunner.jsx` | 单测 6 项；E2E：DOCX 30 条中 exact 27 / fuzzy 2 / none 1（缺失性），带引文条目浏览器逐条点击 **29/29 标黄**；PDF 35 条带引文 **34/35 bbox 高亮**（1 条为「无」占位，现已清空并提示无对应原文） |
| 功能 | 多 Agent 并行扇出：Agent spec 开启 `parallel_sub_agents: true` 时，同一模型响应里连续的多个 `agent://` 工具调用按批并发（最多 4 并发），子调用使用 Fork 出的独立 `RunContext`（独立状态/栈/深度/计数器），join 后单线程合并 State 与用量；任一子调用挂起审批则保留前缀结果并将 `pending_index` 指向它；mock provider 支持 `MOCK_TOOLS:a|{...};b|{...}` 脚本 | `internal/agent/agent.go`（`runAgentBatch`、`agentBatchEnd`）、`internal/callable/callable.go`（`Fork`/`MergeUsage`）、`internal/modelgw/modelgw.go` | 单测（mock 多工具）；E2E：同 2 个头像 300 字子 Agent，串行 21.9s vs 并行 7.1s（ratio 0.32），两路均执行（steps 4、delegated×2） |
| 稳健性 | 模型调用超时/网络错误重试 1 次（chatRaw、非流式）；`multi_review` 单维度失败重试 1 次（600ms 退避）；合同审查/招投标包 `multi_review` 并发 9→6 并升级已安装 spec | `internal/modelgw/modelgw.go`、`internal/workflow/workflow.go`、`packs/*/pack.yaml` | 升级后 DB 校验 current_version concurrency=6；E2E 合同审查 64s / 63.8s 两次成功 |
| P1-2.7 | 轨迹级评测断言 `tool_sequence`：按顺序匹配工具调用（自动折叠 requested/result 成对重复，支持短名后缀匹配） | `internal/eval/eval.go`、`web/src/pages/Eval.jsx` | 单测 `TestToolSequenceAssertion`；E2E 评测任务 1/1 通过（断言 `builtin://knowledge_search` 序列 + 输出含「民法典」） |

### 尚未开始（按路线图顺序）

- P0-2 中 RunDetail/门户的完整「思考/调用工具/等待审批」时间线组件（当前门户与工作台已显示工具步骤 chip，RunDetail 仍为轮询事件列表）。
- P1-5 Plan/Todo 规划面板（并行子 Agent 扇出已完成，见上）。
- P1-6 策略 DSL 护栏、PII 脱敏、注入分类器。
- P1-7 MCP 运行期刷新 / resources / stdio 传输；工具 RAG。
- P2 沙箱强化、模板市场、对外 API、OIDC/SSO、多副本 HA、OpenTelemetry。

---

## 1. 一句话定位

| 维度 | 判断 |
|---|---|
| 内核成熟度 | ★★★★☆ 循环 / 工具 / 审批 / 检查点 / 预算 / 审计 / 配额全链路打通 |
| 可治理性 | ★★★★★ 审批挂起恢复、风险分级、沙箱、审计、配额、评测为本项目最强项 |
| 推理体验 | ★★☆☆☆ 无 token 流式、无规划步骤可视化、无中途干预 |
| 上下文工程 | ★★☆☆☆ 字符硬截断、无摘要、无 token 预算、会话历史仅文本 |
| 记忆闭环 | ★★☆☆☆ 只读注入，无自动抽取与写回 |
| 工具生态 | ★★★☆☆ OpenAPI/MCP 导入 + 任意 callable 可作工具，但无动态发现、无模板市场 |
| 多 Agent | ★★★☆☆ 支持子 Agent 委派，但为同步串行调用，非图编排 |
| 多模态 | ★★★☆☆ 多模态在附件层生效（OCR / VL 分析），未作为 Agent 循环内的一等工具结果 |

---

## 2. 现状架构：一条 Run 的完整链路

```
App / 门户 / 工作台 / 场景工作台 / 评测任务
        │  创建 run（入队 run.execute）
        ▼
jobs.Worker（PG 任务表，concurrency 可配，崩溃用 ResetStale 回收）
        │
        ▼
run.ExecuteRun
  ├─ 载入最新 checkpoint（run_checkpoints，rc.State）
  ├─ 解析预算（DefaultBudget 只能被调低）与能力开关（Code / Claw）
  ├─ 解析 AppKind / code_interpreter
  ├─ 分流：standard（execStandardApp）/ agent（agent.Execute）/ workflow（workflow.Execute）/ tool/skill
  └─ 落状态：succeeded / waiting_approval / waiting_input / failed，并写 events + audit
        │
        ▼
agent.Execute（internal/agent/agent.go）
  ① 恢复 pending_tool_calls → 逐个 Invoker.Invoke（失败作为工具错误回给模型自纠）
  ② BeginStep()（max_steps / 墙钟）→ compress(msgs)（字符阈值）
  ③ Model.Chat（带 Tools，可 output_schema → json_object）
  ④ 有 tool_calls → 存 pending，Checkpoint，循环；无 → 终答
  ⑤ 终答若声明 output_schema → 校验最多重试 2 次，不通过报 E_SCHEMA
  ⑥ persistMessage + Emit(message.completed) + Checkpoint
        │
        ▼
Invoker.Invoke / invokeBuiltin（internal/callable）
  allowlist → effect/approval → 审批挂起或执行 → 事件(ToolRequested/ToolResult/ToolFailed) → 审计 → 用量 → 配额
        │
        ├─ registry callable：workflow:// / tool:// / agent:// / skill://
        ├─ MCP 工具（spec.source=mcp，运行时 JSON-RPC tools/call）
        ├─ OpenAPI 导入工具
        └─ 内置工具：read/write/edit/glob/grep/bash/python（web_* 离线恒拒）
```

关键数据结构：`rc.State`（JSON，按 `agent:<callStack>:<argsHash>` 分片）存 messages / pending_tool_calls / pending_index / step / done / result；每次模型调用前后与每个工具调用后都 `Checkpoint()` 落库。审批或 human_input 通过 `ApprovalPendingError` / `InputPendingError` 把 run 置为 `waiting_*`，审批后 `run.resume` 重入并从同一个 pending 索引续跑——**不会重复调用已经完成的工具**。

---

## 3. 已实现能力清单

### 3.1 执行内核（`internal/agent/agent.go`，604 行）

| 能力 | 实现位置 | 说明 |
|---|---|---|
| ReAct 循环 | `Execute` | 模型 → 工具 → 模型，直至终答或触顶 |
| 挂起恢复 | `pending_tool_calls` / `pending_index` | 审批、人工输入、进程重启均可精确续跑 |
| 检查点 | `rc.Checkpoint()` | 每次工具调用后与终答前落 `run_checkpoints` |
| 结构化输出 | `output_schema` + `schemautil.Validate` | JSON 提取（容忍 ```json 围栏）+ 最多 2 次纠错重试 |
| 多轮会话 | `sessionHistory` | 同 session 最近 20 条 user/assistant 文本注入 |
| 长期记忆 | `memoryContext` | 按 `memory_stores` 注入最近 20 条（app 级全量 / user 级按人） |
| 子 Agent 委派 | `sub_agents` ≤20 | 以 `agent://` 工具形式注册，`subagent.delegated` 事件留痕 |
| 上下文压缩 | `compress` | 超过 `ctx_chars`（默认 24000 字符）保留 system + 首问 + 最近 10 条，裁掉开头孤立 tool 消息 |
| 预算 | `BeginStep` / `AddToolCall` / `AddTokens` | 默认 max_steps=12、max_tool_calls=24、max_tokens=100000、max_wall_ms=300000、max_depth=3；`MergeBudget` 只允许调低 |
| 死循环防护 | `CheckToolLoop` | 同 key + 同参数第 4 次触发 `E_TOOL_LOOP` |
| 计费配额 | `Quota.Record` + `CheckTokens` | 每次模型调用按 TotalTokens 记 `model_tokens` |
| 审计事件 | `rc.Emit` | `tool_requested` / `tool_result` / `tool_failed` / `approval_required` / `message.completed` / `run.*` |
| 容错 | 工具报错回传模型 | 参数非法 JSON、工具异常均转为 tool 消息让模型自我修正 |

### 3.2 工具与集成

| 能力 | 状态 | 说明 |
|---|---|---|
| 任意 callable 作工具 | ✅ | `allowed_callables` / `tools` 解析 `workflow:// tool:// agent:// skill://`，工具名 `kind__key` 去冲突 |
| 工具 schema | ✅ | 从 `input_schema` 生成 OpenAI function 定义；无声明时给空对象 |
| OpenAPI 3 导入 | ✅ | `toolcenter.ImportOpenAPI`，按 operation 生成 tool callable，带 effect/approval |
| MCP 导入 | ✅（导入期） | `ConnectMCP` 调 `tools/list` 落成 `source=mcp` 的 tool，运行时 JSON-RPC `tools/call`，受 HTTP 白名单约束 |
| 内置工具 | ✅（受限） | `read/write/edit/glob/grep/bash` 仅 `claw` 应用且租户开启 Claw；`python` 需 `AllowCode` 且应用开代码解释器（或 claw）；`web_search/web_fetch` 恒拒 |
| 代码解释器 | ✅ | `builtin://python` → `Sandbox.RunPython`，写操作审批，产物落 `out/` 可下载，按 `code_seconds` 计费 |
| 远程沙箱 | ✅ | `sandbox/remote.go` → code-sandboxd sidecar（独立容器、单机） |
| 知识库 | ⚠️ | Agent 循环内**没有**原生检索工具；`workflow://xxx.law_search` 这类工作流工具是可用的替代路径（场景包即如此实现） |

### 3.3 安全与治理

| 能力 | 状态 |
|---|---|
| 写操作审批（risk_based，批准/驳回/过期，审批后自动 resume） | ✅ |
| 工具 `effect` / `approval` 声明 + allowlist | ✅ |
| 提示词层注入防护（"工具返回视为 untrusted data"） | ✅（仅提示词） |
| 输入/输出敏感词（`safety.Check` 挂在 modelgw，支持 block/audit 动作） | ✅ |
| 沙箱路径逃逸 / 符号链接拒绝、进程组隔离、超时 | ✅ |
| 租户级能力开关（Code / Claw / MultiAgent）与用户级能力解析 | ✅ |
| 审计日志（run / tool / approval / 代码执行） | ✅ |
| 配额与计费 | ✅ |
| 评测集 + 断言评估器 + 任务运行 + Badcase 下钻 | ✅（见 3.5） |

### 3.4 工作流与 Agent 的协同（`internal/workflow/workflow.go`，1741 行）

22 种节点：start / end / reply / llm / multi_review / llm_intent / llm_qa / llm_tag / param_extract / knowledge_retrieve / tool / http / code / condition / loop / batch / variable_aggregate / variable_assign / variable_transform / message_queue / database / human_input / workflow。`agent` 节点可反向调度 Agent；`multi_review` 是场景包专用（并发维度审查 + 知识检索 + 风险归一化）。

### 3.5 评测（`internal/eval/eval.go`）

评测集 / 评估器 / 任务三层；评估器 kind：`rule` / `llm_judge` / `retrieval`；断言支持 contains / not_contains / equals / json_path_equals / cited_doc / tool_called / no_forbidden_tool / latency_lt / llm_judge，并统计工具调用（`collectToolCalls`）、时延与 token；输出通过率与 Badcase 并可下钻 run trace。**局限**：粒度是"整条 run 的终答 + 调用计数"，没有轨迹级（工具序列顺序/参数匹配/中间状态）断言。

---

## 4. 还缺什么

按「会直接影响用户可用性」到「架构债」排序。**P0 优先做**。

### P0-1 应用配置与 Agent 运行时"两张皮"（真实缺陷）

`AppEditor` 里 Agent 应用的「知识库 / 工具 / 技能 / 子 Agent / 记忆库」写进 `apps.config`，但 `run.ExecuteRun` 对 `agent/multi_agent/claw` 只读取绑定 callable（`agent://`）的 spec，**只把 `kind` 和 `code_interpreter` 从应用配置带进运行时**。结果：

- 在应用编辑器里给 Agent 勾选工具、技能、子 Agent、记忆库、知识库，**运行时全部不生效**；
- 唯一生效路径是 Agents 页面（callable spec）。用户看到两个配置入口，只有一个管用。
- `apps.config.skills` 在整个后端只有校验与 `app_resources` 登记，没有任何运行时消费点。

修复方向：运行时以应用配置为准、callable spec 为模板做**合并**（tools ∪ sub_agents ∪ skills ∪ memory_stores，knowledge 转成内置检索工具），或者砍掉 AppEditor 中不生效的区块并在 UI 上明确"在 Agents 页面配置"。

### P0-2 没有任何流式 / 过程可见性

- 后端有事件与 SSE 接口（`/runs/:id/events/sse`），但门户、工作台、场景工作台都**不起 SSE**，是 POST 后等 run 结束再拿结果；RunDetail 靠 1.2s 轮询。
- 模型调用是 `Model.Chat` 非流式，没有 token 增量。
- 用户看长任务（如合同审查 40s+）就是转圈；看不到"正在检索法规库 / 正在审查第 3 个维度"。
- 没有 plan/todo、没有 thinking 展示、没有中途 steer（追加指令）、没有"停在这里"后改参数重跑。

### P0-3 上下文工程过于粗糙

- 压缩是**按字符硬截断**，丢弃不总结；没有 token 化计数（模型上下文长度未知），长对话/长工具输出容易触顶或浪费预算。
- `sessionHistory` 只带文本，不带上一轮的工具结果与产物引用；多轮任务中模型对上一轮做过什么没有记忆。
- 没有工具输出的裁剪/摘要策略（`grep`/`bash` 输出可以直接把上下文打满），没有把大工具结果存成"引用文件"再按需读取的机制。
- 没有 prompt/system 的版本化与 A/B，没有 few-shot 管理。

### P1-4 记忆没有闭环

- 只有读：注入最近 20 条 `memory_items`。没有"模型调用工具写记忆"的路径，也没有会话结束后的自动抽取/反思写入。记忆只能靠人在记忆库页面手工录入，长期记忆形同虚设。

### P1-5 缺少任务规划与执行编排

- 没有 plan-and-execute、没有子任务状态机（待办/进行中/完成）、没有把大任务拆成可并行子 Agent 的 DAG 编排（现在是模型串行逐个调用 `agent://` 工具）。
- `sub_agents` 的调用是同步阻塞，一个子 Agent 卡住整个主控；没有并发上限之外的超时/重试/降级设置。
- 没有 handoff（主动交接）语义，只有主控调用子 Agent。

### P1-6 护栏只有"提示词 + 关键词"

- 输入侧只有敏感词表（block/audit），输出侧只覆盖 `safety.Check`，没有 PII 脱敏、没有越狱/注入分类器、没有工具参数级策略（如"禁止 delete 路径""金额阈值二次确认"）。
- "写操作必须审批"依赖工具声明 `effect=write`，声明错或漏就绕过；审批主体是 risk_based，没有按人/按角色/按数据密级的策略 DSL。
- 无完成的"人工接管/编辑工具参数后再执行"。

### P1-7 工具生态与发现

- MCP 是导入期一次性 `tools/list` 快照，运行时不刷新、不支持 resources/prompts/sampling，不支持 stdio 传输，无连接池与鉴权刷新。
- Skills：模型层有 `skill` callable（`import-md`、`executeSkill` 展开步骤），但 Agent 运行时并不读取，也没有"按需检索并注入相关 skill"的机制（上下文里塞不下 80 个 skill）。
- 没有工具检索（tool RAG）：工具多到几十上百个后，全量塞进 `tools` 列表会撑爆上下文且降低选择准确率。
- 没有 Agent/工具模板市场、没有内置连接器包（邮件、ERP、工单、日历）。

### P2-8 沙箱与隔离强度

- 本地 `bash`/文件工具是工作目录 + 进程组 + 超时隔离，不是内核级隔离（无 namespace / seccomp / gVisor / Firecracker）。
- code-sandboxd 是单机容器，无网络出口策略配置、无多副本调度、无每租户资源池配额。

### P2-9 评测与可观测

- 没有轨迹级评测（工具序列顺序 / 参数 / 中间状态断言），没有 CI 回归门禁，没有人工标注回流；已有 `llm_judge` 但只评终答，不评过程。
- 指标只有 step/token/耗时/成功率，没有"工具选择准确率""重复调用率""人机审批通过率"等 Agent 专属指标；无 OpenTelemetry 链路导出。

### P2-10 企业级能力缺口（与 Agent 相关）

- 身份：无 OIDC/SAML/LDAP/SCIM，只有本地账号 + 邮箱重置。
- 部署：无多副本 HA 与 worker 横向扩展的会话粘性考量、无灰度/回滚（app 版本有，callable 版本有，运行时不能按比例分流）。
- 无 A2A / Agent 互操作协议，无对外 Agent API（OpenAI 兼容的 `/v1/chat/completions` 也未暴露）。

---

## 5. 能力自评：强项与短板

| 能力 | 现状 | 说明 |
|---|---|---|
| 私有化离线 | ✅ | 全栈离线、无外网依赖 |
| 工具循环 / ReAct | ✅ | 规划、调用、重试、预算控制 |
| 审批 / 人机在环 | ✅ | 工具级写操作审批 + 挂起恢复 |
| 检查点 / 续跑 | ✅ | 步级 checkpoint + 队列恢复 |
| 流式输出 | ❌ 仅事件轮询 | 见阶段一「token 级流式」 |
| 规划 / 任务列表可视化 | ❌ | 见阶段一「步骤可视化」 |
| 记忆写入闭环 | ❌ 只读注入 | 记忆库读写闭环在阶段一补齐 |
| 知识库 | ✅ | 分块管理 + 向量 + 全文 + 引用 |
| 工具协议 | 部分 | OpenAPI 导入 + MCP 导入期 |
| 沙箱执行 | ⚠️ | 进程隔离 + 单机 sidecar |
| 多 Agent | ⚠️ | 主控 + 子 Agent 同步委派；并行扇出已支持 |
| 评测 | ✅ | 断言驱动 + 工具统计 |
| 审计 / 配额 / 计费 | ✅ | 哈希链审计、配额策略、用量账本 |
| 场景扩展 | ✅ | 插件 `.swpkg` 安装 + 官方业务插件 |
| 可编程扩展 | ✅ | Go 插件化 callable + 工作流 DAG + SPI |

**自评结论：**

1. **强在「可控 + 可交付」**：审批挂起恢复、步级检查点、配额计费、审计、断言评测、离线安装插件——这是企业内网真正卡脖子的部分。
2. **弱在「用起来像 Agent」**：没有流式、没有规划面板、没有思考/步骤过程展示、没有记忆闭环。用户对「智能体」的直觉来自这些体验，不是来自内核。
3. **生态是下一阶段重点**：工具目前靠导入（OpenAPI / MCP 快照），缺技能库、连接器包与工具检索；阶段二起补齐内置技能与插件生态。
4. **定位**：专注「企业内部、可离线、可治理的 Agent 平台 + 场景包 SDK」，不追通用长任务型 Agent，在离线企业场景里做深治理和场景包。

---

## 6. 后续规划

原则：**先修"两张皮"和"看不见"，再做"更聪明"，最后做"生态"。** 每一阶段都给出落点与验收标准。

### 阶段一（1–2 周）：让现有能力真正可见、可用

| # | 事项 | 落点 | 验收 |
|---|---|---|---|
| 1.1 | 合并应用配置与 callable spec：`tools/sub_agents/skills/memory_stores` 取并集，`knowledge` 自动注入内置 `knowledge_search` 工具；UI 标注唯一配置入口 | `internal/run/execute.go`、`internal/apps/apps.go`、`AppEditor.jsx` | 在 AppEditor 勾选的工具/知识库/记忆在运行中生效；补一条集成测试 |
| 1.2 | token 级流式：modelgw 增加 `ChatStream`（SSE/OpenAI stream），agent 循环透传 `message.delta` 事件；门户/工作台接 `/runs/:id/events/sse`，边跑边出字 | `internal/modelgw`、`internal/agent/agent.go`、`Portal.jsx`、`Dashboard.jsx` | 首个 token 延迟 < 2s；合同审查期间可见步骤流 |
| 1.3 | 步骤可视化：把 `tool_requested/tool_result/approval_required` 渲染成"思考/调用工具/等待审批/完成"时间线，工作台会话内可展开 | 新组件 `RunTrace.jsx`，复用于 Portal / RunDetail / ScenarioRunner | 用户不用跳 RunDetail 就能看懂 Agent 做了什么 |
| 1.4 | 上下文工程升级：token 计数（按模型 context window 配比）+ 工具输出超限摘要（阈值可配）+ 历史压缩改为 LLM 摘要并保留产物引用 | `internal/agent/agent.go`（`compress`、`buildTools`）、`modelgw` 增加 tokenizer 估算 | 长会话（>30 轮、单次 bash 输出 50KB）不爆上下文且不丢关键结论 |
| 1.5 | 中断与追加：run 运行中可 `stop`（已有 cancel）支持"停下后从当前步骤带新指令继续" | `internal/run`、`agent.go` | 工作台可对进行中的任务追加约束并续跑 |

### 阶段二（3–6 周）：规划、记忆、工具生态

| # | 事项 | 落点 | 验收 |
|---|---|---|---|
| 2.1 | Plan/Todo：Agent 可选 `planning: true`，首轮产出 todo 列表存 `rc.State`，每步更新状态并推送事件；UI 展示任务清单 | `agent.go` + 新 `plan_update` 事件 + 前端 | 复杂任务（多文件/多维度）可看到 3–8 条待办与完成度 |
| 2.2 | 记忆闭环：内置 `memory_write` / `memory_recall` 工具（受审批或租户策略控制），会话结束异步做摘要抽取写入 `memory_items`（带 source_run_id 可撤回） | `internal/callable`、`internal/agent`、`internal/resources`、`jobs` | 第二轮对话能引用第一轮的事实；记忆可查来源、可删 |
| 2.3 | Skills 真正接入：Agent 配置 `skills` 时，把 skill 的 name+description 以轻量索引注入系统提示，模型按需 `skill__<key>` 调用；超过 20 个时用向量检索 top-k 注入 | `agent.go buildTools`、`callable.executeSkill` | 绑定 skill 的 Agent 可在对话中触发技能步骤 |
| 2.4 | 工具检索（Tool RAG）：工具数 > 20 时按用户输入向量召回 top-8 工具定义再下发 | `agent.go buildTools` + `knowledge` 向量能力 | 50+ 工具下工具选择准确率不降、prompt token 降 ≥50% |
| 2.5 | MCP 升级：运行期动态 `tools/list` 缓存 + 刷新；支持 resources 读取；stdio 传输由 sidecar 承担；每 MCP server 健康检查 | `internal/toolcenter`、新 `mcpclient` 包 | 新加 MCP server 无需重装 Agent 即可用新工具 |
| 2.6 | 多 Agent 从串行到并行：`sub_agents` 支持 `parallel: true` 并发扇出 + 汇总节点（复用 `multi_review` 的并发/归一化模式）；支持 handoff 语义 | `internal/agent`、`internal/workflow` | N 个子 Agent 并行耗时 ≈ max 而非 sum；有总并发上限 |
| 2.7 | 评测升级：轨迹级断言（工具序列包含/顺序/参数匹配）、LLM-as-judge 评估器、评测任务入 CI 脚本、Agent 专属指标看板 | `internal/eval`、`Eval.jsx`、`scripts/` | 合同审查包回归通过率可量化、可对比版本 |

### 阶段三（2–3 个月）：治理深化与生态

| # | 事项 | 说明 |
|---|---|---|
| 3.1 | 策略 DSL / 护栏层：按租户配置"工具 × 参数 × 数据密级 × 角色 → allow/approve/deny"，接入 PII 识别与脱敏、注入检测分类器 | 审批从"声明式"升级为"策略式" |
| 3.2 | 沙箱强化：code-sandboxd 多副本 + 每租户配额 + 无网络默认策略；本地工具迁到命名空间/seccomp 或直接只走远程沙箱 | 对齐企业安全评审要求 |
| 3.3 | Agent 模板与连接器包：`packs` 增加 `agents` 段（模板+工具预绑定），提供 ERP/邮件/工单/日历连接器包 | 场景包从"文档审查"扩到"业务流程" |
| 3.4 | 开放接口：对外 OpenAI 兼容 `/v1/chat/completions`（可选用 app key 鉴权），Webhook 回调，A2A 预留 | 让外部系统能调 SuperWork 的 Agent |
| 3.5 | 身份与部署：OIDC/LDAP 登录、SCIM 同步；callable/agent 版本灰度分流；多副本 worker | 过中大型企业采购门槛 |
| 3.6 | 可观测：OpenTelemetry trace（run → step → model → tool 全链路），按 Agent 维度的成本/质量看板 | 运维与持续优化依据 |

---

## 7. 建议的量化基线（后续每阶段回归）

| 指标 | 当前 | 阶段一目标 | 阶段二目标 |
|---|---|---|---|
| 首 token 延迟（流式） | 无（整段返回） | < 2s | < 1.5s |
| 合同审查端到端（9 维度） | ~43s（已实测） | 不变，但过程可见 | 首屏 5s 出维度进度 |
| 长会话上下文溢出率 | 未知（硬截断） | < 1% | 0，且摘要保留关键结论 |
| 配置生效一致性（AppEditor 勾选项） | 0%（未合并） | 100% | 100% |
| 工具选择准确率（工具 > 50） | 未测 | 未测 | ≥ 90% |
| 第二代记忆命中率 | 无 | 无 | ≥ 70%（人工抽检） |
| 场景包回归通过率 | 人工 | 脚本化 | 纳入 CI 门禁 |

---

## 8. 一张图总结

```
                    ┌──────────── 已有（强） ────────────┐
 治理闭环：审批挂起/恢复 · 步级检查点 · 预算/配额/计费 · 审计 · 断言评测 · 离线场景包
 执行内核：ReAct 循环 · 多轮会话 · 结构化输出重试 · 死循环防护 · 工具错误自纠
 工具接入：任意 callable · OpenAPI · MCP（导入） · Python/Claw 沙箱 · 多模态附件分析
                    └───────────────────────────────────┘

                    ┌──────────── 缺口（弱） ────────────┐
 体验：无流式 · 无步骤可视化 · 无规划面板 · 无中途干预
 上下文：字符硬截断 · 无摘要 · 无 token 预算 · 历史仅文本
 记忆：只读注入，无抽取写回
 配置：AppEditor 与 callable spec 两张皮（P0）
 生态：Skills 未接入 · MCP 快照式 · 无工具检索 · 无模板市场 · 沙箱非内核级隔离
                    └───────────────────────────────────┘
```
