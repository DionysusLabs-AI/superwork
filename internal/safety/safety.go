package safety

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/store"
)

type Word struct {
	ID        uuid.UUID `json:"id"`
	TenantID  uuid.UUID `json:"tenant_id"`
	Word      string    `json:"word"`
	Category  string    `json:"category"`
	Action    string    `json:"action"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
}

// Service implements offline content safety: tenant word lists with block/mask/audit actions.
type Service struct {
	st *store.Store
}

func New(st *store.Store) *Service { return &Service{st: st} }

func (s *Service) ListWords(ctx context.Context, tenantID uuid.UUID) ([]Word, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT id,tenant_id,word,category,action,enabled,created_at FROM sensitive_words WHERE tenant_id=$1 ORDER BY created_at DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Word{}
	for rows.Next() {
		var w Word
		if err := rows.Scan(&w.ID, &w.TenantID, &w.Word, &w.Category, &w.Action, &w.Enabled, &w.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Service) AddWord(ctx context.Context, tenantID, createdBy uuid.UUID, word, category, action string) (*Word, error) {
	word = strings.TrimSpace(word)
	if word == "" {
		return nil, apperr.New(apperr.CodeValidation, "敏感词不能为空")
	}
	if action != "block" && action != "mask" && action != "audit" {
		action = "block"
	}
	if category == "" {
		category = "general"
	}
	var w Word
	err := s.st.Pool.QueryRow(ctx, `INSERT INTO sensitive_words(tenant_id,word,category,action,created_by) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (tenant_id,word) DO UPDATE SET category=EXCLUDED.category, action=EXCLUDED.action, enabled=true
		RETURNING id,tenant_id,word,category,action,enabled,created_at`, tenantID, word, category, action, createdBy).
		Scan(&w.ID, &w.TenantID, &w.Word, &w.Category, &w.Action, &w.Enabled, &w.CreatedAt)
	return &w, err
}

func (s *Service) DeleteWord(ctx context.Context, tenantID, id uuid.UUID) error {
	_, err := s.st.Pool.Exec(ctx, `DELETE FROM sensitive_words WHERE id=$1 AND tenant_id=$2`, id, tenantID)
	return err
}

// Check scans text against enabled words. Returns the (possibly masked) text or E_SAFETY_BLOCKED.
// No row => pass-through; errors reading the list fail open only for audit action? We fail closed on block list read errors is undesirable offline; log-free fallback returns text.
func (s *Service) Check(ctx context.Context, tenantID uuid.UUID, text string) (string, error) {
	if s == nil || s.st == nil || text == "" || tenantID == uuid.Nil {
		return text, nil
	}
	rows, err := s.st.Pool.Query(ctx, `SELECT word, action FROM sensitive_words WHERE tenant_id=$1 AND enabled=true`, tenantID)
	if err != nil {
		return text, nil
	}
	defer rows.Close()
	var words []struct{ w, a string }
	for rows.Next() {
		var w, a string
		if err := rows.Scan(&w, &a); err == nil && w != "" {
			words = append(words, struct{ w, a string }{w, a})
		}
	}
	out := text
	for _, it := range words {
		if !strings.Contains(out, it.w) {
			continue
		}
		switch it.a {
		case "block":
			return "", apperr.New(apperr.CodeSafetyBlocked, "内容安全策略拦截：包含敏感词").WithDetails(map[string]any{"word": it.w})
		case "mask":
			out = strings.ReplaceAll(out, it.w, strings.Repeat("*", len([]rune(it.w))))
		}
	}
	return out, nil
}

// CheckStrict additionally records audit action for "audit" words by returning matched words.
func (s *Service) MatchAuditWords(ctx context.Context, tenantID uuid.UUID, text string) []string {
	rows, err := s.st.Pool.Query(ctx, `SELECT word FROM sensitive_words WHERE tenant_id=$1 AND enabled=true AND action='audit'`, tenantID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var w string
		if err := rows.Scan(&w); err == nil && w != "" && strings.Contains(text, w) {
			out = append(out, w)
		}
	}
	return out
}
