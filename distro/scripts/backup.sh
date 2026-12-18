#!/usr/bin/env bash
# 备份：pg_dump -Fc + SeaweedFS 数据卷 + .env，保留最近 N 份
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "$0")/../.." && pwd)
COMPOSE_DIR="$ROOT_DIR/distro/compose"
BACKUP_DIR="${BACKUP_DIR:-$ROOT_DIR/distro/backups}"
KEEP="${KEEP:-7}"
mkdir -p "$BACKUP_DIR"
STAMP=$(date +%Y%m%d-%H%M%S)
cd "$COMPOSE_DIR"
set -a; [ -f .env ] && . ./.env; set +a

docker compose exec -T postgres pg_dump -Fc -U "${PG_USER:-superwork}" "${PG_DB:-superwork}" > "$BACKUP_DIR/pg-$STAMP.dump"
docker run --rm -v superwork_seaweeddata:/data -v "$BACKUP_DIR":/backup alpine:3.20 tar czf "/backup/seaweed-$STAMP.tgz" -C /data . 2>/dev/null || \
  docker run --rm -v "${COMPOSE_PROJECT_NAME:-superwork}_seaweeddata":/data -v "$BACKUP_DIR":/backup alpine:3.20 tar czf "/backup/seaweed-$STAMP.tgz" -C /data .
cp .env "$BACKUP_DIR/env-$STAMP.bak"
echo "[backup] 完成: $BACKUP_DIR/*-$STAMP.*"
ls -1t "$BACKUP_DIR"/pg-*.dump | tail -n +$((KEEP+1)) | xargs -r rm -f
