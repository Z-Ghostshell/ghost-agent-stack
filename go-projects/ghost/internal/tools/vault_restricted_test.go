package tools_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

// collectionsJSON is the canned /collections response used by the guard tests.
// It mixes user collections with the password book and the runtime's own
// bookkeeping collections, which is what a real Ghostline tenant looks like.
const collectionsJSON = `{"collections":[
	{"ID":"col-notes","Name":"notes"},
	{"ID":"col-pw","Name":"Password"},
	{"ID":"col-dlg","Name":"__user_dialog"},
	{"ID":"col-cfg","Name":"__agent_config"},
	{"ID":"col-skills","Name":"__user_skills"}
]}`

// serveCollections answers the collections lookup and records anything else, so
// a test can assert that a refused call never reached a document endpoint.
func serveCollections(stub *vaultStub) {
	stub.respond = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/collections") && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(collectionsJSON))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}
}

// The password book is reachable only through the unlock-gated
// syscall.password.* tools. Password *entries* are deliberately stored
// unencrypted so their non-secret fields stay searchable, which means nothing
// but this guard stops a plain vault.read from returning the account beside a
// document named for a password — the exact shape that led an agent to report
// an account address as the credential.
func TestVaultTools_RefusePasswordCollectionByName(t *testing.T) {
	cases := map[string]func(vc *tools.VaultContext) (exitCode int, output string){
		"read": func(vc *tools.VaultContext) (int, string) {
			res, _ := tools.NewSyscallVaultReadTool(vc).Execute(context.Background(),
				map[string]any{"path": "entries/text-ab849cde", "collection": "Password"})
			return res.ExitCode, res.Output
		},
		"list": func(vc *tools.VaultContext) (int, string) {
			res, _ := tools.NewSyscallVaultListTool(vc).Execute(context.Background(),
				map[string]any{"collection": "Password", "prefix": "entries/"})
			return res.ExitCode, res.Output
		},
		"write": func(vc *tools.VaultContext) (int, string) {
			res, _ := tools.NewSyscallVaultWriteTool(vc).Execute(context.Background(),
				map[string]any{"collection": "Password", "path": "entries/x", "content": "hi"})
			return res.ExitCode, res.Output
		},
		"delete": func(vc *tools.VaultContext) (int, string) {
			res, _ := tools.NewSyscallVaultDeleteTool(vc).Execute(context.Background(),
				map[string]any{"collection": "Password", "path": ".keyring"})
			return res.ExitCode, res.Output
		},
		"propose": func(vc *tools.VaultContext) (int, string) {
			res, _ := tools.NewSyscallVaultProposeTool(vc).Execute(context.Background(), map[string]any{
				"collection": "Password", "dialog_id": "dlg-1",
				"ops": []any{map[string]any{"op": "update", "path": "entries/x"}},
			})
			return res.ExitCode, res.Output
		},
		"read_draft": func(vc *tools.VaultContext) (int, string) {
			res, _ := tools.NewSyscallVaultReadDraftTool(vc).Execute(context.Background(),
				map[string]any{"collection": "Password", "path": "entries/x", "dialog_id": "dlg-1"})
			return res.ExitCode, res.Output
		},
	}

	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			stub := newVaultStub(t)
			serveCollections(stub)
			vc := newCtx(stub, "notes")

			exitCode, output := run(vc)
			if exitCode == 0 {
				t.Fatalf("%s allowed the password book; output=%q", name, output)
			}
			// The refusal has to name the way in, or the agent will just retry.
			if !strings.Contains(output, "syscall.password.") {
				t.Errorf("refusal should point at syscall.password.*, got %q", output)
			}
			if strings.Contains(stub.url, "col-pw") {
				t.Errorf("%s reached the password collection at %s", name, stub.url)
			}
		})
	}
}

