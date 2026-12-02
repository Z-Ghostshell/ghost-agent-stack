package passwordbook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

const bundleVersion = 1

// Bundle limits. MaxBundleEntries matches the per-share recipient ceiling so a
// shared bundle never fans out into more grants than one entry may hold.
const (
	MaxBundleEntries   = 100
	maxBundleNameRunes = 200
	maxBundleMemoBytes = 16 << 10
)

var (
	ErrBundleNotFound    = errors.New("password bundle not found")
	ErrBundleName        = errors.New("bundle name is required")
	ErrBundleNameTooLong = errors.New("bundle name must be 200 characters or fewer")
	ErrBundleMemoTooLong = errors.New("bundle memo must be 16 KB or smaller")
	ErrBundleTooLarge    = errors.New("a bundle holds at most 100 entries")
)

// Bundle is a named group of entries of any kind. It stores only plaintext
// metadata and member paths; secrets stay in each member entry.
//
// Kind is read from documents written when a bundle was locked to one kind.
// Nothing enforces it, and every rewrite omits it.
type Bundle struct {
	V         int      `json:"v"`
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Memo      string   `json:"memo,omitempty"`
	Kind      string   `json:"kind,omitempty"`
	Entries   []string `json:"entries"`
	CreatedAt string   `json:"created_at,omitempty"`
	UpdatedAt string   `json:"updated_at,omitempty"`
}

// BundleSummary is a bundle as returned to clients. Kinds are not part of the
// bundle; clients derive them from the member entries.
type BundleSummary struct {
	Path      string   `json:"path"`
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Memo      string   `json:"memo,omitempty"`
	Entries   []string `json:"entries"`
	UpdatedAt string   `json:"updated_at,omitempty"`
}

func (b *Bundle) summarize(path string) BundleSummary {
	entries := make([]string, len(b.Entries))
	copy(entries, b.Entries)
	return BundleSummary{Path: path, ID: b.ID, Name: b.Name, Memo: b.Memo, Entries: entries, UpdatedAt: b.UpdatedAt}
}

// BundleInput creates or updates a bundle. On update a nil Entries keeps the
// existing members.
type BundleInput struct {
	Name    string
	Memo    string
	Entries []string
}

func (in *BundleInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return ErrBundleName
	}
	if utf8.RuneCountInString(in.Name) > maxBundleNameRunes {
		return ErrBundleNameTooLong
	}
	if len(in.Memo) > maxBundleMemoBytes {
		return ErrBundleMemoTooLong
	}
	return nil
}

// ParseBundle decodes a stored bundle document. A legacy kind is kept on the
// struct and ignored.
func ParseBundle(data []byte) (*Bundle, error) {
	var b Bundle
	if err := json.Unmarshal(data, &b); err != nil || b.V != bundleVersion || b.ID == "" {
		return nil, ErrBundleNotFound
	}
	return &b, nil
}

// BundlePath builds the document path for a new bundle. Like entries, a random
// suffix keeps two bundles with the same name distinct.
func BundlePath(name string) string {
	base := slugify(name)
	if base == "" {
		base = "bundle"
	}
	if len(base) > 48 {
		base = base[:48]
	}
	return vaultcrypto.BundlePrefix + base + "-" + strings.ToLower(uuid.NewString()[:8])
}

// ValidateBundlePath keeps bundle writes inside the bundle namespace.
func ValidateBundlePath(path string) error {
	p := strings.TrimPrefix(strings.TrimSpace(path), "/")
	if !strings.HasPrefix(p, vaultcrypto.BundlePrefix) || p == vaultcrypto.BundlePrefix {
		return fmt.Errorf("bundle path must start with %q", vaultcrypto.BundlePrefix)
	}
	if strings.Contains(p, "..") || strings.HasSuffix(p, "/") || strings.Count(p, "/") != 1 {
		return errors.New("bundle path must name a single document")
	}
	return nil
}

// WriteBundle stores a bundle document.
func (c *Client) WriteBundle(ctx context.Context, path string, b *Bundle) error {
	if err := ValidateBundlePath(path); err != nil {
		return err
	}
	p, err := c.docPath(ctx, path)
	if err != nil {
		return err
	}
	blob, err := json.Marshal(b)
	if err != nil {
		return err
	}
	q := url.Values{
		"mime":           {vaultcrypto.MIMEBundle},
		"content_format": {vaultcrypto.ContentFormat},
		"wait":           {"true"},
	}
	_, _, err = c.do(ctx, http.MethodPost, p+"?"+q.Encode(), blob, vaultcrypto.MIMEBundle)
	return err
}

// ReadBundle fetches and parses one bundle.
func (c *Client) ReadBundle(ctx context.Context, path string) (*Bundle, error) {
	if err := ValidateBundlePath(path); err != nil {
		return nil, err
	}
	data, ok, err := c.ReadRaw(ctx, path)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrBundleNotFound
	}
	return ParseBundle(data)
}

// DeleteBundle removes a bundle document. Member entries are untouched.
func (c *Client) DeleteBundle(ctx context.Context, path string) error {
	if err := ValidateBundlePath(path); err != nil {
		return err
	}
	p, err := c.docPath(ctx, path)
	if err != nil {
		return err
	}
	_, status, err := c.do(ctx, http.MethodDelete, p, nil, "")
	if status == http.StatusNotFound {
		return ErrBundleNotFound
	}
	return err
}

// StoredBundle pairs a parsed bundle with its path.
type StoredBundle struct {
	Path   string
	Bundle *Bundle
}

