package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/identity"
	"superwork/internal/modelgw"
	"superwork/internal/run"
)

// ---------- portal unified chat with automatic app routing ----------

func portalTokens(s string) []string {
	s = strings.ToLower(s)
	seen := map[string]bool{}
	var tokens []string
	add := func(t string) {
		if t == "" || seen[t] {
			return
		}
		seen[t] = true
		tokens = append(tokens, t)
	}
	var word, han []rune
	flushWord := func() {
		if len(word) >= 2 {
			add(string(word))
		}
		word = nil
	}
	flushHan := func() {
		for i := 0; i+1 < len(han); i++ {
			add(string(han[i : i+2]))
		}
		han = nil
	}
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			flushHan()
			word = append(word, r)
		case r >= 0x4e00 && r <= 0x9fff:
			flushWord()
			han = append(han, r)
		default:
			flushWord()
			flushHan()
		}
	}
	flushWord()
	flushHan()
	return tokens
}

func portalAppByID(apps []map[string]any, id string) map[string]any {
	for _, a := range apps {
		if fmt.Sprint(a["id"]) == id {
			return a
		}
	}
	return nil
}

func portalAppText(a map[string]any) string {
	ex, _ := a["examples"].([]any)
	exs := make([]string, 0, len(ex))
	for _, e := range ex {
		exs = append(exs, fmt.Sprint(e))
	}
	return strings.ToLower(strings.Join([]string{
		fmt.Sprint(a["name"]), fmt.Sprint(a["description"]), fmt.Sprint(a["welcome"]), strings.Join(exs, " "),
	}, " "))
}

func extractJSONObject(s string) map[string]any {
	i := strings.Index(s, "{")
	j := strings.LastIndex(s, "}")
	if i < 0 || j <= i {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(s[i:j+1]), &m) != nil {
		return nil
	}
	return m
}

