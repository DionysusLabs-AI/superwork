#!/usr/bin/env bash
# 等待服务 readyz 并输出状态
cd "$(dirname "$0")/../compose"
for i in $(seq 1 40); do
  if curl -fsS --max-time 3 http://127.0.0.1:8080/readyz >/dev/null 2>&1; then
    break
  fi
  sleep 2
done
echo "== readyz =="
curl -sS --max-time 5 http://127.0.0.1:8080/readyz || true
echo
echo "== containers =="
docker compose ps --format "table {{.Name}}\t{{.Status}}"
echo "== healthz =="
curl -sS --max-time 5 http://127.0.0.1:8080/healthz || true
echo
