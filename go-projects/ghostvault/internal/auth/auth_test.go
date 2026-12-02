package auth

import (
	"strings"
	"testing"
)

func TestMintAndParseKey(t *testing.T) {
	token, prefix, hash, err := MintKey()
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if !strings.HasPrefix(token, KeyScheme+"_") {
		t.Fatalf("scheme: %s", token)
	}
	parts := strings.Split(token, "_")
	if len(parts) != 3 {
		t.Fatalf("parts: %d", len(parts))
	}
	if parts[1] != prefix {
		t.Fatalf("prefix mismatch: %s vs %s", parts[1], prefix)
	}
	gotPrefix, secret, err := ParseKey(token)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if gotPrefix != prefix {
		t.Fatalf("parse prefix: %s vs %s", gotPrefix, prefix)
	}
	if !ConstantTimeEqual(hash, HashSecret(secret)) {
		t.Fatalf("hash mismatch")
	}
}

func TestParseRejectsBadKeys(t *testing.T) {
	cases := []string{"", "wrong", "gvk_only_two", "wrong_prefix_secret", "gvk_short_x"}
	for _, c := range cases {
		if _, _, err := ParseKey(c); err == nil {
			t.Errorf("expected error for %q", c)
		}
	}
}

func TestPrincipalCaps(t *testing.T) {
	p := &Principal{Caps: map[Capability]bool{CapRead: true}}
	if !p.Has(CapRead) {
		t.Fatal("read")
	}
	if p.Has(CapWrite) {
		t.Fatal("write should be denied")
	}
	p.Caps[CapAdmin] = true
	if !p.Has(CapWrite) {
		t.Fatal("admin grants write")
	}

	root := &Principal{IsRoot: true}
	if !root.Has(CapAdmin) || !root.Has(CapRead) {
		t.Fatal("root grants all")
	}
}
