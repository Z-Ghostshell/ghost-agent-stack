package passwordbook

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

func TestService_BundleLifecycle(t *testing.T) {
	svc, fv := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	gmail, err := svc.Put(ctx, "", EntryInput{Name: "Gmail", Account: "me@gmail.com", Secret: testSecret})
	if err != nil {
		t.Fatal(err)
	}
	github, err := svc.Put(ctx, "", EntryInput{Name: "GitHub", Account: "me", Secret: testSecret})
	if err != nil {
		t.Fatal(err)
	}

	created, err := svc.PutBundle(ctx, "", BundleInput{
		Name: " Work ", Memo: "shared with the team",
		Entries: []string{gmail.Path, github.Path, gmail.Path},
	})
	if err != nil {
		t.Fatalf("PutBundle: %v", err)
	}
	if !strings.HasPrefix(created.Path, vaultcrypto.BundlePrefix+"work-") || created.ID == "" {
		t.Fatalf("created = %+v", created)
	}
	if created.Name != "Work" || len(created.Entries) != 2 {
		t.Fatalf("name not trimmed or members not deduplicated: %+v", created)
	}
	d, ok := fv.doc(created.Path)
	if !ok || d.mime != vaultcrypto.MIMEBundle {
		t.Fatalf("bundle document = %+v, %v", d, ok)
	}
	if strings.Contains(string(d.body), testSecret) {
		t.Fatal("bundle stored a member secret")
	}
	if strings.Contains(string(d.body), `"kind"`) {
		t.Fatalf("new bundle stored a kind: %s", d.body)
	}

	// Bundles are not entries: the entry listing must not pick them up.
	entries, err := svc.List(ctx)
	if err != nil || len(entries) != 2 {
		t.Fatalf("List = %d entries, %v", len(entries), err)
	}

	// A document written when bundles were one kind still loads, and a rewrite drops that kind.
	legacy, _ := json.Marshal(map[string]any{
		"v": bundleVersion, "id": created.ID, "name": created.Name, "kind": KindPassword,
		"entries": created.Entries, "created_at": "2020-01-01T00:00:00Z", "updated_at": "2020-01-01T00:00:00Z",
	})
	fv.mu.Lock()
	stored := fv.docs[created.Path]
	stored.body = legacy
	fv.docs[created.Path] = stored
	fv.mu.Unlock()
	loaded, err := svc.GetBundle(ctx, created.Path)
	if err != nil || loaded.Name != "Work" || len(loaded.Entries) != 2 {
		t.Fatalf("legacy bundle = %+v, %v", loaded, err)
	}

	// Omitting entries on update keeps the members.
	updated, err := svc.PutBundle(ctx, created.Path, BundleInput{Name: "Work accounts", Memo: "rotated"})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.ID != created.ID || len(updated.Entries) != 2 || updated.Memo != "rotated" {
		t.Fatalf("updated = %+v", updated)
	}
	rewritten, ok := fv.doc(created.Path)
	if !ok || strings.Contains(string(rewritten.body), `"kind"`) {
		t.Fatalf("rewrite kept a legacy kind: %s", rewritten.body)
	}

	// Listing works while locked; writes do not.
	if _, err := svc.Lock(ctx); err != nil {
		t.Fatal(err)
	}
	listed, err := svc.ListBundles(ctx)
	if err != nil || len(listed) != 1 || listed[0].Name != "Work accounts" {
		t.Fatalf("ListBundles while locked = %+v, %v", listed, err)
	}
	if _, err := svc.PutBundle(ctx, created.Path, BundleInput{Name: "x"}); !errors.Is(err, ErrLocked) {
		t.Fatalf("PutBundle while locked: err = %v", err)
	}
	if err := svc.DeleteBundle(ctx, created.Path); !errors.Is(err, ErrLocked) {
		t.Fatalf("DeleteBundle while locked: err = %v", err)
	}
	if _, err := svc.Unlock(ctx, testPassphrase, ""); err != nil {
		t.Fatal(err)
	}

	// Deleting a member entry drops it from the bundle.
	if err := svc.Delete(ctx, gmail.Path); err != nil {
		t.Fatal(err)
	}
	after, err := svc.GetBundle(ctx, created.Path)
	if err != nil || len(after.Entries) != 1 || after.Entries[0] != github.Path {
		t.Fatalf("bundle after member delete = %+v, %v", after, err)
	}

	// Deleting the bundle leaves its entries alone.
	if err := svc.DeleteBundle(ctx, created.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetBundle(ctx, created.Path); !errors.Is(err, ErrBundleNotFound) {
		t.Fatalf("deleted bundle: err = %v", err)
	}
	if _, err := svc.Get(ctx, github.Path); err != nil {
		t.Fatalf("member entry removed with bundle: %v", err)
	}
}

func TestService_BundleAcceptsMixedKinds(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	login, err := svc.Put(ctx, "", EntryInput{Name: "Gmail", Account: "me@gmail.com", Secret: testSecret})
	if err != nil {
		t.Fatal(err)
	}
	key, err := svc.Put(ctx, "", EntryInput{Kind: KindAPIKey, Platform: "OpenAI", APIKey: "sk-test"})
	if err != nil {
		t.Fatal(err)
	}

	bundle, err := svc.PutBundle(ctx, "", BundleInput{Name: "Mixed", Entries: []string{login.Path, key.Path}})
	if err != nil {
		t.Fatalf("mixed kinds: %v", err)
	}
	if len(bundle.Entries) != 2 {
		t.Fatalf("members = %v", bundle.Entries)
	}
	updated, err := svc.PutBundle(ctx, bundle.Path, BundleInput{Name: "Mixed", Entries: []string{key.Path}})
	if err != nil || len(updated.Entries) != 1 || updated.Entries[0] != key.Path {
		t.Fatalf("narrowing members = %+v, %v", updated, err)
	}
	widened, err := svc.PutBundle(ctx, bundle.Path, BundleInput{Name: "Mixed", Entries: []string{key.Path, login.Path}})
	if err != nil || len(widened.Entries) != 2 {
		t.Fatalf("adding another kind = %+v, %v", widened, err)
	}
	if _, err := svc.PutBundle(ctx, "", BundleInput{Name: "Ghost", Entries: []string{"entries/missing"}}); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("missing member: err = %v", err)
	}
	if _, err := svc.PutBundle(ctx, "", BundleInput{Name: "Escape", Entries: []string{vaultcrypto.KeyringPath}}); err == nil {
		t.Fatal("bundle accepted a non-entry member path")
	}
	if _, err := svc.PutBundle(ctx, "", BundleInput{Name: "  "}); !errors.Is(err, ErrBundleName) {
		t.Fatalf("blank name: err = %v", err)
	}
}

