#!/usr/bin/env bash
# 回滚：切回上一版本镜像 tag（升级前请先 docker tag superwork/superwork:1.0.0 superwork/superwork:prev）
set -euo pipefail
cd "$(dirname "$0")/../compose"
if docker image inspect superwork/superwork:prev >/dev/null 2>&1; then
  docker tag superwork/superwork:prev superwork/superwork:1.0.0
  docker compose up -d --no-build
  echo "[rollback] 已切回 prev 镜像"
else
  echo "[rollback] 未找到 superwork/superwork:prev；如需恢复数据请用 backup 产物 pg_restore"
  exit 1
fi
