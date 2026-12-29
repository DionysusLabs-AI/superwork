# 档案管理与知识库「文件唯一来源」方案评估

> 2026-12-28 · 状态：**已实现（方案 A + 全部推荐选项）**
> 落地说明：模块对外名称统一为「文档管理」（前端菜单/页面/工作台/接口文案；表名与 `/drive` 接口路径保持兼容）。已实现：文档版本表与上传新版本/回滚、`documents.drive_file_id` 关联（1:N）、`kb.sync` 异步同步、知识库上传自动归档、从文档管理关联、删文档引用检查+级联、启停与密级联动、手工分块覆盖、存量回填迁移（00018）、对账接口 `POST /api/v1/admin/kb-sync/reconcile`。验证：`go build ./...`、`go test ./...`、`npm run build` 通过；迁移未在实库上跑过，需在测试环境执行后验证。
> 需求：客户希望以档案管理为统一入口管理所有文件（含知识库文件）；档案管理更新文件后，对应知识库同步更新。

## 1. 结论

**当前实现不满足需求，且不是「同步没做好」，而是两套完全独立的系统。**

- 「档案管理」和「知识库」各自建表、各自存 S3 对象、各自算 sha256、各自有上传/删除接口，**数据库里没有任何关联字段**。同一份文件在两边上传，就是两个独立的文件、两份存储。
- 档案管理**不支持替换文件内容**（PATCH 只能改元数据），知识库文档也没有「更新」语义（`documents.version` 与 `document_versions` 表存在，但代码里只有 version=1，从不写新版本）。
- 因此「档案更新 → 知识库更新」目前**没有任何触发点可挂**。

**推荐方案（A）**：`drive_files` 作为唯一文件实体与内容真源；`documents` 降级为档案在知识库中的「索引投影」，新增 `documents.drive_file_id` 建立关联（一个档案可被 N 个知识库引用），**共享同一个 S3 对象不复制**；档案内容变更通过现有 `jobs` 队列事件驱动，复用 `ProcessDocument` 重解析重建分块。

**工作量**：约 6–8 人日（Go 单体 + React，无新中间件）。**风险等级**：中（涉及存量数据迁移与唯一索引冲突）。

**需先拍板的 5 个产品问题**见第 8 节，其中「删档案但被知识库引用时拒绝还是级联」「是否保留历史版本」会直接改变实现范围。

---

## 2. 现状实测

### 2.1 档案管理（drive）

| 项 | 现状 | 代码位置 |
|---|---|---|
| 表 | `drive_files`（00002+00011+00015：id, tenant_id, space_id, filename, mime, size, s3_key, sha256, uploaded_by, folder_id, category, tags, description, classification, archive_no, enabled, visibility, owner_dept_id, updated_at）+ `drive_folders` | `internal/store/migrations/00002_safety_claw.sql`、`00011_drive_archive.sql`、`00015_org_acl_kb_policy.sql` |
| S3 Key | `drive/<tenant>/<space>/<id>/<filename>` | `internal/httpapi/routes_ext.go:545` |
| 上传 | `POST /drive/files`，20MB 上限，插入 `drive_files` | `routes_ext.go:497 handleUploadDriveFile` |
| 更新 | `PATCH /drive/files/:id` 只改 folder/category/tags/description/classification/archive_no/enabled/visibility/owner_dept，**无内容替换** | `routes_drive_archive.go:200 handleUpdateDriveFile` |
| 删除 | `DELETE /drive/files/:id` 直接 DELETE 行 + 删 S3 对象（无引用检查、无软删） | `routes_ext.go:640 handleDeleteDriveFile` |
| 预览 | 按需读对象 + `a.know.ExtractText`（仅复用 docengine 客户端，不落库、不建索引） | `routes_drive_archive.go:310 handlePreviewDriveFile` |
| 版本 | **无版本表** | — |

### 2.2 知识库（knowledge）

