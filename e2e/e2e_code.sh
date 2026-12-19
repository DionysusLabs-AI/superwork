# shellcheck shell=bash
# ---------------------------------------------------------------------------
# 扩展验收：能力分层（专业模式偏好 / 租户能力开关）、代码执行硬门槛、
#           Python 代码节点、代码解释器、产物下载、沙箱隔离（无外网 / 超时 / 无逃逸）
# 依赖 run_e2e.sh 中已定义的全局变量/函数：call、code_of、jget、wait_run、create_callable、publish_app、assert_eq、assert_contains、ok、fail
# 依赖 e2e_ext.sh 中的 approve_waiting
# ---------------------------------------------------------------------------

echo "== 22. 能力分层：专业模式偏好与租户能力开关 =="
PRO=$(call PATCH /auth/preferences '{"pro_mode":true}')
assert_eq "$(echo "$PRO" | jget 'd["capabilities"]["pro_mode"]')" "True" "用户偏好：开启专业模式"
assert_eq "$(call GET /auth/me | jget 'd["capabilities"]["pro_mode"]')" "True" "/auth/me 返回专业模式状态"
call PATCH /auth/preferences '{"pro_mode":false}' >/dev/null
assert_eq "$(call GET /auth/me | jget 'd["capabilities"]["pro_mode"]')" "False" "用户偏好：关闭专业模式"

DIS=$(call PUT /admin/features '{"features":{"code_enabled":false,"claw_enabled":true,"multi_agent_enabled":true}}')
assert_eq "$(echo "$DIS" | jget 'd["features"]["code_enabled"]')" "False" "管理员关闭代码执行"
assert_eq "$(code_of PUT /admin/features '{"features":{"nope":true}}')" "400" "不支持的开关被拒绝"

echo "== 23. 代码执行硬门槛：开关关闭时创建/发布/运行均被服务端拒绝 =="
create_callable workflow code.calc '{"inputs_schema":{"type":"object"},"nodes":[{"id":"start","type":"start","name":"开始","config":{}},{"id":"py","type":"code","name":"计算","config":{"language":"python","code":"import sys, json\nctx=json.load(sys.stdin)\nprint(json.dumps({\"total\": ctx[\"a\"]+ctx[\"b\"]}))","input":{"a":2,"b":3},"timeout_ms":5000,"output_mode":"json"}},{"id":"end","type":"end","name":"结束","config":{"outputs":{"total":"{{py.total}}","result":"{{py.result}}"}}}],"edges":[{"source":"start","target":"py"},{"source":"py","target":"end"}]}'

R_OFF=$(call POST /runs '{"callable_ref":"workflow://code.calc","input":{}}'); R_OFF_ID=$(echo "$R_OFF" | jget 'd["id"]')
wait_run "$R_OFF_ID" failed succeeded >/dev/null
assert_eq "$(call GET "/runs/$R_OFF_ID" | jget 'd["error"]["code"]')" "E_SANDBOX_DISABLED" "代码执行关闭时 Python 节点运行被拒绝 E_SANDBOX_DISABLED"

create_callable agent code.helper '{"instruction":"你是代码计算助手，需要计算时调用 python 工具，并把结果用中文说明。","model":"mock-chat"}' >/dev/null
CI_APP_BODY='{"key":"code-off-demo","name":"代码解释器演示","description":"代码解释器","kind":"agent","callable_ref":"agent://code.helper","config":{"model":"mock-chat","prompt":"","welcome":"你好","examples":[],"code_interpreter":true}}'
CI_APP=$(call POST /apps "$CI_APP_BODY" | jget 'd["id"]')
assert_eq "$(code_of POST "/apps/$CI_APP/publish" '{}')" "422" "代码执行关闭时含代码解释器的应用发布校验失败"
assert_contains "$(cat /tmp/sw_e2e_body.json)" "E_FEATURE_DISABLED" "发布校验返回 E_FEATURE_DISABLED"

