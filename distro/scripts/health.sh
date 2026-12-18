#!/usr/bin/env bash
# 健康检查：superwork readyz + 内部指标 + docengine + 容器状态
set -uo pipefail
ROOT_DIR=$(cd "$(dirname "$0")/../.." && pwd)
cd "$ROOT_DIR/distro/compose"
echo "== /healthz =="; curl -fsS http://127.0.0.1:8080/healthz; echo
echo "== /readyz =="; curl -fsS http://127.0.0.1:8080/readyz; echo
echo "== docengine =="; curl -fsS http://127.0.0.1:8000/healthz; echo
echo "== metrics (head) =="; curl -fsS http://127.0.0.1:9090/metrics | head -8
echo "== containers =="; docker compose ps --format "table {{.Name}}\t{{.Status}}\t{{.Ports}}"
