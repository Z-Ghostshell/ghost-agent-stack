package dialog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// VaultWriter is a tiny HTTP client used by Ghost's transport layer to
// persist dialog turn bodies to GhostVault out-of-band from the agent loop.
// It intentionally does not depend on internal/tools to keep the dialog
// package self-contained and free of circular imports.
//
// One VaultWriter is constructed per agent and shared across transports.
// The Endpoint should already include /v1 (e.g. https://vault/v1) to match
// the convention used by the syscall.vault.* tools.
type VaultWriter struct {
	Endpoint string
	TenantID string
	APIKey   string
	HTTP     *http.Client

	// Cached UUID of the user_dialog collection. gvsvd's
	// /collections/{collectionID}/paths route requires a UUID, not a name,
	// so we resolve once and reuse. Guarded by collMu.
	collMu sync.RWMutex
	collID string
}

// NewVaultWriter returns a VaultWriter with a reasonable default timeout.
// Pass an http.Client with a custom transport (e.g. for tests) when needed.
func NewVaultWriter(endpoint, tenantID, apiKey string) *VaultWriter {
	return &VaultWriter{
		Endpoint: strings.TrimRight(strings.TrimSpace(endpoint), "/"),
		TenantID: tenantID,
		APIKey:   apiKey,
		HTTP:     &http.Client{Timeout: 30 * time.Second},
	}
}

// ErrNotConfigured is returned when the writer is invoked without a valid
// endpoint/tenant/key. The transport should log + skip the write instead of
// failing the user-facing turn.
var ErrNotConfigured = errors.New("dialog: vault writer not configured")

// Configured reports whether the writer has everything it needs to make a
// request. Callers should check this before each write.
func (w *VaultWriter) Configured() bool {
	return w != nil && w.Endpoint != "" && w.TenantID != "" && w.APIKey != ""
}

// turnPath returns the GhostVault document path for a given dialog + turn.
// Per docs/dialog-schema.md: user_dialog/{dialog_id}/turn-NNNN.md.
func turnPath(dialogID string, turnN int) string {
	return fmt.Sprintf("%s/%s/turn-%04d.md", CollectionName, dialogID, turnN)
}

// resolveCollectionID returns the UUID of the user_dialog collection,
// fetching and caching it on first use. gvsvd's path routes require a UUID;
// passing the name yields "invalid UUID length" 400s.
//
// When the collection is missing, lazily creates it with the default 30d
// forget_policy (agent keys are provisioned with admin). This covers tenants
// provisioned before __user_dialog was part of the stack checklist.
func (w *VaultWriter) resolveCollectionID(ctx context.Context) (string, error) {
	w.collMu.RLock()
	if id := w.collID; id != "" {
		w.collMu.RUnlock()
		return id, nil
	}
	w.collMu.RUnlock()

	id, err := w.lookupCollectionID(ctx)
	if err != nil {
		return "", err
	}
	if id != "" {
		w.collMu.Lock()
		w.collID = id
		w.collMu.Unlock()
		return id, nil
	}

	created, err := w.createCollection(ctx)
	if err != nil {
		// Race: another writer may have created it between list and create.
		if id, lookupErr := w.lookupCollectionID(ctx); lookupErr == nil && id != "" {
			w.collMu.Lock()
			w.collID = id
			w.collMu.Unlock()
			return id, nil
		}
		return "", err
	}
	w.collMu.Lock()
	w.collID = created
	w.collMu.Unlock()
	return created, nil
}

