package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"superwork/internal/apperr"
	"superwork/internal/approval"
	"superwork/internal/audit"
	"superwork/internal/identity"
	"superwork/internal/modelgw"
	"superwork/internal/objstore"
	"superwork/internal/sandbox"
)

// ---------- approvals: shared helper + batch ----------

func (a *API) decideApprovalByID(ctx context.Context, p *identity.Principal, id uuid.UUID, approve bool, comment string) (*approval.Approval, any, error) {
	ap, err := a.appr.Get(ctx, p.TenantID, id)
	if err != nil {
		return nil, nil, err
	}
	if ap.Status != "pending" {
		return nil, nil, apperr.New(apperr.CodeConflict, "审批已处理: "+ap.Status)
	}
	if ap.RunID != nil {
		if r, rerr := a.runs.GetRun(ctx, p.TenantID, *ap.RunID); rerr == nil {
			if err := a.auth.OnSpace(ctx, p, r.SpaceID, true); err != nil {
				// Tenant may allow members to approve write operations of their own runs
				// (member_self_approve, default off).
				allowedSelf := false
				if ap.Kind == "tool_write" && r.UserID == p.UserID {
					if feat, ferr := a.caps.TenantFeatures(ctx, p.TenantID); ferr == nil && feat.MemberSelfApprove {
						allowedSelf = true
					}
				}
				if !allowedSelf {
					return nil, nil, err
				}
			}
		}
	}
	var payload map[string]any
	_ = json.Unmarshal(ap.Payload, &payload)
	var result any
	updated, err := a.appr.Decide(ctx, p.TenantID, id, p.UserID, approve, comment)
	if err != nil {
		return nil, nil, err
	}
	switch ap.Kind {
	case "tool_write":
		a.runs.HandleApprovalDecision(ctx, updated)
		if updated.RunID != nil {
			result, _ = a.runs.GetRun(ctx, p.TenantID, *updated.RunID)
		}
	case "app_publish":
		if approve {
			appID, _ := uuid.Parse(fmt.Sprint(payload["app_id"]))
			if appID == uuid.Nil {
				return nil, nil, apperr.New(apperr.CodeValidation, "审批载荷缺少 app_id")
			}
			app, perr := a.apps.PublishNow(ctx, p.TenantID, appID, p.UserID, &updated.ID)
			if perr != nil {
				return updated, nil, perr
			}
			result = app
		}
	case "app_archive":
		if approve {
			appID, _ := uuid.Parse(fmt.Sprint(payload["app_id"]))
			if appID != uuid.Nil {
				app, perr := a.apps.ArchiveNow(ctx, p.TenantID, appID, p.UserID, &updated.ID)
				if perr != nil {
					return updated, nil, perr
				}
				result = app
			}
		}
	}
	return updated, result, nil
}

func (a *API) handleBatchDecideApprovals(c *gin.Context) {
	var in struct {
		IDs     []uuid.UUID `json:"ids"`
		Approve bool        `json:"approve"`
		Comment string      `json:"comment"`
	}
	if !bind(c, &in) {
		return
	}
	if len(in.IDs) == 0 {
		a.fail(c, apperr.New(apperr.CodeValidation, "ids 不能为空"))
		return
	}
	if len(in.IDs) > 100 {
		a.fail(c, apperr.New(apperr.CodeValidation, "单次批量审批最多 100 条"))
		return
	}
	p := principal(c)
	results := make([]map[string]any, 0, len(in.IDs))
	succeeded := 0
	for _, id := range in.IDs {
		_, _, err := a.decideApprovalByID(c.Request.Context(), p, id, in.Approve, in.Comment)
		if err != nil {
			results = append(results, map[string]any{"id": id, "ok": false, "error": err.Error()})
			continue
		}
		succeeded++
		results = append(results, map[string]any{"id": id, "ok": true})
	}
	a.audit(c, "approval.batch_decide", "approval", "", "ok", map[string]any{"count": len(in.IDs), "succeeded": succeeded, "approve": in.Approve})
	c.JSON(200, gin.H{"total": len(in.IDs), "succeeded": succeeded, "results": results})
}

