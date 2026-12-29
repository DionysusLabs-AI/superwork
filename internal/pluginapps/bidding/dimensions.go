package bidding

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

const biddingSystemPrompt = `你是一位资深的招投标审核专家。请逐项审查文件并只输出 JSON 对象：{"items":[{"item":"审查项","detail":"问题说明","risk":"high|medium|low|none","suggestion":"修改建议","source_text":"文件原文中的准确摘录（必须逐字来自文件，找不到对应原文时留空字符串）","clause_no":"条款号","laws":[{"name":"法规或制度名称","article":"第X条","quote":"条文要点"}],"revised_text":"建议修改后的条款文本","confidence":0.85}]}
规则：1) 每个维度最多输出 4 条最关键的条目，detail 与 suggestion 各不超过 80 字；2) source_text 必须是文件原文精确摘录（不超过 80 字），禁止编造；3) 没有发现问题的维度返回 {"items":[]}；4) 不得自行计算得分、基准价或排名（由系统代码复算）；5) 只输出 JSON，不要输出解释文字。`

const biddingSummarySystem = `你是资深招投标审核专家。基于各维度审查结果撰写 300 字以内中文总结，包含主要风险与处理建议；不得编造未出现的问题。只输出总结正文。`

func tenderDimensions() []pluginlib.Dimension {
	return []pluginlib.Dimension{
		{
			Key: "qualification", Label: "资格条件",
			Prompt: `请审查以下招标文件中的资格条件设置：是否与项目规模和需要相适应、是否存在不合理限制或排斥潜在投标人的条件、资质与业绩要求是否明确。当前审查对象：招标文件。

文件文本：
{{text}}`,
		},
		{
			Key: "evaluation", Label: "评分办法",
			Prompt: `请审查评分办法：评分因素与权重是否明确、价格分计算公式与基准价规则是否清晰、主观分是否可控、是否存在量身定制或明显倾向某一投标人的评分项。

文件文本：
{{text}}`,
		},
		{
			Key: "reject_clauses", Label: "废标条款",
			Prompt: `请审查废标（否决投标）条款：是否集中列明、表述是否明确可执行、是否存在过宽或模糊的废标情形、是否与法律法规冲突。

文件文本：
{{text}}`,
		},
		{
			Key: "unfair_terms", Label: "倾向性条款",
			Prompt: `请识别招标文件中的倾向性、排他性或歧视性条款：指定品牌/型号/产地、特定区域业绩、不合理注册资本要求、与项目无关的资质要求等。

文件文本：
{{text}}`,
		},
		{
			Key: "compliance", Label: "法律法规符合性",
			Prompt: "请依据以下招投标法律法规参考，对招标文件进行法律法规符合性审查；每条结果在 laws 字段注明依据的法条（name/article/quote）。\n\n【法律法规参考】\n" + strings.TrimSpace(kbLaw) + "\n\n【文件文本】\n{{text}}",
		},
		{
			Key: "policy", Label: "企业制度符合性",
			Prompt: "请依据以下企业制度参考，对招标文件进行制度符合性审查；每条结果在 detail 中注明依据的制度条款。\n\n【企业制度参考】\n" + strings.TrimSpace(kbPolicy) + "\n\n【文件文本】\n{{text}}",
		},
		{
			Key: "template", Label: "范本比对",
			Prompt: "请将招标文件与以下评标办法与投标文件范本进行比对，指出缺失项、偏离项或表述不一致之处。\n\n【范本参考】\n" + strings.TrimSpace(kbTemplate) + "\n\n【文件文本】\n{{text}}",
		},
	}
}

func bidDimensions(tenderText, bidderName string) []pluginlib.Dimension {
	vars := map[string]string{
		"bidder_name": bidderName,
		"tender_text": tenderText,
	}
	return []pluginlib.Dimension{
		{
			Key: "bid_response", Label: "投标响应偏离", Vars: vars,
			Prompt: `请对照以下招标文件要求（节选），逐条检查投标文件的响应情况：资格条件、技术参数、商务条款、工期/交付、质保等是否存在未响应、负偏离或需要澄清的条款。

【招标文件要求（节选）】
{{tender_text}}

【投标文件文本】
{{text}}`,
		},
		{
			Key: "qualification_docs", Label: "资格材料与证照", Vars: vars,
			Prompt: `请核查以下投标文件（投标人：{{bidder_name}}）中的资格审查资料：营业执照、资质证书、安全生产许可证、业绩、人员证书、财务与社保等是否齐全、是否在有效期内、主体名称是否一致；列出缺失、过期或存疑项。

【投标文件文本】
{{text}}`,
		},
		{
			Key: "commercial_terms", Label: "商务条款响应", Vars: vars,
			Prompt: `请核查以下投标文件（投标人：{{bidder_name}}）商务条款：投标函、投标有效期、付款条件、工期、质保、违约责任、签章与授权是否齐全一致；列出偏离或风险。

【投标文件文本】
{{text}}`,
		},
		{
			Key: "compliance", Label: "法律法规符合性", Vars: vars,
			Prompt: "请依据以下招投标法律法规参考，对投标文件进行合规性审查（如串通投标、弄虚作假、低于成本报价等风险线索，只列可解释线索不作定性）；每条结果在 laws 字段注明依据的法条。\n\n【法律法规参考】\n" + strings.TrimSpace(kbLaw) + "\n\n【投标文件文本】\n{{text}}",
		},
		{
			Key: "pricing_consistency", Label: "报价与算术一致性", Vars: vars,
			Prompt: `请核查以下投标文件（投标人：{{bidder_name}}）中的报价与算术一致性（不要自行计算最终得分或排名）：大写与小写金额是否一致、分项合计与总价是否一致、是否超过最高限价、是否存在明显不平衡报价或算术错误；列出问题及原文依据。

【投标文件文本】
{{text}}`,
		},
	}
}