| 项 | 现状 | 代码位置 |
|---|---|---|
| 表 | `datasets` → `documents`（id, dataset_id, filename, mime, size, s3_key, sha256, version, status, enabled, deleted_at）+ `document_versions` + `chunks` + `chunk_embeddings` | `00001_init.sql`、`00010_knowledge_chunks.sql` |
| S3 Key | `tenants/<tenant>/datasets/<ds>/<doc>/v1/<filename>` | `internal/knowledge/knowledge.go:329` |
| 上传 | `POST /datasets/:id/documents`，60MB 上限；**同 dataset 内按 sha256 去重**，命中直接返回已有文档；唯一索引 `documents_dataset_sha_idx (dataset_id, sha256) WHERE deleted_at IS NULL` | `routes_knowledge.go:194`、`knowledge.go:311 UploadDocument` |
| 更新 | `PATCH /documents/:id` 仅切换 `enabled`；**无替换内容/新版本接口** | `routes_knowledge.go:994 handleUpdateDocument` |
| 重索引 | `POST /documents/:id/reindex` 用**原 s3_key 的旧文件**重跑分块；`ReindexDataset` 全库重建 | `knowledge/chunks.go:43` |
| 分块手工编辑 | 新增/编辑/删除分块均开放（`UpdateChunk/AddChunk/DeleteChunk`） | `routes_knowledge.go:913-974` |
| 摄取 | `doc.ingest` job → `ProcessDocument`：解析 → 删旧 chunks → 写 chunks+embeddings | `knowledge/ingest.go:42` |
| 检索过滤 | `dataset.enabled AND dataset.classification<=上限 AND dataset ACL` + `c.enabled AND d.enabled AND d.deleted_at IS NULL` | `knowledge/search.go:36-40,222-249` |

### 2.3 两边的唯一交集

- `POST /workbench/attachments/from-drive`：从云盘读文件当聊天附件，**一次性解析文本，不写知识库**（`routes_workbench.go:651`）。
- 档案预览调用 `knowledge.ExtractText`：只是函数复用。

**结论：无数据关系、无生命周期联动。**

---

## 3. 差距清单（逐条对应客户反馈）

| # | 缺口 | 现状证据 | 影响 |
|---|---|---|---|
| G1 | 无关联字段 | `drive_files` 与 `documents` 无外键/映射表 | 无法知道哪份档案对应哪个知识库文档 |
| G2 | 档案不能更新内容 | `PATCH /drive/files/:id` 仅元数据；换文件只能删了重传（id / archive_no / 授权全丢） | 客户核心诉求无入口 |
| G3 | 知识库文档不能更新 | `documents.version` 恒为 1；`document_versions` 只写 v1；reindex 用的是旧文件 | 即使档案换了文件，知识库也没有"换文件"动作可调 |
| G4 | 双份存储、双份 sha256 | 同上两条 S3 key 规则；同文件两边各存一份 | 存储浪费、口径不一 |
| G5 | 元数据不同步 | 密级两边独立字段（`drive_files.classification` vs `datasets.classification`）；启用状态两边独立（`drive_files.enabled` vs `documents.enabled`）；可见范围两边独立 | 档案停用后知识库仍可检索，存在合规风险 |
| G6 | 删除不同步 | 删档案不碰 documents；软删文档不碰 drive_files 与对象 | 孤儿文件/孤儿索引 |
| G7 | 知识库手工改分块 | `UpdateChunk/AddChunk/DeleteChunk` 开放 | 档案重索引会覆盖人工修订，需明确策略 |

---

## 4. 方案设计

### 4.1 方案对比

| 方案 | 做法 | 优点 | 缺点 | 结论 |
|---|---|---|---|---|
| **A. 档案为真源，知识库做投影** | 新增 `documents.drive_file_id` 关联；档案新增版本与内容更新能力；事件驱动同步；共享 S3 对象 | 与客户心智一致（档案管所有文件）；改动集中；可增量迁移 | 需处理唯一索引冲突、手工分块冲突、存量迁移 | **推荐** |
| B. 知识库为真源，档案做视图 | documents 升主表，drive 变引用视图 | 少改知识库 | 档案已有独立语义（档案号/目录/部门授权/密级）且已上线数据；与客户方向相反；改动面更大 | 否决 |
| C. 不合并，加「同步/对账」按钮 | 保持两套，提供手动从档案导入/覆盖知识库 | 1–2 人日，最快 | 未解决「唯一来源」，仍需两处维护；每次都是人工触发 | 仅可作过渡一期 |