echo "== 24. 空间自愈：新建空间 + 数据空间内建知识库 =="
SP_NEW=$(call POST /spaces '{"name":"验收空间E2E","slug":"space-e2e-ok"}'); SP_NEW_ID=$(echo "$SP_NEW" | jget 'd["id"]')
if [ -n "$SP_NEW_ID" ] && [ "$SP_NEW_ID" != "None" ]; then ok "新建工作空间成功（无外键错误）"; else fail "新建工作空间失败: $SP_NEW"; fi
DS_NEW=$(call POST /datasets "{\"name\":\"E2E 空间知识库\",\"description\":\"空间内建库\",\"classification\":1,\"space_id\":\"$SP_NEW_ID\",\"embedding_model\":\"mock-embed\",\"chunk_policy\":{\"strategy\":\"general\",\"max_chars\":400,\"overlap\":40}}")
assert_eq "$(echo "$DS_NEW" | jget 'd["name"]')" "E2E 空间知识库" "在工作空间内新建知识库成功"

EN=$(call PUT /admin/features '{"features":{"code_enabled":true}}')
assert_eq "$(echo "$EN" | jget 'd["features"]["code_enabled"]')" "True" "管理员开启代码执行"
FEAT=$(call GET /admin/features)
SBX=$(echo "$FEAT" | jget 'd["sandbox_configured"]')
if [ "$SBX" != "True" ]; then
  echo "  [skip] 代码沙箱未部署（sandbox_configured=$SBX），跳过 25/26 沙箱执行用例"
