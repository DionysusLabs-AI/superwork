#!/usr/bin/env bash
# SuperWork 端到端验收脚本（在 WSL 部署机上执行：bash e2e/run_e2e.sh）
# 覆盖：登录→模型→工具(OpenAPI/MCP)→workflow↔agent 互调→写工具审批→批准恢复→
#      知识库入库/检索→标准应用发布/门户对话→评测→越权矩阵→kill -9 恢复→审计链→Pack→SSE
set -uo pipefail
ROOT_DIR=$(cd "$(dirname "$0")/.." && pwd)
BASE="${SW_BASE:-http://127.0.0.1:8080}"
API="$BASE/api/v1"
ADMIN_EMAIL="${SW_ADMIN_EMAIL:-admin@superwork.local}"
ADMIN_PASSWORD="${SW_ADMIN_PASSWORD:-Admin@12345}"
COMPOSE_DIR="${SW_COMPOSE_DIR:-$ROOT_DIR/distro/compose}"
PASS=0; FAIL=0; TOKEN=""
MOCK_PID=""

jget() { python3 -c '
import sys,json
d=json.load(sys.stdin)
v=eval(sys.argv[1], {"d": d, "len": len, "str": str, "any": any, "float": float, "sum": sum})
print(json.dumps(v, ensure_ascii=False) if isinstance(v,(dict,list)) else v)
' "$1"; }
ok() { PASS=$((PASS+1)); echo "  [ok] $*"; }
fail() { FAIL=$((FAIL+1)); echo "  [FAIL] $*"; }
assert_eq() { if [ "$1" = "$2" ]; then ok "$3 ($1)"; else fail "$3: got [$1] want [$2]"; fi; }
assert_contains() { case "$1" in *"$2"*) ok "$3";; *) fail "$3: [$1] does not contain [$2]";; esac; }

call() { # method path [json]  (uses global TOKEN)
  local m=$1 p=$2 body=${3:-}
  if [ -n "$body" ]; then
    curl -sS -X "$m" "$API$p" -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d "$body"
  else
    curl -sS -X "$m" "$API$p" -H "Authorization: Bearer $TOKEN"
  fi
}
code_of() { # method path [json] -> http code
  local m=$1 p=$2 body=${3:-}
  if [ -n "$body" ]; then
    curl -sS -o /tmp/sw_e2e_body.json -w "%{http_code}" -X "$m" "$API$p" -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d "$body"
  else
    curl -sS -o /tmp/sw_e2e_body.json -w "%{http_code}" -X "$m" "$API$p" -H "Authorization: Bearer $TOKEN"
  fi
}
wait_run() { # run_id status...
  local id=$1; shift
  local st=""
  for _ in $(seq 1 150); do
    st=$(call GET "/runs/$id" | jget 'd["status"]')
    for w in "$@"; do if [ "$st" = "$w" ]; then echo "$st"; return 0; fi; done
    sleep 0.25
  done
  echo "TIMEOUT:$st"
  return 1
}
create_callable() { # kind key spec_json [publish]
  local kind=$1 key=$2 spec=$3 pub=${4:-true}
  python3 - "$kind" "$key" "$spec" "$pub" <<'PY' > /tmp/sw_call_body.json
import json,sys
kind,key,spec,pub=sys.argv[1],sys.argv[2],json.loads(sys.argv[3]),sys.argv[4]=="true"
print(json.dumps({"kind":kind,"key":key,"spec":spec,"publish":pub},ensure_ascii=False))
PY
  call POST /callables "$(cat /tmp/sw_call_body.json)"
}
publish_app() { # app_id
  local aid=$1 resp code
  resp=$(call POST "/apps/$aid/publish" "{}")
  local apid
  apid=$(echo "$resp" | jget 'd.get("approval",{}).get("id","")' 2>/dev/null || true)
  if [ -n "$apid" ] && [ "$apid" != "None" ]; then
    local dec
    dec=$(call POST "/approvals/$apid/decide" '{"approve":true,"comment":"e2e approve"}')
    assert_eq "$(echo "$dec" | jget 'd["approval"]["status"]')" "approved" "应用发布审批通过"
  fi
}

