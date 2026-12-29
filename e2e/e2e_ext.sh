# shellcheck shell=bash
# ---------------------------------------------------------------------------
# 扩展验收：多 Agent、Claw 沙箱、内容安全、云盘、触发器、审计报表、配额、限频、超时升级
# 依赖 run_e2e.sh 中已定义的全局变量/函数：API、TOKEN、call、code_of、jget、wait_run、publish_app、create_callable、assert_eq、assert_contains、ok、fail
# ---------------------------------------------------------------------------

app_id_by_key() { call GET /apps | jget "next(a['id'] for a in d['items'] if a['key']=='$1')"; }

body_run_input() { APP_ID="$1" IN_TEXT="$2" python3 -c 'import json,os;print(json.dumps({"app_id":os.environ["APP_ID"],"input":{"input":os.environ["IN_TEXT"]}},ensure_ascii=False))'; }

approve_waiting() {
  local rid=$1 aid
  for _ in $(seq 1 50); do
    aid=$(call GET "/approvals?status=pending" 2>/dev/null | jget "[a['id'] for a in d['items'] if a['run_id']=='$rid'][0]" 2>/dev/null || true)
    if [ -n "$aid" ] && [ "$aid" != "None" ]; then
      call POST "/approvals/$aid/decide" '{"approve":true,"comment":"e2e auto approve"}' >/dev/null
      return 0
    fi
    sleep 0.3
  done
  return 1
}

echo "== 14. 多 Agent：主控 Agent 委派子 Agent =="
create_callable agent sub.pricing '{"instruction":"你是报价子 Agent，查询 ERP 订单价格并汇总为中文结论。","model":"mock-chat","allowed_callables":["tool://erp.query"]}' >/dev/null
create_callable agent multi.main '{"instruction":"你是主控 Agent，负责把子任务委派给专属子 Agent 并汇总结果。","model":"mock-chat","sub_agents":["agent://sub.pricing"],"multi_agent":true}' >/dev/null
MA_APP_JSON='{"key":"multi-agent-demo","name":"多 Agent 协同助手","description":"主控委派子 Agent","kind":"multi_agent","callable_ref":"agent://multi.main","config":{"model":"mock-chat","prompt":"","welcome":"你好，多 Agent 助手","examples":[]}}'
MA_APP=$(call POST /apps "$MA_APP_JSON" | jget 'd["id"]')
publish_app "$MA_APP"
assert_eq "$(call GET "/apps/$MA_APP" | jget 'd["status"]')" "published" "多 Agent 应用发布成功"
MA_BODY=$(body_run_input "$MA_APP" 'MOCK_TOOL:agent__sub_pricing|{"input":"查询订单价格"}')
MA_RUN=$(call POST /runs "$MA_BODY"); MA_RID=$(echo "$MA_RUN" | jget 'd["id"]')
assert_eq "$(wait_run "$MA_RID" succeeded failed)" "succeeded" "主控 Agent 委派子 Agent 运行成功"
MA_EVS=$(call GET "/runs/$MA_RID/events.json")
assert_contains "$(echo "$MA_EVS" | jget '[e["type"] for e in d["items"]]')" "subagent.delegated" "事件流记录子 Agent 委派 subagent.delegated"
assert_contains "$(echo "$MA_EVS" | jget '[e["data"].get("callable") for e in d["items"] if e["type"]=="tool.result"]')" "tool://erp.query" "子 Agent 内工具调用记录可追溯"

echo "== 15. Claw 等价：本地沙箱内置工具（Read/Write/Edit/Glob/Grep/Bash） =="
create_callable agent claw.helper '{"instruction":"你是本地沙箱助手，使用内置工具读写文件并执行命令。","model":"mock-chat","builtin_tools":["read","write","edit","glob","grep","bash","web_search"],"claw":true}' >/dev/null
CLAW_APP_JSON='{"key":"claw-demo","name":"Claw 沙箱助手","description":"本地受限沙箱 + 内置工具","kind":"claw","callable_ref":"agent://claw.helper","config":{"model":"mock-chat","prompt":"","welcome":"你好，Claw 沙箱助手","examples":[]}}'
CLAW_APP=$(call POST /apps "$CLAW_APP_JSON" | jget 'd["id"]')
publish_app "$CLAW_APP"
assert_eq "$(call GET "/apps/$CLAW_APP" | jget 'd["status"]')" "published" "Claw 应用发布成功"

