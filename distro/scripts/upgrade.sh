#!/usr/bin/env bash
# 升级：备份 -> 构建 -> 滚动重启 -> 健康检查（迁移采用 expand/contract，向前兼容上一版本）
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "$0")/../.." && pwd)
"$ROOT_DIR/distro/scripts/backup.sh" || { echo "[upgrade] 备份失败，已中止"; exit 1; }
cd "$ROOT_DIR/distro/compose"
EXTRA=()
if grep -qE '^SANDBOX_URL=http' .env; then EXTRA+=(--profile code); fi
docker compose "${EXTRA[@]}" build
docker compose "${EXTRA[@]}" up -d
for i in $(seq 1 60); do curl -fsS http://127.0.0.1:8080/readyz >/dev/null 2>&1 && { echo "[upgrade] 完成"; exit 0; }; sleep 2; done
echo "[upgrade] 健康检查失败，请执行 rollback.sh"; exit 1