echo "== 0. 启动 mock 服务 =="
python3 "$ROOT_DIR/e2e/mock_server.py" 9100 >/tmp/sw-mock.log 2>&1 &
MOCK_PID=$!
trap '[ -n "$MOCK_PID" ] && kill $MOCK_PID 2>/dev/null || true' EXIT
sleep 0.6
curl -fsS http://127.0.0.1:9100/healthz >/dev/null && ok "mock server :9100 就绪" || fail "mock server 启动失败"

echo "== 1. 健康检查与登录 =="
for i in $(seq 1 40); do curl -fsS "$BASE/readyz" >/dev/null 2>&1 && break; sleep 2; done
assert_contains "$(curl -sS "$BASE/readyz")" '"status":"ok"' "readyz 正常"
curl -fsS "$BASE/healthz" >/dev/null && ok "healthz 正常"
LOGIN=$(curl -sS -X POST "$API/auth/login" -H 'Content-Type: application/json' -d "{\"email\":\"$ADMIN_EMAIL\",\"password\":\"$ADMIN_PASSWORD\"}")
TOKEN=$(echo "$LOGIN" | jget 'd["access_token"]')
[ -n "$TOKEN" ] && ok "管理员登录获得 JWT" || { fail "登录失败: $LOGIN"; exit 1; }
TOKEN_ADMIN="$TOKEN"
ME=$(call GET /auth/me); assert_eq "$(echo "$ME" | jget 'd["role"]')" "owner" "me 返回 owner 角色"
INFO=$(call GET /system/info); echo "  [info] $(echo "$INFO" | jget 'd["version"]+" text_search="+d["text_search"]')"
[ "$(code_of GET /auth/me)" = "401" ] && ok "无 token 请求 401" || true
SAVED_TOKEN="$TOKEN"; TOKEN=""
assert_eq "$(code_of GET /auth/me)" "401" "无 token 访问被 401 拦截"
TOKEN="$SAVED_TOKEN"

echo "== 2. 模型配置（离线 mock，无默认权重） =="
for p in '{"key":"mock-chat","name":"离线Mock对话","kind":"mock","model":"mock-chat","model_type":"chat","is_default":true,"features":{"tool_calling":true,"json_mode":true,"ctx_window":32768}}' \
         '{"key":"mock-embed","name":"离线Mock向量","kind":"mock","model":"mock-embed","model_type":"embedding","is_default":true}'; do
  r=$(call POST /model-providers "$p")
  echo "$r" | grep -q '"id"' && ok "模型创建: $(echo "$p" | jget 'd["key"]' 2>/dev/null || echo ok)" || { echo "$r" | grep -q "已存在" && ok "模型已存在（复用）" || fail "模型创建失败: $r"; }
done
PROVS=$(call GET /model-providers)
CHAT_ID=$(echo "$PROVS" | jget '[p["id"] for p in d["items"] if p["key"]=="mock-chat"][0]')
TR=$(call POST "/model-providers/$CHAT_ID/test" "{}")
assert_eq "$(echo "$TR" | jget 'd["ok"]')" "True" "mock-chat 连接测试通过"

