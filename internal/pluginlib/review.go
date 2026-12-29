package pluginlib

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Dimension is one parallel review axis. Prompt may reference {{text}} and any Vars key.
type Dimension struct {
	Key    string
	Label  string
	Prompt string
	System string
	Vars   map[string]string
}

// ReviewOptions tunes the shared multi-dimension review engine.
type ReviewOptions struct {
	System      string
	Concurrency int
	MaxTokens   int
	Model       string
	Temperature float64
}

type DimStatus struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int    `json:"count"`
	Error string `json:"error,omitempty"`
}

type dimResult struct {
	items []map[string]any
	err   string
	count int
}

// RunReview runs every dimension in parallel against the tenant's chat model,
// parses the structured items, anchors them to the source text and returns the
// flattened item list, per-dimension status and a compact brief for summaries.
func RunReview(ctx context.Context, sdk *SDK, text string, dims []Dimension, opt ReviewOptions) (items []map[string]any, dimsOut []DimStatus, brief string, tokens int, err error) {
	if len(dims) == 0 {
		return nil, nil, "", 0, fmt.Errorf("审查维度为空")
	}
	conc := opt.Concurrency
	if conc <= 0 {
		conc = 6
	}
	if conc > 8 {
		conc = 8
	}
	maxTok := opt.MaxTokens
	if maxTok <= 0 {
		maxTok = 2600
	}
	temp := opt.Temperature
	if temp == 0 {
		temp = 0.1
	}

	results := make([]dimResult, len(dims))
	sem := make(chan struct{}, conc)
	var wg sync.WaitGroup
	var mu sync.Mutex

	for i := range dims {
		wg.Add(1)
		go func(idx int, d Dimension) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			prompt := d.Prompt
			for k, v := range d.Vars {
				prompt = strings.ReplaceAll(prompt, "{{"+k+"}}", v)
			}
			prompt = strings.ReplaceAll(prompt, "{{text}}", text)
			sys := d.System
			if sys == "" {
				sys = opt.System
			}
			if sys == "" {
				sys = defaultReviewSystem
			}

			var content string
			var usage Usage
			var callErr error
			for attempt := 0; attempt < 2; attempt++ {
				content, usage, callErr = sdk.Chat(ctx, []ChatMessage{
					{Role: "system", Content: sys},
					{Role: "user", Content: prompt},
				}, ChatOptions{MaxTokens: maxTok, Temperature: temp, JSONMode: true, Model: opt.Model})
				if callErr == nil {
					break
				}
				if ctx.Err() != nil || attempt == 1 {
					break
				}
				select {
				case <-ctx.Done():
				case <-time.After(600 * time.Millisecond):
				}
			}
			if callErr != nil {
				results[idx] = dimResult{err: callErr.Error()}
				return
			}
			mu.Lock()
			tokens += usage.TotalTokens
			mu.Unlock()

			parsed, perr := parseReviewItems(content)
			if perr != nil {
				snippet := strings.Join(strings.Fields(content), " ")
				results[idx] = dimResult{err: "模型输出解析失败: " + perr.Error() + " | 原文片段: " + truncateRunes(snippet, 200)}
				return
			}
			out := make([]map[string]any, 0, len(parsed))
			for _, it := range parsed {
				it["dimension"] = d.Key
				it["dimension_label"] = d.Label
				normalizeReviewItem(it)
				out = append(out, it)
			}
			results[idx] = dimResult{items: out, count: len(out)}
		}(i, dims[i])
	}
	wg.Wait()

	dimsOut = make([]DimStatus, 0, len(dims))
	var all []map[string]any
	var errs []string
	for i, d := range dims {
		st := DimStatus{Key: d.Key, Label: d.Label, Count: results[i].count}
		if results[i].err != "" {
			st.Error = results[i].err
			errs = append(errs, d.Label+": "+results[i].err)
		}
		dimsOut = append(dimsOut, st)
		all = append(all, results[i].items...)
	}
	if len(all) == 0 && len(errs) == len(dims) {
		return nil, dimsOut, "", tokens, fmt.Errorf("全部维度失败: %s", strings.Join(errs, "; "))
	}
	if all == nil {
		all = []map[string]any{}
	}
	AnchorItems(all, text)
	brief = buildReviewBrief(dims, results)
	return all, dimsOut, brief, tokens, nil
}

const defaultReviewSystem = `你是资深审查专家。请逐项审查并只输出 JSON 对象：
{"items":[{"item":"审查项","detail":"问题说明","risk":"high|medium|low|none","suggestion":"修改建议","source_text":"原文精确摘录","clause_no":"条款号","laws":[{"name":"法规名","article":"第X条","quote":"条文要点"}],"revised_text":"建议修改后的条款文本","confidence":0.8}]}
规则：1) 每个维度最多输出 5 条最关键的条目；2) source_text 必须是原文中的精确摘录，找不到对应原文时留空字符串；3) 没有问题的维度返回 {"items":[]}；4) 只输出 JSON，不要输出解释文字。`

