#!/usr/bin/env bash
# SuperWork 一键本地/单机部署（离线 bundle 场景由 distro/bundle 脚本替代）
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "$0")/../.." && pwd)
COMPOSE_DIR="$ROOT_DIR/distro/compose"
cd "$COMPOSE_DIR"

command -v docker >/dev/null || { echo "需要 docker"; exit 1; }
docker compose version >/dev/null || { echo "需要 docker compose v2"; exit 1; }

if [ ! -f .env ]; then
  cp .env.example .env
  JWT=$(openssl rand -hex 32)
  MK=$(openssl rand -base64 32 | tr -d '\n')
  sed -i "s|^JWT_SECRET=.*|JWT_SECRET=${JWT}|" .env
  sed -i "s|^MASTER_KEY=.*|MASTER_KEY=${MK}|" .env
  echo "[install] 已生成 distro/compose/.env（含随机 JWT_SECRET / MASTER_KEY）"
fi

set -a
# shellcheck disable=SC1091
. ./.env
set +a

if [ ! -f "$ROOT_DIR/web/dist/index.html" ]; then
  echo "[install] 未找到 web/dist，开始构建前端..."
  ( cd "$ROOT_DIR/web" && (npm ci --no-audit --no-fund || npm install --no-audit --no-fund) && npm run build )
fi
if [ ! -d "$ROOT_DIR/vendor" ]; then
  echo "[install] 未找到 vendor/，执行 go mod vendor（离线构建需要）..."
  ( cd "$ROOT_DIR" && go mod vendor )
fi

EXTRA=()
if grep -qE '^SANDBOX_URL=http' .env; then EXTRA+=(--profile code); echo "[install] 检测到 SANDBOX_URL，启用 code profile（代码沙箱）"; fi
echo "[install] 构建镜像..."
docker compose "${EXTRA[@]}" build

echo "[install] 启动 core profile (superwork + docengine + postgres + valkey + seaweedfs)..."
docker compose "${EXTRA[@]}" up -d

echo "[install] 等待 readyz..."
ok=0
for i in $(seq 1 90); do
  if curl -fsS http://127.0.0.1:8080/readyz >/dev/null 2>&1; then ok=1; break; fi
  sleep 2
done
if [ "$ok" != "1" ]; then
  echo "[install] 服务未就绪，最近日志："
  docker compose logs --tail=80 superwork || true
  exit 1
fi
curl -fsS http://127.0.0.1:8080/readyz; echo
echo "[install] 控制台: http://127.0.0.1:8080"
echo "[install] 初始管理员: ${SUPERWORK_ADMIN_EMAIL} / ${SUPERWORK_ADMIN_PASSWORD}（首次登录后请修改）"
echo "[install] 内网指标: http://127.0.0.1:9090/metrics"
