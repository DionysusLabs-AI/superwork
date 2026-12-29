# 资源权限、知识库策略与档案 ACL（本轮实现与评估）

> 2026-12-22。范围：组织架构、档案可见范围与授权、知识库分块/检索策略与权限、资源配置 CRUD、应用下架/删除、工作台对话化、技能与工具权限评估。

## 1. 本轮已实现

### 1.1 工作台（对话式布局）
- 左侧栏可收起/展开（状态存 localStorage）；收起后仅保留折叠按钮与「+ 新任务」。
- 项目树：每个项目可展开/收起查看任务列表（`sessions.project_id`），未归档任务列在「最近任务」；点项目名在该项目内新建任务。
- 输入框工具条：`+` 菜单（上传文件 / 从云盘选择 / 引用知识库 / 添加技能）+ **项目目录选择** + **模型选择**（同排展示），顶部标题栏不再重复放模型。

### 1.2 资源配置菜单 CRUD
排查结果：原来只有模型可删、凭证可删，其余均只能新建。现已补齐：

| 菜单 | 编辑 | 删除 | 说明 |
|---|---|---|---|
| 模型 | ✅ | ✅ | PATCH `/model-providers/:id`（已存在，补 UI） |
| 连接器与工具 | ✅ 说明 / 风险分级 / 审批策略 | ✅ | PATCH/DELETE `/tools/:id`（新版本发布；删除清理 app_resources） |
| Skills | ✅ 名称/描述/分类/触发词/指令 | ✅ | PATCH/DELETE `/skills/:id` |
| 记忆库 | ✅ 重命名 | ✅ 记忆库 / ✅ 单条记忆 | PATCH/DELETE `/memory-stores/:id`、DELETE `/memory-stores/:id/items/:itemId`（被应用引用时拒绝删除） |
| 授权凭证 | ✅ 名称/作用域/类型/轮换密钥 | ✅ | PATCH `/credentials/:id`（密钥留空不轮换） |
| 提示词 | ✅ 保存为新版本 | ✅ 删除全部版本 | PATCH/DELETE `/prompts/:id`（需构建者） |
| 知识库 | ✅ 知识库设置（分块/检索/可见范围/授权） | ✅（已有） | 见 1.4 |

权限：所有编辑/删除都校验空间写权限（editor+）或构建者；member/viewer 被拒。

### 1.3 应用下架 / 删除
- 列表页与编辑器新增「下架」（已发布应用，`POST /apps/:id/archive`，走审批）与「删除」（草稿/已下架应用，`DELETE /apps/:id` → 彻底删除，级联清理版本/资源/发布记录）。
- 已发布应用直接删除返回 409「请先下架后再删除」。

### 1.4 知识库对齐 soradatabrain
- **分块策略**：general / parent_child / table / qa，`max_chars`、`overlap` 可配（知识库设置弹窗，可保存并重建索引）。
- **检索策略** `datasets.retrieval_policy`：`mode`（默认/hybrid/vector/keyword）、`top_k`、`vector_weight`、`keyword_weight`、`score_threshold`（按最高分归一后过滤弱尾部）、`rerank` 开关；`knowledge.Search` 全部生效（RRF 融合按权重加权）。
- **权限** `datasets.visibility`：`space`（原逻辑：空间/共享）、`tenant`（全租户，受密级限制）、`dept`（归属部门 `owner_dept_id`，自动取创建者主部门）、`private`（仅创建者）；叠加 `resource_grants`（按部门/角色/用户邮箱，支持到期时间）。
- 列表 / 详情 / 检索 / Agent 检索 / 工作流检索统一走 ACL（`authz.Scope` 加载 DeptIDs 与按资源类型的授权集合，SQL 召回阶段过滤，权限变更即失效缓存）。
- 仍待（soradatabrain 规范中超出本期）：文档级 ACL（当前授权在知识库/档案级）、SSO 部门组同步、检索过滤不足的监控指标、目录级检索范围。

### 1.5 档案管理权限（集团多部门）
- 新增组织架构：`departments`（树）+ `user_departments`；运维管理新增「组织架构（部门）」：创建/删除部门、维护成员。
- 档案 `visibility`：`tenant`（全租户）/ `dept`（本部门，默认：有部门则本部门，否则全租户）/ `private`（仅自己）/ `space`（所属空间）；历史数据默认 `tenant` 保持兼容。
- 档案列表/目录/下载/预览/工作台引用（from-drive）/编辑/删除全部执行 ACL：非管理员需满足 创建者 / 显式授权（部门、角色、用户）/ 可见范围；并按密级上限过滤。
- 跨部门临时授权：`resource_grants`（`GET/POST/DELETE /grants`，resource_type=`drive_file`/`drive_folder`），档案列表「授权」弹窗可加部门/角色/用户 + 到期时间；知识库设置中复用同一套授权。
- 授权/部门成员变更立即调用 `auth.Invalidate`，下一次请求生效。

## 2. 技能与工具权限控制评估

### 2.1 结论
- **工具：必须有严格权限控制（高优先）**。工具直接触达外部系统、可能写数据，且会携带凭证。当前已有：effect（read/compute/write）+ approval、write 强制审批、HTTP/MCP 域名白名单、限频熔断、凭证 AES 加密、审计、`member_connector_ids`（仅对 member 经 Agent 自主调用时生效）、空间角色（viewer 不可调用、member 不能编辑工具）。
- **技能：需要"可见性/可用性"控制，但风险低于工具（中优先）**。技能本质是"指令+步骤模板"，不直接触达外部系统；真正风险来自它调用的工具/沙箱/模型，而这些已有独立治理。当前已有：技能按空间过滤可见（列表与 `skill_search` 均按 `scope.SpaceIDs`）、管理操作要求构建者、调用继承用户权限与审批、`skill_catalog` 召回不会越权注入。

### 2.2 缺口与建议
| 维度 | 工具 | 技能 | 建议 |
|---|---|---|---|
| 可见性 | 空间级 + 管理员；成员默认仅白名单内可用 | 空间级；`+` 菜单列出空间内全部技能 | 复用 `resource_grants` + `visibility`（builtin/tenant/dept/space/private）扩展到 skill/tool，实现部门级共享（如法务部工具/技能不对财务部可见） |
| 授权粒度 | member 白名单是"整个工具"粒度 | 同上 | 统一策略引擎：subject(role/dept/user) × resource(tool/skill) × effect → allow/approve/deny；写操作按 `owner_dept` 路由审批人 |
| 参数级策略 | 无（risk_based 只按 effect） | 不适用 | 高价值工具（付款、删除、提交）增加参数阈值/目标系统限制（阶段三） |
| 凭证隔离 | 凭证按空间；工具引用凭证 | 不适用 | 凭证增加部门/可见性；调用时校验"用户是否有权使用该凭证" |
| 调用审计 | 已有 tool.invoke/code.execute；缺部门维度统计 | 技能调用无独立事件（作为 tool 调用时记录） | 审计/用量增加 dept 维度；增加技能调用统计与评测门禁 |
| 管理权限 | 空间 writer（本轮补齐 PATCH/DELETE 校验） | 空间 writer（本轮补齐） | 保持；增加"租户级技能/工具管理员"时可细分 |

### 2.3 结论落地
- 本轮已完成工具/技能管理操作权限校验与基础可见性（空间级）；**部门级可见性与统一策略引擎建议在阶段三实施**（与连接器目录、SSO 部门同步一起做）。
