package knowledge

import (
	"encoding/json"
	"strings"
	"testing"
)

func testIR() *parsedIR {
	ir := &parsedIR{Markdown: "合同审查\n第一条 付款\n第二条 违约"}
	ir.Pages = append(ir.Pages, struct {
		Page   int    `json:"page"`
		Text   string `json:"text"`
		Blocks []struct {
			Text string    `json:"text"`
			BBox []float64 `json:"bbox"`
		} `json:"blocks"`
	}{Page: 1, Text: "合同审查\n第一条 付款\n第二条 违约"})
	ir.Pages[0].Blocks = append(ir.Pages[0].Blocks,
		struct {
			Text string    `json:"text"`
			BBox []float64 `json:"bbox"`
		}{Text: "合同审查", BBox: []float64{1, 1, 100, 20}},
		struct {
			Text string    `json:"text"`
			BBox []float64 `json:"bbox"`
		}{Text: "第一条 付款期限为三十日，逾期按日万分之五支付违约金。", BBox: []float64{1, 30, 100, 60}},
	)
	ir.Tables = append(ir.Tables, struct {
		Page     int    `json:"page"`
		Markdown string `json:"markdown"`
	}{Page: 1, Markdown: "| 条款 | 金额 |\n| --- | --- |\n| 付款 | 100 |\n| 违约 | 20 |"})
	return ir
}

func TestBuildGeneralChunks(t *testing.T) {
	chunks := buildGeneral(testIR(), 20, 2)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	joined := ""
	for _, c := range chunks {
		joined += c.Text
		if c.PageFrom != 1 || len(c.BBox) != 4 {
			t.Fatalf("missing page/bbox metadata: %+v", c)
		}
	}
	if !strings.Contains(joined, "违约金") {
		t.Fatalf("text lost in chunking")
	}
}

func TestBuildChunkStrategies(t *testing.T) {
	pc := buildChunks(testIR(), json.RawMessage(`{"strategy":"parent_child","max_chars":60}`))
	if len(pc) == 0 || pc[0].Meta["strategy"] != "parent_child" || pc[0].Meta["parent_text"] == nil {
		t.Fatalf("parent_child metadata missing")
	}
	tb := buildChunks(testIR(), json.RawMessage(`{"strategy":"table","max_chars":100}`))
	if len(tb) == 0 || !strings.Contains(tb[0].Text, "| 条款 | 金额 |") {
		t.Fatalf("table chunk wrong: %+v", tb)
	}
	qa := buildChunks(testIR(), json.RawMessage(`{"strategy":"qa","max_chars":100}`))
	if len(qa) == 0 {
		t.Fatalf("qa chunks empty")
	}
}

func TestBigramText(t *testing.T) {
	out := bigramText("合同审查 2026")
	if !strings.Contains(out, "合同") || !strings.Contains(out, "同审") || !strings.Contains(out, "2026") {
		t.Fatalf("unexpected bigram: %s", out)
	}
	q := ftsQueryText("合同审查")
	if !strings.Contains(q, "|") {
		t.Fatalf("query must be OR of grams: %s", q)
	}
}

func TestVectorLiteral(t *testing.T) {
	s := vectorLiteral([]float32{0.5, -1, 0})
	if s != "[0.500000,-1.000000,0.000000]" {
		t.Fatalf("unexpected vector literal: %s", s)
	}
}
