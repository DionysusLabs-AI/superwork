package license

import (
	"testing"
	"time"
)

func TestSignAndVerify(t *testing.T) {
	pub, priv, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	lic, err := Sign(priv, Payload{V: 1, Licensee: "测试客户", KeyID: "k-1", Features: []string{"core"}, Limits: map[string]any{"tenants": 1}, IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(24 * time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	p, err := Verify(pub, lic)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if p.Licensee != "测试客户" || p.KeyID != "k-1" {
		t.Fatalf("payload mismatch: %+v", p)
	}
	if _, err := Verify(pub, lic+"x"); err == nil {
		t.Fatalf("tampered license must fail")
	}
}
