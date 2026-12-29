package knowledge

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"superwork/internal/apperr"
	"superwork/internal/authz"
)

func (s *Service) Search(ctx context.Context, scope *authz.Scope, req SearchRequest) (*SearchResult, error) {
	t0 := time.Now()
	if strings.TrimSpace(req.Query) == "" {
		return nil, apperr.New(apperr.CodeValidation, "query 不能为空")
	}
	if req.TopK > 50 {
		req.TopK = 50
	}
	// ACL pre-filter: classification + dataset visibility (space/tenant/dept/private)
	// + creator + explicit grants (scope.GrantedByType["dataset"]).
	granted := scope.GrantedByType["dataset"]
	if granted == nil {
		granted = []uuid.UUID{}
	}
	depts := scope.DeptIDs
	if depts == nil {
		depts = []uuid.UUID{}
	}
	q := `SELECT id, COALESCE(embedding_model,''), COALESCE(retrieval_policy,'{}'::jsonb) FROM datasets d
		WHERE d.tenant_id=$1 AND d.enabled AND d.classification <= $2 AND (
			$3 OR d.visibility='tenant' OR d.created_by=$4 OR d.id = ANY($5)
			OR (d.visibility='dept' AND d.owner_dept_id IS NOT NULL AND d.owner_dept_id = ANY($6))
			OR (d.visibility='space' AND (d.shared OR d.space_id = ANY($7)))
		)`
	args := []any{scope.TenantID, scope.ClassificationMax, scope.IsTenantAdmin, scope.UserID, granted, depts, scope.SpaceIDs}
	if len(req.DatasetIDs) > 0 {
		args = append(args, req.DatasetIDs)
		q += fmt.Sprintf(" AND d.id = ANY($%d)", len(args))
	}
	rows, err := s.st.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	var allowed []uuid.UUID
	embedModel := ""
	var policyRaw []byte
	for rows.Next() {
		var id uuid.UUID
		var em string
		var rp []byte
		if err := rows.Scan(&id, &em, &rp); err != nil {
			rows.Close()
			return nil, err
		}
		allowed = append(allowed, id)
		if embedModel == "" && em != "" {
			embedModel = em
		}
		if len(policyRaw) == 0 && len(rp) > 2 {
			policyRaw = append([]byte(nil), rp...)
		}
	}
	rows.Close()
	// Apply the dataset retrieval policy (top_k / mode / hybrid weights / threshold / rerank).
	type rPolicy struct {
		Mode           string  `json:"mode"`
		TopK           int     `json:"top_k"`
		VectorWeight   float64 `json:"vector_weight"`
		KeywordWeight  float64 `json:"keyword_weight"`
		ScoreThreshold float64 `json:"score_threshold"`
		Rerank         bool    `json:"rerank"`
	}
	pol := rPolicy{}
	if len(policyRaw) > 0 {
		_ = json.Unmarshal(policyRaw, &pol)
	}
	if req.TopK <= 0 {
		req.TopK = pol.TopK
	}
	if req.TopK <= 0 {
		req.TopK = 8
	}
	if req.Mode == "" {
		if pol.Mode == "hybrid" || pol.Mode == "vector" || pol.Mode == "keyword" {
			req.Mode = pol.Mode
		} else {
			req.Mode = "hybrid"
		}
	}
	if pol.VectorWeight <= 0 && pol.KeywordWeight <= 0 {
		pol.VectorWeight, pol.KeywordWeight = 0.5, 0.5
	} else if pol.VectorWeight <= 0 {
		pol.VectorWeight = 0.2
	} else if pol.KeywordWeight <= 0 {
		pol.KeywordWeight = 0.2
	}
	useRerank := req.Rerank || pol.Rerank
	result := &SearchResult{Hits: []Citation{}, Mode: req.Mode}
	if len(allowed) == 0 {
		result.LatencyMS = int(time.Since(t0).Milliseconds())
		return result, nil
	}

	rankScores := map[uuid.UUID]float64{}
	const rrfK = 60.0

	if req.Mode == "hybrid" || req.Mode == "keyword" {
		var kwIDs []uuid.UUID
		var kerr error
		if s.chineseFTS {
			kwIDs, kerr = s.keywordSearch(ctx, allowed, req.Query, false)
		} else {
			kwIDs, kerr = s.keywordSearch(ctx, allowed, ftsQueryText(req.Query), true)
		}
		if kerr != nil {
			return nil, kerr
		}
		for i, id := range kwIDs {
			rankScores[id] += pol.KeywordWeight / (rrfK + float64(i+1))
		}
	}

	if req.Mode == "hybrid" || req.Mode == "vector" {
		vecs, modelKey, verr := s.mw.Embed(ctx, scope.TenantID, embedModel, []string{req.Query})
		if verr != nil {
			if req.Mode == "vector" {
				return nil, verr
			}
			result.Degraded = "fulltext_only: " + verr.Error()
		} else {
			vecIDs, verr := s.vectorSearch(ctx, allowed, modelKey, vectorLiteral(vecs[0]))
			if verr != nil {
				return nil, verr
			}
			for i, id := range vecIDs {
				rankScores[id] += pol.VectorWeight / (rrfK + float64(i+1))
			}
		}
	}

	type scored struct {
		id    uuid.UUID
		score float64
	}
	list := make([]scored, 0, len(rankScores))
	for id, sc := range rankScores {
		list = append(list, scored{id, sc})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].score > list[j].score })
	if pol.ScoreThreshold > 0 && len(list) > 0 {
		// Threshold is relative to the top fused score (0..1), dropping weak tail hits.
		maxScore := list[0].score
		kept := list[:0]
		for _, x := range list {
			if maxScore > 0 && x.score/maxScore >= pol.ScoreThreshold {
				kept = append(kept, x)
			}
		}
		list = kept
	}
	if len(list) > 60 {
		list = list[:60]
	}
	ids := make([]uuid.UUID, len(list))
	for i, x := range list {
		ids[i] = x.id
	}
	details, err := s.loadCitations(ctx, ids)
	if err != nil {
		return nil, err
	}
	hits := make([]Citation, 0, len(ids))
	for _, x := range list {
		if c, ok := details[x.id]; ok {
			c.Score = x.score
			hits = append(hits, c)
		}
	}
	if useRerank && len(hits) > 1 {
		docs := make([]string, len(hits))
		for i := range hits {
			docs[i] = hits[i].Quote
		}
		if order, rerr := s.mw.Rerank(ctx, scope.TenantID, "", req.Query, docs); rerr == nil {
			sorted := make([]Citation, 0, len(hits))
			for _, idx := range order {
				if idx >= 0 && idx < len(hits) {
					sorted = append(sorted, hits[idx])
				}
			}
			hits = sorted
		}
	}
	if len(hits) > req.TopK {
		hits = hits[:req.TopK]
	}
	result.Hits = hits
	result.LatencyMS = int(time.Since(t0).Milliseconds())

	hj, _ := json.Marshal(hits)
	filters, _ := json.Marshal(map[string]any{"dataset_ids": req.DatasetIDs, "mode": req.Mode, "rerank": useRerank, "policy": pol})
	_, _ = s.st.Pool.Exec(ctx, `INSERT INTO retrieval_logs(tenant_id,user_id,dataset_ids,query,filters,top_k,hits,latency_ms) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		scope.TenantID, scope.UserID, allowed, req.Query, filters, req.TopK, hj, result.LatencyMS)
	return result, nil
}

func (s *Service) keywordSearch(ctx context.Context, allowed []uuid.UUID, qText string, simple bool) ([]uuid.UUID, error) {
	if simple && qText == "" {
		return nil, nil
	}
	var rows pgx.Rows
	var err error
	if simple {
		rows, err = s.st.Pool.Query(ctx, `
			SELECT c.id FROM chunks c JOIN documents d ON d.id=c.document_id AND d.deleted_at IS NULL
			WHERE d.dataset_id = ANY($1) AND c.enabled AND d.enabled AND d.status='ready' AND c.tsv @@ to_tsquery('simple',$2)
			ORDER BY ts_rank_cd(c.tsv, to_tsquery('simple',$2)) DESC LIMIT 100`, allowed, qText)
	} else {
		rows, err = s.st.Pool.Query(ctx, `
			SELECT c.id FROM chunks c JOIN documents d ON d.id=c.document_id AND d.deleted_at IS NULL
			WHERE d.dataset_id = ANY($1) AND c.enabled AND d.enabled AND d.status='ready' AND c.tsv @@ plainto_tsquery('chinese',$2)
			ORDER BY ts_rank_cd(c.tsv, plainto_tsquery('chinese',$2)) DESC LIMIT 100`, allowed, qText)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Service) vectorSearch(ctx context.Context, allowed []uuid.UUID, modelKey, vec string) ([]uuid.UUID, error) {
	rows, err := s.st.Pool.Query(ctx, `
		SELECT ce.chunk_id FROM chunk_embeddings ce JOIN chunks c ON c.id=ce.chunk_id JOIN documents d ON d.id=c.document_id AND d.deleted_at IS NULL
		WHERE d.dataset_id = ANY($1) AND c.enabled AND d.enabled AND d.status='ready' AND ce.model=$2
		ORDER BY ce.embedding <=> $3::vector LIMIT 100`, allowed, modelKey, vec)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Service) loadCitations(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]Citation, error) {
	out := map[uuid.UUID]Citation{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.st.Pool.Query(ctx, `
		SELECT c.id,c.document_id,COALESCE(c.document_version_id,'00000000-0000-0000-0000-000000000000'::uuid),c.dataset_id,c.text,c.page_from,c.page_to,c.bbox,c.section_path,
			d.filename, COALESCE(dv.version, d.version), d.sha256
		FROM chunks c JOIN documents d ON d.id=c.document_id LEFT JOIN document_versions dv ON dv.id=c.document_version_id
		WHERE c.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c Citation
		var text, section string
		var bbox []byte
		if err := rows.Scan(&c.ChunkID, &c.DocumentID, &c.DocumentVersionID, &c.DatasetID, &text, &c.PageFrom, &c.PageTo, &bbox, &section, &c.Filename, &c.Version, &c.SHA256); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(bbox, &c.BBox)
		c.SectionPath = section
		c.Quote = truncateStr(text, 500)
		out[c.ChunkID] = c
	}
	return out, rows.Err()
}

// ChunkText returns the full text of a chunk for answer assembly.
func (s *Service) ChunkText(ctx context.Context, chunkID uuid.UUID) (string, error) {
	var text string
	err := s.st.Pool.QueryRow(ctx, `SELECT text FROM chunks WHERE id=$1`, chunkID).Scan(&text)
	return text, err
}
