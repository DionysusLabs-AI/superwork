package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"superwork/internal/apperr"
	"superwork/internal/jobs"
	"superwork/internal/objstore"
)

// ---------- 文档管理：目录树、元数据、版本、预览 ----------

func (a *API) handleListDriveFolders(c *gin.Context) {
	p := principal(c)
	scope, err := a.auth.Scope(c.Request.Context(), p)
	if err != nil {
		a.fail(c, err)
		return
	}
	rows, err := a.st.Pool.Query(c.Request.Context(), `
		SELECT fo.id,fo.space_id,fo.parent_id,fo.name,fo.description,fo.category,fo.created_at,
		       (SELECT count(*) FROM drive_files f WHERE f.folder_id=fo.id) AS file_count, fo.visibility, fo.owner_dept_id, fo.created_by
		FROM drive_folders fo
		WHERE fo.tenant_id=$1
		ORDER BY fo.created_at`, p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, spaceID uuid.UUID
		var parentID *uuid.UUID
		var name, desc, category string
		var created time.Time
		var cnt int
		var visibility string
		var ownerDept, createdBy *uuid.UUID
		if rows.Scan(&id, &spaceID, &parentID, &name, &desc, &category, &created, &cnt, &visibility, &ownerDept, &createdBy) == nil {
			if !driveVisible(scope, visibility, ownerDept, createdBy, spaceID, "drive_folder", id) {
				continue
			}
			out = append(out, map[string]any{"id": id, "space_id": spaceID, "parent_id": parentID, "name": name, "description": desc, "category": category, "file_count": cnt, "created_at": created, "visibility": visibility, "owner_dept_id": ownerDept})
		}
	}
	okList(c, out)
}

func (a *API) handleCreateDriveFolder(c *gin.Context) {
	var in struct {
		Name        string `json:"name"`
		ParentID    string `json:"parent_id"`
		SpaceID     string `json:"space_id"`
		Category    string `json:"category"`
		Description string `json:"description"`
	}
	if !bind(c, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		a.fail(c, apperr.New(apperr.CodeValidation, "目录名称不能为空"))
		return
	}
	p := principal(c)
	spaceID := uuid.Nil
	if strings.TrimSpace(in.SpaceID) != "" {
		if id, err := uuid.Parse(in.SpaceID); err == nil {
			spaceID = id
		}
	}
	var parentID *uuid.UUID
	if strings.TrimSpace(in.ParentID) != "" {
		pid, err := uuid.Parse(in.ParentID)
		if err != nil {
			a.fail(c, apperr.New(apperr.CodeValidation, "parent_id 非法"))
			return
		}
		var pspace uuid.UUID
		if err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT space_id FROM drive_folders WHERE id=$1 AND tenant_id=$2`, pid, p.TenantID).Scan(&pspace); err != nil {
			a.fail(c, apperr.New(apperr.CodeNotFound, "上级目录不存在"))
			return
		}
		parentID = &pid
		if spaceID == uuid.Nil {
			spaceID = pspace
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
	var id uuid.UUID
	if err := a.st.Pool.QueryRow(c.Request.Context(), `INSERT INTO drive_folders(tenant_id,space_id,parent_id,name,description,category,created_by) VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
		p.TenantID, spaceID, parentID, name, strings.TrimSpace(in.Description), strings.TrimSpace(in.Category), p.UserID).Scan(&id); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "drive.folder.create", "drive_folder", id.String(), "ok", map[string]any{"name": name})
	c.JSON(201, gin.H{"id": id, "name": name, "parent_id": parentID, "space_id": spaceID, "category": in.Category, "description": in.Description})
}

