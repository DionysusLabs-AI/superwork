package httpapi

import (
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"superwork/internal/apperr"
	"superwork/internal/store"
)

// ---------- skills / tools: edit (new published version) & delete ----------

func (a *API) patchCallableResource(c *gin.Context, kind string) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Title       *string        `json:"title"`
		Description *string        `json:"description"`
		Instruction *string        `json:"instruction"`
		Category    *string        `json:"category"`
		Triggers    *[]string      `json:"triggers"`
		Effect      *string        `json:"effect"`
		Approval    *string        `json:"approval"`
		InputSchema map[string]any `json:"input_schema"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	ctx := c.Request.Context()
	var key, title, desc string
	var spaceID uuid.UUID
	if err := a.st.Pool.QueryRow(ctx, `SELECT key,title,COALESCE(description,''),space_id FROM callables WHERE id=$1 AND tenant_id=$2 AND kind=$3`, id, p.TenantID, kind).Scan(&key, &title, &desc, &spaceID); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "资源不存在"))
		return
	}
	if err := a.auth.OnSpace(ctx, p, spaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	var specRaw []byte
	if err := a.st.Pool.QueryRow(ctx, `SELECT v.spec FROM callables c JOIN callable_versions v ON v.callable_id=c.id AND v.version=c.current_version WHERE c.id=$1`, id).Scan(&specRaw); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "资源缺少已发布版本"))
		return
	}
	spec := map[string]any{}
	_ = json.Unmarshal(specRaw, &spec)
	if in.Title != nil && strings.TrimSpace(*in.Title) != "" {
		title = strings.TrimSpace(*in.Title)
	}
	if in.Description != nil {
		desc = strings.TrimSpace(*in.Description)
		spec["description"] = desc
	}
	if kind == "skill" {
		if in.Instruction != nil {
			spec["instruction"] = *in.Instruction
		}
		if in.Category != nil {
			spec["category"] = strings.TrimSpace(*in.Category)
		}
		if in.Triggers != nil {
			tr := []any{}
			for _, t := range *in.Triggers {
				if t = strings.TrimSpace(t); t != "" {
					tr = append(tr, t)
				}
			}
			spec["triggers"] = tr
		}
	} else {
		if in.Effect != nil {
			ef := strings.TrimSpace(*in.Effect)
			if ef == "read" || ef == "compute" || ef == "write" {
				spec["effect"] = ef
			}
		}
		if in.Approval != nil {
			ap := strings.TrimSpace(*in.Approval)
			if ap == "none" || ap == "risk_based" || ap == "always" {
				spec["approval"] = ap
			}
		}
		if in.InputSchema != nil {
			spec["input_schema"] = in.InputSchema
		}
	}
	_, ver, cerr := a.reg.Create(ctx, p.TenantID, spaceID, kind, key, title, desc, spec, true)
	if cerr != nil {
		a.fail(c, cerr)
		return
	}
	a.audit(c, kind+".update", kind, id.String(), "ok", map[string]any{"version": ver.Version})
	c.JSON(200, gin.H{"ok": true, "key": key, "version": ver.Version})
}

func (a *API) handlePatchSkill(c *gin.Context) { a.patchCallableResource(c, "skill") }
func (a *API) handlePatchTool(c *gin.Context)  { a.patchCallableResource(c, "tool") }

func (a *API) deleteCallableResource(c *gin.Context, kind string) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	ctx := c.Request.Context()
	var key string
	var spaceID uuid.UUID
	if err := a.st.Pool.QueryRow(ctx, `SELECT key,space_id FROM callables WHERE id=$1 AND tenant_id=$2 AND kind=$3`, id, p.TenantID, kind).Scan(&key, &spaceID); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "资源不存在"))
		return
	}
	if err := a.auth.OnSpace(ctx, p, spaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	if _, err := a.st.Pool.Exec(ctx, `DELETE FROM callables WHERE id=$1 AND tenant_id=$2`, id, p.TenantID); err != nil {
		a.fail(c, err)
		return
	}
	_, _ = a.st.Pool.Exec(ctx, `DELETE FROM app_resources WHERE resource_type='callable' AND resource_id=$1`, id)
	a.audit(c, kind+".delete", kind, id.String(), "ok", map[string]any{"key": key})
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleDeleteSkill(c *gin.Context) { a.deleteCallableResource(c, "skill") }
func (a *API) handleDeleteTool(c *gin.Context)  { a.deleteCallableResource(c, "tool") }

// ---------- memory stores & items ----------

func (a *API) handleUpdateMemoryStore(c *gin.Context) {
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
	ctx := c.Request.Context()
	var spaceID uuid.UUID
	if err := a.st.Pool.QueryRow(ctx, `SELECT space_id FROM memory_stores WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&spaceID); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "记忆库不存在"))
		return
	}
	if err := a.auth.OnSpace(ctx, p, spaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			a.fail(c, apperr.New(apperr.CodeValidation, "记忆库名称不能为空"))
			return
		}
		if _, err := a.st.Pool.Exec(ctx, `UPDATE memory_stores SET name=$1, updated_at=now() WHERE id=$2 AND tenant_id=$3`, name, id, p.TenantID); err != nil {
			a.fail(c, err)
			return
		}
	}
	if in.Description != nil {
		if _, err := a.st.Pool.Exec(ctx, `UPDATE memory_stores SET description=$1, updated_at=now() WHERE id=$2 AND tenant_id=$3`, strings.TrimSpace(*in.Description), id, p.TenantID); err != nil {
			a.fail(c, err)
			return
		}
	}
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleDeleteMemoryStore(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	ctx := c.Request.Context()
	var spaceID uuid.UUID
	if err := a.st.Pool.QueryRow(ctx, `SELECT space_id FROM memory_stores WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&spaceID); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "记忆库不存在"))
		return
	}
	if err := a.auth.OnSpace(ctx, p, spaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	var refs int
	_ = a.st.Pool.QueryRow(ctx, `SELECT count(*) FROM app_resources WHERE resource_type='memory_store' AND resource_id=$1`, id).Scan(&refs)
	if refs > 0 {
		a.fail(c, apperr.New(apperr.CodeConflict, "该记忆库正在被应用引用，请先解除引用后再删除"))
		return
	}
	if _, err := a.st.Pool.Exec(ctx, `DELETE FROM memory_stores WHERE id=$1 AND tenant_id=$2`, id, p.TenantID); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "memory.store.delete", "memory_store", id.String(), "ok", nil)
	c.JSON(200, gin.H{"ok": true})
}

func (a *API) handleDeleteMemoryItem(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	itemID, ok2 := parseID(c, "itemId")
	if !ok2 {
		return
	}
	p := principal(c)
	ctx := c.Request.Context()
	var spaceID uuid.UUID
	if err := a.st.Pool.QueryRow(ctx, `SELECT space_id FROM memory_stores WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&spaceID); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "记忆库不存在"))
		return
	}
	if err := a.auth.OnSpace(ctx, p, spaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	tag, err := a.st.Pool.Exec(ctx, `DELETE FROM memory_items WHERE id=$1 AND store_id=$2 AND tenant_id=$3`, itemID, id, p.TenantID)
	if err != nil {
		a.fail(c, err)
		return
	}
	if tag.RowsAffected() == 0 {
		a.fail(c, apperr.New(apperr.CodeNotFound, "记忆条目不存在"))
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

// ---------- credentials (edit / rotate secret) ----------

func (a *API) handleUpdateCredential(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Name   *string `json:"name"`
		Scope  *string `json:"scope"`
		Kind   *string `json:"kind"`
		Secret *string `json:"secret"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	ctx := c.Request.Context()
	var spaceID uuid.UUID
	if err := a.st.Pool.QueryRow(ctx, `SELECT space_id FROM credentials WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&spaceID); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "凭证不存在"))
		return
	}
	if err := a.auth.OnSpace(ctx, p, spaceID, true); err != nil {
		a.fail(c, err)
		return
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		if _, err := a.st.Pool.Exec(ctx, `UPDATE credentials SET name=$1, updated_at=now() WHERE id=$2 AND tenant_id=$3`, strings.TrimSpace(*in.Name), id, p.TenantID); err != nil {
			a.fail(c, err)
			return
		}
	}
	if in.Scope != nil && strings.TrimSpace(*in.Scope) != "" {
		if _, err := a.st.Pool.Exec(ctx, `UPDATE credentials SET scope=$1, updated_at=now() WHERE id=$2 AND tenant_id=$3`, strings.TrimSpace(*in.Scope), id, p.TenantID); err != nil {
			a.fail(c, err)
			return
		}
	}
	if in.Kind != nil && strings.TrimSpace(*in.Kind) != "" {
		if _, err := a.st.Pool.Exec(ctx, `UPDATE credentials SET kind=$1, updated_at=now() WHERE id=$2 AND tenant_id=$3`, strings.TrimSpace(*in.Kind), id, p.TenantID); err != nil {
			a.fail(c, err)
			return
		}
	}
	if in.Secret != nil && strings.TrimSpace(*in.Secret) != "" {
		enc, err := a.cred.EncryptString(*in.Secret)
		if err != nil {
			a.fail(c, err)
			return
		}
		if _, err := a.st.Pool.Exec(ctx, `UPDATE credentials SET secret_enc=$1, updated_at=now() WHERE id=$2 AND tenant_id=$3`, []byte(enc), id, p.TenantID); err != nil {
			a.fail(c, err)
			return
		}
	}
	a.audit(c, "credential.update", "credential", id.String(), "ok", map[string]any{"rotated": in.Secret != nil && *in.Secret != ""})
	c.JSON(200, gin.H{"ok": true})
}