// resolveCollection short-circuits on any UUID-shaped ref without consulting the
// server, and discover hands the agent the id of every collection. So a
// name-only deny-list would be bypassed by passing back the id just read from
// discover. The guard resolves ids to names before deciding.
func TestVaultRead_RefusesPasswordCollectionByUUID(t *testing.T) {
	const pwUUID = "4186c381-9562-43e3-960f-c3db972c745f"
	stub := newVaultStub(t)
	stub.respond = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/collections") && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"collections":[
				{"ID":"col-notes","Name":"notes"},
				{"ID":"` + pwUUID + `","Name":"Password"}
			]}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}
	vc := newCtx(stub, "notes")

	res, err := tools.NewSyscallVaultReadTool(vc).Execute(context.Background(),
		map[string]any{"path": "entries/text-ab849cde", "collection": pwUUID})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode == 0 {
		t.Fatalf("UUID bypassed the password-book guard; output=%q", res.Output)
	}
	if strings.Contains(stub.url, pwUUID) {
		t.Errorf("read reached the password collection at %s", stub.url)
	}
}

// __user_dialog holds the agent's own prior turns. An agent that searches it can
// retrieve its own earlier answer and read it back as corroboration — a
// hallucination that cites itself, which is how a wrong answer survived into a
// second turn. Earlier conversation reaches the agent through its briefing and
// syscall.dialog.*, which carry the right provenance.
func TestVaultTools_RefuseInternalCollections(t *testing.T) {
	for _, col := range []string{"__user_dialog", "__agent_config", "__user_skills"} {
		t.Run(col, func(t *testing.T) {
			stub := newVaultStub(t)
			serveCollections(stub)
			vc := newCtx(stub, "notes")

			res, _ := tools.NewSyscallVaultReadTool(vc).Execute(context.Background(),
				map[string]any{"path": "turn-0001.md", "collection": col})
			if res.ExitCode == 0 {
				t.Fatalf("read allowed internal collection %s; output=%q", col, res.Output)
			}
			if !strings.Contains(res.Output, "syscall.dialog.") {
				t.Errorf("refusal should point at syscall.dialog.*, got %q", res.Output)
			}
		})
	}
}

// Discover is the agent's map of the vault: a recall skill told to search every
// reachable collection searches exactly what this returns. Restricted
// collections must not appear, or the skill will faithfully sweep them.
func TestVaultDiscover_OmitsRestrictedCollections(t *testing.T) {
	stub := newVaultStub(t)
	serveCollections(stub)
	vc := newCtx(stub, "notes")

	res, err := tools.NewSyscallVaultDiscoverTool(vc).Execute(context.Background(), nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("discover failed: err=%v exit=%d out=%q", err, res.ExitCode, res.Output)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.Output), &out); err != nil {
		t.Fatalf("discover output not json: %v", err)
	}
	cols, _ := out["collections"].([]any)
	if len(cols) != 1 {
		t.Fatalf("collections = %v, want only notes", cols)
	}
	first, _ := cols[0].(map[string]any)
	if first["name"] != "notes" {
		t.Errorf("collections[0].name = %v, want notes", first["name"])
	}
	// The id must not leak either — it is the UUID bypass in another costume.
	if strings.Contains(res.Output, "col-pw") || strings.Contains(res.Output, "col-dlg") {
		t.Errorf("discover leaked a restricted collection id: %s", res.Output)
	}
}