func (a *API) handleUpdateDriveFolder(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Name        *string `json:"name"`
		Category    *string `json:"category"`
		Description *string `json:"description"`
		ParentID    *string `json:"parent_id"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	var spaceID uuid.UUID
	var name, desc, category string
	var parentID *uuid.UUID
	err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT space_id,name,description,category,parent_id FROM drive_folders WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&spaceID, &name, &desc, &category, &parentID)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "目录不存在"))
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, spaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		name = strings.TrimSpace(*in.Name)
	}
	if in.Category != nil {
		category = strings.TrimSpace(*in.Category)
	}
	if in.Description != nil {
		desc = strings.TrimSpace(*in.Description)
	}
	if in.ParentID != nil {
		s := strings.TrimSpace(*in.ParentID)
		if s == "" {
			parentID = nil
		} else {
			pid, perr := uuid.Parse(s)
			if perr != nil || pid == id {
				a.fail(c, apperr.New(apperr.CodeValidation, "上级目录非法"))
				return
			}
			var pspace uuid.UUID
			if qerr := a.st.Pool.QueryRow(c.Request.Context(), `SELECT space_id FROM drive_folders WHERE id=$1 AND tenant_id=$2`, pid, p.TenantID).Scan(&pspace); qerr != nil || pspace != spaceID {
				a.fail(c, apperr.New(apperr.CodeValidation, "上级目录不存在或不在同一空间"))
				return
			}
			parentID = &pid
		}
	}
	if _, err := a.st.Pool.Exec(c.Request.Context(), `UPDATE drive_folders SET name=$2, category=$3, description=$4, parent_id=$5, updated_at=now() WHERE id=$1`, id, name, category, desc, parentID); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "drive.folder.update", "drive_folder", id.String(), "ok", nil)
	c.JSON(200, gin.H{"id": id, "name": name, "category": category, "description": desc, "parent_id": parentID})
}

func (a *API) handleDeleteDriveFolder(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	var spaceID uuid.UUID
	if err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT space_id FROM drive_folders WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&spaceID); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "目录不存在"))
		return
	}
	if err := a.auth.OnSpace(c.Request.Context(), p, spaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	if _, err := a.st.Pool.Exec(c.Request.Context(), `DELETE FROM drive_folders WHERE id=$1 AND tenant_id=$2`, id, p.TenantID); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "drive.folder.delete", "drive_folder", id.String(), "ok", nil)
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleUpdateDriveFile(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		FolderID       *string   `json:"folder_id"`
		Category       *string   `json:"category"`
		Tags           *[]string `json:"tags"`
		Description    *string   `json:"description"`
		Classification *int      `json:"classification"`
		ArchiveNo      *string   `json:"archive_no"`
		Enabled        *bool     `json:"enabled"`
		Visibility     *string   `json:"visibility"`
		OwnerDeptID    *string   `json:"owner_dept_id"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	var spaceID uuid.UUID
	var folderID *uuid.UUID
	var category, description, archiveNo string
	var tags []string
	var classification int
	var enabled bool
	var visibility string
	var ownerDept, uploadedBy *uuid.UUID
	var version int
	err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT space_id,folder_id,category,tags,description,classification,archive_no,enabled,visibility,owner_dept_id,uploaded_by,version FROM drive_files WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).
		Scan(&spaceID, &folderID, &category, &tags, &description, &classification, &archiveNo, &enabled, &visibility, &ownerDept, &uploadedBy, &version)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "文档不存在"))
		return
	}
	if uploadedBy == nil || *uploadedBy != p.UserID {
		if err := a.auth.OnSpace(c.Request.Context(), p, spaceID, true); err != nil {
			a.fail(c, err)
			return
		}
	}
	if in.Visibility != nil {
		switch strings.TrimSpace(*in.Visibility) {
		case "tenant", "dept", "private", "space":
			visibility = strings.TrimSpace(*in.Visibility)
		}
	}
	if in.OwnerDeptID != nil {
		if strings.TrimSpace(*in.OwnerDeptID) == "" {
			ownerDept = nil
		} else if did, derr := uuid.Parse(strings.TrimSpace(*in.OwnerDeptID)); derr == nil {
			ownerDept = &did
		}
	}
	if visibility == "dept" && ownerDept == nil {
		ownerDept = a.userPrimaryDept(c.Request.Context(), p.TenantID, p.UserID)
		if ownerDept == nil {
			visibility = "tenant"
		}
	}
	if in.FolderID != nil {
		s := strings.TrimSpace(*in.FolderID)
		if s == "" {
			folderID = nil
		} else {
			fid, perr := uuid.Parse(s)
			if perr != nil {
				a.fail(c, apperr.New(apperr.CodeValidation, "folder_id 非法"))
				return
			}
			var fspace uuid.UUID
			if qerr := a.st.Pool.QueryRow(c.Request.Context(), `SELECT space_id FROM drive_folders WHERE id=$1 AND tenant_id=$2`, fid, p.TenantID).Scan(&fspace); qerr != nil || fspace != spaceID {
				a.fail(c, apperr.New(apperr.CodeValidation, "目标目录不存在或不在同一空间"))
				return
			}
			folderID = &fid
		}
	}
	if in.Category != nil {
		category = strings.TrimSpace(*in.Category)
	}
	if in.Tags != nil {
		tags = []string{}
		for _, t := range *in.Tags {
			if t = strings.TrimSpace(t); t != "" {
				tags = append(tags, t)
			}
		}
	}
	if in.Description != nil {
		description = strings.TrimSpace(*in.Description)
	}
	if in.Classification != nil && *in.Classification >= 0 && *in.Classification <= 3 {
		classification = *in.Classification
	}
	if in.ArchiveNo != nil && strings.TrimSpace(*in.ArchiveNo) != "" {
		archiveNo = strings.TrimSpace(*in.ArchiveNo)
	}
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if _, err := a.st.Pool.Exec(c.Request.Context(), `UPDATE drive_files SET folder_id=$2, category=$3, tags=$4, description=$5, classification=$6, archive_no=$7, enabled=$8, visibility=$9, owner_dept_id=$10, updated_at=now() WHERE id=$1`,
		id, folderID, category, tags, description, classification, archiveNo, enabled, visibility, ownerDept); err != nil {
		a.fail(c, err)
		return
	}
	// 联动知识库：档案停用/启用同步到关联文档；密级上调超过知识库密级时自动停用关联文档
	ctx := c.Request.Context()
	var disabledByCls int64
	if tag, derr := a.st.Pool.Exec(ctx, `UPDATE documents d SET enabled=false, updated_at=now()
		FROM datasets ds WHERE ds.id=d.dataset_id AND d.drive_file_id=$1 AND d.deleted_at IS NULL
		  AND d.enabled AND ds.classification < $2`, id, classification); derr == nil {
		disabledByCls = tag.RowsAffected()
	}
	if _, lerr := a.st.Pool.Exec(ctx, `UPDATE documents d SET enabled=($2 AND ds.classification >= $3), updated_at=now()
		FROM datasets ds WHERE ds.id=d.dataset_id AND d.drive_file_id=$1 AND d.deleted_at IS NULL
		  AND d.enabled <> ($2 AND ds.classification >= $3)`, id, enabled, classification); lerr != nil {
		a.fail(c, lerr)
		return
	}
	var linkedDocs int
	_ = a.st.Pool.QueryRow(ctx, `SELECT count(*) FROM documents WHERE drive_file_id=$1 AND deleted_at IS NULL`, id).Scan(&linkedDocs)
	a.audit(c, "drive.file.update", "drive_file", id.String(), "ok", map[string]any{"visibility": visibility, "enabled": enabled, "classification": classification, "documents_disabled": disabledByCls})
	c.JSON(200, gin.H{"id": id, "folder_id": folderID, "category": category, "tags": tags, "description": description, "classification": classification, "archive_no": archiveNo, "enabled": enabled, "visibility": visibility, "owner_dept_id": ownerDept, "version": version, "linked_documents": linkedDocs, "documents_disabled": disabledByCls})
}

