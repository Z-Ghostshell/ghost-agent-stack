package control

import (
	"reflect"
	"testing"
)

func mailDescriptor() map[string]any {
	return map[string]any{
		"name":         "agent-mail",
		"role":         "mail",
		"base_url":     "https://mail.example/api/v1/ext",
		"auth_headers": map[string]any{"X-API-Key": "$MAIL_KEY"},
	}
}

func crmDescriptor() map[string]any {
	return map[string]any{
		"name":         "crm",
		"base_url":     "https://crm.example/api/v1/ext",
		"auth_headers": map[string]any{"X-API-Key": "$CRM_KEY"},
	}
}

func TestWithoutConnectionNamed_RemovesOnlyTheNamedOne(t *testing.T) {
	t.Parallel()
	raw := []any{mailDescriptor(), crmDescriptor()}
	remaining, removed := withoutConnectionNamed(raw, "agent-mail")
	if !removed {
		t.Fatal("expected removal")
	}
	if len(remaining) != 1 {
		t.Fatalf("want 1 remaining, got %d", len(remaining))
	}
	survivor := remaining[0].(map[string]any)
	if survivor["name"] != "crm" {
		t.Errorf("wrong survivor: %v", survivor["name"])
	}
	// The survivor must keep its real auth headers. Rebuilding this array from
	// the redacted ConnectionView would leave it bound but unauthenticated,
	// producing 401s on every call instead of an honest unbind.
	if !reflect.DeepEqual(survivor["auth_headers"], map[string]any{"X-API-Key": "$CRM_KEY"}) {
		t.Errorf("survivor lost its auth headers: %v", survivor["auth_headers"])
	}
}

func TestWithoutConnectionNamed_LastConnectionYieldsEmptyArray(t *testing.T) {
	t.Parallel()
	// The common case in world5: mail is the only connection. PatchAgentMetadata
	// refuses an empty array, which is why this path exists at all.
	remaining, removed := withoutConnectionNamed([]any{mailDescriptor()}, "agent-mail")
	if !removed {
		t.Fatal("expected removal")
	}
	if len(remaining) != 0 {
		t.Fatalf("want an empty array, got %v", remaining)
	}
	if remaining == nil {
		t.Error("must be an empty array, not nil, so it marshals as [] rather than null")
	}
}

func TestWithoutConnectionNamed_IsCaseInsensitive(t *testing.T) {
	t.Parallel()
	if _, removed := withoutConnectionNamed([]any{mailDescriptor()}, "Agent-Mail"); !removed {
		t.Error("connection names should match case-insensitively, as ConnectionContext keys them")
	}
	if _, removed := withoutConnectionNamed([]any{mailDescriptor()}, "  agent-mail  "); !removed {
		t.Error("surrounding whitespace should be tolerated")
	}
}

func TestWithoutConnectionNamed_UnknownNameIsNoop(t *testing.T) {
	t.Parallel()
	raw := []any{mailDescriptor()}
	remaining, removed := withoutConnectionNamed(raw, "nope")
	if removed {
		t.Error("unknown name must not report a removal")
	}
	if len(remaining) != 1 {
		t.Errorf("nothing should be dropped, got %d", len(remaining))
	}
}

func TestWithoutConnectionNamed_PreservesMalformedEntries(t *testing.T) {
	t.Parallel()
	// A descriptor we cannot parse is not ours to delete — dropping it would
	// mean a single bad row silently wipes a working connection.
	raw := []any{"garbage", map[string]any{"no_name": true}, mailDescriptor()}
	remaining, removed := withoutConnectionNamed(raw, "agent-mail")
	if !removed {
		t.Fatal("expected the mail descriptor to be removed")
	}
	if len(remaining) != 2 {
		t.Errorf("malformed entries should be preserved, got %v", remaining)
	}
}
