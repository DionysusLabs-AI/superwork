package credential

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/store"
)

type Service struct {
	st  *store.Store
	key []byte
}

func New(st *store.Store, masterKey []byte) *Service { return &Service{st: st, key: masterKey} }

func (s *Service) Encrypt(plaintext string) ([]byte, error) {
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, []byte(plaintext), nil), nil
}

// EncryptString returns base64 ciphertext, used for provider API keys.
func (s *Service) EncryptString(plaintext string) (string, error) {
	b, err := s.Encrypt(plaintext)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

func (s *Service) Decrypt(ciphertext []byte) (string, error) {
	if len(ciphertext) == 0 {
		return "", nil
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	ns := gcm.NonceSize()
	if len(ciphertext) < ns {
		return "", apperr.New(apperr.CodeInternal, "密文损坏")
	}
	plain, err := gcm.Open(nil, ciphertext[:ns], ciphertext[ns:], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (s *Service) DecryptString(ciphertext []byte) string {
	v, err := s.Decrypt(ciphertext)
	if err != nil {
		return ""
	}
	return v
}

type Credential struct {
	ID        uuid.UUID       `json:"id"`
	TenantID  uuid.UUID       `json:"tenant_id"`
	SpaceID   uuid.UUID       `json:"space_id"`
	Name      string          `json:"name"`
	Scope     string          `json:"scope"`
	Kind      string          `json:"kind"`
	RefCount  int             `json:"ref_count"`
	Meta      json.RawMessage `json:"meta"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

func (s *Service) Create(ctx context.Context, tenantID, spaceID uuid.UUID, name, scope, kind, secret string, meta map[string]any) (*Credential, error) {
	if name == "" {
		return nil, apperr.New(apperr.CodeValidation, "凭证名称不能为空")
	}
	if scope != "enterprise_shared" {
		scope = "custom"
	}
	enc, err := s.Encrypt(secret)
	if err != nil {
		return nil, err
	}
	mj, _ := json.Marshal(meta)
	var c Credential
	err = s.st.Pool.QueryRow(ctx, `INSERT INTO credentials(tenant_id,space_id,name,scope,kind,secret_enc,meta) VALUES ($1,$2,$3,$4,$5,$6,$7)
		RETURNING id,tenant_id,space_id,name,scope,kind,ref_count,meta,created_at,updated_at`, tenantID, spaceID, name, scope, kind, enc, mj).
		Scan(&c.ID, &c.TenantID, &c.SpaceID, &c.Name, &c.Scope, &c.Kind, &c.RefCount, &c.Meta, &c.CreatedAt, &c.UpdatedAt)
	return &c, err
}

func (s *Service) List(ctx context.Context, tenantID uuid.UUID) ([]Credential, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT id,tenant_id,space_id,name,scope,kind,ref_count,meta,created_at,updated_at FROM credentials WHERE tenant_id=$1 ORDER BY created_at DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Credential{}
	for rows.Next() {
		var c Credential
		if err := rows.Scan(&c.ID, &c.TenantID, &c.SpaceID, &c.Name, &c.Scope, &c.Kind, &c.RefCount, &c.Meta, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) Secret(ctx context.Context, tenantID, id uuid.UUID) (string, error) {
	var enc []byte
	err := s.st.Pool.QueryRow(ctx, `SELECT secret_enc FROM credentials WHERE id=$1 AND tenant_id=$2`, id, tenantID).Scan(&enc)
	if store.IsNoRows(err) {
		return "", apperr.New(apperr.CodeNotFound, "凭证不存在")
	}
	if err != nil {
		return "", err
	}
	return s.Decrypt(enc)
}

func (s *Service) Delete(ctx context.Context, tenantID, id uuid.UUID) error {
	var refs int
	if err := s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM app_resources WHERE resource_type='credential' AND resource_id=$1`, id).Scan(&refs); err != nil {
		return err
	}
	if refs > 0 {
		return apperr.New(apperr.CodeConflict, "该凭证正在被应用引用，暂无法删除")
	}
	_, err := s.st.Pool.Exec(ctx, `DELETE FROM credentials WHERE id=$1 AND tenant_id=$2`, id, tenantID)
	return err
}