// GhostVault treats an absent or empty "collections" field as "search the whole
// tenant" (api/search.go resolveCollections returns a nil filter). So a search
// with nothing bound and nothing requested must not simply omit the field —
// that would sweep the password book and the dialog history. The tool
// enumerates and filters instead, always scoping positively.
func TestVaultSearch_UnscopedSearchIsPositivelyScoped(t *testing.T) {
	stub := newVaultStub(t)
	serveCollections(stub)
	vc := newCtx(stub) // no bound default collections

	res, err := tools.NewSyscallVaultSearchTool(vc).Execute(context.Background(),
		map[string]any{"query": "test password"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("search failed: err=%v exit=%d out=%q", err, res.ExitCode, res.Output)
	}
	cols, ok := stub.body["collections"].([]any)
	if !ok || len(cols) == 0 {
		t.Fatalf("search sent no collections filter (= whole-tenant search): body=%s", stub.rawBody)
	}
	for _, c := range cols {
		if s, _ := c.(string); s != "notes" {
			t.Errorf("search included restricted collection %q", s)
		}
	}
}

// A recall skill fans out over every collection discover returned. If a stale or
// hand-written list still names a restricted one, drop it and search the rest
// rather than failing the whole recall.
func TestVaultSearch_FiltersRestrictedFromRequestedList(t *testing.T) {
	stub := newVaultStub(t)
	serveCollections(stub)
	vc := newCtx(stub, "notes")

	_, _ = tools.NewSyscallVaultSearchTool(vc).Execute(context.Background(), map[string]any{
		"query":       "test password",
		"collections": []any{"notes", "Password", "__user_dialog"},
	})
	cols, _ := stub.body["collections"].([]any)
	if len(cols) != 1 || cols[0] != "notes" {
		t.Fatalf("collections = %v, want [notes]", cols)
	}
}

// Filtering must not silently widen the search. When every requested collection
// is restricted there is nothing legitimate left to search, and sending an empty
// list would mean "whole tenant" — so the call fails instead.
func TestVaultSearch_AllRestrictedFailsRatherThanWidening(t *testing.T) {
	stub := newVaultStub(t)
	serveCollections(stub)
	vc := newCtx(stub, "notes")

	res, _ := tools.NewSyscallVaultSearchTool(vc).Execute(context.Background(), map[string]any{
		"query":       "test password",
		"collections": []any{"Password", "__user_dialog"},
	})
	if res.ExitCode == 0 {
		t.Fatalf("expected refusal when every collection is restricted, got %q", res.Output)
	}
	if strings.Contains(stub.url, "/search") {
		t.Errorf("a search request was sent anyway: %s", stub.url)
	}
}

// The password book is matched case-insensitively: the collection is
// provisioned as "Password", and a lowercase spelling must not slip past.
func TestVaultRead_PasswordCollectionMatchIsCaseInsensitive(t *testing.T) {
	for _, spelling := range []string{"password", "PASSWORD", " Password "} {
		t.Run(spelling, func(t *testing.T) {
			stub := newVaultStub(t)
			serveCollections(stub)
			vc := newCtx(stub, "notes")

			res, _ := tools.NewSyscallVaultReadTool(vc).Execute(context.Background(),
				map[string]any{"path": "entries/x", "collection": spelling})
			if res.ExitCode == 0 {
				t.Fatalf("spelling %q bypassed the guard; output=%q", spelling, res.Output)
			}
		})
	}
}

// A binding whose default collection is restricted must not become a way in via
// the empty-collection param, which resolveCollection expands to that default.
func TestVaultRead_RestrictedDefaultCollectionIsGuarded(t *testing.T) {
	stub := newVaultStub(t)
	serveCollections(stub)
	vc := newCtx(stub, "Password") // pathological binding

	res, _ := tools.NewSyscallVaultReadTool(vc).Execute(context.Background(),
		map[string]any{"path": "entries/x"}) // no collection param
	if res.ExitCode == 0 {
		t.Fatalf("empty collection param reached the restricted default; output=%q", res.Output)
	}
}

// Normal user collections must be entirely unaffected — the guard is a deny-list
// for two specific kinds of collection, not a change to how the vault is used.
func TestVaultTools_AllowOrdinaryCollections(t *testing.T) {
	stub := newVaultStub(t)
	serveCollections(stub)
	vc := newCtx(stub, "notes")

	res, err := tools.NewSyscallVaultReadTool(vc).Execute(context.Background(),
		map[string]any{"path": "inbox/2026-07-31-note.md", "collection": "notes"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("ordinary read refused: err=%v exit=%d out=%q", err, res.ExitCode, res.Output)
	}
	if !strings.Contains(stub.url, "col-notes") {
		t.Errorf("read did not reach the notes collection, got %s", stub.url)
	}
}
