package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialog"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialogctx"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/memory"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// fakeMemory captures Save calls so we can assert the dialog_archive source
// is forwarded without standing up a real memory provider.
type fakeMemory struct {
	last struct {
		content string
		source  memory.Source
	}
	calls int
}

func (f *fakeMemory) Save(content string, source memory.Source) error {
	f.calls++
	f.last.content = content
	f.last.source = source
	return nil
}
func (f *fakeMemory) Retrieve() (string, error)     { return "", nil }
func (f *fakeMemory) TotalBytes() (int64, error)    { return 0, nil }
func (f *fakeMemory) Consolidate(string, int) error { return nil }

func mkDialog(t *testing.T) (*dialog.Index, string) {
	t.Helper()
	ix, err := dialog.NewIndex(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e, err := ix.Create(dialog.Entry{
		ID: "d1", Source: dialog.SourceWS, SessionKey: "ws-1",
		CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	return ix, e.ID
}

func TestSyscallDialogList_NotConfigured(t *testing.T) {
	tool := NewSyscallDialogListTool(nil)
	res, err := tool.Execute(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == 0 {
		t.Fatalf("expected error exit when context not configured: %+v", res)
	}
}

func TestSyscallDialogList_ReturnsEntries(t *testing.T) {
	ix, _ := mkDialog(t)
	tool := NewSyscallDialogListTool(NewDialogContext("agent-x", ix, nil, nil))
	res, err := tool.Execute(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected ok: %+v", res)
	}
	var got struct {
		Dialogs []map[string]any `json:"dialogs"`
	}
	if err := json.Unmarshal([]byte(res.Output), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Dialogs) != 1 || got.Dialogs[0]["id"] != "d1" {
		t.Fatalf("unexpected list payload: %s", res.Output)
	}
}

func TestSyscallDialogRead_RequiresID(t *testing.T) {
	ix, _ := mkDialog(t)
	tool := NewSyscallDialogReadTool(NewDialogContext("a", ix, nil, nil))
	res, _ := tool.Execute(context.Background(), map[string]any{})
	if res.ExitCode == 0 || !strings.Contains(res.Output, "dialog_id") {
		t.Fatalf("expected dialog_id error: %+v", res)
	}
}

func TestSyscallDialogTools_BlockUserHistoryFromRemoteAdminDialog(t *testing.T) {
	ix, userID := mkDialog(t)
	now := time.Now()
	admin, err := ix.Create(dialog.Entry{
		ID: "admin", Kind: dialog.KindRemoteAdmin, Source: dialog.SourceRemoteAdmin,
		CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := dialogctx.With(context.Background(), admin.ID)
	dc := NewDialogContext("a", ix, nil, &fakeMemory{})
	checks := []struct {
		name string
		tool interface {
			Execute(context.Context, map[string]any) (*types.ToolResult, error)
		}
		params map[string]any
	}{
		{"list", NewSyscallDialogListTool(dc), nil},
		{"read", NewSyscallDialogReadTool(dc), map[string]any{"dialog_id": userID}},
		{"consolidate", NewSyscallDialogConsolidateMarkTool(dc), map[string]any{"dialog_id": userID, "summary": "leak"}},
	}
	for _, check := range checks {
		res, executeErr := check.tool.Execute(ctx, check.params)
		if executeErr != nil {
			t.Fatal(executeErr)
		}
		if res.ExitCode == 0 || !strings.Contains(res.Output, "unavailable from this dialog kind") {
			t.Fatalf("%s unexpectedly exposed user dialogs: %+v", check.name, res)
		}
	}
}

func TestSyscallDialogConsolidateMark_WritesArchive(t *testing.T) {
	ix, did := mkDialog(t)
	mem := &fakeMemory{}
	tool := NewSyscallDialogConsolidateMarkTool(NewDialogContext("a", ix, nil, mem))
	res, err := tool.Execute(context.Background(), map[string]any{
		"dialog_id": did,
		"summary":   "user wanted to plan a trip",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected ok: %+v", res)
	}
	if mem.calls != 1 || mem.last.source != memory.SourceDialogArchive {
		t.Fatalf("memory not saved with dialog_archive source: %+v", mem)
	}
	// MarkConsolidated stores an empty memory id here because the Provider
	// doesn't return one; we still expect the entry to remain queryable.
	if _, err := ix.FindByID(did); err != nil {
		t.Fatalf("entry should still exist: %v", err)
	}
}

func TestSyscallDialogConsolidateMark_RequiresMemory(t *testing.T) {
	ix, did := mkDialog(t)
	tool := NewSyscallDialogConsolidateMarkTool(NewDialogContext("a", ix, nil, nil))
	res, _ := tool.Execute(context.Background(), map[string]any{
		"dialog_id": did, "summary": "x",
	})
	if res.ExitCode == 0 || !strings.Contains(res.Output, "memory provider") {
		t.Fatalf("expected memory error: %+v", res)
	}
}
