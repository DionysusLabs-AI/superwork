#!/usr/bin/env bash
# 仅重建并滚动更新 superwork 容器（保留数据卷），用于代码/前端变更后的本地更新
set -euo pipefail
cd "$(dirname "$0")/../compose"
[ -f .env ] || { echo "缺少 .env，请先执行 install.sh"; exit 1; }
EXTRA=()
if grep -qE '^SANDBOX_URL=http' .env; then EXTRA+=(--profile code); fi
docker compose "${EXTRA[@]}" up -d --build
for i in $(seq 1 60); do
  if curl -fsS http://127.0.0.1:8080/readyz >/dev/null 2>&1; then echo "READY"; break; fi
  sleep 1
done
curl -sS http://127.0.0.1:8080/readyz; echo
