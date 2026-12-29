package httpapi

import (
	"context"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/identity"
	"superwork/internal/store"
)

// ---------- 组织架构（部门） ----------

func (a *API) userDeptIDs(ctx context.Context, tenantID, userID uuid.UUID) []uuid.UUID {
	out := []uuid.UUID{}
	rows, err := a.st.Pool.Query(ctx, `SELECT ud.department_id FROM user_departments ud JOIN departments d ON d.id=ud.department_id WHERE d.tenant_id=$1 AND ud.user_id=$2`, tenantID, userID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

// userPrimaryDept returns the user's first department (used as owner_dept_id for new dept-visible resources).
func (a *API) userPrimaryDept(ctx context.Context, tenantID, userID uuid.UUID) *uuid.UUID {
	ids := a.userDeptIDs(ctx, tenantID, userID)
	if len(ids) == 0 {
		return nil
	}
	return &ids[0]
}

func (a *API) handleListDepartments(c *gin.Context) {
	p := principal(c)
	rows, err := a.st.Pool.Query(c.Request.Context(), `SELECT d.id,d.name,d.parent_id,d.sort,d.created_at,
			(SELECT count(*) FROM user_departments ud WHERE ud.department_id=d.id) AS member_count
		FROM departments d WHERE d.tenant_id=$1 ORDER BY d.sort, d.created_at`, p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var name string
		var parentID *uuid.UUID
		var sort int
		var created time.Time
		var cnt int
		if serr := rows.Scan(&id, &name, &parentID, &sort, &created, &cnt); serr == nil {
			out = append(out, map[string]any{"id": id, "name": name, "parent_id": parentID, "sort": sort, "created_at": created, "member_count": cnt})
		}
	}
	c.JSON(200, gin.H{"items": out})
}

func (a *API) handleCreateDepartment(c *gin.Context) {
	var in struct {
		Name     string `json:"name"`
		ParentID string `json:"parent_id"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		a.fail(c, apperr.New(apperr.CodeValidation, "部门名称不能为空"))
		return
	}
	var parentID *uuid.UUID
	if strings.TrimSpace(in.ParentID) != "" {
		pid, perr := uuid.Parse(strings.TrimSpace(in.ParentID))
		if perr != nil {
			a.fail(c, apperr.New(apperr.CodeValidation, "parent_id 非法"))
			return
		}
		var n int
		if qerr := a.st.Pool.QueryRow(c.Request.Context(), `SELECT count(*) FROM departments WHERE id=$1 AND tenant_id=$2`, pid, p.TenantID).Scan(&n); qerr != nil || n == 0 {
			a.fail(c, apperr.New(apperr.CodeNotFound, "上级部门不存在"))
			return
		}
		parentID = &pid
	}
	var id uuid.UUID
	err := a.st.Pool.QueryRow(c.Request.Context(), `INSERT INTO departments(tenant_id,parent_id,name) VALUES ($1,$2,$3) RETURNING id`, p.TenantID, parentID, name).Scan(&id)
	if err != nil {
		if store.IsUniqueViolation(err) {
			a.fail(c, apperr.New(apperr.CodeConflict, "部门名称已存在"))
		} else {
			a.fail(c, err)
		}
		return
	}
	a.audit(c, "department.create", "department", id.String(), "ok", map[string]any{"name": name})
	c.JSON(201, gin.H{"id": id, "name": name, "parent_id": parentID, "member_count": 0})
}

func (a *API) handleDeleteDepartment(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	tag, err := a.st.Pool.Exec(c.Request.Context(), `DELETE FROM departments WHERE id=$1 AND tenant_id=$2`, id, p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	if tag.RowsAffected() == 0 {
		a.fail(c, apperr.New(apperr.CodeNotFound, "部门不存在"))
		return
	}
	a.auth.Invalidate(nil)
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleListDepartmentMembers(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	rows, err := a.st.Pool.Query(c.Request.Context(), `SELECT u.id,u.email,u.display_name FROM user_departments ud JOIN users u ON u.id=ud.user_id JOIN departments d ON d.id=ud.department_id
		WHERE ud.department_id=$1 AND d.tenant_id=$2 ORDER BY u.email`, id, p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var uid uuid.UUID
		var email, name string
		if rows.Scan(&uid, &email, &name) == nil {
			out = append(out, map[string]any{"user_id": uid, "email": email, "display_name": name})
		}
	}
	okList(c, out)
}

func (a *API) handleAddDepartmentMember(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		UserID string `json:"user_id"`
		Email  string `json:"email"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	var tid uuid.UUID
	if err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT tenant_id FROM departments WHERE id=$1`, id).Scan(&tid); err != nil || tid != p.TenantID {
		a.fail(c, apperr.New(apperr.CodeNotFound, "部门不存在"))
		return
	}
	uid, _ := uuid.Parse(strings.TrimSpace(in.UserID))
	if uid == uuid.Nil && strings.TrimSpace(in.Email) != "" {
		_ = a.st.Pool.QueryRow(c.Request.Context(), `SELECT id FROM users WHERE lower(email)=lower($1)`, strings.TrimSpace(in.Email)).Scan(&uid)
	}
	if uid == uuid.Nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "用户不存在"))
		return
	}
	if _, err := a.st.Pool.Exec(c.Request.Context(), `INSERT INTO user_departments(department_id,user_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, id, uid); err != nil {
		a.fail(c, err)
		return
	}
	a.auth.Invalidate(&uid)
	c.JSON(201, gin.H{"ok": true})
}

func (a *API) handleRemoveDepartmentMember(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	uid, ok := parseID(c, "uid")
	if !ok {
		return
	}
	p := principal(c)
	if err := a.id.RequireTenantAdmin(c.Request.Context(), p); err != nil {
		a.fail(c, err)
		return
	}
	_, err := a.st.Pool.Exec(c.Request.Context(), `DELETE FROM user_departments ud USING departments d WHERE ud.department_id=d.id AND ud.department_id=$1 AND ud.user_id=$2 AND d.tenant_id=$3`, id, uid, p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.auth.Invalidate(&uid)
	c.JSON(200, gin.H{"ok": true})
}

// ---------- 资源授权（dataset / drive_folder / drive_file） ----------

// canManageResource checks write permission on the underlying resource's space.
func (a *API) canManageResource(c *gin.Context, p *identity.Principal, rtype string, rid uuid.UUID) error {
	var spaceID uuid.UUID
	var err error
	switch rtype {
	case "dataset":
		err = a.st.Pool.QueryRow(c.Request.Context(), `SELECT space_id FROM datasets WHERE id=$1 AND tenant_id=$2`, rid, p.TenantID).Scan(&spaceID)
	case "drive_file":
		err = a.st.Pool.QueryRow(c.Request.Context(), `SELECT space_id FROM drive_files WHERE id=$1 AND tenant_id=$2`, rid, p.TenantID).Scan(&spaceID)
	case "drive_folder":
		err = a.st.Pool.QueryRow(c.Request.Context(), `SELECT space_id FROM drive_folders WHERE id=$1 AND tenant_id=$2`, rid, p.TenantID).Scan(&spaceID)
	default:
		return apperr.New(apperr.CodeValidation, "不支持的资源类型: "+rtype)
	}
	if err != nil {
		return apperr.New(apperr.CodeNotFound, "资源不存在")
	}
	return a.auth.OnSpace(c.Request.Context(), p, spaceID, true)
}

func (a *API) handleListGrants(c *gin.Context) {
	p := principal(c)
	rtype := strings.TrimSpace(c.Query("resource_type"))
	rid, perr := uuid.Parse(strings.TrimSpace(c.Query("resource_id")))
	if rtype == "" || perr != nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "需要 resource_type 与 resource_id"))
		return
	}
	rows, err := a.st.Pool.Query(c.Request.Context(), `SELECT id,subject_type,subject_id,permission,expires_at,created_at FROM resource_grants
		WHERE tenant_id=$1 AND resource_type=$2 AND resource_id=$3 ORDER BY created_at`, p.TenantID, rtype, rid)
	if err != nil {
		a.fail(c, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var st, sid, perm string
		var exp *time.Time
		var created time.Time
		if rows.Scan(&id, &st, &sid, &perm, &exp, &created) == nil {
			item := map[string]any{"id": id, "subject_type": st, "subject_id": sid, "permission": perm, "expires_at": exp, "created_at": created}
			if st == "dept" {
				if did, perr := uuid.Parse(sid); perr == nil {
					var name string
					if qerr := a.st.Pool.QueryRow(c.Request.Context(), `SELECT name FROM departments WHERE id=$1 AND tenant_id=$2`, did, p.TenantID).Scan(&name); qerr == nil {
						item["subject_name"] = name
					}
				}
			} else if st == "user" {
				if uid, perr := uuid.Parse(sid); perr == nil {
					var email string
					if qerr := a.st.Pool.QueryRow(c.Request.Context(), `SELECT email FROM users WHERE id=$1`, uid).Scan(&email); qerr == nil {
						item["subject_name"] = email
					}
				}
			} else {
				item["subject_name"] = sid
			}
			out = append(out, item)
		}
	}
	okList(c, out)
}

func (a *API) handleAddGrant(c *gin.Context) {
	var in struct {
		ResourceType string `json:"resource_type"`
		ResourceID   string `json:"resource_id"`
		SubjectType  string `json:"subject_type"`
		SubjectID    string `json:"subject_id"`
		ExpiresAt    string `json:"expires_at"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	rtype := strings.TrimSpace(in.ResourceType)
	rid, perr := uuid.Parse(strings.TrimSpace(in.ResourceID))
	if perr != nil {
		a.fail(c, apperr.New(apperr.CodeValidation, "resource_id 非法"))
		return
	}
	if err := a.canManageResource(c, p, rtype, rid); err != nil {
		a.fail(c, err)
		return
	}
	st := strings.TrimSpace(in.SubjectType)
	sid := strings.TrimSpace(in.SubjectID)
	if st != "user" && st != "dept" && st != "role" {
		a.fail(c, apperr.New(apperr.CodeValidation, "subject_type 只能是 user / dept / role"))
		return
	}
	if st == "user" && strings.Contains(sid, "@") {
		var uid uuid.UUID
		if err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT id FROM users WHERE lower(email)=lower($1)`, sid).Scan(&uid); err != nil {
			a.fail(c, apperr.New(apperr.CodeNotFound, "用户不存在: "+sid))
			return
		}
		sid = uid.String()
	}
	if st == "role" && sid != "admin" && sid != "editor" && sid != "member" && sid != "viewer" && sid != "owner" {
		a.fail(c, apperr.New(apperr.CodeValidation, "role 只能是 owner/admin/editor/member/viewer"))
		return
	}
	var exp *time.Time
	if strings.TrimSpace(in.ExpiresAt) != "" {
		if t, terr := time.Parse(time.RFC3339, strings.TrimSpace(in.ExpiresAt)); terr == nil {
			exp = &t
		} else if t2, terr2 := time.Parse("2006-01-02", strings.TrimSpace(in.ExpiresAt)); terr2 == nil {
			end := t2.Add(24 * time.Hour)
			exp = &end
		} else {
			a.fail(c, apperr.New(apperr.CodeValidation, "expires_at 格式应为 RFC3339 或 YYYY-MM-DD"))
			return
		}
	}
	var gid uuid.UUID
	err := a.st.Pool.QueryRow(c.Request.Context(), `INSERT INTO resource_grants(tenant_id,resource_type,resource_id,subject_type,subject_id,permission,created_by,expires_at)
		VALUES ($1,$2,$3,$4,$5,'view',$6,$7)
		ON CONFLICT (resource_type,resource_id,subject_type,subject_id) DO UPDATE SET expires_at=EXCLUDED.expires_at
		RETURNING id`, p.TenantID, rtype, rid, st, sid, p.UserID, exp).Scan(&gid)
	if err != nil {
		a.fail(c, err)
		return
	}
	a.auth.Invalidate(nil)
	a.audit(c, "grant.add", rtype, rid.String(), "ok", map[string]any{"subject": st + ":" + sid})
	c.JSON(201, gin.H{"id": gid})
}

func (a *API) handleDeleteGrant(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	var rtype string
	var rid uuid.UUID
	if err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT resource_type, resource_id FROM resource_grants WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&rtype, &rid); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "授权不存在"))
		return
	}
	if err := a.canManageResource(c, p, rtype, rid); err != nil {
		a.fail(c, err)
		return
	}
	if _, err := a.st.Pool.Exec(c.Request.Context(), `DELETE FROM resource_grants WHERE id=$1 AND tenant_id=$2`, id, p.TenantID); err != nil {
		a.fail(c, err)
		return
	}
	a.auth.Invalidate(nil)
	c.JSON(200, gin.H{"ok": true})
}
