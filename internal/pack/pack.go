package pack

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"superwork/internal/apperr"
	"superwork/internal/registry"
	"superwork/internal/store"
)

type Service struct {
	st  *store.Store
	reg *registry.Service
}

func New(st *store.Store, reg *registry.Service) *Service {
	return &Service{st: st, reg: reg}
}

type Manifest struct {
	ID        string           `yaml:"id" json:"id"`
	Version   string           `yaml:"version" json:"version"`
	Title     string           `yaml:"title" json:"title"`
	License   string           `yaml:"license" json:"license"`
	Requires  ManifestRequires `yaml:"requires" json:"requires"`
	Evals     string           `yaml:"evals" json:"evals"`
	Callables []CallableDecl   `yaml:"callables" json:"callables"`
	Signature string           `yaml:"signature" json:"signature"`
}

type ManifestRequires struct {
	Core          string   `yaml:"core" json:"core"`
	Contracts     []string `yaml:"contracts" json:"contracts"`
	Capabilities  []string `yaml:"capabilities" json:"capabilities"`
	ModelFeatures []string `yaml:"model_features" json:"model_features"`
}

type CallableDecl struct {
	Kind        string         `yaml:"kind" json:"kind"`
	Key         string         `yaml:"key" json:"key"`
	Title       string         `yaml:"title" json:"title"`
	Description string         `yaml:"description" json:"description"`
	Spec        map[string]any `yaml:"spec" json:"spec"`
}

const CoreVersion = "1.0.0"

// checkCoreRange evaluates a simplified range like ">=1.0 <2.0" against CoreVersion.
func checkCoreRange(rng string) error {
	rng = strings.TrimSpace(rng)
	if rng == "" {
		return nil
	}
	major := strings.Split(CoreVersion, ".")[0]
	parts := strings.Fields(rng)
	if len(parts) == 0 {
		return nil
	}
	for _, p := range parts {
		switch {
		case strings.HasPrefix(p, ">="):
			if CoreVersion < p[2:] {
				return fmt.Errorf("core %s 不满足 %s", CoreVersion, rng)
			}
		case strings.HasPrefix(p, "<"):
			upper := p[1:]
			maj := strings.Split(upper, ".")[0]
			if major >= maj {
				return fmt.Errorf("core %s 不满足 %s", CoreVersion, rng)
			}
		}
	}
	return nil
}

func verifySignature(manifestText string, sig string) error {
	sig = strings.TrimPrefix(strings.TrimSpace(sig), "ed25519:")
	pubB64 := strings.TrimSpace(os.Getenv("SUPERWORK_PACK_PUBKEY"))
	if sig == "" {
		if strings.EqualFold(os.Getenv("SUPERWORK_REQUIRE_PACK_SIGNATURE"), "true") {
			return apperr.New(apperr.CodePackSignature, "场景包缺少签名")
		}
		return nil
	}
	if pubB64 == "" {
		// signature present but no public key configured: cannot verify -> reject if require, else accept dev-signed
		if strings.EqualFold(os.Getenv("SUPERWORK_REQUIRE_PACK_SIGNATURE"), "true") {
			return apperr.New(apperr.CodePackSignature, "未配置场景包公钥，无法验证签名")
		}
		return nil
	}
	pub, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return apperr.New(apperr.CodePackSignature, "场景包公钥非法")
	}
	sigBytes, err := base64.StdEncoding.DecodeString(sig)
	if err != nil {
		return apperr.New(apperr.CodePackSignature, "签名编码非法")
	}
	sum := sha256.Sum256([]byte(manifestText))
	if !ed25519.Verify(ed25519.PublicKey(pub), sum[:], sigBytes) {
		return apperr.New(apperr.CodePackSignature, "场景包签名校验失败")
	}
	return nil
}

type InstallResult struct {
	PackID    uuid.UUID `json:"pack_id"`
	Key       string    `json:"key"`
	Version   string    `json:"version"`
	Callables []string  `json:"callables"`
	Rolled    bool      `json:"rolled_back,omitempty"`
}

