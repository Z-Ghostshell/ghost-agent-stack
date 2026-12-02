package extract

import (
	"encoding/json"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/format"
)

// passwordEntryFields is an allow-list of the indexable fields of a password
// book entry. It is deliberately a typed struct rather than a map with the
// secret keys removed: a deny-list would silently start leaking any
// secret-bearing field added to the entry schema later, whereas an unknown
// field here is simply dropped by encoding/json.
//
// Custom secure-note fields are handled separately: only non-secret values are
// appended after unmarshaling into customNoteFields.
type passwordEntryFields struct {
	Name                string   `json:"name"`
	Account             string   `json:"account"`
	URL                 string   `json:"url"`
	Notes               string   `json:"notes"`
	Tags                []string `json:"tags"`
	Cardholder          string   `json:"cardholder"`
	Brand               string   `json:"brand"`
	ExpMonth            string   `json:"exp_month"`
	ExpYear             string   `json:"exp_year"`
	Last4               string   `json:"last4"`
	KeyFormat           string   `json:"key_format"`
	KeyType             string   `json:"key_type"`
	Fingerprint         string   `json:"fingerprint"`
	PublicKey           string   `json:"public_key"`
	PublicFilename      string   `json:"public_filename"`
	PrivateFilename     string   `json:"private_filename"`
	Platform            string   `json:"platform"`
	AccountIdentifier   string   `json:"account_identifier"`
	WorkspaceIdentifier string   `json:"workspace_identifier"`
}

type customNoteField struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
}

type passwordEntryWithFields struct {
	passwordEntryFields
	Fields []customNoteField `json:"fields"`
}

// passwordExtractor emits only the non-secret fields of a password entry, so
// that "which account is this?" stays searchable while the encrypted password
// never reaches a chunk, a tsvector, or an embedding.
type passwordExtractor struct{}

func (passwordExtractor) Supports(mime string) bool {
	return mime == format.MIMEPasswordEntry || mime == format.MIMEPasswordKeyring || mime == format.MIMEPasswordBundle
}

// passwordBundleFields is the allow-list for a bundle: member paths are
// structure, not content worth searching. A legacy kind is ignored too.
type passwordBundleFields struct {
	Name string `json:"name"`
	Memo string `json:"memo"`
}

func (passwordExtractor) Extract(data []byte, mime string) (Result, error) {
	// A keyring is opaque by construction; never surface any of it.
	if mime == format.MIMEPasswordKeyring {
		return Result{}, nil
	}
	if mime == format.MIMEPasswordBundle {
		var b passwordBundleFields
		if err := json.Unmarshal(data, &b); err != nil {
			return Result{}, nil
		}
		parts := make([]string, 0, 2)
		for _, s := range []string{b.Name, b.Memo} {
			if v := strings.TrimSpace(s); v != "" {
				parts = append(parts, v)
			}
		}
		return Result{Text: strings.Join(parts, "\n")}, nil
	}
	var f passwordEntryWithFields
	if err := json.Unmarshal(data, &f); err != nil {
		// A malformed entry must not fall back to indexing the raw bytes — that
		// would index the ciphertext and, worse, any plaintext a buggy writer
		// left in the body. Empty text is the safe result, and a nil error keeps
		// the version from being marked failed for an unindexable-but-valid doc.
		return Result{}, nil
	}
	parts := make([]string, 0, 12)
	for _, s := range []string{
		f.Name, f.Account, f.URL, f.Notes,
		f.Cardholder, f.Brand, f.ExpMonth, f.ExpYear, f.Last4,
		f.KeyFormat, f.KeyType, f.Fingerprint, f.PublicKey, f.PublicFilename, f.PrivateFilename,
		f.Platform, f.AccountIdentifier, f.WorkspaceIdentifier,
	} {
		if v := strings.TrimSpace(s); v != "" {
			parts = append(parts, v)
		}
	}
	if tags := strings.TrimSpace(strings.Join(f.Tags, " ")); tags != "" {
		parts = append(parts, tags)
	}
	for _, cf := range f.Fields {
		if key := strings.TrimSpace(cf.Key); key != "" {
			parts = append(parts, key)
		}
		// Only index non-secret values. Secret values are absent from the
		// stored Value field anyway, but refuse them explicitly.
		if !cf.Secret {
			if v := strings.TrimSpace(cf.Value); v != "" {
				parts = append(parts, v)
			}
		}
	}
	return Result{Text: strings.Join(parts, "\n")}, nil
}