echo "== 3. 工具：builtin ERP + OpenAPI 导入 + MCP 接入 =="
create_callable tool erp.query '{"description":"查询 ERP 订单","source":"builtin","builtin":"builtin.erp.query","effect":"read","approval":"none","input_schema":{"type":"object","properties":{"order_id":{"type":"string"}}},"fallback":{"handoff":"manual://erp-order"}}' >/dev/null
create_callable tool erp.create_ticket '{"description":"创建 ERP 工单（写操作）","source":"builtin","builtin":"builtin.erp.create_ticket","effect":"write","approval":"risk_based","input_schema":{"type":"object","properties":{"order_id":{"type":"string"},"title":{"type":"string"}}},"fallback":{"handoff":"manual://erp-ticket"}}' >/dev/null
T=$(call GET /tools); assert_contains "$(echo "$T" | jget '[x["ref"] for x in d["items"]]')" "tool://erp.create_ticket" "builtin 工具已发布"
OAS='{"space_id":"","document":{"openapi":"3.0.0","info":{"title":"订单系统"},"servers":[{"url":"http://host.docker.internal:9100"}],"paths":{"/orders/{order_id}":{"get":{"operationId":"getOrder","summary":"查询订单","parameters":[{"name":"order_id","in":"path","required":true,"schema":{"type":"string"}}],"responses":{"200":{"description":"ok"}}}}}},"effect":"read","approval":"none","prefix":"erp"}'
IMP=$(call POST /tools/import-openapi "$OAS")
assert_eq "$(echo "$IMP" | jget 'd["count"]')" "1" "OpenAPI 导入 1 个工具"
assert_contains "$(echo "$IMP" | jget 'd["items"][0]["callable"]["ref"]')" "tool://erp.getorder" "OpenAPI 生成 tool://erp.getorder"
HTTPRUN=$(call POST /runs '{"callable_ref":"tool://erp.getorder","input":{"order_id":"SO-42"}}')
HTTPRUN_ID=$(echo "$HTTPRUN" | jget 'd["id"]')
wait_run "$HTTPRUN_ID" succeeded >/dev/null
HOUT=$(call GET "/runs/$HTTPRUN_ID" | jget 'd["output"]')
assert_contains "$HOUT" "SO-42" "OpenAPI 工具真实调用 mock HTTP 成功"
MCPR=$(call POST /tools/mcp/connect '{"server_url":"http://host.docker.internal:9100/mcp","prefix":"erp-mcp","effect":"read"}')
assert_eq "$(echo "$MCPR" | jget 'd["count"]')" "1" "MCP tools/list 接入 1 个工具"
MCPRUN=$(call POST /runs '{"callable_ref":"tool://erp-mcp.lookup_invoice","input":{"invoice_id":"INV-9"}}')
MCPRUN_ID=$(echo "$MCPRUN" | jget 'd["id"]'); wait_run "$MCPRUN_ID" succeeded >/dev/null
assert_contains "$(call GET "/runs/$MCPRUN_ID" | jget 'd["output"]')" "INV-9" "MCP 工具调用成功"

echo "== 4. 编排资产：agent / workflow（双向互调） =="
create_callable agent erp.assistant '{"instruction":"你是企业 ERP 助手，查询订单并创建工单。","model":"mock-chat","allowed_callables":["tool://erp.query","tool://erp.create_ticket"]}' >/dev/null
create_callable workflow demo.subwork '{"model":"mock-chat","inputs_schema":{"type":"object","properties":{"query":{"type":"string"}}},"nodes":[{"id":"start","type":"start","name":"开始","config":{}},{"id":"llm1","type":"llm","name":"总结","config":{"prompt":"总结: {{start.query}}"}},{"id":"end","type":"end","name":"结束","config":{"outputs":{"summary":"{{llm1.text}}"}}}],"edges":[{"source":"start","target":"llm1"},{"source":"llm1","target":"end"}]}' >/dev/null
create_callable agent wf.caller '{"instruction":"调用工作流并总结结果。","model":"mock-chat","allowed_callables":["workflow://demo.subwork"]}' >/dev/null
create_callable workflow demo.order '{"inputs_schema":{"type":"object","properties":{"input":{"type":"string"}},"required":["input"]},"nodes":[{"id":"start","type":"start","name":"开始","config":{}},{"id":"agent1","type":"agent","name":"ERP Agent","config":{"ref":"agent://erp.assistant","args":{"input":"{{start.input}}"}}},{"id":"reply1","type":"reply","name":"回复","config":{"text":"{{agent1.content}}"}},{"id":"end","type":"end","name":"结束","config":{"outputs":{"reply":"{{reply1.reply}}","agent":"{{agent1.content}}"}}}],"edges":[{"source":"start","target":"agent1"},{"source":"agent1","target":"reply1"},{"source":"reply1","target":"end"}]}' >/dev/null
WF=$(call GET /workflows); assert_contains "$(echo "$WF" | jget '[x["ref"] for x in d["items"]]')" "workflow://demo.order" "workflow://demo.order 已发布"
# agent → workflow 互调（带递归/深度保护逻辑）
AW=$(call POST /runs '{"callable_ref":"agent://wf.caller","input":{"input":"MOCK_TOOL:workflow__demo_subwork|{\"query\":\"合同审查\"}"}}')
AW_ID=$(echo "$AW" | jget 'd["id"]')
assert_eq "$(wait_run "$AW_ID" succeeded)" "succeeded" "Agent→Workflow 互调成功"
assert_contains "$(call GET "/runs/$AW_ID" | jget 'd["output"]["content"]')" "总结: 合同审查" "Workflow 输出回传 Agent"