else
  echo "== 25. Python 代码节点：计算 / 产物 / 超时 / 无外网 =="
  R_ON=$(call POST /runs '{"callable_ref":"workflow://code.calc","input":{}}'); R_ON_ID=$(echo "$R_ON" | jget 'd["id"]')
  assert_eq "$(wait_run "$R_ON_ID" succeeded failed)" "succeeded" "Python 代码节点运行成功"
  assert_eq "$(call GET "/runs/$R_ON_ID" | jget 'd["output"]["total"]')" "5" "Python 节点 stdout JSON 合并到输出 total=5"

  create_callable workflow code.art '{"nodes":[{"id":"start","type":"start","name":"开始","config":{}},{"id":"py","type":"code","name":"写产物","config":{"language":"python","code":"import os, json\nos.makedirs(\"out\", exist_ok=True)\nopen(\"out/report.txt\", \"w\").write(\"superwork-artifact\")\nprint(json.dumps({\"ok\": True}))","timeout_ms":5000,"output_mode":"json"}},{"id":"end","type":"end","name":"结束","config":{"outputs":{"ok":"{{py.ok}}"}}}],"edges":[{"source":"start","target":"py"},{"source":"py","target":"end"}]}'
  RA=$(call POST /runs '{"callable_ref":"workflow://code.art","input":{}}'); RA_ID=$(echo "$RA" | jget 'd["id"]')
  assert_eq "$(wait_run "$RA_ID" succeeded failed)" "succeeded" "代码节点写入 out/ 产物运行成功"
  ARTS=$(call GET "/runs/$RA_ID/artifacts")
  assert_eq "$(echo "$ARTS" | jget 'len(d["items"])')" "1" "运行产物已登记 1 个"
  assert_eq "$(echo "$ARTS" | jget 'd["items"][0]["name"]')" "report.txt" "产物名称 report.txt"
  AID=$(echo "$ARTS" | jget 'd["items"][0]["id"]')
  ART_BODY=$(curl -sS "$API/runs/$RA_ID/artifacts/$AID/download" -H "Authorization: Bearer $TOKEN")
  assert_eq "$ART_BODY" "superwork-artifact" "产物下载内容正确"

  create_callable workflow code.sleep '{"nodes":[{"id":"start","type":"start","name":"开始","config":{}},{"id":"py","type":"code","name":"超时","config":{"language":"python","code":"import time\ntime.sleep(5)\nprint(\"late\")","timeout_ms":1000,"output_mode":"text"}},{"id":"end","type":"end","name":"结束","config":{}}],"edges":[{"source":"start","target":"py"},{"source":"py","target":"end"}]}'
  RS=$(call POST /runs '{"callable_ref":"workflow://code.sleep","input":{}}'); RS_ID=$(echo "$RS" | jget 'd["id"]')
  wait_run "$RS_ID" failed succeeded >/dev/null
  assert_eq "$(call GET "/runs/$RS_ID" | jget 'd["error"]["code"]')" "E_CODE_EXEC_FAILED" "超时被沙箱终止返回 E_CODE_EXEC_FAILED"
  assert_contains "$(call GET "/runs/$RS_ID" | jget 'd["error"]["message"]')" "124" "超时退出码为 124"

  create_callable workflow code.net '{"nodes":[{"id":"start","type":"start","name":"开始","config":{}},{"id":"py","type":"code","name":"外网探测","config":{"language":"python","code":"import socket, json\ns = socket.create_connection((\"1.1.1.1\", 80), timeout=2)\nprint(\"NETWORK_OPEN\")","timeout_ms":4000,"output_mode":"text"}},{"id":"end","type":"end","name":"结束","config":{}}],"edges":[{"source":"start","target":"py"},{"source":"py","target":"end"}]}'
  RN=$(call POST /runs '{"callable_ref":"workflow://code.net","input":{}}'); RN_ID=$(echo "$RN" | jget 'd["id"]')
  wait_run "$RN_ID" failed succeeded >/dev/null
  assert_eq "$(call GET "/runs/$RN_ID" | jget 'd["error"]["code"]')" "E_CODE_EXEC_FAILED" "沙箱内无法访问外网（连接失败）"
  if call GET "/runs/$RN_ID" | jget 'd["error"]["message"]' | grep -q NETWORK_OPEN; then fail "沙箱内竟然访问到外网"; else ok "沙箱无外网出口（未出现 NETWORK_OPEN）"; fi

  echo "== 26. 代码解释器：Agent 内置 python 工具、审批挂起、产物下载、发布强制审批 =="
  publish_app "$CI_APP"
  assert_eq "$(call GET "/apps/$CI_APP" | jget 'd["status"]')" "published" "含代码解释器的应用发布成功"

  CI_BODY=$(APP_ID="$CI_APP" python3 - <<'PY'
import json, os
code = "import os, json\nos.makedirs('out', exist_ok=True)\nopen('out/calc.txt', 'w').write('42')\nprint(json.dumps({'answer': 6*7}))"
inp = 'MOCK_TOOL:builtin__python|' + json.dumps({"code": code}, ensure_ascii=False)
print(json.dumps({"app_id": os.environ["APP_ID"], "input": {"input": inp}}, ensure_ascii=False))
PY
)
  CI_RUN=$(call POST /runs "$CI_BODY"); CI_RID=$(echo "$CI_RUN" | jget 'd["id"]')
  assert_eq "$(wait_run "$CI_RID" waiting_approval succeeded failed)" "waiting_approval" "代码解释器调用触发写操作审批挂起"
  assert_eq "$(approve_waiting "$CI_RID" && echo approved)" "approved" "批准代码解释器审批单"
  assert_eq "$(wait_run "$CI_RID" succeeded failed)" "succeeded" "批准后代码解释器运行成功"
  assert_contains "$(call GET "/runs/$CI_RID" | jget 'd["output"]["content"]')" "42" "Agent 最终回答包含代码计算结果 42"
  CI_ARTS=$(call GET "/runs/$CI_RID/artifacts")
  assert_eq "$(echo "$CI_ARTS" | jget 'd["items"][0]["source"]')" "code_interpreter" "代码解释器产物来源标记 code_interpreter"
  CIA_ID=$(echo "$CI_ARTS" | jget 'd["items"][0]["id"]')
  assert_eq "$(curl -sS "$API/runs/$CI_RID/artifacts/$CIA_ID/download" -H "Authorization: Bearer $TOKEN")" "42" "代码解释器产物下载内容正确"

  CS=$(call GET /code/status)
  assert_eq "$(echo "$CS" | jget 'd["available"]')" "True" "代码沙箱状态 available=true"
  if [ "$(echo "$CS" | jget 'len(d["recent"])')" -ge 1 ] 2>/dev/null; then ok "代码执行审计记录存在（code.execute）"; else fail "缺少 code.execute 审计记录"; fi
