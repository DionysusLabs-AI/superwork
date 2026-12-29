# SuperWork 部署与运维笔记（WSL 单机验证）

## 组件与端口（distro/compose/docker-compose.yml）

| 容器 | 镜像 | 端口（宿主） | 说明 |
|---|---|---|---|
| superwork | 本地构建 `superwork/superwork:1.0.0` | 8080 / 127.0.0.1:9090 | API + 内嵌控制台 + SSE；内部指标 |
| docengine | 本地构建 `superwork/docengine:1.0.0` | 127.0.0.1:8000 | 文档解析/渲染 |
| superwork-postgres | `pgvector/pgvector:pg16`（可选 `superwork-postgres:16` 含 zhparser） | 127.0.0.1:5432 | 单一真相源：业务 + 向量 + 全文 + 队列 + 审计 |
| superwork-valkey | `valkey/valkey:8-alpine` | 127.0.0.1:6379 | 缓存/限流预留 |
| superwork-seaweedfs | `chrislusf/seaweedfs:latest` | 127.0.0.1:9000 | S3 网关（凭证见 `seaweedfs-s3.json`） |
| superwork-vllm | `vllm/vllm-openai:latest`（profile `model`） | 127.0.0.1:8001 | 可选，自备 GPU |

## 中文全文（zhparser）

- 默认 PG 镜像未内置 zhparser 时，内核自动检测并采用 bigram 分词写入 `tsvector`（`simple` 配置），混合检索与引用功能正常，`/api/v1/system/info` 的 `text_search` 字段显示 `bigram_fallback`。
- 需要 zhparser 时构建专用镜像并切换：

```bash
docker build -f distro/compose/pg.Dockerfile -t superwork-postgres:16 distro/compose
# 在 distro/compose/.env 中设置 PG_IMAGE=superwork-postgres:16 后重新 up -d
```

## 网络白名单

`HTTP_ALLOWLIST`（默认 `host.docker.internal,superwork,docengine,localhost,127.0.0.1`）控制 HTTP 工具节点、工作流 HTTP 节点、MCP 地址；默认拒绝其他外联。生产按客户内网域名追加，支持 `.corp.local` 后缀与 `*.internal` 通配。

## 备份与恢复

```bash
bash distro/scripts/backup.sh          # pg_dump -Fc + SeaweedFS 数据卷 + .env，保留最近 7 份
# 恢复：docker compose stop superwork; 用 pg_restore 导入 dump；恢复卷 tar；docker compose start
```

## Windows 浏览器访问与 WSL 自动休眠

现象：Windows 浏览器打开 `http://127.0.0.1:8080` 报 “This site can't be reached”，但 WSL 内 `curl` 正常。
原因：WSL 发行版/VM 空闲自动关闭（`wsl --list --verbose` 显示 `Stopped`），端口转发随之消失。
处理：
1. 在 `C:\Users\<user>\.wslconfig` 增加（WSL 2.6+ 生效）：
   ```ini
   [wsl2]
   vmIdleTimeout=-1
   [general]
   instanceIdleTimeout=-1
   ```
   然后 `wsl --shutdown` 重新进入 Ubuntu-24.04。
2. 临时唤醒：双击 `distro/scripts/start-superwork.bat`（启动 WSL → 等待 readyz → 打开浏览器），或执行 `wsl -d Ubuntu-24.04 -- true`。
3. 若仍偶发断开，可登录时启动一个常驻进程：`wsl -d Ubuntu-24.04 --exec sleep infinity`（最小化即可）。

## 已知限制

- 单活 worker 假设：`jobs` 启动时把上一个进程的 running 任务重新入队，适合单机/主备，不支持多副本并行消费（P4 HA profile）。
- `code` 节点仅支持受限算术表达式求值且默认关闭；`database` 节点默认关闭，仅允许只读 SELECT。
- docengine 默认镜像不含 Docling/PaddleOCR（镜像体积与许可证红线），需要时按 `docengine/Dockerfile` 注释自行构建；扫描件 OCR 未启用时 PDF 文本层为空会返回空页面。
- PDF 页内 bbox 为整页参考坐标（pypdf 文本层），引用以页码定位为准。