echo "== 5. 端到端主链路：Workflow→Agent→写工具→待审批→批准→完成 =="
MAINRUN=$(call POST /runs '{"callable_ref":"workflow://demo.order","input":{"input":"查询订单 SO-1001 并创建工单"}}')
MAIN_ID=$(echo "$MAINRUN" | jget 'd["id"]')
ST=$(wait_run "$MAIN_ID" waiting_approval succeeded failed)
assert_eq "$ST" "waiting_approval" "写工具调用触发审批挂起"
EVS=$(call GET "/runs/$MAIN_ID/events.json")
assert_contains "$(echo "$EVS" | jget '[e["type"] for e in d["items"]]')" "approval.required" "事件流包含 approval.required"
assert_contains "$(echo "$EVS" | jget '[(e["type"],e["data"].get("callable")) for e in d["items"]]')" "erp.create_ticket" "事件流记录写工具调用"
APID=$(call GET "/approvals?status=pending" | jget '[a["id"] for a in d["items"] if a["run_id"]=="'"$MAIN_ID"'"][0]')
assert_eq "$(code_of POST "/runs/$MAIN_ID/approve" '{"comment":"同意创建工单"}')" "200" "批准接口 200"
assert_eq "$(wait_run "$MAIN_ID" succeeded)" "succeeded" "批准后运行恢复并完成"
MOUT=$(call GET "/runs/$MAIN_ID" | jget 'd["output"]')
assert_contains "$MOUT" "TK-" "工具结果包含新工单号"
assert_contains "$MOUT" "已根据工具结果完成处理" "Agent 汇总输出"
# 驳回路径
REJ=$(call POST /runs '{"callable_ref":"workflow://demo.order","input":{"input":"查询订单 SO-2002 并创建工单"}}')
REJ_ID=$(echo "$REJ" | jget 'd["id"]'); wait_run "$REJ_ID" waiting_approval >/dev/null
code_of POST "/runs/$REJ_ID/reject" '{"comment":"测试驳回"}' >/dev/null
assert_eq "$(call GET "/runs/$REJ_ID" | jget 'd["status"]')" "failed" "驳回后运行失败"
assert_eq "$(call GET "/runs/$REJ_ID" | jget 'd["error"]["code"]')" "E_APPROVAL_REJECTED" "驳回错误码正确"

echo "== 6. 知识库：上传→解析→分块→混合检索 =="
DS=$(call POST /datasets '{"name":"制度知识库","description":"报销/合同制度","classification":1,"embedding_model":"mock-embed","chunk_policy":{"strategy":"general","max_chars":400,"overlap":40}}')
DS_ID=$(echo "$DS" | jget 'd["id"]')
cat > /tmp/sw_kb.md <<'EOF'
# 差旅报销制度

## 报销时限
员工报销需在费用发生之日起 30 日内提交，逾期需部门负责人书面说明原因。

## 报销材料
报销需提供发票原件、出差审批单和费用明细表。单笔超过 5000 元需财务总监审批。

