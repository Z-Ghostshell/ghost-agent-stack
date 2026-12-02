package passwordbook

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
)

func TestOpenSSHFingerprint(t *testing.T) {
	raw := []byte{0, 0, 0, 11}
	raw = append(raw, []byte("ssh-ed25519")...)
	raw = append(raw, 0, 0, 0, 32)
	raw = append(raw, bytes.Repeat([]byte{1}, 32)...)
	pub := "ssh-ed25519 " + base64.StdEncoding.EncodeToString(raw) + " comment"

	fp, keyType, ok := opensshFingerprint(pub)
	if !ok || keyType != "ed25519" {
		t.Fatalf("fingerprint ok=%v type=%q fp=%q", ok, keyType, fp)
	}
	sum := sha256.Sum256(raw)
	want := "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
	if fp != want {
		t.Fatalf("fingerprint = %q, want %q", fp, want)
	}
	if _, _, ok := opensshFingerprint("not a key"); ok {
		t.Fatal("plain text was treated as an SSH public key")
	}
}

func TestCleanKeyFilename(t *testing.T) {
	got, err := cleanKeyFilename(`C:\keys\server.key`)
	if err != nil || got != "server.key" {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := cleanKeyFilename(strings.Repeat("a", maxKeyFilenameRunes+1)); err == nil {
		t.Fatal("expected a too-long filename to fail")
	}
}
