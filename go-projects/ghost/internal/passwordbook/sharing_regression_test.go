package passwordbook

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

func TestSharingFailedInitCanRetry(t *testing.T) {
	svc, fv := newTestService(t)
	ctx := WithIdentity(context.Background(), Identity{PrincipalID: "owner", SessionID: "session"})
	fv.failWrites = func(path string) bool { return path == vaultcrypto.KeyringPath }
	if _, err := svc.Init(ctx, "owner-password-1!"); err == nil {
		t.Fatal("expected failed init")
	}
	if _, exists := fv.doc(vaultcrypto.SharingKeysPath); exists {
		t.Fatal("private key orphaned before wraps")
	}
	fv.failWrites = nil
	if _, err := svc.Init(ctx, "owner-password-1!"); err != nil {
		t.Fatal(err)
	}
	if info, err := svc.SharingKeyInfo(ctx); err != nil || !info.Ready {
		t.Fatalf("retry sharing %v %v", info, err)
	}
}
func TestSharingDamageDoesNotBlockOrdinaryUnlock(t *testing.T) {
	for _, mode := range []string{"missing", "corrupt", "inaccessible"} {
		t.Run(mode, func(t *testing.T) {
			svc, fv := newTestService(t)
			ctx := WithIdentity(context.Background(), Identity{PrincipalID: "owner", SessionID: "session"})
			init, err := svc.Init(ctx, "owner-password-1!")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Put(ctx, "entries/test", EntryInput{Account: "test", Secret: "ordinary"}); err != nil {
				t.Fatal(err)
			}
			fv.mu.Lock()
			doc := fv.docs[vaultcrypto.SharingKeysPath]
			switch mode {
			case "missing":
				delete(fv.docs, vaultcrypto.SharingKeysPath)
			case "corrupt":
				doc.body = []byte("corrupt")
				fv.docs[vaultcrypto.SharingKeysPath] = doc
			case "inaccessible":
				var body sharingKeyDocument
				_ = json.Unmarshal(doc.body, &body)
				body.DEKID = "unknown"
				doc.body, _ = json.Marshal(body)
				fv.docs[vaultcrypto.SharingKeysPath] = doc
			}
			fv.mu.Unlock()
			for _, recovery := range []bool{false, true} {
				_, _ = svc.Lock(ctx)
				pass, phrase := "owner-password-1!", ""
				if recovery {
					pass, phrase = "", init.RecoveryPhrase
				}
				if _, err := svc.Unlock(ctx, pass, phrase); err != nil {
					t.Fatalf("ordinary unlock %v", err)
				}
				if value, err := svc.RevealField(ctx, "entries/test", FieldSecret); err != nil || value.Value != "ordinary" {
					t.Fatalf("ordinary reveal %v %v", value, err)
				}
			}
			fv.mu.Lock()
			after, exists := fv.docs[vaultcrypto.SharingKeysPath]
			fv.mu.Unlock()
			if mode == "missing" && exists {
				t.Fatal("silently regenerated missing active key")
			}
			if mode != "missing" && string(after.body) != string(doc.body) {
				t.Fatal("damaged private record silently replaced")
			}
		})
	}
}
func TestSharingInitBootstrapFailureStillUnlocks(t *testing.T) {
	svc, fv := newTestService(t)
	ctx := WithIdentity(context.Background(), Identity{PrincipalID: "owner", SessionID: "session"})
	fv.failWrites = func(path string) bool { return path == vaultcrypto.SharingKeysPath }
	if _, err := svc.Init(ctx, "owner-password-1!"); err != nil {
		t.Fatal(err)
	}
	if status, err := svc.Status(ctx); err != nil || !status.Unlocked {
		t.Fatalf("ordinary status %v %v", status, err)
	}
	if info, err := svc.SharingKeyInfo(ctx); err != nil || info.Ready {
		t.Fatalf("unready sharing %v %v", info, err)
	}
}
func TestSharingPinnedReadIgnoresOnlyIndexing(t *testing.T) {
	for _, logical := range []bool{false, true} {
		t.Run(map[bool]string{false: "indexing", true: "metadata"}[logical], func(t *testing.T) {
			svc, fv := newTestService(t)
			ctx := context.Background()
			if _, err := svc.Init(ctx, "owner-password-1!"); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Put(ctx, "entries/test", EntryInput{Account: "test", Secret: "secret"}); err != nil {
				t.Fatal(err)
			}
			phase := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "/paths/entries/test") && r.Method == "GET" && r.URL.Query().Get("content") != "raw" {
					phase++
					md := map[string]any{"stable": "same"}
					if logical && phase > 1 {
						md["stable"] = "changed"
					}
					writeJSON(w, map[string]any{"version": map[string]any{"Status": phase, "Metadata": md}, "document": map[string]any{"RevisionSeq": 1}})
					return
				}
				fv.ServeHTTP(w, r)
			}))
			defer server.Close()
			svc.Client.Endpoint = server.URL
			_, err := svc.readSharingEntry(ctx, "entries/test")
			if logical && err == nil {
				t.Fatal("logical race accepted")
			}
			if !logical && err != nil {
				t.Fatalf("index-only race rejected %v", err)
			}
		})
	}
}
