package contract

import (
	_ "embed"
	"strings"

	"superwork/internal/pluginlib"
)

//go:embed kb/law.md
var kbLaw string

//go:embed kb/policy.md
var kbPolicy string

//go:embed kb/template.md
var kbTemplate string

const contractSystemPrompt = `你是一位资深的合同审查专家，擅长从法律、商务、交付、履约等多维度审查合同。你必须只输出 JSON 对象：{"items":[{"item":"审查项名称","detail":"问题说明","risk":"high|medium|low|none","suggestion":"修改建议","source_text":"合同原文中的准确摘录（必须逐字来自合同，找不到对应原文时留空字符串）","clause_no":"条款号","laws":[{"name":"法律或制度名称","article":"第X条","quote":"条文要点"}],"revised_text":"建议修改后的条款文本","confidence":0.85}]}
规则：1) 每个维度最多输出 4 条最关键的条目，detail 与 suggestion 各不超过 80 字；2) source_text 必须是合同原文精确摘录（不超过 80 字），禁止编造或改写；3) 没有发现问题的维度返回 {"items":[]}；4) 只输出 JSON，不要输出解释文字。`

var contractTypeLabels = map[string]string{
	"purchase": "采购合同", "service": "服务合同", "construction": "建设工程合同",
	"lease": "租赁合同", "cooperation": "合作合同", "other": "其他合同",
}

var stanceLabels = map[string]string{
	"party_a": "甲方（采购方 / 委托方）", "party_b": "乙方（供应方 / 受托方）", "neutral": "中立审查",
}

func labelOf(m map[string]string, key, def string) string {
	if v, ok := m[key]; ok {
		return v
	}
	return def
}

// contractDimensions builds the 9 review dimensions (6 LLM judgement axes + 3
// evidence-grounded knowledge bases bundled with the plugin).
func contractDimensions(contractType, stance string) []pluginlib.Dimension {
	vars := map[string]string{
		"contract_type": labelOf(contractTypeLabels, contractType, contractType),
		"stance":        labelOf(stanceLabels, stance, stance),
	}
	return []pluginlib.Dimension{
		{
			Key: "basic_info", Label: "基本信息", Vars: vars,
			Prompt: `请对以下合同进行基本面审查，重点关注：合同主体信息是否完整（甲乙方名称、地址、法定代表人）、合同标的是否明确（标的物、数量、规格、质量标准）、合同期限与金额是否明确（总价、单价、币种、含税）、签章与附件清单等形式要素。当前合同类型：{{contract_type}}；审查立场：{{stance}}。

合同文本：
{{text}}`,
		},
		{
			Key: "legal_terms", Label: "法律条款", Vars: vars,
			Prompt: `请对以下合同进行法律条款审查，重点关注：违约责任是否对等、是否存在单方加重责任、争议解决条款（诉讼/仲裁管辖是否明确）、不可抗力、知识产权归属、保密条款、合同解除/终止条件、担保条款、不合理免责或格式条款。审查立场：{{stance}}。

合同文本：
{{text}}`,
		},
		{
			Key: "contract_logic", Label: "合同逻辑", Vars: vars,
			Prompt: `请对以下合同进行逻辑一致性审查，重点关注：条款之间是否矛盾或冲突、权利义务是否对等、条款编号引用是否正确、术语定义是否前后一致、金额与比例计算是否正确、时间节点是否冲突、附件与正文是否一致。

合同文本：
{{text}}`,
		},
		{
			Key: "delivery_terms", Label: "交付验收", Vars: vars,
			Prompt: `请对以下合同进行交付条款审查，重点关注：交付时间/进度是否明确、交付标准/验收标准是否可量化、验收流程与周期、交付地点与方式、分期里程碑、延期交付责任、质保与售后、培训与技术支持。

合同文本：
{{text}}`,
		},
		{
			Key: "payment_terms", Label: "付款税务", Vars: vars,
			Prompt: `请对以下合同进行付款条款审查，重点关注：付款方式、付款条件与触发节点、付款比例与进度、预付款比例是否过高、尾款/质保金比例与返还条件、发票要求、逾期付款违约金、价格调整机制、税费承担。

合同文本：
{{text}}`,
		},
		{
			Key: "risk_items", Label: "风险事项", Vars: vars,
			Prompt: `请对以下合同进行综合风险审查，识别所有潜在风险点：对我方明显不利的条款、歧义或模糊条款、缺失的重要条款、合规风险、财务风险、履约风险、隐性义务、连带责任风险。当前我方立场：{{stance}}。

合同文本：
{{text}}`,
		},
		{
			Key: "law", Label: "法律法规符合性", Vars: vars,
			Prompt: "请依据以下法律法规参考内容，逐条对照合同进行法律法规符合性审查，判断合同条款是否违反法律强制性规定或存在法律风险；每条结果必须在 laws 字段注明依据的法条（name/article/quote）。\n\n【法律法规参考】\n" + strings.TrimSpace(kbLaw) + "\n\n【合同文本】\n{{text}}",
		},
		{
			Key: "policy", Label: "公司制度符合性", Vars: vars,
			Prompt: "请依据以下公司制度参考内容，对合同进行符合性审查，指出不符合公司制度要求的条款；每条结果在 detail 中注明所依据的制度条款，并在 laws 字段列出制度名称与条款。\n\n【公司制度参考】\n" + strings.TrimSpace(kbPolicy) + "\n\n【合同文本】\n{{text}}",
		},
		{
			Key: "template", Label: "合同范本比对", Vars: vars,
			Prompt: "请将合同与以下标准范本条款进行比对，指出缺失条款、实质性偏离或对甲方不利的修改；每条结果说明范本要求与合同现状的差异。\n\n【标准范本参考】\n" + strings.TrimSpace(kbTemplate) + "\n\n【合同文本】\n{{text}}",
		},
	}
}

const contractSummarySystem = `你是资深合同审查专家。基于各维度审查结果撰写 300 字以内中文总结，包含合同整体评价、主要风险与优先处理建议；不得编造未出现的问题。只输出总结正文。`