func (w *VaultWriter) lookupCollectionID(ctx context.Context) (string, error) {
	endpoint := fmt.Sprintf("%s/tenants/%s/collections", w.Endpoint, w.TenantID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+w.APIKey)
	resp, err := w.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("dialog: vault list collections: http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	// gvsvd serializes store.Collection with default Go JSON, which emits
	// PascalCase field names. Accept both PascalCase and snake_case so the
	// loader is robust to future tagged variants.
	var out struct {
		Collections []map[string]any `json:"collections"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("dialog: vault list collections decode: %w", err)
	}
	for _, c := range out.Collections {
		name := stringField(c, "Name", "name")
		id := stringField(c, "ID", "id")
		if name == CollectionName && id != "" {
			return id, nil
		}
	}
	return "", nil
}

func (w *VaultWriter) createCollection(ctx context.Context) (string, error) {
	endpoint := fmt.Sprintf("%s/tenants/%s/collections", w.Endpoint, w.TenantID)
	payload, _ := json.Marshal(map[string]any{
		"name": CollectionName,
		"forget_policy": map[string]any{
			"kind":        "ttl",
			"ttl_seconds": DefaultDialogTTLSeconds,
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+w.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		hint := ""
		if resp.StatusCode == http.StatusForbidden {
			hint = "; provision " + CollectionName + " with a tenant admin key (30d forget_policy) and grant the runtime vault user write"
		}
		return "", fmt.Errorf("dialog: vault create collection %q: http %d: %s%s", CollectionName, resp.StatusCode, strings.TrimSpace(string(body)), hint)
	}
	var created map[string]any
	if err := json.Unmarshal(body, &created); err != nil {
		return "", fmt.Errorf("dialog: vault create collection decode: %w", err)
	}
	id := stringField(created, "ID", "id")
	if id == "" {
		return "", fmt.Errorf("dialog: vault create collection %q: missing id in response", CollectionName)
	}
	return id, nil
}

// stringField returns the first string-valued entry from m matched by keys.
func stringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

// PersistedTurn is the structured representation of a turn document stored in
// GhostVault by FormatTurnMarkdown.
type PersistedTurn struct {
	Turn      int       `json:"turn"`
	Timestamp time.Time `json:"timestamp"`
	User      string    `json:"user"`
	Assistant string    `json:"assistant"`
}

// FormatTurnMarkdown renders a single turn (user + assistant) as the
// markdown body persisted to GhostVault. The format is stable so the loader
// and syscall.dialog.read can parse it back.
func FormatTurnMarkdown(turnN int, ts time.Time, user, assistant string) string {
	user = strings.TrimSpace(user)
	assistant = strings.TrimSpace(assistant)
	var b strings.Builder
	fmt.Fprintf(&b, "<!-- turn: %d -->\n", turnN)
	fmt.Fprintf(&b, "<!-- ts: %s -->\n", ts.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "<!-- user-bytes: %d -->\n", len(user))
	b.WriteString("\n## user\n\n")
	b.WriteString(user)
	b.WriteString("\n\n## assistant\n\n")
	b.WriteString(assistant)
	b.WriteString("\n")
	return b.String()
}

// ParseTurnMarkdown parses the stable document shape emitted by
// FormatTurnMarkdown. It rejects malformed metadata and section boundaries so
// callers can skip corrupt Vault documents instead of presenting partial data.
func ParseTurnMarkdown(body string) (PersistedTurn, error) {
	const (
		turnPrefix      = "<!-- turn: "
		timestampPrefix = "<!-- ts: "
		userBytesPrefix = "<!-- user-bytes: "
		commentSuffix   = " -->"
	)

	var out PersistedTurn
	firstNewline := strings.IndexByte(body, '\n')
	if firstNewline < 0 {
		return out, errors.New("dialog: parse turn: missing metadata")
	}
	newline := "\n"
	turnLine := body[:firstNewline]
	if strings.HasSuffix(turnLine, "\r") {
		newline = "\r\n"
		turnLine = strings.TrimSuffix(turnLine, "\r")
	}
	remainder := body[firstNewline+1:]
	secondNewline := strings.IndexByte(remainder, '\n')
	if secondNewline < 0 {
		return out, errors.New("dialog: parse turn: missing timestamp")
	}
	timestampLine := strings.TrimSuffix(remainder[:secondNewline], "\r")
	sections := remainder[secondNewline+1:]
	if newline == "\r\n" && !strings.HasSuffix(remainder[:secondNewline], "\r") {
		return out, errors.New("dialog: parse turn: inconsistent metadata newlines")
	}

	if !strings.HasPrefix(turnLine, turnPrefix) || !strings.HasSuffix(turnLine, commentSuffix) {
		return out, errors.New("dialog: parse turn: invalid turn metadata")
	}
	turnText := strings.TrimSuffix(strings.TrimPrefix(turnLine, turnPrefix), commentSuffix)
	turnN, err := strconv.Atoi(turnText)
	if err != nil || turnN <= 0 {
		return out, errors.New("dialog: parse turn: invalid turn number")
	}
	if !strings.HasPrefix(timestampLine, timestampPrefix) || !strings.HasSuffix(timestampLine, commentSuffix) {
		return out, errors.New("dialog: parse turn: invalid timestamp metadata")
	}
	timestampText := strings.TrimSuffix(strings.TrimPrefix(timestampLine, timestampPrefix), commentSuffix)
	ts, err := time.Parse(time.RFC3339, timestampText)
	if err != nil {
		return out, fmt.Errorf("dialog: parse turn: invalid timestamp: %w", err)
	}
	userBytes := -1
	if strings.HasPrefix(sections, userBytesPrefix) {
		metadataEnd := strings.IndexByte(sections, '\n')
		if metadataEnd < 0 {
			return out, errors.New("dialog: parse turn: invalid user length")
		}
		lengthLine := strings.TrimSuffix(sections[:metadataEnd], "\r")
		if !strings.HasSuffix(lengthLine, commentSuffix) {
			return out, errors.New("dialog: parse turn: invalid user length")
		}
		lengthText := strings.TrimSuffix(strings.TrimPrefix(lengthLine, userBytesPrefix), commentSuffix)
		userBytes, err = strconv.Atoi(lengthText)
		if err != nil || userBytes < 0 {
			return out, errors.New("dialog: parse turn: invalid user length")
		}
		sections = sections[metadataEnd+1:]
	}
	userBoundary := newline + "## user" + newline + newline
	assistantBoundary := newline + newline + "## assistant" + newline + newline
	if !strings.HasPrefix(sections, userBoundary) {
		return out, errors.New("dialog: parse turn: missing user section")
	}
	sections = strings.TrimPrefix(sections, userBoundary)
	boundaryAt := strings.Index(sections, assistantBoundary)
	if userBytes >= 0 {
		if userBytes > len(sections) || !strings.HasPrefix(sections[userBytes:], assistantBoundary) {
			return out, errors.New("dialog: parse turn: invalid user length")
		}
		boundaryAt = userBytes
	}
	if boundaryAt < 0 {
		return out, errors.New("dialog: parse turn: missing assistant section")
	}

	out.Turn = turnN
	out.Timestamp = ts
	out.User = strings.TrimSpace(sections[:boundaryAt])
	out.Assistant = strings.TrimSpace(sections[boundaryAt+len(assistantBoundary):])
	return out, nil
}

// UpsertTurn writes turn-NNNN.md to the user_dialog collection. The
// expires_at query param honors the agent's TTL — the per-collection
// forget_policy is the safety net, the per-write override keeps the
// document expiry aligned with the index Entry.ExpiresAt even if the
// policy is changed later. Returns ErrNotConfigured when wiring is missing.
func (w *VaultWriter) UpsertTurn(ctx context.Context, dialogID string, turnN int, ts time.Time, user, assistant string, expiresAt time.Time) error {
	if !w.Configured() {
		return ErrNotConfigured
	}
	cid, err := w.resolveCollectionID(ctx)
	if err != nil {
		return err
	}
	body := []byte(FormatTurnMarkdown(turnN, ts, user, assistant))
	q := url.Values{}
	q.Set("wait", "true")
	q.Set("mime", "text/markdown")
	if !expiresAt.IsZero() {
		q.Set("expires_at", expiresAt.UTC().Format(time.RFC3339))
	}
	endpoint := fmt.Sprintf("%s/tenants/%s/collections/%s/paths/%s?%s",
		w.Endpoint, w.TenantID, cid, encodePath(turnPath(dialogID, turnN)), q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+w.APIKey)
	req.Header.Set("Content-Type", "text/markdown")
	resp, err := w.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("dialog: vault upsert turn %s/%d: http %d: %s", dialogID, turnN, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// ReadTurn fetches a single turn body for the loader / syscall.dialog.read.
func (w *VaultWriter) ReadTurn(ctx context.Context, dialogID string, turnN int) (string, error) {
	if !w.Configured() {
		return "", ErrNotConfigured
	}
	cid, err := w.resolveCollectionID(ctx)
	if err != nil {
		return "", err
	}
	endpoint := fmt.Sprintf("%s/tenants/%s/collections/%s/paths/%s?content=raw",
		w.Endpoint, w.TenantID, cid, encodePath(turnPath(dialogID, turnN)))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+w.APIKey)
	resp, err := w.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", ErrNotFound
	}
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("dialog: vault read turn %s/%d: http %d: %s", dialogID, turnN, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return string(b), nil
}

// DeleteTurn soft-deletes a single turn document in GhostVault.
func (w *VaultWriter) DeleteTurn(ctx context.Context, dialogID string, turnN int) error {
	if !w.Configured() {
		return ErrNotConfigured
	}
	cid, err := w.resolveCollectionID(ctx)
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("%s/tenants/%s/collections/%s/paths/%s",
		w.Endpoint, w.TenantID, cid, encodePath(turnPath(dialogID, turnN)))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+w.APIKey)
	resp, err := w.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusNoContent {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("dialog: vault delete turn %s/%d: http %d: %s", dialogID, turnN, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// PurgeDialog best-effort deletes all turn files for a dialog. Returns an
// error only when turnCount > 0 and every delete failed for a reason other
// than a missing collection (nothing to purge).
func (w *VaultWriter) PurgeDialog(ctx context.Context, dialogID string, turnCount int) error {
	if turnCount <= 0 {
		return nil
	}
	if !w.Configured() {
		return ErrNotConfigured
	}
	// Short-circuit when the collection is absent: there are no turn bodies
	// to soft-delete. Avoids failing user-initiated dialog delete when turns
	// were never persisted (e.g. upsert failed before RevertTurn existed).
	if id, err := w.lookupCollectionID(ctx); err != nil {
		return err
	} else if id == "" {
		return nil
	}
	var failed int
	for n := 1; n <= turnCount; n++ {
		if err := w.DeleteTurn(ctx, dialogID, n); err != nil {
			failed++
		}
	}
	if failed == turnCount {
		return fmt.Errorf("dialog: vault purge %s: all %d turn deletes failed", dialogID, turnCount)
	}
	return nil
}

// RefreshDialogExpiry bulk-updates expires_at on all turn documents under
// this dialog's path prefix so older turns slide with last-activity TTL.
func (w *VaultWriter) RefreshDialogExpiry(ctx context.Context, dialogID string, expiresAt time.Time) error {
	if !w.Configured() {
		return ErrNotConfigured
	}
	if expiresAt.IsZero() {
		return fmt.Errorf("dialog: refresh expiry: expires_at is required")
	}
	cid, err := w.resolveCollectionID(ctx)
	if err != nil {
		return err
	}
	prefix := fmt.Sprintf("%s/%s/", CollectionName, dialogID)
	payload, _ := json.Marshal(map[string]any{
		"prefix":     prefix,
		"expires_at": expiresAt.UTC().Format(time.RFC3339),
	})
	endpoint := fmt.Sprintf("%s/tenants/%s/collections/%s/expiry", w.Endpoint, w.TenantID, cid)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+w.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("dialog: vault refresh expiry %s: http %d: %s", dialogID, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// Search runs a hybrid search scoped to the user_dialog collection and
// returns the raw decoded response from gvsvd. The REST search endpoint
// joins hits back to dialog ids via the path prefix.
func (w *VaultWriter) Search(ctx context.Context, query string, k int) (map[string]any, error) {
	return w.SearchPathPrefix(ctx, query, k, "")
}

// SearchPathPrefix additionally limits results to a document path prefix.
func (w *VaultWriter) SearchPathPrefix(ctx context.Context, query string, k int, pathPrefix string) (map[string]any, error) {
	if !w.Configured() {
		return nil, ErrNotConfigured
	}
	if k <= 0 {
		k = 10
	}
	payload := map[string]any{
		"query":       query,
		"mode":        "hybrid",
		"k":           k,
		"collections": []string{CollectionName},
	}
	if pathPrefix != "" {
		payload["path_prefix"] = pathPrefix
	}
	body, _ := json.Marshal(payload)
	endpoint := fmt.Sprintf("%s/tenants/%s/search", w.Endpoint, w.TenantID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+w.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("dialog: vault search: http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// encodePath URL-escapes each segment of a vault document path while
// preserving the "/" separators. Mirrors internal/tools/syscall_vault.go.
func encodePath(p string) string {
	p = strings.TrimLeft(p, "/")
	if p == "" {
		return ""
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}