// ---------- content safety ----------

func (a *API) handleListSafetyWords(c *gin.Context) {
	words, err := a.safety.ListWords(c.Request.Context(), principal(c).TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	okList(c, words)
}

func (a *API) handleAddSafetyWord(c *gin.Context) {
	var in struct {
		Word     string `json:"word"`
		Category string `json:"category"`
		Action   string `json:"action"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	w, err := a.safety.AddWord(c.Request.Context(), p.TenantID, p.UserID, in.Word, in.Category, in.Action)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "safety.word.add", "sensitive_word", w.ID.String(), "ok", map[string]any{"word": w.Word, "action": w.Action})
	c.JSON(201, w)
}

func (a *API) handleDeleteSafetyWord(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	if err := a.safety.DeleteWord(c.Request.Context(), p.TenantID, id); err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleSafetyCheck(c *gin.Context) {
	var in struct {
		Text string `json:"text"`
	}
	if !bind(c, &in) {
		return
	}
	out, err := a.safety.Check(c.Request.Context(), principal(c).TenantID, in.Text)
	if err != nil {
		ae := err.(*apperr.E)
		c.JSON(200, gin.H{"allowed": false, "code": ae.Code, "message": ae.Message, "masked": ""})
		return
	}
	c.JSON(200, gin.H{"allowed": true, "masked": out})
}

// ---------- RBAC roles ----------

func (a *API) handleListRoles(c *gin.Context) {
	rows, err := a.st.Pool.Query(c.Request.Context(), `SELECT r.role, r.description, COALESCE(p.resource,''), COALESCE(p.action,'')
		FROM roles r LEFT JOIN role_permissions p ON p.role=r.role ORDER BY r.role, p.resource, p.action`)
	if err != nil {
		a.fail(c, err)
		return
	}
	defer rows.Close()
	type roleInfo struct {
		Role        string              `json:"role"`
		Description string              `json:"description"`
		Permissions []map[string]string `json:"permissions"`
	}
	m := map[string]*roleInfo{}
	var order []string
	for rows.Next() {
		var role, desc, res, act string
		if err := rows.Scan(&role, &desc, &res, &act); err != nil {
			continue
		}
		if m[role] == nil {
			m[role] = &roleInfo{Role: role, Description: desc, Permissions: []map[string]string{}}
			order = append(order, role)
		}
		if res != "" {
			m[role].Permissions = append(m[role].Permissions, map[string]string{"resource": res, "action": act})
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		rank := map[string]int{"owner": 0, "admin": 1, "space_admin": 2, "member": 3, "editor": 4, "viewer": 5}
		ri, ok1 := rank[order[i]]
		rj, ok2 := rank[order[j]]
		if !ok1 {
			ri = 9
		}
		if !ok2 {
			rj = 9
		}
		return ri < rj
	})
	out := []*roleInfo{}
	for _, r := range order {
		out = append(out, m[r])
	}
	okList(c, out)
}

// ---------- API keys ----------

func (a *API) handleListAPIKeys(c *gin.Context) {
	p := principal(c)
	rows, err := a.st.Pool.Query(c.Request.Context(), `SELECT k.id,k.name,k.scopes,k.expires_at,k.last_used_at,k.created_at,u.email
		FROM api_keys k JOIN users u ON u.id=k.user_id WHERE k.tenant_id=$1 ORDER BY k.created_at DESC LIMIT 100`, p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var name, email string
		var scopes []string
		var exp, last *time.Time
		var created time.Time
		if err := rows.Scan(&id, &name, &scopes, &exp, &last, &created, &email); err != nil {
			continue
		}
		out = append(out, map[string]any{"id": id, "name": name, "scopes": scopes, "expires_at": exp, "last_used_at": last, "created_at": created, "user_email": email})
	}
	okList(c, out)
}

func (a *API) handleDeleteAPIKey(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	_, err := a.st.Pool.Exec(c.Request.Context(), `DELETE FROM api_keys WHERE id=$1 AND tenant_id=$2`, id, p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

// ---------- notifications ----------

func (a *API) handleNotifications(c *gin.Context) {
	p := principal(c)
	ctx := c.Request.Context()
	type item struct {
		ID    string    `json:"id"`
		Kind  string    `json:"kind"`
		Level string    `json:"level"`
		Title string    `json:"title"`
		Desc  string    `json:"desc"`
		Time  time.Time `json:"time"`
		Link  string    `json:"link"`
	}
	items := []item{}
	// pending approvals (top 5)
	rows, err := a.st.Pool.Query(ctx, `SELECT id,kind,summary,created_at,run_id FROM approvals WHERE tenant_id=$1 AND status='pending' ORDER BY created_at DESC LIMIT 5`, p.TenantID)
	if err == nil {
		for rows.Next() {
			var id uuid.UUID
			var kind, summary string
			var created time.Time
			var runID *uuid.UUID
			if rows.Scan(&id, &kind, &summary, &created, &runID) == nil {
				link := "/approvals"
				if runID != nil {
					link = "/runs/" + runID.String()
				}
				items = append(items, item{ID: "ap-" + id.String(), Kind: "approval", Level: "warn", Title: "待审批：" + summary, Desc: "审批类型 " + kind, Time: created, Link: link})
			}
		}
		rows.Close()
	}
	// firing alerts
	arows, aerr := a.st.Pool.Query(ctx, `SELECT id,message,triggered_at FROM alerts WHERE tenant_id=$1 AND status='firing' ORDER BY triggered_at DESC LIMIT 5`, p.TenantID)
	if aerr == nil {
		for arows.Next() {
			var id uuid.UUID
			var msg string
			var t time.Time
			if arows.Scan(&id, &msg, &t) == nil {
				items = append(items, item{ID: "al-" + id.String(), Kind: "alert", Level: "danger", Title: "告警", Desc: msg, Time: t, Link: "/ops"})
			}
		}
		arows.Close()
	}
	//failed runs last 24h (top 3)
	frows, ferr := a.st.Pool.Query(ctx, `SELECT id,root_ref,COALESCE(error->>'message','') ,updated_at FROM runs WHERE tenant_id=$1 AND status='failed' AND updated_at > now() - interval '24 hours' ORDER BY updated_at DESC LIMIT 3`, p.TenantID)
	if ferr == nil {
		for frows.Next() {
			var id uuid.UUID
			var ref, msg string
			var t time.Time
			if frows.Scan(&id, &ref, &msg, &t) == nil {
				items = append(items, item{ID: "run-" + id.String(), Kind: "run", Level: "danger", Title: "运行失败：" + ref, Desc: msg, Time: t, Link: "/runs/" + id.String()})
			}
		}
		frows.Close()
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Time.After(items[j].Time) })
	if len(items) > 12 {
		items = items[:12]
	}
	c.JSON(200, gin.H{"items": items, "count": len(items)})
}

// ---------- audit export / report ----------

func (a *API) handleAuditReport(c *gin.Context) {
	p := principal(c)
	ctx := c.Request.Context()
	if err := a.id.RequireTenantAdmin(ctx, p); err != nil {
		a.fail(c, err)
		return
	}
	rows, err := a.st.Pool.Query(ctx, `SELECT action, result, count(*) FROM audit_logs WHERE tenant_id=$1 AND created_at > now() - interval '30 days' GROUP BY action, result ORDER BY count(*) DESC LIMIT 100`, p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	defer rows.Close()
	// Note: audit_logs is append-only (UPDATE/DELETE blocked); this query is read-only.
	byAction := []map[string]any{}
	for rows.Next() {
		var action, result string
		var cnt int64
		if rows.Scan(&action, &result, &cnt) == nil {
			byAction = append(byAction, map[string]any{"action": action, "result": result, "count": cnt})
		}
	}
	broken, _ := a.aud.VerifyChain(ctx, p.TenantID)
	var total int64
	_ = a.st.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE tenant_id=$1`, p.TenantID).Scan(&total)
	c.JSON(200, gin.H{"period": "30d", "total_logs": total, "by_action": byAction, "chain_ok": broken == 0, "first_broken_id": broken, "generated_at": time.Now().UTC()})
}

func (a *API) handleAuditExport(c *gin.Context) {
	p := principal(c)
	ctx := c.Request.Context()
	if err := a.id.RequireTenantAdmin(ctx, p); err != nil {
		a.fail(c, err)
		return
	}
	q := audit.ListQuery{Action: c.Query("action"), Limit: 5000}
	if s := c.Query("run_id"); s != "" {
		if id, err := uuid.Parse(s); err == nil {
			q.RunID = &id
		}
	}
	entries, err := a.aud.List(ctx, p.TenantID, q)
	if err != nil {
		a.fail(c, err)
		return
	}
	format := c.DefaultQuery("format", "csv")
	if format == "json" {
		payload, _ := json.MarshalIndent(entries, "", "  ")
		c.Header("Content-Disposition", `attachment; filename="superwork-audit-`+time.Now().Format("20060102-150405")+`.json"`)
		c.Data(200, "application/json; charset=utf-8", payload)
		return
	}
	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF") // UTF-8 BOM for Excel
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"id", "time", "actor", "actor_type", "action", "resource", "resource_id", "result", "run_id", "evidence_hash", "prev_hash"})
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		rid := ""
		if e.RunID != nil {
			rid = e.RunID.String()
		}
		_ = w.Write([]string{strconv.FormatInt(e.ID, 10), e.CreatedAt.UTC().Format(time.RFC3339), e.Actor, e.ActorType, e.Action, e.Resource, e.ResourceID, e.Result, rid, e.EvidenceHash, e.PrevHash})
	}
	w.Flush()
	a.audit(c, "audit.export", "audit", "", "ok", map[string]any{"format": "csv", "rows": len(entries)})
	c.Header("Content-Disposition", `attachment; filename="superwork-audit-`+time.Now().Format("20060102-150405")+`.csv"`)
	c.Data(200, "text/csv; charset=utf-8", buf.Bytes())
}