## 合同付款
合同付款期限为三十日，逾期按日万分之五支付违约金。
EOF
UPLOAD=$(curl -sS -X POST "$API/datasets/$DS_ID/documents" -H "Authorization: Bearer $TOKEN" -F "file=@/tmp/sw_kb.md;filename=报销制度.md")
DOC_ID=$(echo "$UPLOAD" | jget 'd["document"]["id"]')
DOC_STATUS=""
for _ in $(seq 1 80); do DOC_STATUS=$(call GET "/documents/$DOC_ID" | jget 'd["status"]'); [ "$DOC_STATUS" = "ready" ] && break; [ "$DOC_STATUS" = "failed" ] && break; sleep 0.4; done
assert_eq "$DOC_STATUS" "ready" "文档解析并索引 ready"
CHUNKS=$(call GET "/documents/$DOC_ID/chunks"); CHUNK_N=$(echo "$CHUNKS" | jget 'len(d["items"])')
[ "$CHUNK_N" -ge 1 ] && ok "分块数量 $CHUNK_N" || fail "分块为空"
SR=$(call POST /knowledge/search '{"query":"报销需要哪些材料？","dataset_ids":["'"$DS_ID"'"],"top_k":5,"mode":"hybrid"}')
HITN=$(echo "$SR" | jget 'len(d["hits"])')
[ "$HITN" -ge 1 ] && ok "混合检索命中 $HITN 条（latency $(echo "$SR" | jget 'd["latency_ms"]')ms）" || fail "检索无命中: $SR"
assert_contains "$(echo "$SR" | jget 'd["hits"][0]["quote"]')" "报销" "检索引用原文"
assert_eq "$(echo "$SR" | jget 'd["hits"][0]["page_from"]')" "1" "引用包含页码"
KW=$(call POST /knowledge/search '{"query":"违约金","dataset_ids":["'"$DS_ID"'"],"top_k":3,"mode":"keyword"}')
assert_contains "$(echo "$KW" | jget '[h["quote"] for h in d["hits"]]')" "违约金" "全文检索命中"
# 去重
UPLOAD2=$(curl -sS -X POST "$API/datasets/$DS_ID/documents" -H "Authorization: Bearer $TOKEN" -F "file=@/tmp/sw_kb.md;filename=报销制度.md")
assert_eq "$(echo "$UPLOAD2" | jget 'd["deduplicated"]')" "True" "相同 sha256 文档去重"

echo "== 7. 应用：校验→发布审批→门户对话 =="
APP_JSON=$(python3 - "$DS_ID" <<'PY'
import json,sys
ds=sys.argv[1]
print(json.dumps({"key":"kb-assistant","name":"制度问答助手","description":"报销制度问答","kind":"standard","config":{"model":"mock-chat","prompt":"你是企业制度助手，仅依据知识库回答并引用来源。","welcome":"你好，我是制度问答助手","examples":["报销时限是多久？"],"knowledge":[ds]}},ensure_ascii=False))
PY
)
APP=$(call POST /apps "$APP_JSON"); APP_ID=$(echo "$APP" | jget 'd["id"]')
VAL=$(call POST "/apps/$APP_ID/validate" "{}"); assert_eq "$(echo "$VAL" | jget 'd["valid"]')" "True" "标准应用发布前校验通过"
PUB=$(call POST "/apps/$APP_ID/publish" "{}"); AP_ID=$(echo "$PUB" | jget 'd["approval"]["id"]')
assert_eq "$(echo "$PUB" | jget 'd["status"]')" "pending_approval" "发布进入审批"
DEC=$(call POST "/approvals/$AP_ID/decide" '{"approve":true,"comment":"批准发布"}')
assert_eq "$(echo "$DEC" | jget 'd["result"]["status"]')" "published" "审批通过后应用已发布"
PA=$(call GET /portal/apps); assert_contains "$(echo "$PA" | jget '[a["id"] for a in d["items"]]')" "$APP_ID" "AgentPortal 展示已发布应用"
SESS=$(call POST "/portal/apps/$APP_ID/sessions" '{"title":"报销咨询"}'); SESS_ID=$(echo "$SESS" | jget 'd["id"]')
SEND=$(call POST "/portal/sessions/$SESS_ID/messages" '{"text":"报销流程是什么？"}')
PRUN_ID=$(echo "$SEND" | jget 'd["run"]["id"]')
assert_eq "$(wait_run "$PRUN_ID" succeeded)" "succeeded" "门户对话运行成功"
POUT=$(call GET "/runs/$PRUN_ID" | jget 'd["output"]')
assert_contains "$(echo "$POUT" | jget 'd["content"]')" "MOCK 回复" "标准应用返回模型回复"
CIT_N=$(echo "$POUT" | jget 'len(d.get("citations",[]))')
[ "$CIT_N" -ge 1 ] && ok "标准应用回答附带引用 $CIT_N 条" || fail "标准应用缺少引用"
PMSG=$(call GET "/sessions/$SESS_ID"); assert_eq "$(echo "$PMSG" | jget 'len(d["messages"])')" "2" "会话保留 user+assistant 两条消息"
# Workflow 应用发布
WFAPP=$(call POST /apps '{"key":"order-workflow-app","name":"订单处理助手","description":"查询订单并创建工单","kind":"workflow","callable_ref":"workflow://demo.order","config":{"prompt":"订单处理","welcome":"请输入订单号","model":"mock-chat"}}')
WFAPP_ID=$(echo "$WFAPP" | jget 'd["id"]')
publish_app "$WFAPP_ID"
assert_eq "$(call GET "/apps/$WFAPP_ID" | jget 'd["status"]')" "published" "单工作流应用发布成功"