**反对 C 作为最终方案的理由**：客户说的是「直接通过档案管理来管理所有文件」，C 仍然让用户面对两套文件列表和两个删除入口，只是把手工同步变成点按钮，根因（两份数据）没解决。

### 4.2 目标模型（方案 A）

```
drive_files (唯一文件实体 + 内容真源)
  ├── drive_file_versions   (新增：版本历史，每版一个 s3_key + sha256)
  └── documents             (新增 drive_file_id, drive_version, sync_status)
        ├── chunks → chunk_embeddings
        └── dataset_id → datasets (可 N 个知识库引用同一档案)
```

规则：

1. **一个档案 → N 条 documents**（可被多个知识库引用）；每条 documents 的 `s3_key` **直接引用** `drive_file_versions.s3_key`，不再复制对象。
2. **对象所有权归档案**：删除档案前必须先没有任何 documents 引用（或走级联）。
3. **同步只走异步 job**：档案内容更新后不内联解析，入 `jobs` 队列（`kb.sync`），状态回写 `documents.status` + `documents.sync_status`。
4. **知识库检索 ACL 不变**：仍以 `datasets` 可见性 + 密级为准；档案的 `visibility` 仅管"档案库内可见/下载"。但关联时校验 `drive_file.classification <= dataset.classification`，档案密级上调时联动停用对应 documents（见 4.5）。

### 4.3 数据模型变更（新增迁移 `00018_drive_kb_link.sql`）

```sql
-- 1) 档案版本表
CREATE TABLE drive_file_versions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  drive_file_id uuid NOT NULL REFERENCES drive_files(id) ON DELETE CASCADE,
  version int NOT NULL,
  filename text NOT NULL,
  mime text NOT NULL DEFAULT '',
  size bigint NOT NULL DEFAULT 0,
  s3_key text NOT NULL,
  sha256 text NOT NULL DEFAULT '',
  uploaded_by uuid,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (drive_file_id, version)
);

ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS version int NOT NULL DEFAULT 1;
ALTER TABLE drive_files ADD COLUMN IF NOT EXISTS current_version_id uuid;

-- 回填 v1（存量档案）
INSERT INTO drive_file_versions(drive_file_id, version, filename, mime, size, s3_key, sha256, uploaded_by, created_at)
SELECT id, 1, filename, mime, size, s3_key, sha256, uploaded_by, created_at FROM drive_files
ON CONFLICT (drive_file_id, version) DO NOTHING;

-- 2) 知识库文档 → 档案关联
ALTER TABLE documents ADD COLUMN IF NOT EXISTS drive_file_id uuid REFERENCES drive_files(id);
ALTER TABLE documents ADD COLUMN IF NOT EXISTS drive_version int NOT NULL DEFAULT 0; -- 0=独立上传
ALTER TABLE documents ADD COLUMN IF NOT EXISTS sync_status text NOT NULL DEFAULT 'none';
  -- none(独立) / pending / syncing / synced / failed
ALTER TABLE documents ADD COLUMN IF NOT EXISTS sync_error text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS documents_drive_file_idx ON documents (drive_file_id) WHERE drive_file_id IS NOT NULL;
```

> 权衡：`drive_file_versions` 与 `document_versions` 功能重叠，但前者是档案域、后者是知识库域且现有代码只用 v1；**不复用**，各自演进，避免知识库重索引语义污染档案版本历史。

### 4.4 接口变更

**档案侧（新增）**

| 方法/路径 | 作用 |
|---|---|
| `POST /drive/files/:id/versions` | 上传新版本文件（表单 `file`，20MB 上限）：写新对象 `drive/<t>/<s>/<id>/v<n>/<name>`，插入 `drive_file_versions`，更新 `drive_files` 的 version/sha256/size/filename/current_version_id，事务内 `jobs.Enqueue("kb.sync", {drive_file_id, reason:"content"})`，返回新版本与受影响知识库数 |
| `GET /drive/files/:id/versions` | 版本列表（含每版关联知识库同步状态） |
| `POST /drive/files/:id/versions/:v/restore` | 回滚到指定版本 = 把该版内容复制/指向为新版本并触发同步（可选二期） |

**档案侧（修改）**

