package passwordbook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

// Client reads and writes password-book documents in GhostVault.
//
// GhostVault is a dumb store here: it receives ciphertext and an envelope, and
// never the passphrase or a data key. Encryption happens entirely on this side,
// which is why writes go through the vault's import-encrypted path rather than
// its server-side encrypt path.
type Client struct {
	Endpoint string
	TenantID string
	APIKey   string
	// Collection is the book's collection name (defaults to vaultcrypto.CollectionName).
	Collection string
	HTTP       *http.Client

	collMu sync.RWMutex
	collID string
}

// NewClient builds a Client against a vault endpoint.
func NewClient(endpoint, tenantID, apiKey, collection string) *Client {
	if collection == "" {
		collection = vaultcrypto.CollectionName
	}
	return &Client{
		Endpoint:   strings.TrimRight(strings.TrimSpace(endpoint), "/"),
		TenantID:   tenantID,
		APIKey:     apiKey,
		Collection: collection,
		HTTP:       &http.Client{Timeout: 60 * time.Second},
	}
}

// apiURL joins the endpoint with an API path, tolerating an endpoint that
// already ends in /v1 (which would otherwise produce /v1/v1/... and 404).
func (c *Client) apiURL(path string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	base := c.Endpoint
	if strings.HasSuffix(base, "/v1") && strings.HasPrefix(path, "/v1/") {
		path = strings.TrimPrefix(path, "/v1")
	}
	return base + path
}

func (c *Client) do(ctx context.Context, method, path string, body []byte, contentType string) ([]byte, int, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.apiURL(path), rdr)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return out, resp.StatusCode, fmt.Errorf("vault http %d: %s", resp.StatusCode, strings.TrimSpace(string(out)))
	}
	return out, resp.StatusCode, nil
}

// encodePath escapes each path segment while preserving the separators the vault
// router expects.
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

// CollectionID resolves the book's collection, creating it if absent.
//
// Lazy creation matters for backfill: tenants provisioned before the password
// book existed have no such collection, and requiring a re-provision would leave
// every existing user unable to use the feature. Agent keys carry admin, so the
// create succeeds.
func (c *Client) CollectionID(ctx context.Context) (string, error) {
	c.collMu.RLock()
	if id := c.collID; id != "" {
		c.collMu.RUnlock()
		return id, nil
	}
	c.collMu.RUnlock()

	id, err := c.lookupCollection(ctx)
	if err != nil {
		return "", err
	}
	if id == "" {
		if id, err = c.createCollection(ctx); err != nil {
			// Another caller may have created it between our list and create.
			if raced, lookupErr := c.lookupCollection(ctx); lookupErr == nil && raced != "" {
				id = raced
			} else {
				return "", err
			}
		}
	}
	c.collMu.Lock()
	c.collID = id
	c.collMu.Unlock()
	return id, nil
}