echo "== 8. 评测：评测集 + 评估器 + 评测任务 =="
SET=$(call POST /eval-sets '{"name":"制度问答评测","description":"e2e","cases":[{"input":{"input":"报销流程是什么？"},"assertions":[{"type":"contains","value":"MOCK 回复"},{"type":"latency_lt","value":20000}]}]}')
SET_ID=$(echo "$SET" | jget 'd["id"]')
EVALR=$(call POST /evaluators '{"name":"通用规则","kind":"rule","config":{"assertions":[{"type":"not_contains","value":"Traceback"}]}}')
EVAL_ID=$(echo "$EVALR" | jget 'd["id"]')
TASK=$(call POST /eval-tasks '{"name":"制度问答回归","set_id":"'"$SET_ID"'","evaluator_ids":["'"$EVAL_ID"'"],"target_app_id":"'"$APP_ID"'"}')
TASK_ID=$(echo "$TASK" | jget 'd["id"]')
ERES=$(call POST "/eval-tasks/$TASK_ID/run" "{}")
assert_eq "$(echo "$ERES" | jget 'float(d["summary"]["pass_rate"])')" "1.0" "评测通过率 100%"

echo "== 9. 权限矩阵（跨空间/只读/审批越权） =="
U=$(call POST /users '{"email":"viewer@superwork.local","display_name":"只读访客","password":"Viewer@12345","role":"member"}')
VIEWER_ID=$(echo "$U" | jget 'd["id"]')
SPB=$(call POST /spaces '{"name":"隔离空间B","slug":"space-b"}'); SPB_ID=$(echo "$SPB" | jget 'd["id"]')
call POST "/spaces/$SPB_ID/members" '{"email":"viewer@superwork.local","role":"viewer"}' >/dev/null
VLOGIN=$(curl -sS -X POST "$API/auth/login" -H 'Content-Type: application/json' -d '{"email":"viewer@superwork.local","password":"Viewer@12345"}')
VIEWER_TOKEN=$(echo "$VLOGIN" | jget 'd["access_token"]')
# 新建一个待审批运行，用于越权审批测试
APRUN=$(call POST /runs '{"callable_ref":"workflow://demo.order","input":{"input":"查询订单 SO-7777 并创建工单"}}')
APRUN_ID=$(echo "$APRUN" | jget 'd["id"]'); wait_run "$APRUN_ID" waiting_approval >/dev/null
APRUN_APID=$(call GET "/approvals?status=pending" | jget '[a["id"] for a in d["items"] if a["run_id"]=="'"$APRUN_ID"'"][0]')
TOKEN="$VIEWER_TOKEN"
assert_eq "$(code_of GET "/apps/$APP_ID")" "403" "只读用户跨空间读应用被 403 拦截"
assert_eq "$(code_of POST /runs '{"callable_ref":"workflow://demo.order","input":{"input":"越权测试"}}')" "403" "只读用户跨空间调用 workflow 被 403 拦截"
assert_eq "$(code_of POST "/approvals/$APRUN_APID/decide" '{"approve":true}')" "403" "只读用户审批他人运行被 403 拦截"
assert_eq "$(code_of POST /tools/import-openapi '{"document":{"paths":{}}}')" "403" "只读成员导入工具被 403 拦截"
SVR=$(call POST /knowledge/search '{"query":"报销","top_k":5,"mode":"keyword"}')
assert_eq "$(echo "$SVR" | jget 'len(d["hits"])')" "0" "跨空间知识检索命中为 0（ACL 前置过滤）"
DSLIST=$(call GET /datasets); assert_eq "$(echo "$DSLIST" | jget 'len(d["items"])')" "0" "只读用户不可见未共享数据集"
# 共享后可见（企业共享）
TOKEN="$TOKEN_ADMIN"
call PATCH "/datasets/$DS_ID" '{"shared":true}' >/dev/null
TOKEN="$VIEWER_TOKEN"
SVR2=$(call POST /knowledge/search '{"query":"报销","top_k":5,"mode":"hybrid"}')
[ "$(echo "$SVR2" | jget 'len(d["hits"])')" -ge 1 ] && ok "共享数据集对租户内用户可见" || fail "共享数据集检索失败"
TOKEN="$TOKEN_ADMIN"
call POST "/runs/$APRUN_ID/reject" '{"comment":"cleanup"}' >/dev/null
wait_run "$APRUN_ID" failed >/dev/null

