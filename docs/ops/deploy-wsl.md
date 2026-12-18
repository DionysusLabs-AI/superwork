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
