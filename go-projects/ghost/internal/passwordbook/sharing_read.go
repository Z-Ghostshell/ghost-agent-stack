package passwordbook

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
)

// readSharingEntry pins the document and version across the raw ciphertext read.
// This includes Vault's incarnation/revision tokens when supplied by the store.
// Comparing the full descriptor also supports older Vaults and test stores.
func (s *Service) readSharingEntry(ctx context.Context, path string) (*Entry, error) {
	p, err := s.Client.docPath(ctx, path)
	if err != nil {
		return nil, err
	}
	descriptor := func() ([]byte, error) {
		data, _, err := s.Client.do(ctx, http.MethodGet, p, nil, "")
		if err != nil {
			return nil, ErrSharingUnavailable
		}
		var value map[string]any
		if json.Unmarshal(data, &value) != nil {
			return nil, ErrSharingUnavailable
		}
		// Indexing progress is not a source mutation. Never strip metadata or
		// cryptographic/lifecycle fields, including similarly named nested keys.
		for _, key := range []string{"status", "Status", "error", "Error", "indexed_at", "IndexedAt"} {
			delete(value, key)
		}
		if version, ok := value["version"].(map[string]any); ok {
			for _, key := range []string{"Status", "Error", "IndexedAt", "status", "error", "indexed_at"} {
				delete(version, key)
			}
		}
		canonical, err := json.Marshal(value)
		return canonical, err
	}
	before, err := descriptor()
	if err != nil {
		return nil, err
	}
	raw, exists, err := s.Client.ReadRaw(ctx, path)
	if err != nil || !exists {
		return nil, ErrSharingUnavailable
	}
	after, err := descriptor()
	if err != nil || !bytes.Equal(before, after) {
		return nil, ErrSharingUnavailable
	}
	return ParseEntry(raw)
}
