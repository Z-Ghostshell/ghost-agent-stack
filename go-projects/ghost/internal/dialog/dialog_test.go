package dialog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIndex_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	ix, err := NewIndex(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e, err := ix.Create(Entry{
		ID:         "d1",
		Source:     SourceWS,
		SessionKey: "ws-abc",
		CreatedAt:  now,
		UpdatedAt:  now,
		ExpiresAt:  now.Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if e.ID != "d1" {
		t.Fatalf("wrong id: %q", e.ID)
	}
	// Re-open from disk; the entry should be there.
	ix2, err := NewIndex(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ix2.FindByID("d1")
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if got.SessionKey != "ws-abc" {
		t.Fatalf("session key not persisted: %q", got.SessionKey)
	}
	if _, err := ix2.FindByID("nope"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestIndex_BumpTurnAndList(t *testing.T) {
	ix, _ := NewIndex(t.TempDir())
	now := time.Now()
	for i, id := range []string{"a", "b"} {
		_, _ = ix.Create(Entry{
			ID: id, Source: SourceWS, SessionKey: id,
			CreatedAt: now.Add(time.Duration(i) * time.Second),
			UpdatedAt: now.Add(time.Duration(i) * time.Second),
			ExpiresAt: now.Add(time.Hour),
		})
	}
	turn, err := ix.BumpTurn("a", "first user msg", now.Add(2*time.Second))
	if err != nil || turn != 1 {
		t.Fatalf("first bump: turn=%d err=%v", turn, err)
	}
	turn, _ = ix.BumpTurn("a", "ignored", now.Add(3*time.Second))
	if turn != 2 {
		t.Fatalf("second bump: turn=%d", turn)
	}
	entry, _ := ix.FindByID("a")
	if !strings.HasPrefix(entry.Title, "first user msg") {
		t.Fatalf("title not set from first turn: %q", entry.Title)
	}
	list := ix.List(now.Add(4 * time.Second))
	if len(list) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(list))
	}
	if list[0].ID != "a" {
		t.Fatalf("expected newest-first: got %s", list[0].ID)
	}
}

func TestIndex_BumpTurnSlidesExpiresAt(t *testing.T) {
	ix, _ := NewIndex(t.TempDir())
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ttl := 30 * 24 * time.Hour
	_, err := ix.Create(Entry{
		ID: "d", Source: SourceWS, SessionKey: "k",
		CreatedAt: created, UpdatedAt: created, ExpiresAt: created.Add(ttl),
	})
	if err != nil {
		t.Fatal(err)
	}
	bumpAt := created.Add(10 * 24 * time.Hour)
	if _, err := ix.BumpTurn("d", "hello", bumpAt); err != nil {
		t.Fatal(err)
	}
	got, err := ix.FindByID("d")
	if err != nil {
		t.Fatal(err)
	}
	want := bumpAt.Add(ttl)
	if !got.ExpiresAt.Equal(want) {
		t.Fatalf("ExpiresAt = %s, want %s (last-activity + original TTL)", got.ExpiresAt, want)
	}
}

func TestIndex_RevertTurn(t *testing.T) {
	ix, _ := NewIndex(t.TempDir())
	now := time.Now()
	_, err := ix.Create(Entry{
		ID: "d", Source: SourceWS, SessionKey: "k",
		CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ix.BumpTurn("d", "hello", now); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.BumpTurn("d", "again", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := ix.RevertTurn("d"); err != nil {
		t.Fatal(err)
	}
	got, err := ix.FindByID("d")
	if err != nil {
		t.Fatal(err)
	}
	if got.TurnCount != 1 {
		t.Fatalf("TurnCount = %d, want 1", got.TurnCount)
	}
	if err := ix.RevertTurn("d"); err != nil {
		t.Fatal(err)
	}
	if err := ix.RevertTurn("d"); err != nil {
		t.Fatal(err)
	}
	got, _ = ix.FindByID("d")
	if got.TurnCount != 0 {
		t.Fatalf("TurnCount = %d, want 0 after extra reverts", got.TurnCount)
	}
	ix2, err := NewIndex(ix.dir)
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := ix2.FindByID("d")
	if err != nil {
		t.Fatal(err)
	}
	if persisted.TurnCount != 0 {
		t.Fatalf("persisted TurnCount = %d, want 0", persisted.TurnCount)
	}
}

func TestIndex_ExpiredFiltered(t *testing.T) {
	ix, _ := NewIndex(t.TempDir())
	now := time.Now()
	_, _ = ix.Create(Entry{
		ID: "expired", Source: SourceWS, SessionKey: "k",
		CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(-time.Hour),
	})
	if got := ix.List(now); len(got) != 0 {
		t.Fatalf("expected expired filtered, got %v", got)
	}
	if _, err := ix.FindBySessionKey(SourceWS, "k", now); err != ErrNotFound {
		t.Fatalf("expected expired not found via session, got %v", err)
	}
}

func TestBinder_Resolve(t *testing.T) {
	ix, _ := NewIndex(t.TempDir())
	fixedNow := time.Now()
	binder := NewBinder(ix, 3600)
	binder.now = func() time.Time { return fixedNow }
	ids := []string{"alpha", "beta"}
	i := 0
	binder.makeID = func() string {
		out := ids[i]
		i++
		return out
	}

	// First resolve with no session key match → lazy create.
	e1, err := binder.Resolve(SourceWS, "ws-1", "")
	if err != nil {
		t.Fatal(err)
	}
	if e1.ID != "alpha" {
		t.Fatalf("expected alpha, got %s", e1.ID)
	}
	// Same session key → reuse.
	e2, err := binder.Resolve(SourceWS, "ws-1", "")
	if err != nil {
		t.Fatal(err)
	}
	if e2.ID != "alpha" {
		t.Fatalf("expected reuse alpha, got %s", e2.ID)
	}
	// Different session key → new dialog.
	e3, err := binder.Resolve(SourceWS, "ws-2", "")
	if err != nil {
		t.Fatal(err)
	}
	if e3.ID != "beta" {
		t.Fatalf("expected beta, got %s", e3.ID)
	}
	// Explicit id → direct lookup.
	e4, err := binder.Resolve(SourceWS, "ignored", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if e4.ID != "alpha" {
		t.Fatalf("expected explicit alpha, got %s", e4.ID)
	}
	// Explicit id that is not found → error.
	if _, err := binder.Resolve(SourceWS, "ignored", "missing"); err == nil {
		t.Fatalf("expected error for unknown explicit id")
	}
}

func TestLoader_NoDialog(t *testing.T) {
	ix, _ := NewIndex(t.TempDir())
	loader := NewLoader(ix, nil)
	got, err := loader.Recent(context.Background(), "", 5, 1000)
	if err != nil || got != "" {
		t.Fatalf("empty dialog id should return empty: got=%q err=%v", got, err)
	}
}

func TestLoader_EmptyDialog(t *testing.T) {
	ix, _ := NewIndex(t.TempDir())
	now := time.Now()
	_, _ = ix.Create(Entry{ID: "d", Source: SourceWS, SessionKey: "k",
		CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour)})
	loader := NewLoader(ix, nil)
	got, err := loader.Recent(context.Background(), "d", 5, 1000)
	if err != nil || got != "" {
		t.Fatalf("dialog with no turns should return empty: got=%q err=%v", got, err)
	}
}

func TestFormatTurnMarkdown(t *testing.T) {
	out := FormatTurnMarkdown(3, time.Unix(0, 0).UTC(), "hi", "hello back")
	for _, want := range []string{"<!-- turn: 3 -->", "## user", "hi", "## assistant", "hello back"} {
		if !strings.Contains(out, want) {
			t.Errorf("formatted turn missing %q in:\n%s", want, out)
		}
	}
}

func TestParseTurnMarkdown_RoundTripMultiline(t *testing.T) {
	ts := time.Date(2026, 8, 15, 18, 30, 45, 0, time.FixedZone("offset", -7*60*60))
	body := FormatTurnMarkdown(12, ts, " first line\n\n## note\nsecond line ", " reply one\n\nreply two ")
	got, err := ParseTurnMarkdown(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.Turn != 12 || !got.Timestamp.Equal(ts) {
		t.Fatalf("metadata = turn %d at %s", got.Turn, got.Timestamp)
	}
	if got.User != "first line\n\n## note\nsecond line" {
		t.Fatalf("user = %q", got.User)
	}
	if got.Assistant != "reply one\n\nreply two" {
		t.Fatalf("assistant = %q", got.Assistant)
	}
}

func TestParseTurnMarkdown_RoundTripReservedHeadings(t *testing.T) {
	user := "Preserve this template:\n\n## assistant\n\nUser continuation"
	assistant := "Explain this response:\n\n## assistant\n\nAssistant continuation"
	body := FormatTurnMarkdown(2, time.Unix(0, 0), user, assistant)
	got, err := ParseTurnMarkdown(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.User != user || got.Assistant != assistant {
		t.Fatalf("parsed = %#v", got)
	}
}

func TestParseTurnMarkdown_LegacyDocument(t *testing.T) {
	body := "<!-- turn: 1 -->\n<!-- ts: 1970-01-01T00:00:00Z -->\n\n## user\n\nuser\n\n## assistant\n\nassistant\n"
	got, err := ParseTurnMarkdown(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.User != "user" || got.Assistant != "assistant" {
		t.Fatalf("parsed = %#v", got)
	}
}

func TestParseTurnMarkdown_CRLF(t *testing.T) {
	user := "first\r\n\r\n## assistant\r\n\r\nsecond"
	assistant := "reply\r\ncontinued"
	body := fmt.Sprintf(
		"<!-- turn: 1 -->\r\n<!-- ts: 1970-01-01T00:00:00Z -->\r\n<!-- user-bytes: %d -->\r\n\r\n## user\r\n\r\n%s\r\n\r\n## assistant\r\n\r\n%s\r\n",
		len(user), user, assistant,
	)
	got, err := ParseTurnMarkdown(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.User != user || got.Assistant != assistant {
		t.Fatalf("parsed = %#v", got)
	}
}

func TestParseTurnMarkdown_RejectsMalformedDocuments(t *testing.T) {
	valid := FormatTurnMarkdown(1, time.Unix(0, 0), "user", "assistant")
	tests := map[string]string{
		"missing metadata":  "## user\n\nuser\n\n## assistant\n\nassistant",
		"invalid turn":      strings.Replace(valid, "turn: 1", "turn: zero", 1),
		"invalid timestamp": strings.Replace(valid, "1970-01-01T00:00:00Z", "yesterday", 1),
		"missing user":      strings.Replace(valid, "## user", "## customer", 1),
		"missing assistant": strings.Replace(valid, "## assistant", "## agent", 1),
		"zero turn":         strings.Replace(valid, "turn: 1", "turn: 0", 1),
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseTurnMarkdown(body); err == nil {
				t.Fatal("expected parse error")
			}
		})
	}
}

func TestIndex_UpdateTitleAndRemove(t *testing.T) {
	ix, _ := NewIndex(t.TempDir())
	now := time.Now()
	e, _ := ix.Create(Entry{
		ID: "d1", Source: SourceWS, SessionKey: "k",
		Title: "old", CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour),
	})
	if err := ix.UpdateTitle("d1", "renamed", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	got, _ := ix.FindByID("d1")
	if got.Title != "renamed" {
		t.Fatalf("title: %q", got.Title)
	}
	if err := ix.Remove("d1"); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.FindByID("d1"); err != ErrNotFound {
		t.Fatalf("expected removed: %v", err)
	}
	_ = e
}

func TestIndex_UpdateModeLockedAfterFirstTurn(t *testing.T) {
	ix, err := NewIndex(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := ix.Create(Entry{
		ID: "d1", Source: SourceWS, SessionKey: "k", Mode: ModeChat,
		CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewIndex(ix.dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reloaded.FindByID("d1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != ModeChat {
		t.Fatalf("mode = %q, want chat", got.Mode)
	}
	if err := reloaded.UpdateMode("d1", ModeNote, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := reloaded.BumpTurn("d1", "hello", now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := reloaded.UpdateMode("d1", ModeChat, now.Add(3*time.Second)); !errors.Is(err, ErrModeLocked) {
		t.Fatalf("expected locked mode, got %v", err)
	}
	if err := reloaded.UpdateMode("d1", "agent", now); !errors.Is(err, ErrInvalidMode) {
		t.Fatalf("expected invalid mode, got %v", err)
	}
	final, _ := reloaded.FindByID("d1")
	if final.Mode != ModeNote || final.TurnCount != 1 {
		t.Fatalf("entry = %+v", final)
	}
}

func TestIndex_LegacyEntryDefaultsToNoteMode(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	legacy := `{"entries":[{"id":"legacy","source":"ws","session_key":"old","created_at":"` + now.Format(time.RFC3339Nano) + `","updated_at":"` + now.Format(time.RFC3339Nano) + `","expires_at":"` + now.Add(time.Hour).Format(time.RFC3339Nano) + `"}]}`
	if err := os.WriteFile(filepath.Join(dir, indexFileName), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	ix, err := NewIndex(dir)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := ix.FindByID("legacy")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Mode != ModeNote {
		t.Fatalf("mode = %q, want note", entry.Mode)
	}
}

func TestIndex_PathInsideDir(t *testing.T) {
	dir := t.TempDir()
	ix, _ := NewIndex(dir)
	if got := ix.Path(); filepath.Dir(got) != dir {
		t.Fatalf("path %s not inside %s", got, dir)
	}
}

func TestIndex_LegacyEntryDefaultsToUserKind(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	legacy := `{"entries":[{"id":"legacy","source":"ws","session_key":"old","created_at":"` + now.Format(time.RFC3339Nano) + `","updated_at":"` + now.Format(time.RFC3339Nano) + `","expires_at":"` + now.Add(time.Hour).Format(time.RFC3339Nano) + `"}]}`
	if err := os.WriteFile(filepath.Join(dir, indexFileName), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	ix, err := NewIndex(dir)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := ix.FindByIDAndKind("legacy", KindUser)
	if err != nil {
		t.Fatalf("legacy entry should be a user dialog: %v", err)
	}
	if entry.Kind != KindUser {
		t.Fatalf("kind = %q, want %q", entry.Kind, KindUser)
	}
	if _, err := ix.FindByIDAndKind("legacy", KindRemoteAdmin); err != ErrNotFound {
		t.Fatalf("remote-admin lookup = %v, want ErrNotFound", err)
	}
}

func TestIndex_KindIsolationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	ix, _ := NewIndex(dir)
	now := time.Now()
	for _, entry := range []Entry{
		{ID: "user", Kind: KindUser, Source: SourceSSE, SessionKey: "same", CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour)},
		{ID: "admin", Kind: KindRemoteAdmin, Source: SourceSSE, SessionKey: "same", CreatedAt: now, UpdatedAt: now.Add(time.Second), ExpiresAt: now.Add(time.Hour)},
	} {
		if _, err := ix.Create(entry); err != nil {
			t.Fatal(err)
		}
	}
	if got := ix.List(now); len(got) != 1 || got[0].ID != "user" {
		t.Fatalf("user list leaked another kind: %#v", got)
	}
	if got := ix.ListByKind(KindRemoteAdmin, now); len(got) != 1 || got[0].ID != "admin" {
		t.Fatalf("admin list = %#v", got)
	}
	if got, err := ix.FindBySessionKey(SourceSSE, "same", now); err != nil || got.ID != "user" {
		t.Fatalf("user session lookup = %#v, %v", got, err)
	}

	reopened, err := NewIndex(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.FindByIDAndKind("admin", KindRemoteAdmin); err != nil || got.Kind != KindRemoteAdmin {
		t.Fatalf("persisted admin kind = %#v, %v", got, err)
	}
}

func TestBinder_UserCannotResolveRemoteAdminDialog(t *testing.T) {
	ix, _ := NewIndex(t.TempDir())
	now := time.Now()
	_, err := ix.Create(Entry{
		ID: "admin", Kind: KindRemoteAdmin, Source: SourceRemoteAdmin,
		CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	binder := NewBinder(ix, 3600)
	if _, err := binder.Resolve(SourceSSE, "request", "admin"); err == nil {
		t.Fatal("user binder resolved a remote-admin dialog")
	}
	created, err := binder.CreateExplicitKind(KindRemoteAdmin, SourceRemoteAdmin, "", "ops", "")
	if err != nil {
		t.Fatal(err)
	}
	if created.Kind != KindRemoteAdmin || created.Source != SourceRemoteAdmin {
		t.Fatalf("created = %#v", created)
	}
}
