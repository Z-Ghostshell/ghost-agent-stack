package api

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/format"
)

func TestBulkOmitReason(t *testing.T) {
	cases := []struct {
		name          string
		isEncrypted   bool
		contentFormat string
		size          int64
		accumulated   int64
		want          string
	}{
		{"plain text included", false, string(format.FormatPlain), 100, 0, ""},
		{"password entry included", false, string(format.FormatData), 100, 0, ""},
		// The server holds no key, so ciphertext would be noise to the caller.
		{"encrypted omitted", true, string(format.FormatData), 100, 0, omitEncrypted},
		// Not representable as a JSON string.
		{"binary omitted", false, string(format.FormatBinary), 100, 0, omitBinary},
		// Encryption is checked before size so the reason stays the most specific.
		{"encrypted beats size", true, string(format.FormatData), maxBulkReadBytes * 2, 0, omitEncrypted},
		{"at the cap included", false, string(format.FormatPlain), maxBulkReadBytes, 0, ""},
		{"one byte over omitted", false, string(format.FormatPlain), maxBulkReadBytes + 1, 0, omitSizeLimit},
		{"cap counts prior bytes", false, string(format.FormatPlain), 2, maxBulkReadBytes - 1, omitSizeLimit},
		{"empty document included", false, string(format.FormatPlain), 0, 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := bulkOmitReason(tc.isEncrypted, tc.contentFormat, tc.size, tc.accumulated)
			if got != tc.want {
				t.Fatalf("bulkOmitReason(%v, %q, %d, %d) = %q, want %q",
					tc.isEncrypted, tc.contentFormat, tc.size, tc.accumulated, got, tc.want)
			}
		})
	}
}