CW_RUN=$(call POST /runs "$(body_run_input "$CLAW_APP" 'MOCK_TOOL:builtin__write|{"path":"notes/demo.txt","content":"hello-claw-42"}')")
CW_RID=$(echo "$CW_RUN" | jget 'd["id"]')
assert_eq "$(wait_run "$CW_RID" waiting_approval succeeded failed)" "waiting_approval" "Claw Write 工具触发审批挂起"
assert_contains "$(call GET "/runs/$CW_RID/events.json" | jget '[e["type"] for e in d["items"]]')" "approval.required" "内置工具审批事件记录"
assert_eq "$(approve_waiting "$CW_RID" && echo approved)" "approved" "批准 Claw write 审批单"
assert_eq "$(wait_run "$CW_RID" succeeded failed)" "succeeded" "批准后 Claw write 完成"

CR_RUN=$(call POST /runs "$(body_run_input "$CLAW_APP" 'MOCK_TOOL:builtin__read|{"path":"notes/demo.txt"}')")
CR_RID=$(echo "$CR_RUN" | jget 'd["id"]')
assert_eq "$(wait_run "$CR_RID" succeeded failed)" "succeeded" "Claw Read 工具运行成功（无需审批）"
assert_contains "$(call GET "/runs/$CR_RID" | jget 'd["output"]["content"]')" "hello-claw-42" "Claw 应用工作区跨运行保留文件内容"

CB_RUN=$(call POST /runs "$(body_run_input "$CLAW_APP" 'MOCK_TOOL:builtin__bash|{"command":"echo bash-ok > bash.txt && ls"}')")
CB_RID=$(echo "$CB_RUN" | jget 'd["id"]')
assert_eq "$(wait_run "$CB_RID" waiting_approval succeeded failed)" "waiting_approval" "Claw Bash 工具触发审批挂起"
approve_waiting "$CB_RID" >/dev/null
assert_eq "$(wait_run "$CB_RID" succeeded failed)" "succeeded" "批准后 Claw Bash 完成"
assert_contains "$(call GET "/runs/$CB_RID" | jget 'd["output"]["content"]')" "bash.txt" "Bash 输出列出工作区文件"

CWS_RUN=$(call POST /runs "$(body_run_input "$CLAW_APP" 'MOCK_TOOL:builtin__web_search|{"query":"离线测试"}')")
CWS_RID=$(echo "$CWS_RUN" | jget 'd["id"]')
wait_run "$CWS_RID" succeeded failed >/dev/null
assert_contains "$(call GET "/runs/$CWS_RID" | jget 'd["output"]["content"]')" "离线版禁用" "Claw 内置 WebSearch 离线禁用"

CT_RUN=$(call POST /runs "$(body_run_input "$CLAW_APP" 'MOCK_TOOL:builtin__read|{"path":"../../etc/passwd"}')")
CT_RID=$(echo "$CT_RUN" | jget 'd["id"]')
wait_run "$CT_RID" succeeded failed >/dev/null
assert_contains "$(call GET "/runs/$CT_RID" | jget 'd["output"]["content"]')" "沙箱禁止路径穿越" "Claw 路径穿越被沙箱拒绝"

echo "== 16. 内容安全：敏感词拦截 / 脱敏 =="
W1=$(call POST /safety/words '{"word":"绝密代号","category":"custom","action":"block"}'); W1_ID=$(echo "$W1" | jget 'd["id"]')
W2=$(call POST /safety/words '{"word":"内部机密","category":"custom","action":"mask"}'); W2_ID=$(echo "$W2" | jget 'd["id"]')
CHK1=$(call POST /safety/check '{"text":"这是绝密代号文件"}')
assert_eq "$(echo "$CHK1" | jget 'd["allowed"]')" "False" "content safety check 拦截 "
CHK2=$(call POST /safety/check '{"text":"这是内部机密资料"}')
assert_eq "$(echo "$CHK2" | jget 'd["masked"]')" "这是****资料" "content safety check 脱敏"
KB_APP=$(app_id_by_key kb-assistant)
SB_RUN=$(call POST /runs "$(body_run_input "$KB_APP" '绝密代号是什么')"); SB_RID=$(echo "$SB_RUN" | jget 'd["id"]')
assert_eq "$(wait_run "$SB_RID" failed succeeded)" "failed" "含拦截敏感词的输入被阻断"
assert_eq "$(call GET "/runs/$SB_RID" | jget 'd["error"]["code"]')" "E_SAFETY_BLOCKED" "拦截错误码 E_SAFETY_BLOCKED"
SM_RUN=$(call POST /runs "$(body_run_input "$KB_APP" '这是内部机密资料')"); SM_RID=$(echo "$SM_RUN" | jget 'd["id"]')
assert_eq "$(wait_run "$SM_RID" succeeded failed)" "succeeded" "含脱敏敏感词的运行正常完成"
SM_OUT=$(call GET "/runs/$SM_RID" | jget 'd["output"]["content"]')
assert_contains "$SM_OUT" "****" "模型输入/输出中敏感词被脱敏为 ****"
case "$SM_OUT" in *"内部机密"*) fail "脱敏后仍出现原文";; *) ok "脱敏后不再出现敏感词原文";; esac
call DELETE "/safety/words/$W1_ID" >/dev/null; call DELETE "/safety/words/$W2_ID" >/dev/null