func (c *Client) lookupCollection(ctx context.Context) (string, error) {
	body, _, err := c.do(ctx, http.MethodGet, "/v1/tenants/"+c.TenantID+"/collections", nil, "")
	if err != nil {
		return "", err
	}
	var out struct {
		Collections []map[string]any `json:"collections"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("passwordbook: decode collections: %w", err)
	}
	for _, m := range out.Collections {
		// gvsvd serializes with default Go JSON (PascalCase); accept both in case
		// tagged variants appear later.
		if stringField(m, "Name", "name") == c.Collection {
			if id := stringField(m, "ID", "id"); id != "" {
				return id, nil
			}
		}
	}
	return "", nil
}

func (c *Client) createCollection(ctx context.Context) (string, error) {
	// No forget_policy: credentials must never expire on a timer.
	payload, _ := json.Marshal(map[string]any{"name": c.Collection})
	body, _, err := c.do(ctx, http.MethodPost, "/v1/tenants/"+c.TenantID+"/collections", payload, "application/json")
	if err != nil {
		return "", err
	}
	var created map[string]any
	if err := json.Unmarshal(body, &created); err != nil {
		return "", fmt.Errorf("passwordbook: decode created collection: %w", err)
	}
	id := stringField(created, "ID", "id")
	if id == "" {
		return "", fmt.Errorf("passwordbook: create collection %q: no id in response", c.Collection)
	}
	return id, nil
}

func stringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func (c *Client) docPath(ctx context.Context, path string) (string, error) {
	cid, err := c.CollectionID(ctx)
	if err != nil {
		return "", err
	}
	return "/v1/tenants/" + c.TenantID + "/collections/" + cid + "/paths/" + encodePath(path), nil
}

// ReadRaw returns a document's stored bytes.
//
// Encrypted documents must be read this way: content=text would ask the vault to
// decrypt, which it cannot do without a password it never receives. Returns
// ok=false when the document does not exist.
func (c *Client) ReadRaw(ctx context.Context, path string) (data []byte, ok bool, err error) {
	p, err := c.docPath(ctx, path)
	if err != nil {
		return nil, false, err
	}
	body, status, err := c.do(ctx, http.MethodGet, p+"?content=raw", nil, "")
	if err != nil {
		if status == http.StatusNotFound {
			return nil, false, nil
		}
		return nil, false, err
	}
	return body, true, nil
}

// ReadMetadata returns a document's current version metadata, which is where the
// encryption envelope lives.
func (c *Client) ReadMetadata(ctx context.Context, path string) (map[string]any, bool, error) {
	p, err := c.docPath(ctx, path)
	if err != nil {
		return nil, false, err
	}
	body, status, err := c.do(ctx, http.MethodGet, p, nil, "")
	if err != nil {
		if status == http.StatusNotFound {
			return nil, false, nil
		}
		return nil, false, err
	}
	var out struct {
		Version struct {
			Metadata map[string]any `json:"Metadata"`
		} `json:"version"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, false, fmt.Errorf("passwordbook: decode metadata: %w", err)
	}
	return out.Version.Metadata, true, nil
}

// WriteEncrypted stores an already-encrypted blob together with its envelope.
//
// The vault marks such documents encrypted, which excludes them from every
// search mode and skips indexing entirely — which is exactly what the keyring
// needs.
//
// public is merged into the document's metadata alongside the envelope. It is
// readable WITHOUT unlocking, so it may carry only non-sensitive facts about the
// keyring (the recovery wrap's format, say) — never anything derived from the
// passphrase or the data keys.
func (c *Client) WriteEncrypted(
	ctx context.Context,
	path string,
	ciphertext []byte,
	env vaultcrypto.Envelope,
	public map[string]any,
) error {
	p, err := c.docPath(ctx, path)
	if err != nil {
		return err
	}
	meta := vaultcrypto.EnvelopeToMetadata(env)
	for k, v := range public {
		// The envelope is load-bearing for decryption; a caller must not be able
		// to shadow it with a "public" key of the same name.
		if k == "encryption" {
			continue
		}
		meta[k] = v
	}
	md, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	q := url.Values{
		"import_encrypted": {"true"},
		"mime":             {vaultcrypto.MIMEKeyring},
		"content_format":   {vaultcrypto.ContentFormat},
		"metadata":         {string(md)},
	}
	_, _, err = c.do(ctx, http.MethodPost, p+"?"+q.Encode(), ciphertext, "application/octet-stream")
	return err
}

// WriteEntry stores an entry document.
//
// Entries are NOT marked encrypted: their secret fields are already ciphertext,
// and leaving the document itself unencrypted is what keeps the account name and
// URL searchable. A dedicated vault-side extractor indexes only those non-secret
// fields.
func (c *Client) WriteEntry(ctx context.Context, path string, entry *Entry) error {
	if err := ValidateEntryPath(path); err != nil {
		return err
	}
	p, err := c.docPath(ctx, path)
	if err != nil {
		return err
	}
	blob, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	q := url.Values{
		"mime":           {vaultcrypto.MIMEEntry},
		"content_format": {vaultcrypto.ContentFormat},
		"wait":           {"true"},
	}
	_, _, err = c.do(ctx, http.MethodPost, p+"?"+q.Encode(), blob, vaultcrypto.MIMEEntry)
	return err
}

