package httpapi

import (
	"context"
	"encoding/json"
	"log"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"superwork/internal/apperr"
)

// builtinSkillDef describes a platform-provided skill provisioned into every tenant.
type builtinSkillDef struct {
	Key         string
	Title       string
	Category    string
	Description string
	Triggers    []string
	Instruction string
}

// builtinSkills is the default skill library for the workbench execution assistant.
var builtinSkills = []builtinSkillDef{
	{
		Key: "builtin.sheet_analysis", Title: "表格分析", Category: "data",
		Description: "读取 CSV/Excel 表格，检查结构，按用户问题做统计、汇总、对比并输出结论（可产出新的 xlsx）。",
		Triggers:    []string{"表格", "excel", "xlsx", "csv", "统计", "汇总", "对比"},
		Instruction: "处理表格类任务：1) 确认输入文件在 input/ 目录或附件文本中；2) 用 python 读取表头、行列数、缺失值；3) 按用户问题做筛选/聚合/排序/透视，优先用 csv 模块或 openpyxl（如环境有 pandas 可直接用）；4) 关键数字要复核，不要臆造；5) 如需交付表格文件，把结果写到 out/ 目录（xlsx 用 openpyxl）并在回答里说明文件名与核心结论。",
	},
	{
		Key: "builtin.word_report", Title: "Word 报告生成", Category: "office",
		Description: "根据要点或数据生成结构化的 Word 报告/公文，支持章节与表格。",
		Triggers:    []string{"word", "docx", "报告", "文档", "公文"},
		Instruction: "生成 Word 文档：先整理出标题、摘要与 2–6 个章节（sections: [{heading, body}]），需要表格时给出 tables: [{headers, rows}]，然后调用 builtin__docgen（format=docx 或 gongwen）。文件名简洁（如 项目周报.docx），生成后告诉用户可以下载。",
	},
	{
		Key: "builtin.ppt_builder", Title: "PPT 生成", Category: "office",
		Description: "把主题或材料组织成演示文稿大纲并生成 pptx 文件。",
		Triggers:    []string{"ppt", "pptx", "演示", "幻灯片"},
		Instruction: "生成演示文稿：先给出 5–10 页的大纲（每页一个 heading + 2–4 条要点作为 body），调用 builtin__docgen（format=pptx，sections 每项对应一页，title 为标题）。生成后说明文件名与页数结构。",
	},
	{
		Key: "builtin.html_dashboard", Title: "网页看板", Category: "viz",
		Description: "生成自包含的 HTML 看板/报告页面（内联 CSS，可含表格与简单图形），在对话中预览。",
		Triggers:    []string{"看板", "网页", "html", "可视化", "报表"},
		Instruction: "生成网页看板：用 python 写出一个自包含的 out/dashboard.html（内联 CSS、无外部资源、无脚本或仅内联安全脚本），包含标题、核心指标卡、数据表格与关键结论；把生成的文件名告诉用户。",
	},
	{
		Key: "builtin.weekly_report", Title: "周报 / 月报", Category: "office",
		Description: "汇总本周/本月进展、风险与下阶段计划，可生成 Word 周报。",
		Triggers:    []string{"周报", "月报", "日报", "总结"},
		Instruction: "写周报/月报：先向用户确认时间范围与材料（没有材料就基于对话内容）；结构固定为「本期进展 / 问题与风险 / 下期计划」三节，必要时生成 Word（builtin__docgen）。",
	},
	{
		Key: "builtin.data_clean", Title: "数据清洗", Category: "data",
		Description: "对脏数据做去重、去空格、统一日期/金额格式、补全缺失并导出干净文件。",
		Triggers:    []string{"清洗", "去重", "格式", "脏数据", "标准化"},
		Instruction: "数据清洗：先用 python 检查字段类型、重复行、空值与异常格式；按用户要求执行清洗规则；把清洗后的文件写到 out/（csv 或 xlsx），并汇报处理了哪些问题、各影响多少行。",
	},
}

// ensureBuiltinSkills provisions platform skill callables for a tenant (idempotent).
func (a *API) ensureBuiltinSkills(ctx context.Context, tenantID, spaceID uuid.UUID) {
	for _, d := range builtinSkills {
		var n int
		if err := a.st.Pool.QueryRow(ctx, `SELECT count(*) FROM callables WHERE tenant_id=$1 AND kind='skill' AND key=$2`, tenantID, d.Key).Scan(&n); err != nil || n > 0 {
			continue
		}
		spec := map[string]any{
			"description": d.Description, "instruction": d.Instruction, "steps": []any{},
			"source": "builtin", "category": d.Category, "triggers": d.Triggers,
		}
		if _, _, cerr := a.reg.Create(ctx, tenantID, spaceID, "skill", d.Key, d.Title, d.Description, spec, true); cerr != nil {
			if ae, ok := cerr.(*apperr.E); !ok || ae.Code != apperr.CodeConflict {
				log.Printf("builtin skill %s provision failed: %v", d.Key, cerr)
			}
		}
	}
}

// handleWorkbenchSkills lists skill callables usable in the workbench + menu.
func (a *API) handleWorkbenchSkills(c *gin.Context) {
	p := principal(c)
	scope, err := a.auth.Scope(c.Request.Context(), p)
	if err != nil {
		a.fail(c, err)
		return
	}
	items, err := a.reg.List(c.Request.Context(), p.TenantID, "skill", nil)
	if err != nil {
		a.fail(c, err)
		return
	}
	out := []map[string]any{}
	for _, it := range items {
		if !scope.IsTenantAdmin {
			ok := false
			for _, sid := range scope.SpaceIDs {
				if sid == it.SpaceID {
					ok = true
					break
				}
			}
			if !ok {
				continue
			}
		}
		spec := map[string]any{}
		_ = json.Unmarshal(it.Spec, &spec)
		out = append(out, map[string]any{
			"ref": it.Ref, "key": it.Key, "title": it.Title, "description": it.Description,
			"category": spec["category"], "triggers": spec["triggers"], "source": spec["source"],
		})
	}
	c.JSON(200, gin.H{"items": out})
}

// skillRefs sanitizes a list of skill refs from request input.
func skillRefs(raw []string) []string {
	out := []string{}
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !strings.HasPrefix(s, "skill://") {
			s = "skill://" + strings.TrimPrefix(s, "/")
		}
		out = append(out, s)
	}
	return out
}