func normalizeReviewItem(it map[string]any) {
	it["risk"] = normalizeRisk(it["risk"])
	for _, k := range []string{"item", "detail", "suggestion", "source_text", "clause_no", "revised_text"} {
		it[k] = strings.TrimSpace(strOf(it[k]))
	}
	if laws, ok := it["laws"].([]any); !ok || laws == nil {
		it["laws"] = []any{}
	}
	if c, ok := toFloat(it["confidence"]); ok {
		if c > 1 {
			c = c / 100
		}
		if c < 0 {
			c = 0
		}
		if c > 1 {
			c = 1
		}
		it["confidence"] = c
	} else {
		it["confidence"] = 0.0
	}
	if it["item"] == "" {
		it["item"] = "审查项"
	}
}

func normalizeRisk(v any) string {
	s := strings.ToLower(strings.TrimSpace(strOf(v)))
	switch s {
	case "high", "高", "高风险", "严重", "critical":
		return "high"
	case "medium", "mid", "中", "中风险":
		return "medium"
	case "low", "低", "低风险":
		return "low"
	case "", "none", "无", "无风险", "pass":
		return "none"
	}
	return "low"
}

func toFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case float32:
		return float64(t), true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	case string:
		var f float64
		if _, err := fmt.Sscanf(strings.TrimSpace(t), "%f", &f); err == nil {
			return f, true
		}
	}
	return 0, false
}

// parseReviewItems tolerates markdown fences and a bare JSON array.
func parseReviewItems(content string) ([]map[string]any, error) {
	s := strings.TrimSpace(content)
	if strings.HasPrefix(s, "```") {
		if i := strings.Index(s, "\n"); i >= 0 {
			s = s[i+1:]
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	objs := []map[string]any{}
	if i, j := strings.Index(s, "{"), strings.LastIndex(s, "}"); i >= 0 && j > i {
		var obj map[string]any
		if err := json.Unmarshal([]byte(s[i:j+1]), &obj); err == nil {
			if arr, ok := obj["items"].([]any); ok {
				for _, x := range arr {
					if m, ok := x.(map[string]any); ok {
						objs = append(objs, m)
					}
				}
				return objs, nil
			}
		}
	}
	if i, j := strings.Index(s, "["), strings.LastIndex(s, "]"); i >= 0 && j > i {
		var arr []any
		if err := json.Unmarshal([]byte(s[i:j+1]), &arr); err == nil {
			for _, x := range arr {
				if m, ok := x.(map[string]any); ok {
					objs = append(objs, m)
				}
			}
			return objs, nil
		}
	}
	return nil, fmt.Errorf("未找到有效 JSON")
}

func buildReviewBrief(dims []Dimension, results []dimResult) string {
	var sb strings.Builder
	for i, d := range dims {
		r := results[i]
		if r.err != "" {
			sb.WriteString(fmt.Sprintf("- %s：失败（%s）\n", d.Label, truncateRunes(r.err, 120)))
			continue
		}
		high, mid, low := 0, 0, 0
		for _, it := range r.items {
			switch strOf(it["risk"]) {
			case "high":
				high++
			case "medium":
				mid++
			case "low":
				low++
			}
		}
		sb.WriteString(fmt.Sprintf("- %s：%d 项（高 %d / 中 %d / 低 %d）\n", d.Label, len(r.items), high, mid, low))
		for j, it := range r.items {
			if j >= 4 {
				break
			}
			sb.WriteString(fmt.Sprintf("  · [%s] %s：%s\n", strOf(it["risk"]), truncateRunes(strOf(it["item"]), 40), truncateRunes(strOf(it["detail"]), 120)))
		}
	}
	return sb.String()
}

// TruncateRunes shortens a string to n runes with an ellipsis; exported for plugins.
func TruncateRunes(s string, n int) string { return truncateRunes(s, n) }

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if n <= 0 || len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// RiskCounts computes the risk histogram for a list of normalized item maps.
func RiskCounts(items []map[string]any) map[string]int {
	out := map[string]int{"high": 0, "medium": 0, "low": 0, "none": 0, "total": len(items)}
	for _, it := range items {
		k := strOf(it["risk"])
		if _, ok := out[k]; !ok || k == "total" {
			k = "none"
		}
		out[k]++
	}
	return out
}

// NormalizeRisk exposes risk normalization for plugin-specific code paths.
func NormalizeRisk(v any) string { return normalizeRisk(v) }