// DeleteEntry removes an entry document.
func (c *Client) DeleteEntry(ctx context.Context, path string) error {
	if err := ValidateEntryPath(path); err != nil {
		return err
	}
	p, err := c.docPath(ctx, path)
	if err != nil {
		return err
	}
	_, _, err = c.do(ctx, http.MethodDelete, p, nil, "")
	return err
}

// StoredEntry pairs a parsed entry with its path.
type StoredEntry struct {
	Path  string
	Entry *Entry
}

// bulkDocument mirrors the vault's bulk-read response entry.
type bulkDocument struct {
	Path        string `json:"path"`
	IsEncrypted bool   `json:"is_encrypted"`
	Body        string `json:"body"`
	BodyOmitted string `json:"body_omitted"`
}

// ListEntries returns every entry in the book in one request.
//
// A per-path fetch loop would cost one round trip per credential; the vault's
// bulk endpoint exists so a flat view of a large book stays responsive.
// Unparseable documents are skipped rather than failing the listing, so one bad
// document cannot make the whole book unopenable.
func (c *Client) ListEntries(ctx context.Context) ([]StoredEntry, error) {
	docs, err := c.bulk(ctx, vaultcrypto.EntryPrefix)
	if err != nil {
		return nil, err
	}
	entries := make([]StoredEntry, 0, len(docs))
	for _, d := range docs {
		if d.Body == "" || vaultcrypto.IsInternalPath(d.Path) {
			continue
		}
		e, err := ParseEntry([]byte(d.Body))
		if err != nil {
			continue
		}
		entries = append(entries, StoredEntry{Path: d.Path, Entry: e})
	}
	return entries, nil
}

func (c *Client) bulk(ctx context.Context, prefix string) ([]bulkDocument, error) {
	cid, err := c.CollectionID(ctx)
	if err != nil {
		return nil, err
	}
	q := url.Values{"prefix": {prefix}, "limit": {"1000"}}
	body, _, err := c.do(ctx, http.MethodGet,
		"/v1/tenants/"+c.TenantID+"/collections/"+cid+"/bulk?"+q.Encode(), nil, "")
	if err != nil {
		return nil, err
	}
	var out struct {
		Documents []bulkDocument `json:"documents"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("passwordbook: decode bulk read: %w", err)
	}
	return out.Documents, nil
}

// ReadEntry fetches and parses a single entry.
func (c *Client) ReadEntry(ctx context.Context, path string) (*Entry, error) {
	if err := ValidateEntryPath(path); err != nil {
		return nil, err
	}
	cid, err := c.CollectionID(ctx)
	if err != nil {
		return nil, err
	}
	return c.readBoundEntry(ctx, c.TenantID, cid, path)
}

// readBoundEntry uses the exact physical book whose identity/session the caller
// checked. Never resolve a collection name again between that check and reading
// the encrypted snapshot. Client endpoint and credentials are immutable bindings
// supplied by the control plane, not reference or request parameters.
func (c *Client) readBoundEntry(ctx context.Context, tenantID, collectionID, path string) (*Entry, error) {
	if err := ValidateEntryPath(path); err != nil {
		return nil, err
	}
	p := "/v1/tenants/" + url.PathEscape(tenantID) + "/collections/" + url.PathEscape(collectionID) + "/paths/" + encodePath(path)
	data, status, err := c.do(ctx, http.MethodGet, p+"?content=raw", nil, "")
	if status == http.StatusNotFound {
		return nil, ErrEntryNotFound
	}
	if err != nil {
		return nil, err
	}
	return ParseEntry(data)
}
