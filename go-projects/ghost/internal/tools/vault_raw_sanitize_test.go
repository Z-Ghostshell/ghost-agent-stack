package tools

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStripDataURIs(t *testing.T) {
	in := `<html><img src="data:image/png;base64,iVBORw0KGgoAAA="><p>hi</p></html>`
	out, n := stripDataURIs(in)
	if n != 1 {
		t.Fatalf("stripped count=%d, want 1", n)
	}
	if strings.Contains(out, "iVBORw0KGgo") {
		t.Fatalf("base64 still present: %s", out)
	}
	if !strings.Contains(out, dataURIPlaceholder) {
		t.Fatalf("placeholder missing: %s", out)
	}
	if !strings.Contains(out, "<p>hi</p>") {
		t.Fatalf("prose lost: %s", out)
	}
}

func TestSanitizeVaultRawForAgent_SmallHTMLUnchanged(t *testing.T) {
	in := map[string]any{"raw": "<!doctype html><h1>hi</h1>"}
	out := sanitizeVaultRawForAgent(in)
	if out["raw"] != in["raw"] {
		t.Fatalf("small html changed: %v", out)
	}
	if _, ok := out["data_uris_stripped"]; ok {
		t.Fatalf("unexpected strip metadata: %v", out)
	}
}

func TestSanitizeVaultRawForAgent_StripsImageDigest(t *testing.T) {
	payload := strings.Repeat("A", 200_000)
	html := `<!doctype html><html lang="en" data-source="image-note"><body>` +
		`<img src="data:image/png;base64,` + payload + `">` +
		`<article><h1>Founder Ownership</h1><p>Median equity falls.</p></article>` +
		`</body></html>`
	out := sanitizeVaultRawForAgent(map[string]any{"raw": html})
	raw, _ := out["raw"].(string)
	if strings.Contains(raw, payload[:32]) {
		t.Fatalf("payload still in raw (%d bytes)", len(raw))
	}
	if out["data_uris_stripped"] == nil {
		t.Fatalf("expected data_uris_stripped, got %v", out)
	}
	if !strings.Contains(raw, "Founder Ownership") {
		t.Fatalf("prose lost: %s", raw[:200])
	}
	if note, _ := out["note"].(string); note == "" {
		t.Fatalf("expected note explaining the omit")
	}
	if len(raw) > 10_000 {
		t.Fatalf("sanitized raw still too large: %d", len(raw))
	}
}

func TestSanitizeVaultRawForAgent_BinaryUntouched(t *testing.T) {
	in := map[string]any{"binary": true, "bytes": 12, "sha256": "abc"}
	out := sanitizeVaultRawForAgent(in)
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"binary":true`) {
		t.Fatalf("binary descriptor altered: %s", b)
	}
}
