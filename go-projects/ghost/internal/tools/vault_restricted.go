package tools

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

// internalCollectionPrefix marks collections the Ghost runtime keeps for its own
// bookkeeping (__user_dialog, __agent_config, __user_skills). The convention is
// already enforced on the human surface — see
// fe-projects/ghost-agent-client-core/src/api/vaultPaths.ts — and this file is
// what makes the agent surface agree with it.
const internalCollectionPrefix = "__"

// isRestrictedCollectionName reports whether a collection is off-limits to the
// generic syscall.vault.* tools. Two kinds are withheld, for different reasons.
//
// The password book (vaultcrypto.CollectionName) is withheld because its entries
// are deliberately stored *unencrypted*: only the secret fields are ciphertext,
// so that name/account/url stay searchable (see ghost/docs/password-book.md).
// That design is sound, but it leaves the book reachable through a plain
// vault.search/read, which walks straight past the unlock gate that the
// syscall.password.* tools enforce. The crypto still holds — no secret leaks —
// but an agent that reads an entry sees the account beside a document *named*
// for a password and is one plausible inference away from reporting the account
// as the credential. Agents must go through syscall.password.*, where a locked
// book returns the unlock sentinel instead.
//
// The runtime's own collections are withheld because they are not user notes.
// __user_dialog is the consequential one: it stores the agent's prior turns, so
// an agent searching it can retrieve its own earlier answer and read it back as
// independent corroboration — a hallucination that cites itself. Prior turns
// reach the agent through its briefing and syscall.dialog.*, which is the
// path that carries the right provenance.
func isRestrictedCollectionName(name string) bool {
	n := strings.TrimSpace(name)
	if n == "" {
		return false
	}
	return strings.HasPrefix(n, internalCollectionPrefix) ||
		strings.EqualFold(n, vaultcrypto.CollectionName)
}

// restrictedCollectionErr explains the refusal in terms of what to do instead.
// Exit code is non-zero: unlike the password book's "locked" state, which is a
// user action away and so reports success (see syscall_password.go), naming a
// restricted collection is a caller error with no retry that would help.
func restrictedCollectionErr(name string) *types.ToolResult {
	if strings.EqualFold(strings.TrimSpace(name), vaultcrypto.CollectionName) {
		return &types.ToolResult{
			Output: fmt.Sprintf("vault: %q is the password book and is not reachable through syscall.vault.*; "+
				"use syscall.password.list to find an entry and syscall.password.get to place a password wrap "+
				"(copy references[].markdown into your reply; secrets never enter this conversation)", name),
			ExitCode: 1,
		}
	}
	return &types.ToolResult{
		Output: fmt.Sprintf("vault: %q is an internal runtime collection, not user content, and is not readable through syscall.vault.*; "+
			"use syscall.dialog.* to recall earlier conversation", name),
		ExitCode: 1,
	}
}

// cacheCollection records a name↔id pair in both directions. The reverse
// direction is what lets the guard resolve a UUID back to a name; see
// collectionRefRestricted.
func (vc *VaultContext) cacheCollection(name, id string) {
	if name == "" || id == "" {
		return
	}
	vc.collMu.Lock()
	vc.collCache[name] = id
	if vc.collNameByID == nil {
		vc.collNameByID = map[string]string{}
	}
	vc.collNameByID[id] = name
	vc.collMu.Unlock()
}

// collectionNameByID resolves a collection UUID to its name, refreshing the
// cache from the server on a miss.
//
// A miss that survives the refresh is reported as an empty name with no error:
// the id does not belong to this tenant, so the request behind it will 404 on
// its own. A transport failure is a real error and is surfaced, so that callers
// can fail closed rather than assume the id is harmless.
func (vc *VaultContext) collectionNameByID(ctx context.Context, id string) (string, error) {
	vc.collMu.RLock()
	name, ok := vc.collNameByID[id]
	vc.collMu.RUnlock()
	if ok {
		return name, nil
	}
	if _, err := vc.listCollections(ctx); err != nil {
		return "", err
	}
	vc.collMu.RLock()
	defer vc.collMu.RUnlock()
	return vc.collNameByID[id], nil
}

// listCollections fetches the tenant's collections and warms both caches.
func (vc *VaultContext) listCollections(ctx context.Context) ([]string, error) {
	out, err := vc.doJSON(ctx, http.MethodGet, "/v1/tenants/"+vc.TenantID+"/collections", nil)
	if err != nil {
		return nil, err
	}
	raw, _ := out["collections"].([]any)
	names := make([]string, 0, len(raw))
	for _, r := range raw {
		m, _ := r.(map[string]any)
		id, name := collectionIDName(m)
		if id == "" || name == "" {
			continue
		}
		vc.cacheCollection(name, id)
		names = append(names, name)
	}
	return names, nil
}

