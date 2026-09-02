package api

import "testing"

func TestValidateNewToken_AllowRestoreAdmin(t *testing.T) {
	if err := validateNewToken("admin"); err != nil {
		t.Fatalf("admin should be allowed as factory default: %v", err)
	}
	if err := validateNewToken("Admin"); err != nil {
		t.Fatalf("Admin (case) should be allowed: %v", err)
	}
}

func TestValidateNewToken_StillRejectOtherWeak(t *testing.T) {
	if err := validateNewToken("password"); err == nil {
		t.Fatal("password should still be rejected")
	}
	if err := validateNewToken("12345678"); err == nil {
		t.Fatal("12345678 should still be rejected")
	}
	if err := validateNewToken("abcdefg"); err == nil {
		t.Fatal("letters-only short of digit rules should fail")
	}
	if err := validateNewToken("abc12345"); err != nil {
		t.Fatalf("strong enough token should pass: %v", err)
	}
}