echo "== 17. 云盘（S3 对象存储） =="
UP=$(curl -sS -X POST "$API/drive/files" -H "Authorization: Bearer $TOKEN" -F "file=@/tmp/sw_kb.md;filename=制度附件.md")
DRIVE_ID=$(echo "$UP" | jget 'd["id"]')
assert_eq "$(echo "$UP" | jget 'd["filename"]')" "制度附件.md" "云盘上传文件成功"
assert_contains "$(call GET /drive/files | jget '[f["filename"] for f in d["items"]]')" "制度附件.md" "云盘文件列表包含上传文件"
DL=$(curl -sS "$API/drive/files/$DRIVE_ID/download" -H "Authorization: Bearer $TOKEN")
assert_contains "$DL" "报销时限" "云盘下载内容与上传一致"
assert_eq "$(curl -sS -o /dev/null -w '%{http_code}' "$API/drive/files/$DRIVE_ID/download")" "401" "云盘下载未认证被 401 拦截"
call DELETE "/drive/files/$DRIVE_ID" >/dev/null
assert_eq "$(call GET /drive/files | jget "sum(1 for f in d['items'] if f['id']=='$DRIVE_ID')")" "0" "云盘删除文件成功"

echo "== 18. 审计报表 / 导出 / 角色矩阵 / 通知中心 =="
REP=$(call GET /audit/report)
assert_eq "$(echo "$REP" | jget 'd["chain_ok"]')" "True" "审计报表：哈希链完整"
[ "$(echo "$REP" | jget 'd["total_logs"]')" -gt 10 ] && ok "审计报表累计日志数统计正常" || fail "审计报表日志数异常"
CSV=$(curl -sS "$API/audit/export?format=csv" -H "Authorization: Bearer $TOKEN")
assert_contains "$CSV" "evidence_hash" "审计日志 CSV 导出包含表头"
assert_contains "$CSV" "run.create" "审计日志 CSV 包含运行创建记录"
assert_contains "$(call GET /roles | jget '[r["role"] for r in d["items"]]')" "viewer" "角色权限矩阵返回 viewer"
assert_contains "$(call GET /roles | jget '[r["role"] for r in d["items"]]')" "owner" "角色权限矩阵返回 owner"
NOTIF=$(call GET /notifications)
assert_contains "$(echo "$NOTIF" | jget 'list(d.keys())')" "items" "通知中心接口可用"

echo "== 19. 触发器：Webhook + 定时调度 =="
ORDER_APP=$(app_id_by_key order-workflow-app)
T_WEB=$(call POST "/apps/$ORDER_APP/triggers" '{"kind":"webhook","name":"订单回调","config":{"token":"hook-secret"}}')
T_WEB_ID=$(echo "$T_WEB" | jget 'd["id"]')
assert_eq "$(curl -sS -o /dev/null -w '%{http_code}' -X POST "$API/hooks/order-workflow-app/$T_WEB_ID" -H 'Content-Type: application/json' -H 'X-Trigger-Token: wrong' -d '{"input":"x"}')" "401" "Webhook 错误令牌被 401 拒绝"
HOOK=$(curl -sS -X POST "$API/hooks/order-workflow-app/$T_WEB_ID" -H 'Content-Type: application/json' -H 'X-Trigger-Token: hook-secret' -d '{"input":"查询订单 SO-3003 并创建工单"}')
HRID=$(echo "$HOOK" | jget 'd["run_id"]')
assert_eq "$(wait_run "$HRID" waiting_approval failed)" "waiting_approval" "Webhook 触发已发布应用并挂起审批"
approve_waiting "$HRID" >/dev/null
assert_eq "$(wait_run "$HRID" succeeded failed)" "succeeded" "Webhook 触发的运行批准后完成"
assert_eq "$(curl -sS -o /dev/null -w '%{http_code}' -X POST "$API/hooks/order-workflow-app/$T_WEB_ID" -H 'Content-Type: application/json' -H 'X-Trigger-Token: hook-secret' -d '{"input":"x"}')" "202" "Webhook 正确令牌再次触发 202"
# 清理第二次 webhook 产生的挂起运行
call GET "/approvals?status=pending" >/dev/null 2>&1 || true
SEC_RID=$(call GET "/approvals?status=pending" | jget "[a['run_id'] for a in d['items'] if a['kind']=='tool_write' and a['run_id']!='$HRID'][0]" 2>/dev/null || true)
if [ -n "$SEC_RID" ] && [ "$SEC_RID" != "None" ]; then call POST "/runs/$SEC_RID/reject" '{"comment":"cleanup"}' >/dev/null; fi

