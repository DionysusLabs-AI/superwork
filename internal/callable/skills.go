package callable

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/google/uuid"

	"superwork/internal/apperr"
)

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func stringSliceAnyLocal(v any) []string {
	switch x := v.(type) {
	case []any:
		out := make([]string, 0, len(x))
		for _, it := range x {
			if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return x
	}
	return nil
}

// skillTokens splits a query into lowercase ascii words and CJK single chars + bigrams.
func skillTokens(q string) []string {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(t string) {
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	var word strings.Builder
	rs := []rune(q)
	for i, r := range rs {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			word.WriteRune(r)
			continue
		}
		if word.Len() > 0 {
			add(word.String())
			word.Reset()
		}
		if r >= 0x2E80 {
			add(string(r))
			if i+1 < len(rs) && rs[i+1] >= 0x2E80 {
				add(string(rs[i : i+2]))
			}
		}
	}
	if word.Len() > 0 {
		add(word.String())
	}
	return out
}

// searchSkills recalls usable skills for the caller (tenant + spaces) by keyword/bigram scoring.
func (inv *Invoker) searchSkills(rc *RunContext, query string, topK int) ([]map[string]any, error) {
	if topK <= 0 || topK > 20 {
		topK = 8
	}
	if inv == nil || inv.Svc == nil || inv.Svc.St == nil {
		return nil, apperr.New(apperr.CodeInternal, "技能检索服务不可用")
	}
	scope, err := inv.Svc.Authz.Scope(rc.Ctx, rc.Principal())
	if err != nil {
		return nil, err
	}
	rows, err := inv.Svc.St.Pool.Query(rc.Ctx, `SELECT c.space_id, c.key, c.title, c.description, COALESCE(v.spec,'{}'::jsonb)
		FROM callables c LEFT JOIN callable_versions v ON v.callable_id=c.id AND v.version=c.current_version
		WHERE c.tenant_id=$1 AND c.kind='skill' ORDER BY c.updated_at DESC LIMIT 500`, rc.TenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type scored struct {
		score float64
		item  map[string]any
	}
	tokens := skillTokens(query)
	lq := strings.ToLower(strings.TrimSpace(query))
	allowedSpace := map[uuid.UUID]bool{}
	for _, sid := range scope.SpaceIDs {
		allowedSpace[sid] = true
	}
	var list []scored
	for rows.Next() {
		var spaceID uuid.UUID
		var key, title, desc string
		var raw []byte
		if serr := rows.Scan(&spaceID, &key, &title, &desc, &raw); serr != nil {
			continue
		}
		if !scope.IsTenantAdmin && !allowedSpace[spaceID] {
			continue
		}
		sp := map[string]any{}
		_ = json.Unmarshal(raw, &sp)
		if d := stringVal(sp["description"]); d != "" {
			desc = d
		}
		triggers := stringSliceAnyLocal(sp["triggers"])
		category := stringVal(sp["category"])
		hayTitle := strings.ToLower(title + " " + key)
		hayDesc := strings.ToLower(desc + " " + strings.Join(triggers, " ") + " " + category)
		score := 0.0
		if lq != "" {
			if strings.Contains(hayTitle, lq) {
				score += 12
			}
			if strings.Contains(hayDesc, lq) {
				score += 8
			}
		}
		for _, tk := range tokens {
			if strings.Contains(hayTitle, tk) {
				score += 3
			}
			if strings.Contains(hayDesc, tk) {
				score += 1.5
			}
		}
		for _, tr := range triggers {
			if tls := strings.ToLower(strings.TrimSpace(tr)); lq != "" && tls != "" && strings.Contains(lq, tls) {
				score += 6
			}
		}
		if lq == "" {
			score = 0.5
		}
		if score <= 0 {
			continue
		}
		list = append(list, scored{score: score, item: map[string]any{
			"ref": "skill://" + key, "key": key, "title": title, "description": desc,
			"category": category, "triggers": triggers, "source": sp["source"], "score": score,
		}})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].score != list[j].score {
			return list[i].score > list[j].score
		}
		return stringVal(list[i].item["title"]) < stringVal(list[j].item["title"])
	})
	if len(list) > topK {
		list = list[:topK]
	}
	out := make([]map[string]any, 0, len(list))
	for _, l := range list {
		out = append(out, l.item)
	}
	return out, nil
}
