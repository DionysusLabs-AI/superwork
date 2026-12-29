// Package pluginlib is the shared runtime for SuperWork code-first plugins.
// Plugins are ordinary HTTP services packaged as containers: they own their
// business code, their PostgreSQL schema, their migrations and their UI, and
// call the kernel only through the narrow SDK exposed on /api/v1/plugin-sdk.
package pluginlib

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func EnvOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func NewID() uuid.UUID { return uuid.New() }

func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// WriteError matches the kernel error envelope: {"error":{"code","message"}}.
func WriteError(w http.ResponseWriter, status int, code, msg string) {
	WriteJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": msg}})
}

func DecodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("请求体为空")
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return errors.New("请求体为空")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("请求体解析失败: %w", err)
	}
	return nil
}

// SplitSQL splits a schema file into single statements. Schema files must not
// contain functions / DO blocks with internal semicolons.
func SplitSQL(sql string) []string {
	var out []string
	for _, line := range strings.Split(sql, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "--") {
			continue
		}
		_ = t
	}
	var cur strings.Builder
	inSingle, inDouble := false, false
	for _, r := range sql {
		switch {
		case r == '\'' && !inDouble:
			inSingle = !inSingle
			cur.WriteRune(r)
		case r == '"' && !inSingle:
			inDouble = !inDouble
			cur.WriteRune(r)
		case r == ';' && !inSingle && !inDouble:
			// drop full-line comments inside the accumulated statement
			stmt := cleanSQL(cur.String())
			if stmt != "" {
				out = append(out, stmt)
			}
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	if stmt := cleanSQL(cur.String()); stmt != "" {
		out = append(out, stmt)
	}
	return out
}

func cleanSQL(s string) string {
	lines := strings.Split(s, "\n")
	kept := make([]string, 0, len(lines))
	for _, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "--") {
			continue
		}
		kept = append(kept, l)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// EnsureSchema executes idempotent DDL statements in order.
func EnsureSchema(ctx context.Context, pool *pgxpool.Pool, sql string) error {
	for i, stmt := range SplitSQL(sql) {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("schema statement %d failed: %w", i+1, err)
		}
	}
	return nil
}

// ObjectKey builds a tenant/plugin-scoped object storage key accepted by the kernel SDK.
func ObjectKey(pluginKey, tenantID string, parts ...string) string {
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.Trim(strings.ReplaceAll(p, "\\", "/"), "/")
		if p != "" {
			clean = append(clean, p)
		}
	}
	return "plugin/" + pluginKey + "/" + tenantID + "/" + strings.Join(clean, "/")
}

func ParseUUID(s string) (uuid.UUID, error) { return uuid.Parse(strings.TrimSpace(s)) }

func URLPathEscape(s string) string { return url.PathEscape(s) }

func HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}
