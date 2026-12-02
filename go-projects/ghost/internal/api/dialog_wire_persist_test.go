package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialog"
)

func TestPersistDialogTurn_RevertsBumpWhenVaultUpsertFails(t *testing.T) {
	ix, err := dialog.NewIndex(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	entry, err := ix.Create(dialog.Entry{
		ID: "dlg-1", Source: dialog.SourceRemoteAdmin, SessionKey: "k",
		Kind: dialog.KindRemoteAdmin, CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections"):
			_ = json.NewEncoder(w).Encode(map[string]any{"collections": []any{}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/collections"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"detail":"missing capability: admin"}`)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)

	writer := dialog.NewVaultWriter(srv.URL+"/v1", "tenant-1", "key")
	writer.HTTP = srv.Client()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	if persistDialogTurn(context.Background(), ix, writer, entry.ID, "post hello", "Current draft\n\nhello", log) {
		t.Fatal("persistDialogTurn reported success after failed vault upsert")
	}

	got, err := ix.FindByID(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TurnCount != 0 {
		t.Fatalf("TurnCount = %d, want 0 after failed vault upsert", got.TurnCount)
	}
}

func TestPersistDialogTurn_RevertsBumpWhenWriterMissing(t *testing.T) {
	ix, err := dialog.NewIndex(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	_, err = ix.Create(dialog.Entry{
		ID: "dlg-2", Source: dialog.SourceWS, SessionKey: "k",
		CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if persistDialogTurn(context.Background(), ix, nil, "dlg-2", "hi", "hello", log) {
		t.Fatal("persistDialogTurn reported success without a writer")
	}
	got, err := ix.FindByID("dlg-2")
	if err != nil {
		t.Fatal(err)
	}
	if got.TurnCount != 0 {
		t.Fatalf("TurnCount = %d, want 0 when writer is nil", got.TurnCount)
	}
}