// routePortalApp picks a visible published app for the user's question:
// explicit @mention > keyword scoring > LLM routing > general assistant fallback.
func (a *API) routePortalApp(c *gin.Context, p *identity.Principal, text string, apps []map[string]any) (uuid.UUID, map[string]any, map[string]any, error) {
	lowerText := strings.ToLower(text)
	// 1) explicit @应用名
	bestName := ""
	var explicit map[string]any
	for _, app := range apps {
		name := strings.TrimSpace(fmt.Sprint(app["name"]))
		if name == "" {
			continue
		}
		if strings.Contains(lowerText, "@"+strings.ToLower(name)) && len([]rune(name)) > len([]rune(bestName)) {
			bestName = name
			explicit = app
		}
	}
	if explicit != nil {
		id, _ := uuid.Parse(fmt.Sprint(explicit["id"]))
		return id, explicit, map[string]any{"mode": "explicit", "reason": "指定应用「" + fmt.Sprint(explicit["name"]) + "」", "confidence": 1.0, "fallback": false}, nil
	}
	// 2) keyword scoring
	tokens := portalTokens(text)
	type scored struct {
		app   map[string]any
		score int
	}
	var best, second scored
	for _, app := range apps {
		doc := portalAppText(app)
		score := 0
		for _, tk := range tokens {
			if strings.Contains(doc, tk) {
				score++
			}
		}
		name := strings.ToLower(strings.TrimSpace(fmt.Sprint(app["name"])))
		if name != "" && len([]rune(name)) >= 2 && strings.Contains(lowerText, name) {
			score += 5
		}
		if score > best.score {
			second = best
			best = scored{app: app, score: score}
		} else if score > second.score {
			second = scored{app: app, score: score}
		}
	}
	// 2.5) execution intents (code / data / documents / charts) go to the built-in execution
	// assistant unless a professional app matched strongly (e.g. contract review).
	if execIntent(lowerText) && best.score < 5 {
		if app, werr := a.ensureWorkbenchApp(c, p); werr == nil {
			var cfg map[string]any
			_ = json.Unmarshal(app.Config, &cfg)
			info := map[string]any{
				"id": app.ID, "name": "SuperWork 助手", "key": app.Key, "kind": app.Kind,
				"description": "通用执行助理：写代码、分析数据与表格、生成文档/PPT/报表、检索知识库", "welcome": cfg["welcome"], "examples": []any{},
			}
			return app.ID, info, map[string]any{"mode": "rule", "reason": "执行型任务由通用执行助理处理（可写代码、操作文件、生成文档）", "confidence": 0.8, "fallback": false}, nil
		}
	}
	if best.app != nil && best.score >= 2 && best.score > second.score {
		id, _ := uuid.Parse(fmt.Sprint(best.app["id"]))
		conf := 0.5 + float64(best.score)*0.1
		if conf > 0.9 {
			conf = 0.9
		}
		return id, best.app, map[string]any{"mode": "rule", "reason": fmt.Sprintf("关键词匹配到「%s」（命中 %d 个特征词）", fmt.Sprint(best.app["name"]), best.score), "confidence": conf, "fallback": false}, nil
	}
	// 3) LLM routing (if a chat model is configured)
	if a.mw != nil && len(apps) > 0 {
		ctx := c.Request.Context()
		if _, rerr := a.mw.ResolveChat(ctx, p.TenantID, ""); rerr == nil {
			var sb strings.Builder
			for i, app := range apps {
				desc := fmt.Sprint(app["description"])
				if r := []rune(desc); len(r) > 120 {
					desc = string(r[:120])
				}
				sb.WriteString(fmt.Sprintf("%d. id=%s 名称=%s 类型=%s 简介=%s\n", i+1, fmt.Sprint(app["id"]), fmt.Sprint(app["name"]), fmt.Sprint(app["kind"]), desc))
			}
			msgs := []modelgw.Message{
				{Role: "system", Content: "你是企业应用路由器。根据用户问题从候选应用中选择最合适的一个；如果都不合适，app_id 返回空字符串。只输出 JSON：{\"app_id\":\"候选应用id\",\"confidence\":0到1之间的小数,\"reason\":\"简短原因\"}"},
				{Role: "user", Content: "用户问题：" + text + "\n\n候选应用：\n" + sb.String()},
			}
			resp, cerr := a.mw.Chat(ctx, p.TenantID, "", modelgw.ChatRequest{Messages: msgs, ResponseFormat: map[string]any{"type": "json_object"}})
			if cerr == nil && resp != nil {
				if m := extractJSONObject(resp.Content); m != nil {
					aid := strings.TrimSpace(fmt.Sprint(m["app_id"]))
					conf, _ := m["confidence"].(float64)
					reason := strings.TrimSpace(fmt.Sprint(m["reason"]))
					picked := portalAppByID(apps, aid)
					if picked == nil && aid != "" {
						for _, app := range apps {
							if strings.EqualFold(strings.TrimSpace(fmt.Sprint(app["name"])), aid) {
								picked = app
								break
							}
						}
					}
					if picked != nil && conf >= 0.55 {
						id, _ := uuid.Parse(fmt.Sprint(picked["id"]))
						if reason == "" {
							reason = "语义匹配到「" + fmt.Sprint(picked["name"]) + "」"
						}
						return id, picked, map[string]any{"mode": "llm", "reason": "模型路由：" + reason, "confidence": conf, "fallback": false}, nil
					}
				}
			}
		}
	}
	// 4) fallback to the built-in general assistant
	app, err := a.ensureWorkbenchApp(c, p)
	if err != nil {
		return uuid.Nil, nil, nil, err
	}
	var cfg map[string]any
	_ = json.Unmarshal(app.Config, &cfg)
	info := map[string]any{
		"id": app.ID, "name": "SuperWork 助手", "key": app.Key, "kind": app.Kind,
		"description": "通用执行助理：写代码、分析数据与表格、生成文档/PPT/报表、检索知识库", "welcome": cfg["welcome"], "examples": []any{},
	}
	return app.ID, info, map[string]any{"mode": "fallback", "reason": "未匹配到专用应用，已由通用执行助理处理", "confidence": 0.0, "fallback": true}, nil
}

