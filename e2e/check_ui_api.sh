#!/usr/bin/env bash
# 控制台所用关键 API 冒烟（只读）
set -uo pipefail
BASE=${SW_BASE:-http://127.0.0.1:8080}
API="$BASE/api/v1"
TOKEN=$(curl -sS -X POST "$API/auth/login" -H 'Content-Type: application/json' -d '{"email":"admin@superwork.local","password":"Admin@12345"}' | python3 -c 'import sys,json;print(json.load(sys.stdin)["access_token"])')
g() { curl -sS "$API$1" -H "Authorization: Bearer $TOKEN"; }
echo "templates: $(g /templates | python3 -c 'import sys,json;print(len(json.load(sys.stdin)["items"]))')"
echo "apps: $(g /apps | python3 -c 'import sys,json;print(len(json.load(sys.stdin)["items"]))')"
APP_ID=$(g /apps | python3 -c 'import sys,json;print([a["id"] for a in json.load(sys.stdin)["items"] if a["kind"]=="standard"][0])')
echo "diff pending: $(g "/apps/$APP_ID/diff" | python3 -c 'import sys,json;d=json.load(sys.stdin);print(d["pending"], len(d["categories"]), len(d["yaml"])>0)')"
echo "ops: $(g "/apps/$APP_ID/ops" | python3 -c 'import sys,json;d=json.load(sys.stdin);print(d["total_runs"], d["succeeded"])')"
WF_ID=$(g /callables?kind=workflow | python3 -c 'import sys,json;print(json.load(sys.stdin)["items"][0]["id"])')
echo "callable detail: $(g "/callables/$WF_ID" | python3 -c 'import sys,json;d=json.load(sys.stdin);print(d["callable"]["ref"], len(d["versions"]))')"
echo "node types: $(g /workflow-node-types | python3 -c 'import sys,json;print(len(json.load(sys.stdin)["items"]))')"
echo "tools: $(g /tools | python3 -c 'import sys,json;print(len(json.load(sys.stdin)["items"]))')"
echo "datasets: $(g /datasets | python3 -c 'import sys,json;print(len(json.load(sys.stdin)["items"]))')"
echo "portal apps: $(g /portal/apps | python3 -c 'import sys,json;print(len(json.load(sys.stdin)["items"]))')"
echo "approvals pending: $(g '/approvals?status=pending' | python3 -c 'import sys,json;print(len(json.load(sys.stdin)["items"]))')"
echo "eval tasks: $(g /eval-tasks | python3 -c 'import sys,json;print(len(json.load(sys.stdin)["items"]))')"
echo "usage: $(g /usage | python3 -c 'import sys,json;print(json.load(sys.stdin)["pu_equivalent"])')"
echo "audit verify: $(g /audit/verify | python3 -c 'import sys,json;print(json.load(sys.stdin)["ok"])')"
echo "plugins: $(g /plugins | python3 -c 'import sys,json;print([p["key"] for p in json.load(sys.stdin)["items"]])')"
echo "web index title: $(curl -sS "$BASE/" | grep -o '<title>[^<]*' | head -1)"
echo "UI API smoke OK"
