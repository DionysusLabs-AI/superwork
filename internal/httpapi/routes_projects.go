package httpapi

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/store"
)

// ---------- workbench projects (personal project folders for conversations) ----------

func (a *API) handleListProjects(c *gin.Context) {
	p := principal(c)
	rows, err := a.st.Pool.Query(c.Request.Context(), `SELECT p.id,p.name,p.description,p.color,p.created_at,p.updated_at,
			(SELECT count(*) FROM sessions s WHERE s.project_id=p.id) AS session_count
		FROM projects p WHERE p.tenant_id=$1 AND p.user_id=$2 ORDER BY p.updated_at DESC LIMIT 100`, p.TenantID, p.UserID)
	if err != nil {
		a.fail(c, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var name, desc, color string
		var created, updated interface{}
		var cnt int
		if serr := rows.Scan(&id, &name, &desc, &color, &created, &updated, &cnt); serr == nil {
			out = append(out, map[string]any{"id": id, "name": name, "description": desc, "color": color, "created_at": created, "updated_at": updated, "session_count": cnt})
		}
	}
	c.JSON(200, gin.H{"items": out})
}

func (a *API) handleCreateProject(c *gin.Context) {
	var in struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Color       string `json:"color"`
	}
	if !bind(c, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		a.fail(c, apperr.New(apperr.CodeValidation, "项目名称不能为空"))
		return
	}
	if len([]rune(name)) > 60 {
		a.fail(c, apperr.New(apperr.CodeValidation, "项目名称不能超过 60 字"))
		return
	}
	p := principal(c)
	spaceID, err := a.defaultSpace(c)
	if err != nil {
		a.fail(c, err)
		return
	}
	var id uuid.UUID
	if err := a.st.Pool.QueryRow(c.Request.Context(), `INSERT INTO projects(tenant_id,space_id,user_id,name,description,color) VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
		p.TenantID, spaceID, p.UserID, name, strings.TrimSpace(in.Description), strings.TrimSpace(in.Color)).Scan(&id); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "project.create", "project", id.String(), "ok", map[string]any{"name": name})
	c.JSON(201, gin.H{"id": id, "name": name, "description": strings.TrimSpace(in.Description), "color": strings.TrimSpace(in.Color), "session_count": 0})
}

func (a *API) handleUpdateProject(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	var owner uuid.UUID
	if err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT user_id FROM projects WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&owner); err != nil {
		if store.IsNoRows(err) {
			a.fail(c, apperr.New(apperr.CodeNotFound, "项目不存在"))
		} else {
			a.fail(c, err)
		}
		return
	}
	if owner != p.UserID {
		a.fail(c, apperr.New(apperr.CodeForbidden, "只能修改自己的项目"))
		return
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			a.fail(c, apperr.New(apperr.CodeValidation, "项目名称不能为空"))
			return
		}
		if _, err := a.st.Pool.Exec(c.Request.Context(), `UPDATE projects SET name=$1, updated_at=now() WHERE id=$2`, name, id); err != nil {
			a.fail(c, err)
			return
		}
	}
	if in.Description != nil {
		if _, err := a.st.Pool.Exec(c.Request.Context(), `UPDATE projects SET description=$1, updated_at=now() WHERE id=$2`, strings.TrimSpace(*in.Description), id); err != nil {
			a.fail(c, err)
			return
		}
	}
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleDeleteProject(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	tag, err := a.st.Pool.Exec(c.Request.Context(), `DELETE FROM projects WHERE id=$1 AND tenant_id=$2 AND user_id=$3`, id, p.TenantID, p.UserID)
	if err != nil {
		a.fail(c, err)
		return
	}
	if tag.RowsAffected() == 0 {
		a.fail(c, apperr.New(apperr.CodeNotFound, "项目不存在"))
		return
	}
	a.audit(c, "project.delete", "project", id.String(), "ok", nil)
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleDeleteWorkbenchSession(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	tag, err := a.st.Pool.Exec(c.Request.Context(), `DELETE FROM sessions WHERE id=$1 AND tenant_id=$2 AND user_id=$3`, id, p.TenantID, p.UserID)
	if err != nil {
		a.fail(c, err)
		return
	}
	if tag.RowsAffected() == 0 {
		a.fail(c, apperr.New(apperr.CodeNotFound, "会话不存在"))
		return
	}
	a.audit(c, "session.delete", "session", id.String(), "ok", nil)
	c.JSON(200, gin.H{"ok": true})
}

// handleUpdateWorkbenchSession renames a workbench session and/or moves it between projects.
func (a *API) handleUpdateWorkbenchSession(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Title     *string `json:"title"`
		ProjectID *string `json:"project_id"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	var userID uuid.UUID
	if err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT user_id FROM sessions WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&userID); err != nil {
		if store.IsNoRows(err) {
			a.fail(c, apperr.New(apperr.CodeNotFound, "会话不存在"))
		} else {
			a.fail(c, err)
		}
		return
	}
	if userID != p.UserID {
		a.fail(c, apperr.New(apperr.CodeForbidden, "只能修改自己的会话"))
		return
	}
	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		if len([]rune(title)) > 120 {
			title = string([]rune(title)[:120])
		}
		if _, err := a.st.Pool.Exec(c.Request.Context(), `UPDATE sessions SET title=$1, updated_at=now() WHERE id=$2`, title, id); err != nil {
			a.fail(c, err)
			return
		}
	}
	if in.ProjectID != nil {
		pid := strings.TrimSpace(*in.ProjectID)
		if pid == "" {
			if _, err := a.st.Pool.Exec(c.Request.Context(), `UPDATE sessions SET project_id=NULL, updated_at=now() WHERE id=$1`, id); err != nil {
				a.fail(c, err)
				return
			}
		} else {
			pu, perr := uuid.Parse(pid)
			if perr != nil {
				a.fail(c, apperr.New(apperr.CodeValidation, "project_id 非法"))
				return
			}
			var n int
			if err := a.st.Pool.QueryRow(c.Request.Context(), `SELECT count(*) FROM projects WHERE id=$1 AND tenant_id=$2 AND user_id=$3`, pu, p.TenantID, p.UserID).Scan(&n); err != nil || n == 0 {
				a.fail(c, apperr.New(apperr.CodeNotFound, "项目不存在"))
				return
			}
			if _, err := a.st.Pool.Exec(c.Request.Context(), `UPDATE sessions SET project_id=$1, updated_at=now() WHERE id=$2`, pu, id); err != nil {
				a.fail(c, err)
				return
			}
			_, _ = a.st.Pool.Exec(c.Request.Context(), `UPDATE projects SET updated_at=now() WHERE id=$1`, pu)
		}
	}
	c.JSON(200, gin.H{"ok": true})
}
