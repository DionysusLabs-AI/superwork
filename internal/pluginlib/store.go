package pluginlib

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ItemRow is the persisted review item shared (per-schema) by official plugins.
type ItemRow struct {
	ID              uuid.UUID  `json:"id"`
	ReviewID        uuid.UUID  `json:"review_id"`
	Seq             int        `json:"seq"`
	Dimension       string     `json:"dimension"`
	DimensionLabel  string     `json:"dimension_label"`
	Item            string     `json:"item"`
	Detail          string     `json:"detail"`
	Risk            string     `json:"risk"`
	Suggestion      string     `json:"suggestion"`
	SourceText      string     `json:"source_text"`
	ClauseNo        string     `json:"clause_no"`
	Laws            []any      `json:"laws"`
	RevisedText     string     `json:"revised_text"`
	Confidence      float64    `json:"confidence"`
	CharStart       int        `json:"char_start"`
	CharEnd         int        `json:"char_end"`
	AnchorQuality   string     `json:"anchor_quality"`
	Disposition     string     `json:"disposition"`
	DispositionNote string     `json:"disposition_note"`
	DispositionBy   string     `json:"disposition_by,omitempty"`
	DispositionAt   *time.Time `json:"disposition_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}

const itemCols = `id, review_id, seq, dimension, dimension_label, item, detail, risk, suggestion, source_text, clause_no, laws, revised_text, confidence, char_start, char_end, anchor_quality, disposition, disposition_note, COALESCE(disposition_by::text,''), disposition_at, created_at`

func scanItem(row pgx.Row) (ItemRow, error) {
	var it ItemRow
	var lawsRaw []byte
	var dispAt *time.Time
	var created time.Time
	err := row.Scan(&it.ID, &it.ReviewID, &it.Seq, &it.Dimension, &it.DimensionLabel, &it.Item, &it.Detail, &it.Risk,
		&it.Suggestion, &it.SourceText, &it.ClauseNo, &lawsRaw, &it.RevisedText, &it.Confidence,
		&it.CharStart, &it.CharEnd, &it.AnchorQuality, &it.Disposition, &it.DispositionNote, &it.DispositionBy, &dispAt, &created)
	if err != nil {
		return it, err
	}
	it.DispositionAt = dispAt
	it.CreatedAt = created
	_ = json.Unmarshal(lawsRaw, &it.Laws)
	if it.Laws == nil {
		it.Laws = []any{}
	}
	return it, nil
}

func toInt(v any, def int) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case float32:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return int(n)
		}
	}
	return def
}

// InsertItems persists normalized item maps with sequential positions.
func InsertItems(ctx context.Context, pool *pgxpool.Pool, schema string, reviewID, tenantID uuid.UUID, items []map[string]any) ([]ItemRow, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	out := make([]ItemRow, 0, len(items))
	for i, m := range items {
		laws := m["laws"]
		if laws == nil {
			laws = []any{}
		}
		lawsArr := []any{}
		if arr, ok := laws.([]any); ok {
			lawsArr = arr
		} else if laws != nil {
			lawsArr = []any{laws}
		}
		lawsRaw, _ := json.Marshal(lawsArr)
		conf, _ := toFloat(m["confidence"])
		quality := strOf(m["anchor_quality"])
		if quality == "" {
			quality = "none"
		}
		it := ItemRow{
			ID: uuid.New(), ReviewID: reviewID, Seq: i,
			Dimension: strOf(m["dimension"]), DimensionLabel: strOf(m["dimension_label"]),
			Item: strOf(m["item"]), Detail: strOf(m["detail"]), Risk: normalizeRisk(m["risk"]),
			Suggestion: strOf(m["suggestion"]), SourceText: strOf(m["source_text"]), ClauseNo: strOf(m["clause_no"]),
			Laws: lawsArr, RevisedText: strOf(m["revised_text"]), Confidence: conf,
			CharStart: toInt(m["char_start"], -1), CharEnd: toInt(m["char_end"], -1), AnchorQuality: quality,
			Disposition: "pending",
		}
		_, err := tx.Exec(ctx, fmt.Sprintf(`INSERT INTO %s.review_items
			(id, review_id, tenant_id, seq, dimension, dimension_label, item, detail, risk, suggestion, source_text, clause_no, laws, revised_text, confidence, char_start, char_end, anchor_quality)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13::jsonb,$14,$15,$16,$17,$18)`, schema),
			it.ID, reviewID, tenantID, it.Seq, it.Dimension, it.DimensionLabel, it.Item, it.Detail, it.Risk,
			it.Suggestion, it.SourceText, it.ClauseNo, string(lawsRaw), it.RevisedText, it.Confidence,
			it.CharStart, it.CharEnd, it.AnchorQuality)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// ListItems returns the items of a review ordered by seq.
func ListItems(ctx context.Context, pool *pgxpool.Pool, schema string, tenantID, reviewID uuid.UUID) ([]ItemRow, error) {
	rows, err := pool.Query(ctx, fmt.Sprintf(`SELECT %s FROM %s.review_items WHERE review_id=$1 AND tenant_id=$2 ORDER BY seq`, itemCols, schema), reviewID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ItemRow{}
	for rows.Next() {
		it, serr := scanItem(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// SetDisposition records a human decision (accepted / rejected / modified / pending) on one item.
func SetDisposition(ctx context.Context, pool *pgxpool.Pool, schema string, tenantID, reviewID, itemID, userID uuid.UUID, disposition, note string) (ItemRow, error) {
	switch disposition {
	case "pending", "accepted", "rejected", "modified":
	default:
		return ItemRow{}, errors.New("无效的处置状态（pending / accepted / rejected / modified）")
	}
	row := pool.QueryRow(ctx, fmt.Sprintf(`UPDATE %s.review_items
		SET disposition=$1, disposition_note=$2, disposition_by=$3, disposition_at=now()
		WHERE id=$4 AND review_id=$5 AND tenant_id=$6
		RETURNING %s`, schema, itemCols), disposition, note, userID, itemID, reviewID, tenantID)
	it, err := scanItem(row)
	if err != nil {
		return ItemRow{}, err
	}
	return it, nil
}

// StatsFromRows returns the risk histogram for persisted item rows.
func StatsFromRows(rows []ItemRow) map[string]int {
	out := map[string]int{"high": 0, "medium": 0, "low": 0, "none": 0, "total": len(rows)}
	for _, it := range rows {
		if _, ok := out[it.Risk]; ok && it.Risk != "total" {
			out[it.Risk]++
		} else {
			out["none"]++
		}
	}
	return out
}

// DimStatusFromRows returns per-dimension counts preserving the manifest order.
func DimStatusFromRows(dims []DimStatus, rows []ItemRow) []DimStatus {
	counts := map[string]int{}
	for _, it := range rows {
		counts[it.Dimension]++
	}
	out := make([]DimStatus, 0, len(dims))
	for _, d := range dims {
		nd := d
		nd.Count = counts[d.Key]
		out = append(out, nd)
	}
	return out
}