T_SCH=$(call POST "/apps/$ORDER_APP/triggers" '{"kind":"schedule","name":"定时订单巡检","config":{"interval_seconds":10,"input":{"input":"查询订单 SO-4004 并创建工单"}}}')
T_SCH_ID=$(echo "$T_SCH" | jget 'd["id"]')
SCH_FOUND=""
for _ in $(seq 1 45); do
  fired=$(call GET "/apps/$ORDER_APP/triggers" | jget "[t['last_run_at'] for t in d['items'] if t['id']=='$T_SCH_ID'][0]" 2>/dev/null || true)
  if [ -n "$fired" ] && [ "$fired" != "None" ]; then SCH_FOUND="yes"; break; fi
  sleep 1
done
call DELETE "/apps/$ORDER_APP/triggers/$T_SCH_ID" >/dev/null
call DELETE "/apps/$ORDER_APP/triggers/$T_WEB_ID" >/dev/null
assert_eq "$SCH_FOUND" "yes" "定时触发器按间隔自动触发（sweeper）"
SCH_RID=$(call GET "/runs?limit=30" | jget "[r['id'] for r in d['items'] if r['app_id']=='$ORDER_APP' and r['status']=='waiting_approval'][0]" 2>/dev/null || true)
if [ -n "$SCH_RID" ] && [ "$SCH_RID" != "None" ]; then call POST "/runs/$SCH_RID/reject" '{"comment":"cleanup schedule"}' >/dev/null; fi

echo "== 20. 智能协作：一键优化提示词 =="
OPT=$(call POST "/apps/$KB_APP/optimize-prompt" '{"instruction":"更加严谨并保留引用"}')
assert_contains "$(echo "$OPT" | jget 'd["prompt"]')" "MOCK 回复" "提示词优化接口返回优化结果"

echo "== 21. 业务插件注册、租户启停与静态 UI =="
PLUGINS=$(call GET /plugins)
assert_contains "$(echo "$PLUGINS" | jget '[p["key"] for p in d["items"]]')" "bidding" "插件注册表包含 bidding"
assert_contains "$(echo "$PLUGINS" | jget '[p["key"] for p in d["items"]]')" "contract-review" "插件注册表包含 contract-review"
DIS=$(call PUT /plugins/contract-review/tenant '{"enabled":false}')
assert_eq "$(echo "$DIS" | jget 'd["enabled"]')" "False" "租户可停用插件"
assert_eq "$(code_of GET /plugins/contract-review/api/reviews)" "403" "停用后插件数据网关拒绝访问（403）"
EN=$(call PUT /plugins/contract-review/tenant '{"enabled":true}')
assert_eq "$(echo "$EN" | jget 'd["enabled"]')" "True" "租户可重新启用插件"
UI_HTML=$(curl -sS "$API/plugin-ui/contract-review/index.html")
assert_contains "$UI_HTML" "SW_PLUGIN_KEY" "插件静态 UI 经内核代理可访问"
ADML=$(call GET /admin/plugins)
assert_contains "$(echo "$ADML" | jget '[p["key"] for p in d["items"] if p["installed"]]')" "contract-review" "插件管理列表包含已安装插件"
assert_eq "$(code_of POST /admin/plugins/contract-review/uninstall '{}')" "200" "插件可卸载"
assert_eq "$(code_of GET /plugins/contract-review/api/reviews)" "403" "卸载后插件网关拒绝访问"
assert_eq "$(code_of POST /admin/plugins/install '{"key":"contract-review"}')" "201" "已配置插件可按 key 重新安装"
SDK_NEG=$(curl -s -o /dev/null -w '%{http_code}' -X POST "$API/plugin-sdk/llm/chat" -H 'Content-Type: application/json' -d '{"messages":[{"role":"user","content":"ping"}]}')
assert_eq "$SDK_NEG" "401" "插件 SDK 无插件身份被拒绝（401）"

