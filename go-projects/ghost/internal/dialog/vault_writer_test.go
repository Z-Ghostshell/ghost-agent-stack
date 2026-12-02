package dialog

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPurgeDialog_MissingCollectionIsNoop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections") {
			_ = json.NewEncoder(w).Encode(map[string]any{"collections": []any{}})
			return
		}
		t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
	}))
	t.Cleanup(srv.Close)

	w := NewVaultWriter(srv.URL+"/v1", "tenant-1", "key")
	w.HTTP = srv.Client()
	if err := w.PurgeDialog(context.Background(), "dialog-1", 3); err != nil {
		t.Fatalf("purge with missing collection: %v", err)
	}
}

func TestResolveCollectionID_LazyCreates(t *testing.T) {
	var createdBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections"):
			_ = json.NewEncoder(w).Encode(map[string]any{"collections": []any{}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/collections"):
			raw, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(raw, &createdBody); err != nil {
				t.Fatalf("decode create body: %v", err)
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"ID": "col-new", "Name": CollectionName})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)

	w := NewVaultWriter(srv.URL+"/v1", "tenant-1", "key")
	w.HTTP = srv.Client()
	id, err := w.resolveCollectionID(context.Background())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if id != "col-new" {
		t.Fatalf("id = %q", id)
	}
	if createdBody["name"] != CollectionName {
		t.Fatalf("create name = %#v", createdBody["name"])
	}
	fp, ok := createdBody["forget_policy"].(map[string]any)
	if !ok {
		t.Fatalf("missing forget_policy: %#v", createdBody)
	}
	if fp["kind"] != "ttl" {
		t.Fatalf("forget_policy.kind = %#v", fp["kind"])
	}
	if int(fp["ttl_seconds"].(float64)) != DefaultDialogTTLSeconds {
		t.Fatalf("forget_policy.ttl_seconds = %#v", fp["ttl_seconds"])
	}
}

func TestRefreshDialogExpiry_RequestShape(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"collections": []map[string]any{
					{"ID": "col-1", "Name": CollectionName},
				},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/expiry"):
			gotMethod = r.Method
			gotPath = r.URL.Path
			raw, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(raw, &gotBody); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"updated": 2})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)

	w := NewVaultWriter(srv.URL+"/v1", "tenant-1", "key")
	w.HTTP = srv.Client()
	expires := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	if err := w.RefreshDialogExpiry(context.Background(), "dlg-abc", expires); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if gotMethod != http.MethodPost {
		t.Fatalf("method = %q", gotMethod)
	}
	if !strings.HasSuffix(gotPath, "/tenants/tenant-1/collections/col-1/expiry") {
		t.Fatalf("path = %q", gotPath)
	}
	wantPrefix := CollectionName + "/dlg-abc/"
	if gotBody["prefix"] != wantPrefix {
		t.Fatalf("prefix = %#v, want %q", gotBody["prefix"], wantPrefix)
	}
	if gotBody["expires_at"] != "2026-02-01T12:00:00Z" {
		t.Fatalf("expires_at = %#v", gotBody["expires_at"])
	}
}
