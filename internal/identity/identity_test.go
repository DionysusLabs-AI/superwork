package identity

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestJWTIssueAndParse(t *testing.T) {
	svc := &Service{jwtSecret: []byte("unit-test-secret")}
	uid, tid := uuid.New(), uuid.New()
	tok, err := svc.IssueToken(uid, tid, "a@b.c", "admin", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	p, err := svc.ParseToken(tok)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if p.UserID != uid || p.TenantID != tid || p.Email != "a@b.c" || p.TenantRole != "admin" {
		t.Fatalf("claims mismatch: %+v", p)
	}
	if _, err := svc.ParseToken(tok + "x"); err == nil {
		t.Fatalf("tampered token must fail")
	}
}
