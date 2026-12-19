#!/usr/bin/env bash
# 重新构建 superwork 并重置数据卷（会清空所有数据，仅用于演示/验收重置）
set -euo pipefail
cd "$(dirname "$0")/../compose"
[ -f .env ] || { echo "缺少 .env，请先执行 install.sh"; exit 1; }
set -a; . ./.env; set +a
EXTRA=()
if grep -qE '^SANDBOX_URL=http' .env; then EXTRA+=(--profile code); fi
docker compose "${EXTRA[@]}" build
docker compose down -v || true
docker compose "${EXTRA[@]}" up -d
for i in $(seq 1 60); do
  if curl -fsS http://127.0.0.1:8080/readyz >/dev/null 2>&1; then echo "READY"; break; fi
  sleep 2
done
curl -sS http://127.0.0.1:8080/readyz; echo
docker compose "${EXTRA[@]}" ps --format "table {{.Name}}\t{{.Status}}"
