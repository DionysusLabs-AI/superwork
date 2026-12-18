#!/usr/bin/env bash
# 部署前环境检查（不修改任何状态）
set -uo pipefail
fail=0
check() { if eval "$2" >/dev/null 2>&1; then echo "[ok] $1"; else echo "[!!] $1"; fail=1; fi; }
check "docker 已安装" "command -v docker"
check "docker compose v2 可用" "docker compose version"
check "docker daemon 运行中" "docker info"
check "cpu >= 4" "[ \$(nproc) -ge 4 ]"
check "内存 >= 7GB" "[ \$(awk '/MemTotal/{print int(\$2/1024/1024)}' /proc/meminfo) -ge 7 ]"
check "磁盘可用 >= 20GB" "[ \$(df -Pk / | awk 'NR==2{print int(\$4/1024/1024)}') -ge 20 ]"
for p in 8080 9090 5432 6379 9000 8000; do
  if ss -ltn 2>/dev/null | awk '{print $4}' | grep -qE "[:.]${p}$"; then echo "[!!] 端口 ${p} 已被占用"; fail=1; else echo "[ok] 端口 ${p} 空闲"; fi
done
exit $fail
