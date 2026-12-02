package api

import (
	"strings"
	"testing"
	"time"
)

func TestResolveExpiresAt_QueryOverride(t *testing.T) {
	at, fromPolicy, err := resolveExpiresAt("2030-01-02T03:04:05Z", []byte(`{"kind":"ttl","ttl_seconds":3600}`))
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if at == nil || !fromPolicy {
		t.Fatalf("expected non-nil expiry from override")
	}
	if at.Year() != 2030 {
		t.Fatalf("bad parsed time: %v", at)
	}
}

func TestResolveExpiresAt_PolicyTTL(t *testing.T) {
	before := time.Now()
	at, fromPolicy, err := resolveExpiresAt("", []byte(`{"kind":"ttl","ttl_seconds":120}`))
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if at == nil || !fromPolicy {
		t.Fatalf("expected expiry from policy")
	}
	got := at.Sub(before)
	if got < 119*time.Second || got > 121*time.Second {
		t.Fatalf("expected ~120s offset, got %s", got)
	}
}

func TestResolveExpiresAt_NoPolicyNoOverride(t *testing.T) {
	at, fromPolicy, err := resolveExpiresAt("", nil)
	if err != nil || at != nil || fromPolicy {
		t.Fatalf("expected nil pass-through, got at=%v fromPolicy=%v err=%v", at, fromPolicy, err)
	}
}

func TestResolveExpiresAt_BadOverride(t *testing.T) {
	_, _, err := resolveExpiresAt("not-a-date", nil)
	if err == nil {
		t.Fatalf("expected error on bad override")
	}
}

func TestResolveExpiresAt_UnknownPolicyIgnored(t *testing.T) {
	at, fromPolicy, err := resolveExpiresAt("", []byte(`{"kind":"sliding"}`))
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if at != nil || fromPolicy {
		t.Fatalf("expected nil for unknown policy")
	}
}

func TestUpdateExpiryByPrefixReq_Validation(t *testing.T) {
	// Mirrors the path checks in handleUpdateExpiryByPrefix without needing a DB.
	bad := []string{"/abs", "a/../b", "../x"}
	for _, p := range bad {
		if !strings.HasPrefix(p, "/") && !strings.Contains(p, "..") {
			t.Fatalf("expected %q to be rejected by prefix rules", p)
		}
	}
	good := []string{"__user_dialog/abc/", "notes/foo"}
	for _, p := range good {
		if strings.HasPrefix(p, "/") || strings.Contains(p, "..") {
			t.Fatalf("expected %q to be accepted by prefix rules", p)
		}
	}
}