// Install parses manifest YAML, validates requirements/signature and imports callables.
func (s *Service) Install(ctx context.Context, tenantID uuid.UUID, manifestYAML string, files map[string]string, signature string, upgrade bool) (*InstallResult, error) {
	var m Manifest
	if err := yaml.Unmarshal([]byte(manifestYAML), &m); err != nil {
		return nil, apperr.New(apperr.CodeValidation, "pack.yaml 解析失败: "+err.Error())
	}
	if m.ID == "" || m.Version == "" {
		return nil, apperr.New(apperr.CodeValidation, "manifest 需要 id 与 version")
	}
	if signature == "" {
		signature = m.Signature
	}
	if err := verifySignature(manifestYAML, signature); err != nil {
		return nil, err
	}
	if err := checkCoreRange(m.Requires.Core); err != nil {
		return nil, apperr.New(apperr.CodePackRequires, err.Error())
	}
	if len(m.Callables) == 0 {
		// callables may be provided via manifest.callables already; nothing else to import
	}
	var existingID uuid.UUID
	var existingManifest, existingFiles []byte
	var existingVersion string
	err := s.st.Pool.QueryRow(ctx, `SELECT id,version,manifest,files FROM packs WHERE tenant_id=$1 AND key=$2`, tenantID, m.ID).Scan(&existingID, &existingVersion, &existingManifest, &existingFiles)
	hasExisting := err == nil
	if hasExisting && !upgrade {
		return nil, apperr.New(apperr.CodeConflict, "场景包已安装，请使用升级接口")
	}
	if !hasExisting && upgrade {
		return nil, apperr.New(apperr.CodeNotFound, "场景包尚未安装")
	}
	// import callables into the tenant's default space so non-admin builders can invoke them
	var spaceID uuid.UUID
	_ = s.st.Pool.QueryRow(ctx, `SELECT id FROM spaces WHERE tenant_id=$1 ORDER BY created_at LIMIT 1`, tenantID).Scan(&spaceID)
	var imported []string
	for _, cd := range m.Callables {
		if cd.Kind == "" || cd.Key == "" {
			continue
		}
		c, _, cerr := s.reg.Create(ctx, tenantID, spaceID, cd.Kind, cd.Key, cd.Title, cd.Description, cd.Spec, true)
		if cerr != nil {
			return nil, fmt.Errorf("导入 %s %s 失败: %w", cd.Kind, cd.Key, cerr)
		}
		imported = append(imported, c.Ref)
	}
	mj, _ := json.Marshal(m)
	fj, _ := json.Marshal(files)
	if fj == nil || string(fj) == "null" {
		fj = []byte("{}")
	}
	if hasExisting {
		// preserve history for rollback
		var oldFiles map[string]any
		_ = json.Unmarshal(existingFiles, &oldFiles)
		if oldFiles == nil {
			oldFiles = map[string]any{}
		}
		oldFiles["_previous"] = map[string]any{"version": existingVersion, "manifest": json.RawMessage(existingManifest), "files": json.RawMessage(existingFiles)}
		fj, _ = json.Marshal(oldFiles)
		_, err = s.st.Pool.Exec(ctx, `UPDATE packs SET version=$1,title=$2,manifest=$3,files=$4,signature=$5,status='installed',updated_at=now() WHERE id=$6`, m.Version, m.Title, mj, fj, signature, existingID)
		if err != nil {
			return nil, err
		}
		return &InstallResult{PackID: existingID, Key: m.ID, Version: m.Version, Callables: imported}, nil
	}
	var id uuid.UUID
	err = s.st.Pool.QueryRow(ctx, `INSERT INTO packs(tenant_id,key,version,title,manifest,files,signature) VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
		tenantID, m.ID, m.Version, m.Title, mj, fj, signature).Scan(&id)
	if err != nil {
		return nil, err
	}
	return &InstallResult{PackID: id, Key: m.ID, Version: m.Version, Callables: imported}, nil
}

// Rollback restores the previous version saved during upgrade.
func (s *Service) Rollback(ctx context.Context, tenantID uuid.UUID, key string) (*InstallResult, error) {
	var id uuid.UUID
	var version string
	var filesRaw, manifestRaw []byte
	err := s.st.Pool.QueryRow(ctx, `SELECT id,version,files,manifest FROM packs WHERE tenant_id=$1 AND key=$2`, tenantID, key).Scan(&id, &version, &filesRaw, &manifestRaw)
	if store.IsNoRows(err) {
		return nil, apperr.New(apperr.CodeNotFound, "场景包未安装")
	}
	if err != nil {
		return nil, err
	}
	var files map[string]any
	_ = json.Unmarshal(filesRaw, &files)
	prev, ok := files["_previous"].(map[string]any)
	if !ok {
		return nil, apperr.New(apperr.CodeConflict, "没有可回滚的历史版本")
	}
	prevVersion, _ := prev["version"].(string)
	prevManifestRaw, _ := json.Marshal(prev["manifest"])
	prevFilesRaw, _ := json.Marshal(prev["files"])
	var pm Manifest
	_ = json.Unmarshal(prevManifestRaw, &pm)
	var spaceID uuid.UUID
	_ = s.st.Pool.QueryRow(ctx, `SELECT id FROM spaces WHERE tenant_id=$1 ORDER BY created_at LIMIT 1`, tenantID).Scan(&spaceID)
	var imported []string
	for _, cd := range pm.Callables {
		if c, _, cerr := s.reg.Create(ctx, tenantID, spaceID, cd.Kind, cd.Key, cd.Title, cd.Description, cd.Spec, true); cerr == nil {
			imported = append(imported, c.Ref)
		}
	}
	_, err = s.st.Pool.Exec(ctx, `UPDATE packs SET version=$1,title=$2,manifest=$3,files=$4,status='rolled_back',updated_at=now() WHERE id=$5`, prevVersion, pm.Title, prevManifestRaw, prevFilesRaw, id)
	if err != nil {
		return nil, err
	}
	return &InstallResult{PackID: id, Key: key, Version: prevVersion, Callables: imported, Rolled: true}, nil
}

func (s *Service) List(ctx context.Context, tenantID uuid.UUID) ([]map[string]any, error) {
	rows, err := s.st.Pool.Query(ctx, `SELECT id,key,version,title,manifest,signature,status,installed_at,updated_at FROM packs WHERE tenant_id=$1 ORDER BY updated_at DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var key, version, title, sig, status string
		var manifest []byte
		var inst, upd time.Time
		if err := rows.Scan(&id, &key, &version, &title, &manifest, &sig, &status, &inst, &upd); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "key": key, "version": version, "title": title, "manifest": json.RawMessage(manifest), "signed": sig != "", "status": status, "installed_at": inst, "updated_at": upd})
	}
	return out, rows.Err()
}