- `GET /drive/files` 返回增加 `version`、`kb_refs`（被多少知识库引用）。
- `PATCH /drive/files/:id`：`enabled` 变更 → 同步写关联 `documents.enabled`；`classification` 变更 → 触发密级联动（4.5）。
- `DELETE /drive/files/:id`：先查 `documents WHERE drive_file_id=$1 AND deleted_at IS NULL`；>0 且未带 `?cascade=true` → 返回 409 + 引用列表；`cascade=true` → 事务内软删全部 documents、删 chunks（异步/同步皆可），再删 drive_files 行与对象。

**知识库侧（新增/修改）**

| 方法/路径 | 作用 |
|---|---|
| `POST /datasets/:id/documents/from-drive` | body `{drive_file_id}`：校验档案可见性 + 密级 ≤ dataset 密级；已关联则幂等返回；插入 documents（`drive_file_id`、`drive_version`、`s3_key` 指向当前版本对象、sha256 为该版 sha256、version=该版 version），入 `doc.ingest`；无 embedding/解析能力时的行为同现有上传 |
| `GET /documents/:id`、`GET /datasets/:id/documents` | 返回增加 `drive_file_id`、`drive_version`、`sync_status`、`sync_error` |
| `DELETE /documents/:id` | 受管文档（`drive_file_id IS NOT NULL`）：只解除本次知识库引用（软删 documents），**不删档案与对象** |
| `POST /documents/:id/reindex` | 受管文档拒绝（409「受管文档请在档案管理重新同步」）或改为触发 `kb.sync` |
| `chunks` 增删改 | 受管文档：默认允许编辑，但**再次同步会整篇重切**（见 4.6 冲突策略） |

**运维侧（新增）**

- `POST /admin/kb-sync/reconcile`（租户管理员）：扫描 `drive_file_id IS NOT NULL` 的 documents，比对 `drive_version`/`sha256` 与当前档案版本，漂移者入队修复；返回差异统计（正常/过期/档案缺失）。
- 可选：Go 启动时注册每日一次 reconcile 定时任务（复用 `app_triggers` 思路或简单 ticker）。

### 4.5 同步流程（内容更新）

```
用户 POST /drive/files/:id/versions（新文件）
  └─ 事务：写新 S3 对象 + drive_file_versions(v+1) + drive_files(version=v+1, sha256, s3_key)
           + jobs.Enqueue("kb.sync", {drive_file_id})
  └─ 返回 202 {version: v+1, affected_datasets: N}
worker 取 kb.sync：
  └─ SELECT id, dataset_id FROM documents WHERE drive_file_id=$1 AND deleted_at IS NULL
  └─ 对每条 documents：
        UPDATE documents SET s3_key=$new, filename=$new, mime=$new, size=$new, sha256=$new,
               version=$v, drive_version=$v, status='pending', sync_status='syncing', sync_error='', updated_at=now()
        UPDATE document_versions：按 (document_id, version) upsert 新版本行
        DELETE FROM chunks WHERE document_id=$1   -- 或交给 ProcessDocument 内部
        调 ProcessDocument(ctx, docID)            -- 复用解析/分块/embedding
        成功 → sync_status='synced'，documents.status='ready'
        失败 → sync_status='failed'，sync_error=原因；旧 chunks 已删（需在 UI 明示"索引已失效"）
```

**幂等与并发**：`kb.sync` job 带 `drive_file_id` 而非版本号时，以处理时刻的当前版本为准（天然幂等，落后版本自动跳过）；多点部署靠 `jobs` 表的 `FOR UPDATE SKIP LOCKED` 已保证单执行者，`ProcessDocument` 里已有 `status IN ('pending','failed')` 抢占保护。

**`ProcessDocument` 必须改的两处**（`internal/knowledge/ingest.go`）：
- 第 77、84 行硬编码 `version=1` → 改为读取 `documents.version`。
- 第 77 行 `document_versions` 需按 `(document_id, version)` upsert，因为 `UploadDocument` 只为 v1 建了版本行。

### 4.6 边界规则