echo "== 10. kill -9 恢复：运行中断点续跑 =="
create_callable workflow demo.slow '{"nodes":[{"id":"start","type":"start","name":"开始","config":{}},{"id":"http1","type":"http","name":"慢接口","config":{"url":"http://host.docker.internal:9100/slow","method":"GET"}},{"id":"end","type":"end","name":"结束","config":{"outputs":{"body":"{{http1.body}}","status":"{{http1.status}}"}}}],"edges":[{"source":"start","target":"http1"},{"source":"http1","target":"end"}]}' >/dev/null
SLOW=$(call POST /runs '{"callable_ref":"workflow://demo.slow","input":{}}'); SLOW_ID=$(echo "$SLOW" | jget 'd["id"]')
sleep 1.2
if command -v docker >/dev/null && docker ps --format '{{.Names}}' | grep -q '^superwork$'; then
  docker kill -s KILL superwork >/dev/null
  sleep 1
  docker start superwork >/dev/null
  for _ in $(seq 1 60); do curl -fsS "$BASE/readyz" >/dev/null 2>&1 && break; sleep 2; done
  ST=$(wait_run "$SLOW_ID" succeeded failed 2>/dev/null || echo "TIMEOUT")
  assert_eq "$ST" "succeeded" "superwork 被 kill -9 重启后运行从断点恢复成功"
  assert_eq "$(call GET "/runs/$SLOW_ID" | jget 'd["output"]["body"]["ok"]')" "True" "恢复后输出正确"
else
  echo "  [skip] 未检测到 docker 中的 superwork 容器，跳过 kill -9 恢复测试"
fi