echo "== 22. 模型限频（Valkey 固定窗口） =="
RL_P=$(call POST /model-providers '{"key":"mock-rl","name":"限频测试模型","kind":"mock","model":"mock-rl","model_type":"chat","rate_limits":{"rpm":1}}')
RL_KEY=$(echo "$RL_P" | jget 'd["key"]')
if [ -z "$RL_KEY" ]; then RL_KEY="mock-rl"; fi
create_callable agent rl.agent '{"instruction":"限频测试助手","model":"mock-rl"}' >/dev/null
RL_CODES=""
for i in 1 2 3; do
  R=$(call POST /runs '{"callable_ref":"agent://rl.agent","input":{"input":"ping"}}'); RID=$(echo "$R" | jget 'd["id"]')
  st=$(wait_run "$RID" succeeded failed)
  if [ "$st" = "failed" ]; then RL_CODES="$RL_CODES $(call GET "/runs/$RID" | jget 'd["error"]["code"]')"; else RL_CODES="$RL_CODES ok"; fi
done
assert_contains "$RL_CODES" "E_MODEL_RATE_LIMIT" "同一分钟第 2/3 次模型调用触发 E_MODEL_RATE_LIMIT ($RL_CODES)"
assert_contains "$(curl -sS http://127.0.0.1:9090/metrics)" "superwork_valkey_up 1" "Prometheus 指标显示 Valkey 正常"

echo "== 23. 审批超时升级（sweeper） =="
ESC_RUN=$(call POST /runs '{"callable_ref":"workflow://demo.order","input":{"input":"查询订单 SO-5005 并创建工单"}}')
ESC_RID=$(echo "$ESC_RUN" | jget 'd["id"]')
assert_eq "$(wait_run "$ESC_RID" waiting_approval failed)" "waiting_approval" "升级测试运行进入等待审批"
ESC_APID=$(call GET "/approvals?status=pending" | jget "[a['id'] for a in d['items'] if a['run_id']=='$ESC_RID'][0]")
if command -v docker >/dev/null && docker ps --format '{{.Names}}' | grep -q '^superwork-postgres$'; then
  docker exec superwork-postgres psql -U superwork -d superwork -tAc "UPDATE approvals SET created_at = now() - interval '2 hours' WHERE id='$ESC_APID';" >/dev/null 2>&1 || true
  sleep 13
  ESC_AT=$(call GET "/approvals/$ESC_APID" | jget 'd.get("escalated_at")')
  [ -n "$ESC_AT" ] && [ "$ESC_AT" != "None" ] && ok "超过升级时限的审批被标记 escalated_at" || fail "审批未标记超时升级 ($ESC_AT)"
  assert_contains "$(call GET /alerts | jget '[a["message"] for a in d["items"]]')" "审批超时升级" "超时升级生成告警记录"
  assert_contains "$(call GET "/audit?limit=50&action=approval.escalated" | jget '[a["action"] for a in d["items"]]')" "approval.escalated" "超时升级写入审计日志"
else
  echo "  [skip] 未检测到 docker 中的 superwork-postgres，跳过超时升级测试"
fi
call POST "/runs/$ESC_RID/reject" '{"comment":"cleanup escalation"}' >/dev/null

echo "== 24. 租户配额强制校验 =="
CUR_RUNS=$(call GET /system/info | jget 'd["counts"]["runs"]')
call PUT /quota-policies "{\"scope\":\"tenant\",\"period\":\"month\",\"limits\":{\"max_runs\":$CUR_RUNS}}" >/dev/null
QB_CODE=$(code_of POST /runs '{"callable_ref":"workflow://demo.subwork","input":{"query":"配额测试"}}')
assert_eq "$QB_CODE" "429" "超过租户月度运行配额返回 429"
call PUT /quota-policies '{"scope":"tenant","period":"month","limits":{"max_runs":1000000,"max_tokens":1000000000}}' >/dev/null
RESTORE=$(call POST /runs '{"callable_ref":"workflow://demo.subwork","input":{"query":"配额恢复"}}'); RESTORE_ID=$(echo "$RESTORE" | jget 'd["id"]')
assert_eq "$(wait_run "$RESTORE_ID" succeeded failed)" "succeeded" "调整配额后运行恢复正常"