| 场景 | 规则（推荐，待确认） |
|---|---|
| 同一档案被多个知识库引用 | 允许；一份内容 N 个 dataset 各自切块（chunk_policy 可能不同），共享一个 S3 对象 |
| 新版本内容与同 dataset 另一份文档 sha256 相同 | `documents_dataset_sha_idx` 会冲突 → 捕获唯一冲突，返回明确错误并保持旧版本索引；不自动合并（会出现两份档案指向一份文档的奇怪状态） |
| 历史手工编辑过的分块 | 同步重切会覆盖。方案：默认覆盖并在同步前记录 `chunks` 中 `updated_at > docs.updated_at` 的人工修改数，返回/审计日志留痕；二期可做"人工修改的分块在重切后按文本相似度回贴" |
| 档案 `enabled=false` | 同步把关联 `documents.enabled=false`（退出检索，保留索引）；恢复时同步 true |
| 档案密级上调 | 若关联 dataset 的 `classification < 档案新密级` → 自动置该 documents `enabled=false` + 审计 + 通知 dataset 创建者；不自动提 dataset 密级（会误伤同库其他文档） |
| 档案软删/硬删被引用 | 默认拒绝；`cascade=true` 显式确认后软删引用并删 chunks |
| 删除知识库 dataset | `documents` 级联删除（已有 FK ON DELETE CASCADE），**不碰档案与 S3 对象** |
| 独立上传的旧文档（无 drive_file_id） | 保持原样可独立存在，标 `sync_status='none'`；迁移期可选择自动生成对应档案（4.7 步骤 4） |

### 4.7 存量数据迁移

```sql
-- 步骤 0：摸底（只读）
SELECT d.id, d.dataset_id, d.sha256, f.id AS matched_drive, f.tenant_id
FROM documents d LEFT JOIN drive_files f
  ON f.tenant_id=d.tenant_id AND f.sha256=d.sha256
WHERE d.deleted_at IS NULL;
-- 统计：命中数 / 未命中数 / 一文档对多档案的歧义数
```

按摸底结果选策略：

1. **命中唯一档案** → 回填 `documents.drive_file_id`、`drive_version=1`、`sync_status='synced'`；`s3_key` 改为指向档案对象，旧知识库对象标记待清理（异步删除，确认无其他引用）。
2. **未命中** → 反向为每条 documents 建一条 `drive_files`（filename/mime/size/sha256/s3_key 原样引用，archive_no 自动生成，`visibility` 取所属 dataset 的 `visibility` 映射，category="知识库文档"），并建立关联；**不复制对象**，直接把原对象所有权划给档案（记录原 key 前缀，避免误删）。这样迁移完成后全量受管，不需要保留"独立文档"双轨。
3. **一对多歧义**（同一档案被多份同 sha 文档引用）→ 全部指向同一 `drive_files`，后续更新一次生效所有。

迁移脚本写成 goose migration + 一次性 Go 命令（放 `cmd/` 或 admin 接口），要求幂等、可重复执行、有 dry-run 输出。

---

## 5. 工作量评估

| 任务 | 内容 | 估时（人日） |
|---|---|---|
| T1 迁移与档案版本 | `00018` 迁移、回填 v1、`drive_file_versions` 读写、`POST /drive/files/:id/versions`、版本列表/回滚 | 1.5 |
| T2 知识库投影与关联 | `documents` 新字段、`from-drive` 接口、去重/唯一冲突处理、`GET` 接口补字段 | 1.5 |
| T3 同步链路 | `kb.sync` job handler、`ProcessDocument` 版本号修复、状态回写、失败处理 | 1.5 |
| T4 联动规则 | 删除引用检查/级联、enabled 同步、密级联动、reindex/手工分块/受管文档的拒绝或改道 | 1 |
| T5 迁移脚本与对账 | 摸底 SQL、存量回填命令（dry-run + 幂等）、`/admin/kb-sync/reconcile` | 1 |
| T6 前端 | 档案：更新文件/版本历史/同步状态/引用数；知识库：从档案选择、来源徽标、受管文档操作限制 | 2 |
| T7 测试 | 单测（版本、同步、冲突）+ e2e 新增用例 + 回归检索/去重/ACL | 1 |
| **合计** | | **~9.5 人日**（乐观 7，含联调与返工 10） |