echo "== 11. 审计哈希链 / 回放 / 用量 / 指标 / SSE =="
AV=$(call GET /audit/verify); assert_eq "$(echo "$AV" | jget 'd["ok"]')" "True" "审计哈希链完整"
AUD=$(call GET "/audit?limit=5"); [ "$(echo "$AUD" | jget 'len(d["items"])')" -ge 1 ] && ok "操作日志可查询" || fail "操作日志为空"
REPLAY=$(call POST "/runs/$MAIN_ID/replay" "{}"); assert_contains "$(echo "$REPLAY" | jget '[e["type"] for e in d["events"]]')" "run.finished" "回放包含完整事件流"
UT=$(call GET /usage); TOK=$(echo "$UT" | jget 'd["totals"].get("model_tokens",0)')
[ "$TOK" -gt 0 ] && ok "用量计量 model_tokens=$TOK" || fail "用量为 0"
SUM=$(call GET "/usage/summary?by=kind"); [ "$(echo "$SUM" | jget 'len(d["items"])')" -ge 1 ] && ok "用量按类型聚合可用" || fail "用量聚合为空"
MET=$(curl -sS http://127.0.0.1:9090/metrics); assert_contains "$MET" "superwork_runs_total" "Prometheus 指标可用"
SSE_RUN=$(call POST /runs '{"callable_ref":"workflow://demo.subwork","input":{"query":"SSE 测试"}}'); SSE_ID=$(echo "$SSE_RUN" | jget 'd["id"]')
SSE_OUT=$(curl -sS -N --max-time 10 "$API/runs/$SSE_ID/events?after=0" -H "Authorization: Bearer $TOKEN" || true)
assert_contains "$SSE_OUT" "event: run.finished" "SSE 事件流返回 run.finished"
assert_contains "$SSE_OUT" "id: 1" "SSE 事件带 Last-Event-ID"

echo "== 12. 场景包 Pack 安装 / 升级 / 回滚 / 依赖校验 =="
PACK_V1='id: pack-demo
version: 1.0.0
title: 演示场景包
requires:
  core: ">=1.0 <2.0"
callables:
  - kind: agent
    key: pack.demo
    title: 包内助手
    description: v1
    spec:
      instruction: 你是场景包助手 v1
'
PACK_V2='id: pack-demo
version: 1.1.0
title: 演示场景包
requires:
  core: ">=1.0 <2.0"
callables:
  - kind: agent
    key: pack.demo
    title: 包内助手
    description: v2
    spec:
      instruction: 你是场景包助手 v2
'
P1=$(python3 -c 'import json,sys;print(json.dumps({"manifest_yaml":sys.argv[1]}))' "$PACK_V1")
INST=$(call POST /packs/install "$P1"); assert_eq "$(echo "$INST" | jget 'd["version"]')" "1.0.0" "Pack 1.0.0 安装成功"
P2=$(python3 -c 'import json,sys;print(json.dumps({"manifest_yaml":sys.argv[1]}))' "$PACK_V2")
UPG=$(call POST /packs/pack-demo/upgrade "$P2"); assert_eq "$(echo "$UPG" | jget 'd["version"]')" "1.1.0" "Pack 升级到 1.1.0"
RB=$(call POST /packs/pack-demo/rollback "{}"); assert_eq "$(echo "$RB" | jget 'd["version"]')" "1.0.0" "Pack 回滚到 1.0.0"
PACK_BAD=$(python3 -c 'import json;print(json.dumps({"manifest_yaml":"id: bad-pack\nversion: 1.0.0\ntitle: bad\nrequires:\n  core: \">=9.0 <10.0\"\ncallables: []\n"}))')
assert_eq "$(code_of POST /packs/install "$PACK_BAD")" "400" "Pack 内核版本不满足被拒绝"
# repo 内置场景包校验（contract-review）
CR_PACK=$(python3 -c 'import json;print(json.dumps({"manifest_yaml":open("'"$ROOT_DIR"'/packs/contract-review/pack.yaml").read()}))')
CRI=$(call POST /packs/install "$CR_PACK"); assert_eq "$(echo "$CRI" | jget 'd["version"]')" "1.0.0" "内置 contract-review 场景包安装成功"

echo "== 13. 许可证与 Web 冒烟 =="
LS=$(call GET /license/status); assert_eq "$(echo "$LS" | jget 'd["mode"]')" "community" "未强制许可时社区模式可用"
assert_eq "$(code_of POST /license/activate '{"license":"bad.license"}')" "402" "非法许可证返回 402 E_LICENSE_INVALID"
HTML=$(curl -sS "$BASE/"); assert_contains "$HTML" "<div id=\"root\">" "Web 控制台首页可访问"
JS_PATH=$(echo "$HTML" | grep -oE '/assets/[^"]+\.js' | head -1)
[ -n "$JS_PATH" ] && { curl -fsS "$BASE$JS_PATH" >/dev/null && ok "Web 静态资源可访问 $JS_PATH" || fail "Web JS 资源 404"; } || fail "未找到前端 JS 资源"

# 扩展验收前置：开启 Claw / 多 Agent 能力开关（Claw 依赖代码执行；e2e_code.sh 会单独验证代码开关关闭/开启）
call PUT /admin/features '{"features":{"code_enabled":true,"claw_enabled":true,"multi_agent_enabled":true}}' >/dev/null
# 扩展验收（多 Agent / Claw / 内容安全 / 云盘 / 触发器 / 审计 / 配额 / 限频 / 超时升级）
source "$ROOT_DIR/e2e/e2e_ext.sh"
# 能力分层 / 专业开关 / 代码沙箱 / 工作台（需要 .env 配置 SANDBOX_URL 与 COMPOSE_PROFILES=code）
source "$ROOT_DIR/e2e/e2e_code.sh"

echo ""
echo "================ E2E 结果: PASS=$PASS FAIL=$FAIL ================"
[ "$FAIL" -eq 0 ]