## 内网邮件（SMTP）与自助重置密码

在 `distro/compose/.env` 配置内网 SMTP 后，员工在登录页「忘记密码」输入邮箱即可收到 6 位验证码并自行重置密码（10 分钟有效、单次使用、最多 5 次尝试）；登录后可在右上角头像菜单「修改密码」自助改密。

```ini
SUPERWORK_SMTP_HOST=mail.company.local
SUPERWORK_SMTP_PORT=25
SUPERWORK_SMTP_USER=                 # 中继无需认证可留空
SUPERWORK_SMTP_PASS=
SUPERWORK_SMTP_FROM="SuperWork <no-reply@company.local>"
SUPERWORK_SMTP_TLS=none              # none（内网明文）| starttls | tls（465 隐式 TLS）
```

修改后执行 `docker compose -f distro/compose/docker-compose.yml --env-file distro/compose/.env up -d superwork` 生效。未配置 `SUPERWORK_SMTP_HOST` 或邮件发送失败时，系统自动回退为「管理员审批重置」：申请出现在「权限管理 → 密码重置申请」，管理员核实后生成临时密码。


## 多模态模型与 PaddleOCR（图片 / 音频 / 视频 / 扫描件）

### 1) 配置多模态模型（客户自有模型即可）

登录控制台 →「模型」→ 添加模型：
- 类型选择 `multimodal（多模态 multimodal）`，provider 类型选 `openai_compatible` 或 `vllm`；
- Base URL 填 OpenAI 兼容的 `/v1` 地址（如内网 vLLM `http://vllm:8001/v1`），模型名填实际模型（如 `Qwen2.5-VL-7B-Instruct`、`Qwen2-Audio-7B-Instruct`、`Qwen2.5-Omni-7B`）；
- 设为默认后，工作台/门户对话中的图片、音频、视频附件会自动调用该模型分析，再把分析结果交给助手回答。
- 请求格式：`/v1/chat/completions`，媒体以 data URL 放在 content parts 中（`image_url` / `audio_url` / `video_url`），文本用 `text`。
- 未配置多模态模型时：图片仍可用 PaddleOCR 提取文字；音频/视频上传会明确提示需要配置多模态模型。

### 2) 启用 PaddleOCR（docengine）

默认镜像不包含 PaddleOCR 以控制体积；需要时构建 docengine 时传入 `INSTALL_OCR=true`：

```bash
docker compose -f distro/compose/docker-compose.yml build --build-arg INSTALL_OCR=true docengine
```

安装内容见 `docengine/requirements-ocr.txt`（paddlepaddle + paddleocr + pymupdf）。离线交付时请提前把 wheels 放入 `docengine/wheels-ocr/`，并在构建时使用离线安装。首次调用 OCR 会加载 PaddleOCR 模型，完全离线部署请提前把模型缓存预置到镜像或挂载目录。

启用后：
- `POST /ocr` 识别图片文字（自动兼容 PaddleOCR 2.x / 3.x，自动关闭 oneDNN/MKLDNN 规避 CPU 兼容问题）；
- 图片上传为对话附件时自动 OCR，文字与多模态分析结果一并注入上下文；
- `POST /parse` 支持 png/jpg/webp/bmp/tiff 图片；扫描 PDF 无文本层时自动逐页渲染（pypdfium2）+ OCR；
- OCR 场景下 docengine 默认单 worker（多 worker 会重复加载模型并可能引发子进程崩溃），请求在线程池中并发处理；首次 OCR 会自动下载模型到 `~/.paddlex/official_models`，离线交付请预置该目录。

### 3) 输入框「+」与门户智能工作台

- 工作台输入框 `+`：上传文件（文档/表格/图片/音频/视频）、从云盘选择、引用知识库（按问题检索并注入引用片段）；支持拖拽上传。
- 应用门户顶部「智能工作台」：自由输入问题，系统在可见已发布应用内按「@指定 > 关键词匹配 > 模型语义路由 > 通用助手兜底」自动选择应用并开启会话；支持 `+` 上传附件；结果页显示路由方式与原因。
