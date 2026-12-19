# ADR-012 渐进式能力暴露与隔离代码沙箱（code-sandboxd）

- 状态：已采纳（2026-12-19）
- 关联：`docs/03-界面分层与代码执行能力方案.md`、ADR-011

## 背景

五种应用模式、多 Agent、Claw 内置工具、评测等能力全部平铺在导航与新建表单里，业务用户难以理解；
同时「代码」节点只有受限算术表达式、在 superwork 进程内求值，无法满足数据处理/复杂计算诉求，
且有代码能力的应用发布与运行缺少独立审批语义与隔离边界。

## 决策

1. **能力分层只改可见性，不改授权**
   - 后端按 `capabilities`（`builder / pro_mode_allowed / pro_mode / admin / code / claw / multi_agent / sandbox_configured`）下发，
     界面据此渐进暴露入口；真正的拒绝发生在服务端（`apps.Validate`、`run.execute`、`agent.buildTools`、`workflow.nodeCode`）。
   - 「专业模式」是用户偏好（`users.settings.pro_mode`），仅控制显示，不参与鉴权；开关位于顶栏。
   - 租户级能力开关 `tenants.features`：`code_enabled`（默认关）、`claw_enabled`（默认关）、`multi_agent_enabled`（默认开），
     管理员在「运维管理 → 专业能力开关」切换，未知键拒绝。

2. **代码执行独立成 `code-sandboxd` sidecar**
   - FastAPI 服务，仅接入 compose `internal: true` 的 `sandbox-net`（无外网出口），superwork 通过 `SANDBOX_URL` + `X-Sandbox-Token` 调用。
   - 容器加固：`read_only` 根文件系统、`tmpfs /tmp`、`cap_drop: ALL`、`no-new-privileges`、非 root（10001）、`pids_limit 64`、`mem_limit 512m`、`cpus 1.0`；
     工作区卷 `/workspace`，按 `tenant/app`（持久）或 `tenant/run`（临时）划分 scope，路径穿越/符号链接逃逸拒绝。
   - 每次执行由 sandboxd 以 `python -I` 启动子进程，输入经 stdin 传入，超时强杀（退出码 124），输出截断 64KB，`out/` 目录文件作为产物返回（≤20MB、≤20 个）。
   - 默认部署不启用（`--profile code` + `.env` 中 `SANDBOX_URL`）；未配置时 `Claw`/代码解释器/Python 节点统一返回 `E_SANDBOX_DISABLED`。

3. **两种使用面，同一套隔离与审计**
   - Workflow `code` 节点：`{language:"python", code, input, timeout_ms, output_mode}`；stdout 为 JSON 时合并进节点输出；
     旧表达式节点保留 `{enabled:true, expression}` 兼容路径。
   - Agent 代码解释器：应用配置 `code_interpreter:true`（仅 agent/claw/multi_agent）自动注入内置工具 `builtin://python`，走写操作审批挂起。
   - 每次执行记录 `code.execute` 审计（含代码指纹、耗时、产物数）与 `code_seconds` 用量；产物落 S3 并登记 `run_artifacts`，运行详情可下载。

4. **发布硬门槛**
   - 含代码能力的应用（`code_interpreter` 或绑定工作流含 Python 代码节点/内置 python 工具）发布**始终**创建 `app_publish` 审批单，
     审批载荷带 `code_approval_required:true`，不受租户关闭发布审批影响；
   - 校验阶段同时检查 `code_enabled` 与沙箱可用性，返回 `E_FEATURE_DISABLED` / `E_SANDBOX_DISABLED`。

5. **界面改造**
   - 首屏「智能工作台」：对话式输入 + 场景卡片 + 待办/最近运行/用量/首次使用；`POST /workbench/quick-start` 按场景生成草稿应用。
   - 新建应用默认 3 种常用模式，高级模式（多 Agent / 本地工作区）折叠且受能力开关控制。
   - 应用编辑器：基础信息 / 模型提示词；技能、子 Agent、Claw 内置工具折叠为「高级资源」；代码解释器置于「专业能力」区。
   - 工作流画布：常用节点直出，其余节点折叠在「全部节点」；`code` 节点提供 Python 专用配置表单。
   - 运行详情：先给「运行结果」摘要与产物下载，输入输出/事件流折叠为技术详情。
   - 统一下拉框样式与表单/按钮间距；品牌文案只保留「SuperWork」。

6. **工作台是 Agent 对话入口，不是「生成应用草稿」表单**
   - 首屏输入框直接解决用户问题：`POST /workbench/chat {text, session_id?}` → 自动确保内置助手应用
     （tenant 内 key `superwork-assistant`，绑定已发布 `agent://workbench.assistant`，首次对话自动创建并发布，复用默认空间自愈）；
     新建或复用 `sessions`/`messages`，经 run 管线执行（授权/审批/审计/配额/审计与门户一致），agent 运行时加载会话历史实现多轮上下文。
   - `GET /workbench/sessions` 返回当前用户的工作台会话；回答附运行详情链接与产物下载，等待审批/输入/失败分别给出处理入口与模型配置引导。
   - 「保存为应用」是显式二级动作（调用 `POST /workbench/quick-start` 基于对话生成草稿），
     场景卡片收进左侧会话栏底部「从场景创建应用」；快速验证脚本与旧接口保持兼容。
   - 布局对齐 ADP 对话工作台：左会话栏（新对话/最近对话/场景入口）+ 右侧主区（顶栏会话标题与保存为应用；
     空态居中问候、大输入框、2×2 建议问题卡；对话态消息流 + 底部输入框），移除首页冗余的待办/用量/最近应用大卡片区，
     避免视觉堆叠；知识库页对齐 ADP 的「列表 → 详情」两级结构（列表含搜索/规模/嵌入模型/空间/更新时间；
     详情含统计卡、文档/召回测试 Tab、分块预览弹窗、上传入口），不再使用左右分栏列表+空面板的割裂布局。

## 后果

- 正向：业务用户默认界面显著收敛；专业能力按需开启；代码执行隔离边界清晰、可审计、可下载产物；
  所有硬限制在服务端强制执行，前端只做显示。
- 代价：Claw/代码能力必须有 `code-sandboxd`（不再有进程内回退）；单机共享内核隔离仍弱于 gVisor/Firecracker，后续可替换 `sandboxd/Dockerfile` 运行时而不改 SPI。
- 测试：`e2e/e2e_code.sh` 覆盖专业模式偏好、能力开关、代码执行开关关闭拒绝、Python 节点计算/产物/超时/无外网、代码解释器审批与产物、发布审批门、工作台 quick-start。