// ---------- prompts (new version / delete all versions of a key) ----------

func (a *API) handleUpdatePrompt(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	var in struct {
		Name    *string `json:"name"`
		Content *string `json:"content"`
	}
	if !bind(c, &in) {
		return
	}
	p := principal(c)
	caps, err := a.caps.Resolve(c.Request.Context(), p.UserID, p.TenantID)
	if err != nil || !caps.Builder {
		a.fail(c, apperr.New(apperr.CodeForbidden, "需要构建者权限"))
		return
	}
	ctx := c.Request.Context()
	var key, name, content string
	var spaceID *uuid.UUID
	if err := a.st.Pool.QueryRow(ctx, `SELECT key,name,content,space_id FROM prompts WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&key, &name, &content, &spaceID); err != nil {
		if store.IsNoRows(err) {
			a.fail(c, apperr.New(apperr.CodeNotFound, "提示词不存在"))
		} else {
			a.fail(c, err)
		}
		return
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		name = strings.TrimSpace(*in.Name)
	}
	if in.Content != nil {
		content = *in.Content
	}
	item, cerr := a.res.CreatePrompt(ctx, p.TenantID, spaceID, key, name, content, map[string]any{})
	if cerr != nil {
		a.fail(c, cerr)
		return
	}
	c.JSON(200, gin.H{"ok": true, "prompt": item})
}

func (a *API) handleDeletePrompt(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	p := principal(c)
	caps, err := a.caps.Resolve(c.Request.Context(), p.UserID, p.TenantID)
	if err != nil || !caps.Builder {
		a.fail(c, apperr.New(apperr.CodeForbidden, "需要构建者权限"))
		return
	}
	ctx := c.Request.Context()
	var key string
	if err := a.st.Pool.QueryRow(ctx, `SELECT key FROM prompts WHERE id=$1 AND tenant_id=$2`, id, p.TenantID).Scan(&key); err != nil {
		a.fail(c, apperr.New(apperr.CodeNotFound, "提示词不存在"))
		return
	}
	if _, err := a.st.Pool.Exec(ctx, `DELETE FROM prompts WHERE tenant_id=$1 AND key=$2`, p.TenantID, key); err != nil {
		a.fail(c, err)
		return
	}
	a.audit(c, "prompt.delete", "prompt", id.String(), "ok", map[string]any{"key": key})
	c.JSON(200, gin.H{"ok": true})
}
