package pack

import "testing"

func TestCheckCoreRange(t *testing.T) {
	if err := checkCoreRange(">=1.0 <2.0"); err != nil {
		t.Fatalf("1.0.0 should satisfy range: %v", err)
	}
	if err := checkCoreRange(">=2.0 <3.0"); err == nil {
		t.Fatalf("core 1.0.0 must not satisfy >=2.0")
	}
}