// ListBundles returns every bundle in the book. Unparseable documents are
// skipped so one bad document cannot hide the rest.
func (c *Client) ListBundles(ctx context.Context) ([]StoredBundle, error) {
	docs, err := c.bulk(ctx, vaultcrypto.BundlePrefix)
	if err != nil {
		return nil, err
	}
	out := make([]StoredBundle, 0, len(docs))
	for _, d := range docs {
		if d.Body == "" || ValidateBundlePath(d.Path) != nil {
			continue
		}
		b, err := ParseBundle([]byte(d.Body))
		if err != nil {
			continue
		}
		out = append(out, StoredBundle{Path: d.Path, Bundle: b})
	}
	return out, nil
}

// ListBundles returns every bundle's metadata. Works while locked: a bundle
// holds no secret.
func (s *Service) ListBundles(ctx context.Context) ([]BundleSummary, error) {
	stored, err := s.Client.ListBundles(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]BundleSummary, 0, len(stored))
	for _, sb := range stored {
		out = append(out, sb.Bundle.summarize(sb.Path))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// GetBundle returns one bundle's metadata. Also works while locked.
func (s *Service) GetBundle(ctx context.Context, path string) (*BundleSummary, error) {
	b, err := s.Client.ReadBundle(ctx, path)
	if err != nil {
		return nil, err
	}
	sum := b.summarize(path)
	return &sum, nil
}

// PutBundle creates or updates a bundle. Requires an unlocked book, like entry
// writes, so a locked agent cannot regroup credentials it cannot read.
func (s *Service) PutBundle(ctx context.Context, path string, in BundleInput) (result *BundleSummary, err error) {
	err = s.mutate(ctx, false, func(ctx context.Context) error {
		result, err = s.putBundle(ctx, path, in)
		return err
	})
	return
}

// DeleteBundle removes a bundle. Member entries are untouched.
func (s *Service) DeleteBundle(ctx context.Context, path string) error {
	return s.mutate(ctx, false, func(ctx context.Context) error {
		sess, err := s.session(ctx)
		if err != nil {
			return err
		}
		defer sess.Release()
		if err := s.checkAttempt(ctx); err != nil {
			return err
		}
		return s.Client.DeleteBundle(ctx, path)
	})
}

func (s *Service) putBundle(ctx context.Context, path string, in BundleInput) (*BundleSummary, error) {
	sess, err := s.session(ctx)
	if err != nil {
		return nil, err
	}
	defer sess.Release()

	var existing *Bundle
	if path != "" {
		if existing, err = s.Client.ReadBundle(ctx, path); err != nil {
			return nil, err
		}
		if in.Entries == nil {
			in.Entries = existing.Entries
		}
	}
	if err := in.validate(); err != nil {
		return nil, err
	}
	members, err := s.bundleMembers(ctx, in.Entries)
	if err != nil {
		return nil, err
	}

	now := s.now().UTC().Format(time.RFC3339)
	// Kind stays empty so a rewrite drops a legacy kind from the document.
	b := &Bundle{V: bundleVersion, Name: in.Name, Memo: in.Memo, Entries: members, UpdatedAt: now}
	if existing != nil {
		b.ID, b.CreatedAt = existing.ID, existing.CreatedAt
	} else {
		b.ID, b.CreatedAt = uuid.NewString(), now
		path = BundlePath(in.Name)
	}
	if err := s.checkAttempt(ctx); err != nil {
		return nil, err
	}
	if err := s.Client.WriteBundle(ctx, path, b); err != nil {
		return nil, err
	}
	sum := b.summarize(path)
	return &sum, nil
}

// bundleMembers deduplicates the requested paths and checks every one names an
// existing entry. A bundle may mix entry kinds.
func (s *Service) bundleMembers(ctx context.Context, paths []string) ([]string, error) {
	seen := make(map[string]bool, len(paths))
	members := make([]string, 0, len(paths))
	for _, raw := range paths {
		p := strings.TrimPrefix(strings.TrimSpace(raw), "/")
		if err := ValidateEntryPath(p); err != nil {
			return nil, err
		}
		if !seen[p] {
			seen[p] = true
			members = append(members, p)
		}
	}
	if len(members) > MaxBundleEntries {
		return nil, ErrBundleTooLarge
	}
	if len(members) == 0 {
		return members, nil
	}
	stored, err := s.Client.ListEntries(ctx)
	if err != nil {
		return nil, err
	}
	present := make(map[string]bool, len(stored))
	for _, se := range stored {
		present[se.Path] = true
	}
	for _, p := range members {
		if !present[p] {
			return nil, ErrEntryNotFound
		}
	}
	return members, nil
}

// pruneBundleMember drops a deleted entry from every bundle naming it. Runs
// after the entry delete has succeeded, so failure leaves a dangling member
// that listing and sharing already treat as unavailable.
func (s *Service) pruneBundleMember(ctx context.Context, path string) {
	stored, err := s.Client.ListBundles(ctx)
	if err != nil {
		slog.Warn("passwordbook: could not list bundles after entry delete", "agent_id", s.AgentID, "error", err)
		return
	}
	for _, sb := range stored {
		kept := sb.Bundle.Entries[:0:0]
		for _, member := range sb.Bundle.Entries {
			if member != path {
				kept = append(kept, member)
			}
		}
		if len(kept) == len(sb.Bundle.Entries) {
			continue
		}
		sb.Bundle.Entries = kept
		sb.Bundle.Kind = ""
		sb.Bundle.UpdatedAt = s.now().UTC().Format(time.RFC3339)
		if err := s.Client.WriteBundle(ctx, sb.Path, sb.Bundle); err != nil {
			slog.Warn("passwordbook: could not prune deleted entry from bundle", "agent_id", s.AgentID, "bundle", sb.Path, "error", err)
		}
	}
}