// execIntent reports whether the text asks for executable work (code, data, documents, charts).
func execIntent(lower string) bool {
	for _, kw := range []string{
		"python", "代码", "脚本", "计算", "excel", "xlsx", "csv", "表格", "图表", "画图", "可视化", "数据", "统计", "汇总", "透视",
		"ppt", "word", "文档", "报告", "周报", "月报", "看板", "html", "网页", "批量", "重命名", "转换格式", "生成文件", "爬取", "抓取",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// handlePortalChat is the unified portal input: routes a free-form question to a visible
// published app (or the general assistant) and starts a new session/run under that app.
func (a *API) handlePortalChat(c *gin.Context) {
	var in struct {
		Text        string   `json:"text"`
		AppID       string   `json:"app_id"`
		Attachments []string `json:"attachments"`
	}
	if !bind(c, &in) {
		return
	}
	text := strings.TrimSpace(in.Text)
	if text == "" && len(in.Attachments) == 0 {
		a.fail(c, apperr.New(apperr.CodeValidation, "请输入你要解决的问题"))
		return
	}
	if len([]rune(text)) > 4000 {
		a.fail(c, apperr.New(apperr.CodeValidation, "单条消息不能超过 4000 字"))
		return
	}
	p := principal(c)
	ctx := c.Request.Context()
	apps, err := a.res.ListPortalApps(ctx, p)
	if err != nil {
		a.fail(c, err)
		return
	}
	var appID uuid.UUID
	var appInfo map[string]any
	var routing map[string]any
	if strings.TrimSpace(in.AppID) != "" {
		if aid, perr := uuid.Parse(strings.TrimSpace(in.AppID)); perr == nil {
			if picked := portalAppByID(apps, aid.String()); picked != nil {
				appID = aid
				appInfo = picked
				routing = map[string]any{"mode": "explicit", "reason": "指定应用「" + fmt.Sprint(picked["name"]) + "」", "confidence": 1.0, "fallback": false}
			}
		}
		if appInfo == nil {
			a.fail(c, apperr.New(apperr.CodeValidation, "应用不存在、未发布或当前账号无权使用"))
			return
		}
	} else {
		appID, appInfo, routing, err = a.routePortalApp(c, p, text, apps)
		if err != nil {
			a.fail(c, err)
			return
		}
	}
	displayText, augmented, attCount, err := a.buildAttachmentContext(ctx, p, text, in.Attachments, nil)
	if err != nil {
		a.fail(c, err)
		return
	}
	titleRunes := []rune(displayText)
	if len(titleRunes) > 30 {
		titleRunes = titleRunes[:30]
	}
	sess, err := a.res.CreateSession(ctx, p, appID, strings.TrimSpace(string(titleRunes)))
	if err != nil {
		a.fail(c, err)
		return
	}
	sid, _ := uuid.Parse(fmt.Sprint(sess["id"]))
	runInput := map[string]any{"input": augmented, "display_text": displayText}
	if attCount > 0 {
		runInput["attachments"] = attCount
	}
	if fl := a.attachmentFiles(ctx, p, in.Attachments); len(fl) > 0 {
		runInput["__files"] = fl
	}
	r, err := a.runs.CreateRun(ctx, p, run.CreateRunInput{AppID: &appID, SessionID: &sid, Input: runInput})
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "portal.chat", "session", sid.String(), "ok", map[string]any{"run_id": r.ID, "app_id": appID.String(), "mode": fmt.Sprint(routing["mode"]), "attachments": attCount})
	c.JSON(201, gin.H{"app": appInfo, "session": sess, "run": r, "routing": routing})
}
