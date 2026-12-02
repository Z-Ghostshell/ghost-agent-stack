package store

import (
	"os"
	"strings"
	"testing"
)

func TestEmbeddableOnlyFilter_excludesCSSAndCode(t *testing.T) {
	filter := embeddableOnlyFilter()
	if filter == "" {
		t.Fatal("expected non-empty filter")
	}
	if !strings.Contains(filter, "'css'") {
		t.Fatalf("filter should exclude css, got %q", filter)
	}
	if !strings.Contains(filter, "'code'") {
		t.Fatalf("filter should exclude code, got %q", filter)
	}
}

// Encrypted documents must be invisible to every search mode, not just the
// vector ones. The password book relies on this: its keyring is stored
// encrypted precisely so that no search path can surface the wrapped data keys.
//
// Asserted against the source rather than a live query because the filter is
// concatenated into four separate inline SQL strings; a new mode added without
// the filter is the regression this catches.
func TestAllSearchModesExcludeEncrypted(t *testing.T) {
	src, err := os.ReadFile("search.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)

	// Every WHERE clause that scopes by tenant is a retrieval query and must
	// carry the filter on the same line.
	const anchor = "WHERE c.tenant_id = $1"
	found := 0
	for _, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, anchor) {
			continue
		}
		found++
		if !strings.Contains(line, "nonEncryptedFilter") {
			t.Errorf("retrieval query is missing nonEncryptedFilter:\n\t%s", strings.TrimSpace(line))
		}
	}
	if found < 4 {
		t.Fatalf("found %d retrieval queries, expected at least 4 (dense, lexical, trigram, exact) — did a query stop using the %q anchor?", found, anchor)
	}
}

// FormatData carries password-book entries. It must stay embeddable, or the
// non-secret fields (name/account/url) would drop out of search and the flat
// view could no longer answer "which accounts do I have?".
func TestEmbeddableOnlyFilter_keepsData(t *testing.T) {
	if strings.Contains(embeddableOnlyFilter(), "'data'") {
		t.Fatal("data must remain embeddable; password entry fields would stop being searchable")
	}
}