// ---------- drive (文档管理，历史接口路径 /drive 保持不变) ----------

func parseDriveTags(raw string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range strings.Split(raw, ",") {
		t = strings.TrimSpace(t)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func (a *API) handleListDriveFiles(c *gin.Context) {
	p := principal(c)
	scope, err := a.auth.Scope(c.Request.Context(), p)
	if err != nil {
		a.fail(c, err)
		return
	}
	rows, err := a.st.Pool.Query(c.Request.Context(), `
		SELECT f.id,f.filename,f.mime,f.size,f.sha256,f.space_id,f.uploaded_by,f.created_at,f.folder_id,COALESCE(fo.name,''),
		       f.category,f.tags,f.description,f.classification,f.archive_no,f.enabled,f.updated_at,COALESCE(u.email,''),
		       f.visibility,f.owner_dept_id,f.version,
		       (SELECT count(*) FROM documents d WHERE d.drive_file_id=f.id AND d.deleted_at IS NULL) AS kb_refs
		FROM drive_files f
		LEFT JOIN drive_folders fo ON fo.id=f.folder_id
		LEFT JOIN users u ON u.id=f.uploaded_by
		WHERE f.tenant_id=$1
		ORDER BY f.created_at DESC LIMIT 1000`, p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, spaceID uuid.UUID
		var filename, mime, sha, folderName, category, description, archiveNo, uploader string
		var size int64
		var by, folderID *uuid.UUID
		var tags []string
		var classification int
		var enabled bool
		var created, updated time.Time
		var visibility string
		var ownerDept *uuid.UUID
		var version, kbRefs int
		if rows.Scan(&id, &filename, &mime, &size, &sha, &spaceID, &by, &created, &folderID, &folderName,
			&category, &tags, &description, &classification, &archiveNo, &enabled, &updated, &uploader, &visibility, &ownerDept, &version, &kbRefs) == nil {
			if !driveVisible(scope, visibility, ownerDept, by, spaceID, "drive_file", id) || classification > scope.ClassificationMax {
				continue
			}
			if tags == nil {
				tags = []string{}
			}
			out = append(out, map[string]any{
				"id": id, "filename": filename, "mime": mime, "size": size, "sha256": sha, "space_id": spaceID,
				"uploaded_by": by, "uploader": uploader, "created_at": created, "updated_at": updated,
				"folder_id": folderID, "folder_name": folderName, "category": category, "tags": tags,
				"description": description, "classification": classification, "archive_no": archiveNo, "enabled": enabled,
				"visibility": visibility, "owner_dept_id": ownerDept, "version": version, "kb_refs": kbRefs,
			})
		}
	}
	okList(c, out)
}

func (a *API) handleUploadDriveFile(c *gin.Context) {
	p := principal(c)
	if a.obj == nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "对象存储不可用"))
		return
	}
	spaceIDStr := c.PostForm("space_id")
	spaceID := uuid.Nil
	if spaceIDStr != "" {
		if id, err := uuid.Parse(spaceIDStr); err == nil {
			spaceID = id
		}
	}
	if spaceID == uuid.Nil {
		var err error
		spaceID, err = a.defaultSpace(c)
		if err != nil {
			a.fail(c, err)
			return
		}
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, spaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "缺少上传文件字段 file"))
		return
	}
	if fh.Size > 20<<20 {
		a.fail(c, apperr.New(apperr.CodeValidation, "单个文档不超过 20MB"))
		return
	}
	f, err := fh.Open()
	if err != nil {
		a.fail(c, err)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 20<<20))
	if err != nil {
		a.fail(c, err)
		return
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	id := uuid.New()
	key := objstore.SafeKey("drive", p.TenantID.String(), spaceID.String(), id.String(), fh.Filename)
	mime := fh.Header.Get("Content-Type")
	if mime == "" || mime == "application/octet-stream" {
		if m := guessMime(fh.Filename); m != "" {
			mime = m
		}
	}
	if err := a.obj.Put(c.Request.Context(), key, data, mime); err != nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "写入对象存储失败: "+err.Error()))
		return
	}
	var folderID *uuid.UUID
	if fidStr := strings.TrimSpace(c.PostForm("folder_id")); fidStr != "" {
		if fid, ferr := uuid.Parse(fidStr); ferr == nil {
			var fspace uuid.UUID
			if qerr := a.st.Pool.QueryRow(c.Request.Context(), `SELECT space_id FROM drive_folders WHERE id=$1 AND tenant_id=$2`, fid, p.TenantID).Scan(&fspace); qerr == nil && fspace == spaceID {
				folderID = &fid
			}
		}
	}
	category := strings.TrimSpace(c.PostForm("category"))
	description := strings.TrimSpace(c.PostForm("description"))
	archiveNo := strings.TrimSpace(c.PostForm("archive_no"))
	if archiveNo == "" {
		archiveNo = "ARC-" + time.Now().Format("20060102") + "-" + strings.ToUpper(id.String()[:6])
	}
	tags := parseDriveTags(c.PostForm("tags"))
	classification, _ := strconv.Atoi(strings.TrimSpace(c.PostForm("classification")))
	if classification < 0 || classification > 3 {
		classification = 1
	}
	ownerDept := a.userPrimaryDept(c.Request.Context(), p.TenantID, p.UserID)
	visibility := strings.TrimSpace(c.PostForm("visibility"))
	if visibility == "" {
		if ownerDept != nil {
			visibility = "dept"
		} else {
			visibility = "tenant"
		}
	}
	switch visibility {
	case "tenant", "dept", "private", "space":
	default:
		visibility = "tenant"
	}
	if visibility == "dept" && ownerDept == nil {
		visibility = "tenant"
	}
	err = a.st.Tx(c.Request.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(c.Request.Context(), `INSERT INTO drive_files(id,tenant_id,space_id,filename,mime,size,s3_key,sha256,uploaded_by,folder_id,category,tags,description,classification,archive_no,visibility,owner_dept_id,version,enabled) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,1,true)`,
			id, p.TenantID, spaceID, fh.Filename, mime, len(data), key, sha, p.UserID, folderID, category, tags, description, classification, archiveNo, visibility, ownerDept); err != nil {
			return err
		}
		var verID uuid.UUID
		if err := tx.QueryRow(c.Request.Context(), `INSERT INTO drive_file_versions(tenant_id,drive_file_id,version,filename,mime,size,s3_key,sha256,uploaded_by) VALUES ($1,$2,1,$3,$4,$5,$6,$7,$8) RETURNING id`,
			p.TenantID, id, fh.Filename, mime, len(data), key, sha, p.UserID).Scan(&verID); err != nil {
			return err
		}
		_, err := tx.Exec(c.Request.Context(), `UPDATE drive_files SET current_version_id=$2 WHERE id=$1`, id, verID)
		return err
	})
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "drive.upload", "drive_file", id.String(), "ok", map[string]any{"filename": fh.Filename, "size": len(data), "archive_no": archiveNo, "visibility": visibility})
	c.JSON(201, gin.H{"id": id, "filename": fh.Filename, "size": len(data), "mime": mime, "sha256": sha, "space_id": spaceID, "folder_id": folderID, "category": category, "tags": tags, "description": description, "classification": classification, "archive_no": archiveNo, "visibility": visibility, "owner_dept_id": ownerDept, "url": "/api/v1/drive/files/" + id.String() + "/download"})
}

