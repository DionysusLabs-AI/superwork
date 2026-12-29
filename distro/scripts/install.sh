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
# 安装包签名密钥（实例）：缺失时自动生成并写入 .env
if ! grep -qE '^PLUGIN_SIGNING_KEY=.+' .env || ! grep -qE '^PLUGIN_SIGNING_PUBKEY=.+' .env; then
  KEYOUT=$(bash "$(cd "$(dirname "$0")" && pwd)/gen_plugin_signing_key.sh")
  K=$(printf '%s\n' "$KEYOUT" | grep '^PLUGIN_SIGNING_KEY=' | cut -d= -f2-)
  PUB=$(printf '%s\n' "$KEYOUT" | grep '^PLUGIN_SIGNING_PUBKEY=' | cut -d= -f2-)
  sed -i "s|^PLUGIN_SIGNING_KEY=.*|PLUGIN_SIGNING_KEY=${K}|" .env
  sed -i "s|^PLUGIN_SIGNING_PUBKEY=.*|PLUGIN_SIGNING_PUBKEY=${PUB}|" .env
  if ! grep -q '^PLUGIN_SIGNING_KEY=' .env; then printf '\nPLUGIN_SIGNING_KEY=%s\nPLUGIN_SIGNING_PUBKEY=%s\n' "$K" "$PUB" >> .env; fi
  echo "[install] 已生成安装包签名密钥（实例）：PLUGIN_SIGNING_KEY / PLUGIN_SIGNING_PUBKEY"
fi

# 安装包签名密钥（市场）：默认把市场签名公钥追加进 PLUGIN_SIGNING_PUBKEY（逗号分隔多公钥），
# 下载受信的 .swpkg 后即可在控制台直接安装，无需手工配置。PLUGIN_TRUST_MARKET=0 可关闭，
# 关闭后 daemon 只信任本实例自签的安装包。公钥须与插件市场 market.config.json 的 signing.pubkey 一致。
MARKET_SIGNING_PUBKEY="VpQPj5n/vdNQHx/xJRA1EAVeCX2Kb+Y99bHyI3HAb3c="
if ! grep -qE '^PLUGIN_TRUST_MARKET=0([[:space:]]|$)' .env; then
  CUR_PUB=$( (grep -E '^PLUGIN_SIGNING_PUBKEY=' .env || true) | tail -1 | cut -d= -f2- | tr -d '\r' )
  case ",${CUR_PUB}," in
    *",${MARKET_SIGNING_PUBKEY},"*) ;;
    *)
      if [ -n "$CUR_PUB" ]; then NEW_PUB="${CUR_PUB},${MARKET_SIGNING_PUBKEY}"; else NEW_PUB="${MARKET_SIGNING_PUBKEY}"; fi
      if grep -qE '^PLUGIN_SIGNING_PUBKEY=' .env; then
        sed -i "s|^PLUGIN_SIGNING_PUBKEY=.*|PLUGIN_SIGNING_PUBKEY=${NEW_PUB}|" .env
      else
        printf '\nPLUGIN_SIGNING_PUBKEY=%s\n' "$NEW_PUB" >> .env
      fi
      echo "[install] 已默认信任 SuperWork 市场签名公钥（PLUGIN_TRUST_MARKET=0 可关闭）"
      ;;
  esac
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
