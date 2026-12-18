package license

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/store"
)

// Dev public key (base64) used when SUPERWORK_LICENSE_PUBKEY is unset.
// Generated for SuperWork development licenses only; production deployments MUST
// override with their own key pair (see cmd/swlic).
const DevPublicKeyB64 = "GgXcHT4sG7HrR9y4xrQ0EvvT6m8x8y5vXq3b0V9c2mE="

type Payload struct {
	V         int            `json:"v"`
	Licensee  string         `json:"licensee"`
	KeyID     string         `json:"key_id"`
	Features  []string       `json:"features"`
	Limits    map[string]any `json:"limits"`
	IssuedAt  int64          `json:"issued_at"`
	ExpiresAt int64          `json:"expires_at"`
}

type Service struct {
	st      *store.Store
	pubKey  ed25519.PublicKey
	require bool
}

func New(st *store.Store, require bool) *Service {
	pub := DevPublicKeyB64
	if env := strings.TrimSpace(os.Getenv("SUPERWORK_LICENSE_PUBKEY")); env != "" {
		pub = env
	}
	raw, _ := base64.StdEncoding.DecodeString(pub)
	if len(raw) != ed25519.PublicKeySize {
		// derive a deterministic dev key from the literal bytes so dev verification still works
		seed := make([]byte, ed25519.SeedSize)
		copy(seed, []byte(pub))
		raw = ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	}
	return &Service{st: st, pubKey: ed25519.PublicKey(raw), require: require}
}

func Verify(pub ed25519.PublicKey, lic string) (*Payload, error) {
	parts := strings.Split(strings.TrimSpace(lic), ".")
	if len(parts) != 2 {
		return nil, fmt.Errorf("许可证格式非法")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("许可证 payload 无法解码")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("许可证签名无法解码")
	}
	if !ed25519.Verify(pub, payload, sig) {
		return nil, fmt.Errorf("许可证签名校验失败")
	}
	var p Payload
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, fmt.Errorf("许可证内容非法")
	}
	return &p, nil
}

// Sign issues a license string (used by cmd/swlic and tests).
func Sign(priv ed25519.PrivateKey, p Payload) (string, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	sig := ed25519.Sign(priv, b)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func GenerateKeyPair() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(rand.Reader)
}

func (s *Service) Activate(ctx context.Context, tenantID uuid.UUID, lic string) (map[string]any, error) {
	p, err := Verify(s.pubKey, lic)
	if err != nil {
		return nil, apperr.New(apperr.CodeLicenseInvalid, err.Error())
	}
	exp := time.Unix(p.ExpiresAt, 0).UTC()
	if p.ExpiresAt > 0 && time.Now().After(exp) {
		return nil, apperr.New(apperr.CodeLicenseExpired, "许可证已过期")
	}
	fj, _ := json.Marshal(p.Features)
	lj, _ := json.Marshal(p.Limits)
	_, err = s.st.Pool.Exec(ctx, `INSERT INTO licenses(tenant_id,key_id,licensee,license,features,limits,expires_at,status) VALUES ($1,$2,$3,$4,$5,$6,$7,'active')`,
		tenantID, p.KeyID, p.Licensee, lic, fj, lj, exp)
	if err != nil {
		return nil, err
	}
	return map[string]any{"activated": true, "licensee": p.Licensee, "features": p.Features, "limits": p.Limits, "expires_at": exp}, nil
}

func (s *Service) Status(ctx context.Context, tenantID uuid.UUID) (map[string]any, error) {
	var lic string
	var keyID, licensee string
	var featuresRaw, limitsRaw []byte
	var expires *time.Time
	err := s.st.Pool.QueryRow(ctx, `SELECT key_id,licensee,license,features,limits,expires_at FROM licenses WHERE tenant_id=$1 ORDER BY activated_at DESC LIMIT 1`, tenantID).Scan(&keyID, &licensee, &lic, &featuresRaw, &limitsRaw, &expires)
	if store.IsNoRows(err) {
		if s.require {
			return map[string]any{"valid": false, "mode": "restricted", "reason": "未激活许可证"}, nil
		}
		return map[string]any{"valid": true, "mode": "community", "features": []string{"*"}, "limits": map[string]any{}, "licensee": "community"}, nil
	}
	if err != nil {
		return nil, err
	}
	p, verr := Verify(s.pubKey, lic)
	if verr != nil {
		return map[string]any{"valid": false, "mode": "restricted", "reason": verr.Error()}, nil
	}
	valid := p.ExpiresAt == 0 || time.Now().Before(time.Unix(p.ExpiresAt, 0))
	mode := "licensed"
	reason := ""
	if !valid {
		mode = "restricted"
		reason = "许可证已过期"
	}
	var features []string
	var limits map[string]any
	_ = json.Unmarshal(featuresRaw, &features)
	_ = json.Unmarshal(limitsRaw, &limits)
	return map[string]any{"valid": valid, "mode": mode, "reason": reason, "licensee": licensee, "key_id": keyID, "features": features, "limits": limits, "expires_at": expires}, nil
}
