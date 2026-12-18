#!/usr/bin/env bash
# docengine 渲染/解析回环检查
set -euo pipefail
DE=${DOCENGINE_URL:-http://127.0.0.1:8000}
echo "== /healthz =="
curl -fsS "$DE/healthz"; echo
for fmt in docx gongwen pptx xlsx; do
  code=$(curl -s -o "/tmp/render.$fmt" -w "%{http_code}" -X POST "$DE/render" -H "Content-Type: application/json" \
    -d "{\"format\":\"$fmt\",\"title\":\"测试报告\",\"sections\":[{\"heading\":\"一、结论\",\"bullets\":[\"通过验收\",\"可离线部署\"]}],\"tables\":[{\"headers\":[\"项目\",\"得分\"],\"rows\":[[\"功能\",\"90\"]]}]}")
  echo "render $fmt -> HTTP $code size $(stat -c%s "/tmp/render.$fmt")"
  [ "$code" = "200" ] || { cat "/tmp/render.$fmt"; exit 1; }
done
for f in xlsx docx pptx; do
  echo "== parse rendered $f =="
  curl -s -X POST "$DE/parse" -F "file=@/tmp/render.$f;filename=report.$f" > "/tmp/parse.$f.json"
  python3 - "$f" <<'PY'
import json,sys
f=sys.argv[1]
d=json.load(open(f"/tmp/parse.{f}.json"))
print("parser", d["meta"]["parser"], "pages", len(d["pages"]), "tables", len(d.get("tables",[])), "md_len", len(d.get("markdown","")))
if not d["pages"]: raise SystemExit("no pages")
PY
done
echo "docengine OK"
