package passwordbook

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

const (
	ReferenceVersion      = 1
	MaxReferenceURIBytes  = 8192
	maxReferenceNameBytes = 128
	maxReferencePathBytes = 2048
	referencePrefix       = "ghost://password/v1/"
)

var (
	ErrInvalidReference  = errors.New("invalid password reference")
	ErrReferenceMismatch = errors.New("password reference does not match this book")
)

// Reference is a non-authorizing locator, safe for model output and chat history.
// Book is an opaque physical-book fingerprint; it is not a tenant ID or a grant.
// EntryVersion binds ciphertext AND metadata so an edit cannot silently retarget
// an already-rendered reference. No key, plaintext, or password hash is included.
type Reference struct {
	Version      int    `json:"version"`
	AgentID      string `json:"agent_id"`
	Book         string `json:"book"`
	EntryVersion string `json:"entry_version"`
	Field        string `json:"field"`
	Path         string `json:"path"`
}

func validReferenceText(value string, maxBytes int) bool {
	if value == "" || len(value) > maxBytes || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r == '\\' || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validReferencePath(path string) bool {
	if !validReferenceText(path, maxReferencePathBytes) {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func lowercaseSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, c := range value {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// referenceComponent encodes UTF-8 bytes, leaving ONLY RFC3986 unreserved bytes
// literal. PathEscape/QueryEscape intentionally have different safe alphabets.
func referenceComponent(value string) string {
	const hexDigits = "0123456789ABCDEF"
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || strings.ContainsRune("-._~", rune(c)) {
			out.WriteByte(c)
		} else {
			out.WriteByte('%')
			out.WriteByte(hexDigits[c>>4])
			out.WriteByte(hexDigits[c&15])
		}
	}
	return out.String()
}

// URI returns the sole canonical serialization, including encoding slashes in
// Path as %2F: the entire relative path is ONE URI component.
func (r Reference) URI() (string, error) {
	if r.Version != ReferenceVersion || !validReferenceText(r.AgentID, maxReferenceNameBytes) ||
		!lowercaseSHA256(r.Book) || !lowercaseSHA256(r.EntryVersion) ||
		!validReferenceText(r.Field, maxReferenceNameBytes) || r.Field == FieldTOTP || !validReferencePath(r.Path) {
		return "", ErrInvalidReference
	}
	uri := referencePrefix + referenceComponent(r.AgentID) + "/" + r.Book + "/" + r.EntryVersion + "/" + referenceComponent(r.Field) + "/" + referenceComponent(r.Path)
	if len(uri) > MaxReferenceURIBytes {
		return "", ErrInvalidReference
	}
	return uri, nil
}

// ParseReference rejects aliases rather than normalizing them: casing, escape
// hex, escaped unreserved bytes, raw Unicode, URL decorations, and extra path
// components must all match URI byte-for-byte. Errors never echo caller input.
func ParseReference(uri string) (Reference, error) {
	invalid := func() (Reference, error) { return Reference{}, ErrInvalidReference }
	if len(uri) > MaxReferenceURIBytes || !strings.HasPrefix(uri, referencePrefix) {
		return invalid()
	}
	parts := strings.Split(strings.TrimPrefix(uri, referencePrefix), "/")
	if len(parts) != 5 {
		return invalid()
	}
	for i := range parts {
		decoded, err := url.PathUnescape(parts[i])
		if err != nil {
			return invalid()
		}
		parts[i] = decoded
	}
	r := Reference{Version: ReferenceVersion, AgentID: parts[0], Book: parts[1], EntryVersion: parts[2], Field: parts[3], Path: parts[4]}
	canonical, err := r.URI()
	if err != nil || canonical != uri {
		return invalid()
	}
	return r, nil
}

// bookFingerprint uses a domain-separated JSON tuple, not delimiter concatenation.
// Two differently named agents sharing a physical book get the same fingerprint;
// the reference separately binds the agent authorized by the human API route.
func bookFingerprint(k Key) string {
	tuple, _ := json.Marshal([2]string{k.TenantID, k.CollectionID})
	hash := sha256.New()
	_, _ = hash.Write([]byte("ghost-password-reference-v1\x00"))
	_, _ = hash.Write(tuple)
	return hex.EncodeToString(hash.Sum(nil))
}

// FieldReference includes server-generated display text and copy-ready Markdown.
// Neither the label nor possession of the reference confers reveal authority.
type FieldReference struct {
	Field     string `json:"field"`
	Label     string `json:"label"`
	Reference string `json:"reference"`
	Markdown  string `json:"markdown"`
}

type ReferencedSummary struct {
	Summary
	References []FieldReference `json:"references"`
}

// GetWithReferences reads once while locked or unlocked. Summary, labels, fields,
// and version all come from the same encrypted snapshot and physical binding.
func (s *Service) GetWithReferences(ctx context.Context, path string) (*ReferencedSummary, error) {
	if !validReferencePath(path) || !validReferenceText(s.AgentID, maxReferenceNameBytes) {
		return nil, ErrInvalidReference
	}
	k, err := s.key(ctx)
	if err != nil {
		return nil, err
	}
	entry, err := s.Client.readBoundEntry(ctx, k.TenantID, k.CollectionID, path)
	if err != nil {
		return nil, err
	}
	result := &ReferencedSummary{Summary: entry.Summarize(path), References: []FieldReference{}}
	book, version := bookFingerprint(k), EntryVersion(entry)
	for _, field := range result.SecretFields {
		if field == FieldTOTP || !referenceFieldPresent(entry.sealedField(field)) {
			continue
		}
		r := Reference{Version: ReferenceVersion, AgentID: s.AgentID, Book: book, EntryVersion: version, Field: field, Path: path}
		uri, err := r.URI()
		if err != nil {
			// Legacy field keys outside the reference contract remain available in
			// the password book UI; never issue an unusable or ambiguous reference.
			continue
		}
		label := referenceLabel(result.Summary, field)
		result.References = append(result.References, FieldReference{
			Field: field, Label: label, Reference: uri, Markdown: "[" + escapeMarkdownLabel(label) + "](" + uri + ")",
		})
	}
	return result, nil
}

// AES-GCM's ciphertext includes a 16-byte tag. A tag-only ciphertext encrypts an
// empty value, so even historical empty slots can be omitted WITHOUT decryption.
func referenceFieldPresent(field *SealedField) bool {
	if field == nil || field.Cipher != vaultcrypto.CipherAESGCM {
		return false
	}
	ct, err := base64.RawURLEncoding.DecodeString(field.CT)
	return err == nil && len(ct) > 16
}

func referenceLabel(summary Summary, field string) string {
	name := summary.Name
	if strings.TrimSpace(name) == "" {
		name = summary.Platform
	}
	if strings.TrimSpace(name) == "" {
		name = "Password book"
	}
	// Labels are plain display metadata, not Markdown, an identity, or a field
	// selector. Remove control/format characters and bound their rendered length.
	label := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(name+" · "+field, ""))
	runes := []rune(strings.Join(strings.Fields(label), " "))
	if len(runes) > 160 {
		return string(runes[:159]) + "…"
	}
	return string(runes)
}

func escapeMarkdownLabel(label string) string {
	var out strings.Builder
	for _, r := range label {
		// Escape all ASCII Markdown punctuation, including entity/HTML/link
		// delimiters, rather than relying on renderer-specific label parsing.
		if r < 128 && ((r >= '!' && r <= '/') || (r >= ':' && r <= '@') || (r >= '[' && r <= '`') || (r >= '{' && r <= '~')) {
			out.WriteByte('\\')
		}
		out.WriteRune(r)
	}
	return out.String()
}

type RevealedReference struct {
	Reference string `json:"reference"`
	RevealedField
}

// RevealReference is human-only even for internal callers. A URI is not a bearer
// credential: the authenticated route's agent, current physical book, and live
// human unlock session must match independently. There is no fallback to an
// unversioned reveal on a missing, edited, recreated, or rebound entry.
func (s *Service) RevealReference(ctx context.Context, uri string) (*RevealedReference, error) {
	if _, ok := IdentityFromContext(ctx); !ok {
		return nil, ErrApprovalRequired
	}
	r, err := ParseReference(uri)
	if err != nil {
		return nil, err
	}
	if r.AgentID != s.AgentID {
		return nil, ErrReferenceMismatch
	}
	k, err := s.key(ctx)
	if err != nil {
		return nil, err
	}
	if r.Book != bookFingerprint(k) {
		return nil, ErrReferenceMismatch
	}
	generation := s.Sessions.Generation(k)
	if !s.Sessions.Valid(k, generation) {
		return nil, ErrLocked
	}
	var result *RevealedReference
	err = s.Sessions.WithBookOperation(ctx, k, func() error {
		value, err := s.revealBoundVersionedField(ctx, k, r.Path, r.Field, r.EntryVersion, generation)
		if err != nil {
			return err
		}
		if value == "" {
			return ErrFieldNotFound
		}
		if ctx.Err() != nil || !s.Sessions.Valid(k, generation) {
			return ErrLocked
		}
		result = &RevealedReference{Reference: uri, RevealedField: RevealedField{Path: r.Path, Field: r.Field, Value: value}}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