fi

echo "== 27. 工作台一键生成场景草稿 =="
for SC in kb_qa contract_review bidding agent blank; do
  QS=$(call POST /workbench/quick-start "{\"scenario\":\"$SC\",\"prompt\":\"e2e $SC\"}")
  assert_eq "$(echo "$QS" | jget 'd["scenario"]')" "$SC" "工作台 quick-start 场景 $SC 返回场景标识"
  assert_eq "$(echo "$QS" | jget 'd["next"] != None')" "True" "工作台 quick-start 场景 $SC 返回跳转路径"
done
AUTO=$(call POST /workbench/quick-start '{"scenario":"smart","prompt":"帮我做一个合同审查助手"}')
assert_eq "$(echo "$AUTO" | jget 'd["scenario"]')" "contract_review" "工作台自动识别「合同」意图为 contract_review"

echo "== 28. 智能工作台：对话式解决问题（内置助手 / 多轮上下文 / 会话列表 / 保存为应用） =="
CHAT1=$(call POST /workbench/chat '{"text":"用三句话说明合同审查的关键步骤"}')
CH_SID=$(echo "$CHAT1" | jget 'd["session_id"]'); CH_RID=$(echo "$CHAT1" | jget 'd["run"]["id"]'); CH_APP=$(echo "$CHAT1" | jget 'd["app_id"]')
assert_eq "$(wait_run "$CH_RID" succeeded failed)" "succeeded" "工作台对话首轮运行成功"
assert_eq "$(call GET "/apps/$CH_APP" | jget 'd["key"]')" "superwork-assistant" "首次对话自动创建内置 SuperWork 助手应用"
assert_eq "$(call GET "/apps/$CH_APP" | jget 'd["status"]')" "published" "内置工作台助手自动发布"
assert_eq "$(call GET "/runs/$CH_RID" | jget 'len(d["output"]["content"]) > 0')" "True" "工作台助手返回非空文本回复"
CHAT2=$(call POST /workbench/chat "{\"text\":\"再精简成两点\",\"session_id\":\"$CH_SID\"}")
CH_RID2=$(echo "$CHAT2" | jget 'd["run"]["id"]')
assert_eq "$(echo "$CHAT2" | jget 'd["session_id"]')" "$CH_SID" "同一会话继续追问复用 session_id"
assert_eq "$(wait_run "$CH_RID2" succeeded failed)" "succeeded" "工作台多轮追问运行成功"
SESS=$(call GET "/sessions/$CH_SID")
assert_eq "$(echo "$SESS" | jget 'len(d["messages"])')" "4" "会话落库 4 条消息（2 问 2 答）"
assert_eq "$(echo "$SESS" | jget 'd["messages"][1]["role"]')" "assistant" "消息顺序为 user/assistant/user/assistant"
WB_LIST=$(call GET /workbench/sessions)
assert_contains "$(echo "$WB_LIST" | jget '[s["id"] for s in d["items"]]')" "$CH_SID" "工作台最近对话列表包含新会话"
assert_eq "$(code_of POST /workbench/chat '{"text":""}')" "400" "空消息被拒绝"
assert_eq "$(code_of POST /workbench/chat '{"text":"hi","session_id":"00000000-0000-0000-0000-000000000000"}')" "404" "不存在会话被拒绝"