// handlePreviewDriveFile extracts a text preview of an archived file (docengine for docs, direct for text).
func (a *API) handlePreviewDriveFile(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	ctx := c.Request.Context()
	var filename, mime, key string
	var spaceID uuid.UUID
	var size int64
	var visibility string
	var ownerDept, uploadedBy *uuid.UUID
	var classification int
	if err := a.st.Pool.QueryRow(ctx, `SELECT filename,mime,s3_key,space_id,size,visibility,owner_dept_id,uploaded_by,classification FROM drive_files WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&filename, &mime, &key, &spaceID, &size, &visibility, &ownerDept, &uploadedBy, &classification); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "文档不存在"))
		return
	}
	scope, serr := a.auth.Scope(ctx, p)
	if serr != nil {
		a.fail(c, serr)
		return
	}
	if !driveVisible(scope, visibility, ownerDept, uploadedBy, spaceID, "drive_file", id) || classification > scope.ClassificationMax {
		a.fail(c, apperr.New(apperr.CodeAuthzDenied, "无权查看该文档"))
		return
	}
	if a.obj == nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "对象存储不可用"))
		return
	}
	data, err := a.obj.Get(ctx, key)
	if err != nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "读取文档失败"))
		return
	}
	text := ""
	ext := strings.ToLower(extOf(filename))
	switch ext {
	case ".txt", ".md", ".markdown", ".csv", ".tsv", ".json", ".log", ".yaml", ".yml", ".xml":
		text = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(string(data), ""), "\x00", ""))
	default:
		if a.know != nil {
			if t, terr := a.know.ExtractText(ctx, filename, mime, data); terr == nil {
				text = strings.TrimSpace(t)
			}
		}
	}
	total := utf8.RuneCountInString(text)
	preview := text
	if r := []rune(preview); len(r) > 8000 {
		preview = string(r[:8000]) + "\n\n……（预览已截断，共 " + itoa(total) + " 字符，可下载查看完整内容）"
	}
	c.JSON(200, gin.H{"id": id, "filename": filename, "mime": mime, "size": size, "chars": total, "text": preview})
}

func extOf(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[i:]
	}
	return ""
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// ---------- 文档版本：列表 / 上传新版本（同步知识库）/ 回滚 ----------

func (a *API) handleListDriveFileVersions(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	ctx := c.Request.Context()
	var spaceID uuid.UUID
	var visibility string
	var ownerDept, uploadedBy *uuid.UUID
	var classification, curVersion int
	if err := a.st.Pool.QueryRow(ctx, `SELECT space_id,visibility,owner_dept_id,uploaded_by,classification,version FROM drive_files WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).
		Scan(&spaceID, &visibility, &ownerDept, &uploadedBy, &classification, &curVersion); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "文档不存在"))
		return
	}
	scope, serr := a.auth.Scope(ctx, p)
	if serr != nil {
		a.fail(c, serr)
		return
	}
	if !driveVisible(scope, visibility, ownerDept, uploadedBy, spaceID, "drive_file", id) || classification > scope.ClassificationMax {
		a.fail(c, apperr.New(apperr.CodeAuthzDenied, "无权查看该文档"))
		return
	}
	versions := []map[string]any{}
	vrows, err := a.st.Pool.Query(ctx, `SELECT v.version,v.filename,v.mime,v.size,v.sha256,v.created_at,COALESCE(u.email,'')
		FROM drive_file_versions v LEFT JOIN users u ON u.id=v.uploaded_by
		WHERE v.drive_file_id=$1 ORDER BY v.version DESC`, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	for vrows.Next() {
		var v int
		var filename, mime, sha, by string
		var size int64
		var created time.Time
		if vrows.Scan(&v, &filename, &mime, &size, &sha, &created, &by) == nil {
			versions = append(versions, map[string]any{"version": v, "filename": filename, "mime": mime, "size": size, "sha256": sha, "created_by": by, "created_at": created, "current": v == curVersion})
		}
	}
	vrows.Close()
	docs := []map[string]any{}
	drows, err := a.st.Pool.Query(ctx, `SELECT d.id,d.dataset_id,ds.name,d.status,d.sync_status,d.drive_version,d.enabled,d.sync_error
		FROM documents d JOIN datasets ds ON ds.id=d.dataset_id
		WHERE d.drive_file_id=$1 AND d.deleted_at IS NULL ORDER BY d.created_at`, id)
	if err != nil {
		a.fail(c, err)
		return
	}
	for drows.Next() {
		var docID, dsID uuid.UUID
		var dsName, status, syncStatus, syncErr string
		var driveVersion int
		var enabled bool
		if drows.Scan(&docID, &dsID, &dsName, &status, &syncStatus, &driveVersion, &enabled, &syncErr) == nil {
			docs = append(docs, map[string]any{"id": docID, "dataset_id": dsID, "dataset_name": dsName, "status": status, "sync_status": syncStatus, "drive_version": driveVersion, "enabled": enabled, "sync_error": syncErr})
		}
	}
	drows.Close()
	c.JSON(200, gin.H{"id": id, "current_version": curVersion, "versions": versions, "documents": docs})
}

