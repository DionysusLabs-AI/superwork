#!/usr/bin/env bash
# 生成离线交付 bundle：镜像 tar.gz + compose + 脚本 + SBOM + manifest + checksums。
# 用法：bash distro/scripts/bundle.sh [--manifest-only]
#   --manifest-only 跳过 docker save（用于校验 manifest/checksums 生成逻辑，产物不含镜像）
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "$0")/../.." && pwd)
VERSION="${SUPERWORK_VERSION:-1.0.0}"
ARCH="${SUPERWORK_ARCH:-amd64}"
OUT="${BUNDLE_OUT:-$ROOT_DIR/distro/bundles/superwork-$VERSION-offline-$ARCH}"
MANIFEST_ONLY=false
[ "${1:-}" = "--manifest-only" ] && MANIFEST_ONLY=true

IMAGES=(
  "superwork/superwork:$VERSION"
  "superwork/plugin-daemon:$VERSION"
  "superwork/docengine:$VERSION"
  "pgvector/pgvector:pg16"
  "valkey/valkey:8-alpine"
  "chrislusf/seaweedfs:latest"
)

rm -rf "$OUT"
mkdir -p "$OUT/images" "$OUT/compose" "$OUT/scripts" "$OUT/licenses"
cp "$ROOT_DIR/distro/compose/docker-compose.yml" "$ROOT_DIR/distro/compose/.env.example" "$ROOT_DIR/distro/compose/pg.Dockerfile" "$ROOT_DIR/distro/compose/seaweedfs-s3.json" "$OUT/compose/"
cp "$ROOT_DIR"/distro/scripts/*.sh "$OUT/scripts/"
cp "$ROOT_DIR/LICENSE" "$ROOT_DIR/NOTICE" "$OUT/licenses/"

if [ "$MANIFEST_ONLY" = false ]; then
  for img in "${IMAGES[@]}"; do
    name=$(echo "$img" | tr '/:' '__')
    echo "[bundle] docker save $img -> images/$name.tar.gz"
    docker save "$img" | gzip -c > "$OUT/images/$name.tar.gz"
  done
else
  for img in "${IMAGES[@]}"; do
    name=$(echo "$img" | tr '/:' '__')
    echo "$img" > "$OUT/images/$name.tar.gz.missing"
  done
fi

# SBOM (CycloneDX-like simplified, offline generated)
python3 - "$ROOT_DIR" "$OUT/sbom.cdx.json" "$VERSION" "$ARCH" "$MANIFEST_ONLY" <<'PY'
import json, os, re, sys, time
root, out, version, arch, manifest_only = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4], sys.argv[5] == "true"
comps = []

def add(name, ver, lic, kind):
    comps.append({"type": "library", "name": name, "version": ver, "licenses": [{"license": {"id": lic}}], "properties": [{"name": "category", "value": kind}]})

for line in open(os.path.join(root, "go.mod"), encoding="utf-8"):
    m = re.match(r"^\s+([\w./\-]+)\s+(v[\w.\-]+)", line)
    if m and "indirect" not in line:
        add(m.group(1), m.group(2), "NOASSERTION", "go-module")
for line in open(os.path.join(root, "docengine", "requirements.txt"), encoding="utf-8"):
    line = line.split("#")[0].strip()
    if "==" in line:
        n, v = line.split("==", 1)
        add(n, v, "NOASSERTION", "python-package")
for img in ["superwork/superwork", "superwork/plugin-daemon", "superwork/docengine", "pgvector/pgvector", "valkey/valkey", "chrislusf/seaweedfs"]:
    add(img, version if "superwork" in img else "pinned", "NOASSERTION", "container-image")
bom = {
    "bomFormat": "CycloneDX", "specVersion": "1.5", "version": 1,
    "metadata": {"timestamp": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "tools": [{"name": "superwork-bundle", "version": version}],
                 "component": {"type": "application", "name": "superwork", "version": version}},
    "components": comps,
}
json.dump(bom, open(out, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PY

python3 - "$ROOT_DIR" "$OUT" "$VERSION" "$ARCH" "$MANIFEST_ONLY" <<'PY'
import hashlib, json, os, sys, time
root, out, version, arch, manifest_only = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4], sys.argv[5] == "true"
def sha(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for b in iter(lambda: f.read(1 << 20), b""):
            h.update(b)
    return h.hexdigest()
files = []
for base, _, names in os.walk(out):
    for n in sorted(names):
        if n in ("checksums.txt", "manifest.json"):
            continue
        p = os.path.join(base, n)
        files.append({"path": os.path.relpath(p, out), "size": os.path.getsize(p), "sha256": sha(p)})
manifest = {
    "product": "superwork", "version": version, "arch": arch, "mode": "manifest-only" if manifest_only else "full",
    "created_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    "license": "Apache-2.0",
    "components": {
        "containers": ["superwork", "docengine", "postgres(pgvector/pgvector:pg16)", "valkey(valkey/valkey:8-alpine)", "seaweedfs(chrislusf/seaweedfs:latest)"],
        "optional": ["vllm (profile model)"],
        "ports": {"api": 8080, "metrics": 9090, "docengine": 8000, "postgres": 5432, "valkey": 6379, "s3": 9000},
    },
    "requires": {"docker": ">=24", "compose": "v2", "cpu": ">=4", "memory_gb": ">=7", "disk_gb": ">=20"},
    "files": files,
}
json.dump(manifest, open(os.path.join(out, "manifest.json"), "w", encoding="utf-8"), ensure_ascii=False, indent=2)
with open(os.path.join(out, "checksums.txt"), "w", encoding="utf-8") as f:
    for it in files:
        f.write(f"{it['sha256']}  {it['path']}\n")
PY

cat > "$OUT/README-offline.md" <<'EOF'
# SuperWork 离线安装包

1. 校验完整性：`cd superwork-<ver>-offline-<arch> && sha256sum -c checksums.txt`
2. 导入镜像：`for f in images/*.tar.gz; do gunzip -c "$f" | docker load; done`
3. 部署：`cd compose && cp .env.example .env`（按需修改密码与密钥）→ `docker compose up -d`
4. 健康检查：`curl -fsS http://127.0.0.1:8080/readyz`
5. 控制台：`http://127.0.0.1:8080`（初始管理员见 .env）

说明：无需公网；默认 6 容器（含插件守护进程 plugin-daemon，内置两个官方插件安装包）；模型可接内网 OpenAI 兼容服务或 `--profile model` 自备 vLLM；安装包可在插件管理页上传安装。
EOF

echo "[bundle] 完成：$OUT"
du -sh "$OUT"
ls "$OUT"
