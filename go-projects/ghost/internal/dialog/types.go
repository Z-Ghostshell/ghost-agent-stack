// Package dialog implements server-authoritative conversation threads for an
// agent. Dialogs are user-initiated, ordered turns persisted out-of-band to
// GhostVault under a TTL-bounded collection. See docs/dialog.md and
// docs/dialog-schema.md for the contract.
//
// Concepts:
//
//	Entry      — per-dialog metadata stored in the volume index.
//	Index      — atomic, JSON-on-disk per-agent registry of all live dialogs.
//	             Lives at {DataDir}/dialogs/index.json.
//	Binder     — resolves an inbound session_key (WS conn id, SSE request id,
//	             Slack thread key) into an Entry; lazy-creates when none
//	             matches.
//	VaultWriter — minimal HTTP client to upsert turn bodies into the
//	             user_dialog collection using the agent's GHOST_VAULT_KEY.
//	Loader     — reads recent turns of an active dialog and formats the
//	             <active_dialog> XML block injected into the LLM briefing.
package dialog

import "time"

// Kind identifies the audience and authorization boundary for a dialog.
type Kind string

const (
	// KindUser is the backward-compatible kind for normal user conversations.
	KindUser Kind = "user"
	// KindRemoteAdmin is reserved for the admin-key-protected gateway API.
	KindRemoteAdmin Kind = "remote_admin"
)

// CollectionName is the GhostVault collection that holds dialog turn bodies.
// It must be provisioned with forget_policy.ttl_seconds matching DefaultDialogTTLSeconds
// so document expiry and metadata expiry stay in lockstep.
//
// The "__" prefix marks it as a system-internal collection: user-facing
// "Create collection" UIs reject names starting with "__" so operators
// cannot accidentally shadow or delete it.
const CollectionName = "__user_dialog"

// DefaultDialogTTLSeconds is the default dialog retention window (30 days).
// Kept in sync with agent DialogTTLSeconds defaults and the vault collection
// forget_policy written at provision / lazy-create time.
const DefaultDialogTTLSeconds = 30 * 24 * 60 * 60

// Mode selects how a dialog is briefed. Empty and unknown values are note
// mode so indexes written before modes existed keep the vault-capable agent.
const (
	ModeNote = "note"
	ModeChat = "chat"
)

// EffectiveMode returns note unless the stored value is exactly chat.
func EffectiveMode(mode string) string {
	if mode == ModeChat {
		return ModeChat
	}
	return ModeNote
}

// Entry is the per-dialog metadata persisted in the volume index. The
// authoritative turn bodies live in GhostVault under
// {CollectionName}/{ID}/turn-NNNN.md.
type Entry struct {
	ID         string `json:"id"`          // ULID-like (using UUIDv4 for now).
	Kind       Kind   `json:"kind"`        // "user" | "remote_admin".
	Source     string `json:"source"`      // "ws" | "sse" | "slack".
	SessionKey string `json:"session_key"` // Transport-specific origin key.
	Title      string `json:"title"`       // First user turn truncated; mutable.
	// Mode is "note" (vault-capable agent) or "chat" (plain assistant).
	// Omitted on legacy rows; readers treat that as note.
	Mode      string    `json:"mode,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	ExpiresAt time.Time `json:"expires_at"` // Matches Vault forget_policy TTL.
	TurnCount int       `json:"turn_count"` // Last allocated turn (1-based).
	// ConsolidatedMemoryID, when non-empty, marks the dialog as already
	// archived by syscall.dialog.consolidate_mark. Stored as the row id
	// returned by the memory provider (best-effort; informational).
	ConsolidatedMemoryID string `json:"consolidated_memory_id,omitempty"`
}

// Expired returns true if ExpiresAt is set and in the past. Expired entries
// are filtered out by List and Find* helpers but kept on disk until the next
// index rewrite (the Vault forget worker is the authoritative cleaner).
func (e *Entry) Expired(now time.Time) bool {
	return !e.ExpiresAt.IsZero() && e.ExpiresAt.Before(now)
}