// collectionIDName reads the id/name pair out of a collections-list entry.
// gvsvd has serialized these with both Go field names and json tags over time,
// so both spellings are accepted.
func collectionIDName(m map[string]any) (id, name string) {
	if v, ok := m["ID"].(string); ok {
		id = v
	} else if v, ok := m["id"].(string); ok {
		id = v
	}
	if v, ok := m["Name"].(string); ok {
		name = v
	} else if v, ok := m["name"].(string); ok {
		name = v
	}
	return id, name
}

// collectionRefRestricted reports the restricted collection a ref names, or ""
// when the ref is allowed. ref may be a name, a UUID, or "" (meaning the
// binding's default collection).
//
// Resolving UUIDs back to names is load-bearing, not defensive tidiness:
// resolveCollection short-circuits on any UUID-shaped string without ever
// consulting the server, and syscall.vault.discover hands the agent the UUID of
// every collection it can see. A name-only deny-list would be bypassed by
// passing back the id the agent was just given.
func (vc *VaultContext) collectionRefRestricted(ctx context.Context, ref string) (string, error) {
	r := strings.TrimSpace(ref)
	if r == "" {
		// An empty ref resolves to the binding's default. Check that rather than
		// waving it through, so a binding whose default is a restricted
		// collection cannot be used to reach one by simply omitting the param.
		r = vc.defaultCollection()
	}
	if r == "" {
		return "", nil // no ref and no default; resolveCollection reports it
	}
	if !isUUID(r) {
		if isRestrictedCollectionName(r) {
			return r, nil
		}
		return "", nil
	}
	name, err := vc.collectionNameByID(ctx, r)
	if err != nil {
		return "", err
	}
	if isRestrictedCollectionName(name) {
		return name, nil
	}
	return "", nil
}

// guardCollection is the one-line check the collection-scoped vault tools run
// before resolving. It returns a non-nil ToolResult when the call must not
// proceed.
//
// This deliberately lives in the tools rather than in
// VaultContext.resolveCollection: the runtime itself writes __agent_config and
// reads __user_skills through the exported ResolveCollectionByName/DoBytes
// helpers on VaultContext (control.mirrorUserSkillsToVault,
// control.loadVaultUserSkills). Guarding the shared resolver would break those
// legitimate internal writers along with the agent-facing tools.
func (vc *VaultContext) guardCollection(ctx context.Context, ref string) *types.ToolResult {
	name, err := vc.collectionRefRestricted(ctx, ref)
	if err != nil {
		// Fail closed. If we cannot establish what this ref names, we cannot
		// establish that it is not the password book.
		return vaultErr(fmt.Errorf("cannot verify collection %q is reachable: %w", ref, err))
	}
	if name != "" {
		return restrictedCollectionErr(name)
	}
	return nil
}

// allowedSearchCollections returns the explicit collection list a search should
// send, with restricted collections removed.
//
// It must never return an empty list. GhostVault treats an absent or empty
// "collections" field as "search the whole tenant" (api/search.go
// resolveCollections returns a nil filter, and store/search.go then emits no
// collection predicate). So dropping restricted names from a request without
// replacing them would *widen* the search to include them rather than narrow
// it — the request would come back with password-book and dialog hits. When
// nothing is named and nothing is bound, the full collection list is enumerated
// and filtered so the request is always positively scoped.
func (vc *VaultContext) allowedSearchCollections(ctx context.Context, requested []string) ([]string, error) {
	candidates := requested
	if len(candidates) == 0 {
		candidates = vc.DefaultCollections
	}
	if len(candidates) == 0 {
		all, err := vc.listCollections(ctx)
		if err != nil {
			return nil, fmt.Errorf("cannot enumerate collections to scope the search: %w", err)
		}
		candidates = all
	}
	allowed := make([]string, 0, len(candidates))
	for _, c := range candidates {
		name, err := vc.collectionRefRestricted(ctx, c)
		if err != nil {
			return nil, fmt.Errorf("cannot verify collection %q is searchable: %w", c, err)
		}
		if name == "" {
			allowed = append(allowed, c)
		}
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("no searchable collections: every collection named is restricted " +
			"(the password book is reachable only through syscall.password.*)")
	}
	return allowed, nil
}
