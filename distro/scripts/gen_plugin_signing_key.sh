#!/usr/bin/env bash
# 生成一套 ed25519 插件签名密钥并打印为 .env 两行：
#   PLUGIN_SIGNING_KEY=<base64 32 字节 seed>     （仅打包/构建时使用）
#   PLUGIN_SIGNING_PUBKEY=<base64 32 字节公钥>    （plugin-daemon 验签）
# 用法：bash distro/scripts/gen_plugin_signing_key.sh
set -euo pipefail
python3 - <<'PY'
import base64, os, subprocess

seed = os.urandom(32)
# PKCS#8 Ed25519 私钥 DER：固定前缀 + 32 字节 seed
der = bytes.fromhex("302e020100300506032b657004220420") + seed
b64 = base64.b64encode(der).decode()
pem = "-----BEGIN PRIVATE KEY-----\n" + "\n".join(b64[i:i+64] for i in range(0, len(b64), 64)) + "\n-----END PRIVATE KEY-----\n"
proc = subprocess.run(["openssl", "pkey", "-pubout", "-outform", "DER"], input=pem.encode(), capture_output=True)
if proc.returncode != 0:
    raise SystemExit("openssl 生成公钥失败: " + proc.stderr.decode(errors="ignore"))
pub = proc.stdout[-32:]
print("PLUGIN_SIGNING_KEY=" + base64.b64encode(seed).decode())
print("PLUGIN_SIGNING_PUBKEY=" + base64.b64encode(pub).decode())
PY
