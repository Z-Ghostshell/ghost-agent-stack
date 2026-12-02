package api

import (
	"errors"
	"testing"
)

func TestValidateImportEncryptedRequest(t *testing.T) {
	validMD := map[string]any{
		"encryption": map[string]any{
			"v":      float64(1),
			"cipher": "aes-256-gcm",
			"kdf":    "argon2id",
			"kdf_params": map[string]any{
				"memory_kb":   float64(65536),
				"iterations":  float64(3),
				"parallelism": float64(4),
			},
			"salt":  "c2FsdHNhbHQ",
			"nonce": "bm9uY2Vub25jZQ",
		},
	}

	tests := []struct {
		name    string
		mime    string
		cf      string
		md      map[string]any
		wantErr error
	}{
		{
			name: "ok",
			mime: "text/markdown",
			cf:   "markdown",
			md:   validMD,
		},
		{
			name:    "missing mime",
			mime:    "",
			cf:      "markdown",
			md:      validMD,
			wantErr: errors.New("mime is required when import_encrypted=true"),
		},
		{
			name:    "missing content_format",
			mime:    "text/markdown",
			cf:      "",
			md:      validMD,
			wantErr: errors.New("content_format is required when import_encrypted=true"),
		},
		{
			name:    "missing metadata",
			mime:    "text/markdown",
			cf:      "markdown",
			md:      nil,
			wantErr: errInvalidEncryptionMetadata,
		},
		{
			name:    "bad envelope",
			mime:    "text/markdown",
			cf:      "markdown",
			md:      map[string]any{"encryption": "not-an-object"},
			wantErr: errInvalidEncryptionMetadata,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateImportEncryptedRequest(tc.mime, tc.cf, tc.md)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("expected nil, got %v", err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr.Error() {
				t.Fatalf("got err=%v want %v", err, tc.wantErr)
			}
		})
	}
}