func TestParseBundle_LegacyKind(t *testing.T) {
	legacy, err := ParseBundle([]byte(`{"v":1,"id":"abc","name":"Old","kind":"password","entries":["entries/a"]}`))
	if err != nil || legacy.Kind != KindPassword || legacy.Name != "Old" || len(legacy.Entries) != 1 {
		t.Fatalf("legacy = %+v, %v", legacy, err)
	}
	fresh, err := ParseBundle([]byte(`{"v":1,"id":"def","name":"New","entries":[]}`))
	if err != nil || fresh.Kind != "" || fresh.Name != "New" {
		t.Fatalf("fresh = %+v, %v", fresh, err)
	}
	if _, err := ParseBundle([]byte(`{"v":1,"name":"no id","entries":[]}`)); !errors.Is(err, ErrBundleNotFound) {
		t.Fatalf("missing id: err = %v", err)
	}
}

func TestValidateBundlePath(t *testing.T) {
	for _, p := range []string{"bundles/work-1a2b3c4d", "/bundles/x"} {
		if err := ValidateBundlePath(p); err != nil {
			t.Errorf("ValidateBundlePath(%q) = %v", p, err)
		}
	}
	for _, p := range []string{"", "bundles/", "entries/x", ".keyring", "bundles/../.keyring", "bundles/a/b"} {
		if err := ValidateBundlePath(p); err == nil {
			t.Errorf("ValidateBundlePath(%q) accepted", p)
		}
	}
}