**分期建议**（若需尽快给客户演示）：
- **一期（MVP，~4.5 人日）**：T2 + T3 + T4 中的「删档案引用检查」「enabled 同步」+ T6 的最小 UI（从档案选文档、档案更新按钮 + 同步状态）。允许档案内容更新走「上传新版本」一条路径，先不做版本历史列表与回滚。
- **二期（~3 人日）**：T1 完整版本（历史/回滚）+ T5 迁移与对账 + 密级联动。
- **三期**：手工分块回贴、知识库侧写入口全部收敛（禁止在知识库内直接上传）后下线旧路径。

---

## 6. 风险与坑

| 风险 | 说明 | 缓解 |
|---|---|---|
| 唯一索引冲突 | `documents_dataset_sha_idx`：新版本 sha 与同库另一文档相同 → 同步失败 | 捕获冲突、保留旧索引、返回可读错误；UI 提示"该知识库已存在相同内容的文档" |
| 双轨期间的权限口径 | 档案密级与 dataset 密级是两个概念，混用会让用户困惑 | 文档明确：档案密级管下载/预览，dataset 密级管检索；关联时只做单向校验（档案 ≤ dataset） |
| S3 对象共享后的删对象顺序 | 先删 drive_files 行再删对象会留下悬空 s3_key | 先确认无 documents 引用再删行与对象；一律在事务/补偿里做 |
| 重新摄取失败把旧索引删没了 | 当前 `ProcessDocument` 先 `DELETE FROM chunks` 再重建，解析失败即 0 块 | 改造为「新分块先落临时表/新 version_id，成功后切换」或至少在失败时保留旧 chunks 并标 `status='failed'` 不参与检索？注意现状 search 只过滤 `enabled/deleted_at`，不看 status → **失败文档的残留 chunks 仍会被检索到**，这是现有隐患，需在 T3 一并修 |
| 手工编辑分块被覆盖 | `UpdateChunk` 无痕迹 | 同步前统计并审计；二期做差异保留 |
| 旧的 from-drive 工作台附件 | 只是读取，不受影响 | 无需改 |

---

## 7. 需要的产品决策（请客户/产品确认）

**编号回复即可：**

1. **档案更新是否保留历史版本？**（推荐：保留，可回滚；若不要可省 T1 一半）
2. **一份档案能否被多个知识库引用？**（推荐：允许，1:N）
3. **删除被知识库引用的档案时**：默认拒绝并列出引用（推荐） / 提示后级联删 / 静默级联？
4. **知识库手工编辑过的分块，档案更新后**：直接覆盖（推荐，简单） / 提示用户确认 / 保留人工修改？
5. **知识库里的上传入口**：保留「上传并自动归档到档案库」（推荐） / 改成只能「从档案选择」 / 两者都保留？
6. **存量知识库文档迁移**：全部反向生成档案并受管（推荐，一次到位） / 分离线不动，只对新建生效？
7. 档案密级上调导致关联知识库文档被停用：**自动停用**（推荐） / 仅告警不自动处理？

---

## 8. 附：关键代码位置索引

| 关注点 | 文件:行 |
|---|---|
| 档案上传 / 下载 / 删除 | `internal/httpapi/routes_ext.go:497, 603, 640` |
| 档案元数据更新 / 预览 | `internal/httpapi/routes_drive_archive.go:200, 310` |
| 档案表结构 | `internal/store/migrations/00002_safety_claw.sql:24`、`00011_drive_archive.sql`、`00015_org_acl_kb_policy.sql:45` |
| 知识库文档上传 / 去重 | `internal/knowledge/knowledge.go:311` |
| 文档摄取（version=1 硬编码） | `internal/knowledge/ingest.go:42, 77, 84` |
| 重索引 / 启停 / 分块编辑 | `internal/knowledge/chunks.go:43, 101, 148` |
| 检索过滤条件 | `internal/knowledge/search.go:36-40, 222-249` |
| 集群任务队列 | `internal/jobs/jobs.go`（`Enqueue` / `kb.sync` 直接复用） |
| 工作台 from-drive | `internal/httpapi/routes_workbench.go:651` |
| 前端档案页 | `web/src/pages/CloudDrive.jsx` |
| 前端知识库页 | `web/src/pages/Knowledge.jsx` |