// driveVersionConflict returns the dataset name if any linked dataset already contains
// a different document with the given sha256 (would violate documents_dataset_sha_idx).
func (a *API) driveVersionConflict(ctx context.Context, driveID uuid.UUID, sha string) string {
	var name string
	_ = a.st.Pool.QueryRow(ctx, `SELECT ds.name FROM documents d JOIN datasets ds ON ds.id=d.dataset_id
		WHERE d.deleted_at IS NULL AND d.sha256=$1
		  AND d.dataset_id IN (SELECT dataset_id FROM documents WHERE drive_file_id=$2 AND deleted_at IS NULL)
		  AND (d.drive_file_id IS NULL OR d.drive_file_id <> $2) LIMIT 1`, sha, driveID).Scan(&name)
	return name
}

func (a *API) handleUploadDriveFileVersion(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	ctx := c.Request.Context()
	if a.obj == nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "对象存储不可用"))
		return
	}
	var spaceID uuid.UUID
	var uploadedBy *uuid.UUID
	var curVersion int
	var curSha string
	if err := a.st.Pool.QueryRow(ctx, `SELECT space_id,uploaded_by,version,sha256 FROM drive_files WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).
		Scan(&spaceID, &uploadedBy, &curVersion, &curSha); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "文档不存在"))
		return
	}
	if uploadedBy == nil || *uploadedBy != p.UserID {
		if err := a.auth.OnSpace(ctx, p, spaceID, true); err != nil {
			a.fail(c, err)
			return
		}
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
	if sha == curSha {
		a.fail(c, apperr.New(apperr.CodeValidation, "新文件内容与当前版本相同，无需更新"))
		return
	}
	if dup := a.driveVersionConflict(ctx, id, sha); dup != "" {
		a.fail(c, apperr.New(apperr.CodeConflict, "关联知识库「"+dup+"」已存在相同内容的文档，无法更新为该内容"))
		return
	}
	mime := fh.Header.Get("Content-Type")
	if mime == "" || mime == "application/octet-stream" {
		if m := guessMime(fh.Filename); m != "" {
			mime = m
		}
	}
	newVersion := curVersion + 1
	key := objstore.SafeKey("drive", p.TenantID.String(), spaceID.String(), id.String(), "v"+strconv.Itoa(newVersion), fh.Filename)
	if err := a.obj.Put(ctx, key, data, mime); err != nil {
		a.fail(c, apperr.New(apperr.CodeInternal, "写入对象存储失败: "+err.Error()))
		return
	}
	var verID uuid.UUID
	err = a.st.Tx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO drive_file_versions(tenant_id,drive_file_id,version,filename,mime,size,s3_key,sha256,uploaded_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`,
			p.TenantID, id, newVersion, fh.Filename, mime, len(data), key, sha, p.UserID).Scan(&verID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE drive_files SET version=$2,current_version_id=$3,filename=$4,mime=$5,size=$6,s3_key=$7,sha256=$8,updated_at=now() WHERE id=$1`,
			id, newVersion, verID, fh.Filename, mime, len(data), key, sha); err != nil {
			return err
		}
		_, err := jobs.Enqueue(ctx, tx, "kb.sync", map[string]any{"drive_file_id": id.String(), "reason": "content"})
		return err
	})
	if err != nil {
		a.fail(c, err)
		return
	}
	var affected int
	_ = a.st.Pool.QueryRow(ctx, `SELECT count(*) FROM documents WHERE drive_file_id=$1 AND deleted_at IS NULL`, id).Scan(&affected)
	a.audit(c, "drive.file.new_version", "drive_file", id.String(), "ok", map[string]any{"version": newVersion, "filename": fh.Filename, "sha256": sha, "affected_documents": affected})
	c.JSON(201, gin.H{"id": id, "version": newVersion, "filename": fh.Filename, "mime": mime, "size": len(data), "sha256": sha, "affected_documents": affected})
}

func (a *API) handleRestoreDriveFileVersion(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	v, err := strconv.Atoi(c.Param("v"))
	if err != nil || v <= 0 {
		a.fail(c, apperr.New(apperr.CodeValidation, "版本号非法"))
		return
	}
	p := principal(c)
	ctx := c.Request.Context()
	var spaceID uuid.UUID
	var uploadedBy *uuid.UUID
	var curVersion int
	var curSha string
	if err := a.st.Pool.QueryRow(ctx, `SELECT space_id,uploaded_by,version,sha256 FROM drive_files WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).
		Scan(&spaceID, &uploadedBy, &curVersion, &curSha); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "文档不存在"))
		return
	}
	if uploadedBy == nil || *uploadedBy != p.UserID {
		if err := a.auth.OnSpace(ctx, p, spaceID, true); err != nil {
			a.fail(c, err)
			return
		}
	}
	var filename, mime, s3Key, sha string
	var size int64
	if err := a.st.Pool.QueryRow(ctx, `SELECT filename,mime,size,s3_key,sha256 FROM drive_file_versions WHERE drive_file_id=$1 AND version=$2`, id, v).
		Scan(&filename, &mime, &size, &s3Key, &sha); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "版本不存在"))
		return
	}
	if sha == curSha {
		a.fail(c, apperr.New(apperr.CodeValidation, "该版本已是当前内容，无需回滚"))
		return
	}
	if dup := a.driveVersionConflict(ctx, id, sha); dup != "" {
		a.fail(c, apperr.New(apperr.CodeConflict, "关联知识库「"+dup+"」已存在相同内容的文档，无法回滚到该版本"))
		return
	}
	newVersion := curVersion + 1
	var verID uuid.UUID
	err = a.st.Tx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO drive_file_versions(tenant_id,drive_file_id,version,filename,mime,size,s3_key,sha256,uploaded_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`,
			p.TenantID, id, newVersion, filename, mime, size, s3Key, sha, p.UserID).Scan(&verID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE drive_files SET version=$2,current_version_id=$3,filename=$4,mime=$5,size=$6,s3_key=$7,sha256=$8,updated_at=now() WHERE id=$1`,
			id, newVersion, verID, filename, mime, size, s3Key, sha); err != nil {
			return err
		}
		_, err := jobs.Enqueue(ctx, tx, "kb.sync", map[string]any{"drive_file_id": id.String(), "reason": "restore"})
		return err
	})
	if err != nil {
		a.fail(c, err)
		return
	}
	var affected int
	_ = a.st.Pool.QueryRow(ctx, `SELECT count(*) FROM documents WHERE drive_file_id=$1 AND deleted_at IS NULL`, id).Scan(&affected)
	a.audit(c, "drive.file.restore_version", "drive_file", id.String(), "ok", map[string]any{"version": newVersion, "restored_from": v, "affected_documents": affected})
	c.JSON(200, gin.H{"id": id, "version": newVersion, "restored_from": v, "affected_documents": affected})
}

// handleReconcileKBSync rescans drive↔knowledge links, enqueues kb.sync for drifted
// documents and disables documents whose drive file classification exceeds the dataset.
func (a *API) handleReconcileKBSync(c *gin.Context) {
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	res, err := a.know.ReconcileDriveLinks(c.Request.Context(), p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "kb.sync.reconcile", "document", "", "ok", res)
	c.JSON(200, res)
}
