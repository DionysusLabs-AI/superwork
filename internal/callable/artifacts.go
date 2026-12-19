package callable

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"

	"github.com/google/uuid"

	"superwork/internal/objstore"
	"superwork/internal/sandbox"
)

// SaveArtifacts persists code-execution output files to S3 and run_artifacts, returning
// metadata safe to expose to models/UI (no raw bytes).
func SaveArtifacts(rc *RunContext, source string, arts []sandbox.Artifact) []map[string]any {
	out := make([]map[string]any, 0, len(arts))
	if rc == nil || rc.Services == nil || len(arts) == 0 {
		return out
	}
	for _, a := range arts {
		sum := sha256.Sum256(a.Data)
		sha := hex.EncodeToString(sum[:])
		id := uuid.New()
		name := filepath.Base(a.Name)
		if name == "" || name == "." || name == "/" {
			name = "artifact.bin"
		}
		meta := map[string]any{
			"id": id.String(), "name": a.Name, "mime": a.MIME, "size": len(a.Data), "sha256": sha,
			"download": "/api/v1/runs/" + rc.RunID.String() + "/artifacts/" + id.String() + "/download",
		}
		if rc.Services.Obj != nil {
			key := objstore.SafeKey("artifacts", rc.TenantID.String(), rc.RunID.String(), id.String(), name)
			if err := rc.Services.Obj.Put(rc.Ctx, key, a.Data, a.MIME); err == nil && rc.Services.St != nil {
				_, _ = rc.Services.St.Pool.Exec(rc.Ctx, `INSERT INTO run_artifacts(id,tenant_id,run_id,source,name,mime,size,s3_key,sha256) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
					id, rc.TenantID, rc.RunID, source, a.Name, a.MIME, len(a.Data), key, sha)
			} else {
				meta["download"] = ""
			}
		} else {
			meta["download"] = ""
		}
		out = append(out, meta)
	}
	return out
}