func (a *API) handleDownloadDriveFile(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	var filename, mime, key string
	var spaceID uuid.UUID
	var visibility string
	var ownerDept, uploadedBy *uuid.UUID
	var classification int
	err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT filename,mime,s3_key,space_id,visibility,owner_dept_id,uploaded_by,classification FROM drive_files WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&filename, &mime, &key, &spaceID, &visibility, &ownerDept, &uploadedBy, &classification)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "文档不存在"))
		return
	}
	scope, serr := a.auth.Scope(c.Request.Context(), p)
	if serr != nil {
		a.fail(c, serr)
		return
	}
	if !driveVisible(scope, visibility, ownerDept, uploadedBy, spaceID, "drive_file", id) || classification > scope.ClassificationMax {
		a.fail(c, apperr.New(apperr.CodeAuthzDenied, "无权访问该文档"))
		return
	}
	data, err := a.obj.Get(c.Request.Context(), key)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "读取对象存储失败"))
		return
	}
	c.Header("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(filename))
	if mime == "" {
		mime = "application/octet-stream"
	}
	c.Data(200, mime, data)
}

func (a *API) handleDeleteDriveFile(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	ctx := c.Request.Context()
	var spaceID uuid.UUID
	var uploadedBy *uuid.UUID
	err := a.st.Pool.QueryRow(ctx, `SELECT space_id, uploaded_by FROM drive_files WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&spaceID, &uploadedBy)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "文档不存在"))
		return
	}
	if uploadedBy == nil || *uploadedBy != p.UserID {
		if err := a.auth.OnSpace(ctx, p, spaceID, true); err != nil {
			a.fail(c, err)
			return
		}
	}
	// 被知识库引用时默认拒绝；显式 cascade=true 才级联从知识库移除（软删）
	refRows, err := a.st.Pool.Query(ctx, `SELECT d.id, ds.name FROM documents d JOIN datasets ds ON ds.id=d.dataset_id
		WHERE d.drive_file_id=$1 AND d.deleted_at IS NULL`, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	var refDocIDs []uuid.UUID
	var refDatasets []string
	for refRows.Next() {
		var did uuid.UUID
		var dsName string
		if refRows.Scan(&did, &dsName) == nil {
			refDocIDs = append(refDocIDs, did)
			refDatasets = append(refDatasets, dsName)
		}
	}
	refRows.Close()
	cascade := c.Query("cascade") == "true"
	if len(refDocIDs) > 0 && !cascade {
		a.fail(c, apperr.New(apperr.CodeConflict, "该文档仍被知识库引用，请先从知识库移除，或使用级联删除（同时从知识库移除）").
			WithDetails(map[string]any{"documents": len(refDocIDs), "datasets": refDatasets}))
		return
	}
	keyRows, err := a.st.Pool.Query(ctx, `SELECT s3_key FROM drive_file_versions WHERE drive_file_id=$1`, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	keySet := map[string]bool{}
	for keyRows.Next() {
		var k string
		if keyRows.Scan(&k) == nil && k != "" {
			keySet[k] = true
		}
	}
	keyRows.Close()
	var curKey string
	_ = a.st.Pool.QueryRow(ctx, `SELECT s3_key FROM drive_files WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&curKey)
	if curKey != "" {
		keySet[curKey] = true
	}
	err = a.st.Tx(ctx, func(tx pgx.Tx) error {
		if len(refDocIDs) > 0 {
			if _, err := tx.Exec(ctx, `UPDATE documents SET deleted_at=now(), updated_at=now() WHERE drive_file_id=$1 AND deleted_at IS NULL`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM chunks WHERE document_id = ANY($1)`, refDocIDs); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `DELETE FROM drive_files WHERE id=$1 AND tenant_id=$2`, id, p.TenantID)
		return err
	})
	if err != nil {
		a.fail(c, err)
		return
	}
	if a.obj != nil {
		for k := range keySet {
			_ = a.obj.Delete(ctx, k)
		}
	}
	a.audit(c, "drive.delete", "drive_file", id.String(), "ok", map[string]any{"cascade": cascade, "removed_documents": len(refDocIDs)})
	c.JSON(200, gin.H{"ok": true, "removed_documents": len(refDocIDs)})
}

// ---------- webhook (public) ----------

func (a *API) handleWebhook(c *gin.Context) {
	appKey := c.Param("app")
	triggerID, err := uuid.Parse(c.Param("trigger"))
	if err != nil {
		c.JSON(400, gin.H{"error": apperr.New(apperr.CodeValidation, "非法触发器 ID")})
		return
	}
	body := map[string]any{}
	if c.Request.ContentLength != 0 {
		_ = json.NewDecoder(io.LimitReader(c.Request.Body, 1<<20)).Decode(&body)
	}
	if body == nil {
		body = map[string]any{}
	}
	token := c.GetHeader("X-Trigger-Token")
	if token == "" {
		token = c.Query("token")
	}
	runObj, err := a.runs.TriggerWebhook(c.Request.Context(), appKey, triggerID, token, body)
	if err != nil {
		a.fail(c, err)
		return
	}
	c.JSON(202, gin.H{"run_id": runObj.ID, "status": runObj.Status, "run": runObj})
}

// ---------- prompt optimization (一键优化) ----------

func (a *API) handleOptimizePrompt(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Instruction string `json:"instruction"`
	}
	_ = c.ShouldBindJSON(&in)
	p := principal(c)
	app, err := a.apps.GetApp(c.Request.Context(), p.TenantID, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, app.SpaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	cfg := map[string]any{}
	_ = json.Unmarshal(app.Config, &cfg)
	cur, _ := cfg["prompt"].(string)
	modelKey, _ := cfg["model"].(string)
	goal := strings.TrimSpace(in.Instruction)
	if goal == "" {
		goal = "在保持原意的前提下，使提示词结构更清晰、边界更明确、输出格式更稳定"
	}
	resp, err := a.mw.Chat(c.Request.Context(), p.TenantID, modelKey, modelgw.ChatRequest{Messages: []modelgw.Message{
		{Role: "system", Content: "你是企业级提示词优化专家，只输出优化后的系统提示词正文，不要解释。"},
		{Role: "user", Content: "当前提示词：\n" + cur + "\n\n优化目标：" + goal},
	}})
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "app.optimize_prompt", "app", id.String(), "ok", map[string]any{"model": resp.Model})
	c.JSON(200, gin.H{"prompt": resp.Content, "usage": resp.Usage})
}

// ---------- builtin tools catalog ----------

func (a *API) handleBuiltinTools(c *gin.Context) {
	enabled := a.cfg.EnableBash
	items := sandbox.Catalog()
	c.JSON(200, gin.H{"items": items, "bash_enabled": enabled, "note": "离线版禁用 WebSearch/WebFetch；Write/Edit/Bash 需审批"})
}

var _ = strings.TrimSpace
