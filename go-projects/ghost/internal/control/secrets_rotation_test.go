package control

import (
	"bytes"
	"testing"
)

func TestParseSessionSecretPrevious(t *testing.T) {
	got := ParseSessionSecretPrevious(" old-one , new-prev , old-one ")
	if len(got) != 2 || got[0] != "old-one" || got[1] != "new-prev" {
		t.Fatalf("unexpected parse: %#v", got)
	}
	if ParseSessionSecretPrevious("  ") != nil {
		t.Fatal("expected nil for empty")
	}
}

func TestDecryptSecretBlobWithKeysCurrentAndPrevious(t *testing.T) {
	current := "current-session-secret"
	previous := "previous-session-secret"
	plain := []byte("vault-api-key-value")
	oldBlob, err := encryptAgentSecretsBlob(previous, plain)
	if err != nil {
		t.Fatal(err)
	}
	got, usedPrevious, err := decryptSecretBlobWithKeys(oldBlob, current, []string{previous})
	if err != nil || !usedPrevious || !bytes.Equal(got, plain) {
		t.Fatalf("previous key fallback failed: usedPrevious=%v err=%v got=%q", usedPrevious, err, got)
	}

	_, _, err = decryptSecretBlobWithKeys(oldBlob, current, nil)
	if err == nil {
		t.Fatal("expected failure without previous key")
	}

	newBlob, err := encryptAgentSecretsBlob(current, plain)
	if err != nil {
		t.Fatal(err)
	}
	got, usedPrevious, err = decryptSecretBlobWithKeys(newBlob, current, []string{previous})
	if err != nil || usedPrevious || !bytes.Equal(got, plain) {
		t.Fatalf("re-encrypted blob should decrypt with current only: usedPrevious=%v err=%v", usedPrevious, err)
	}
}

func TestLazyReencryptPersistsUnderCurrentKey(t *testing.T) {
	current := "rotate-target-secret"
	previous := "rotate-source-secret"
	plain := []byte("secret-plaintext")
	oldBlob, err := encryptAgentSecretsBlob(previous, plain)
	if err != nil {
		t.Fatal(err)
	}
	_, usedPrevious, err := decryptSecretBlobWithKeys(oldBlob, current, []string{previous})
	if err != nil || !usedPrevious {
		t.Fatalf("expected previous decrypt, got usedPrevious=%v err=%v", usedPrevious, err)
	}
	newBlob, err := encryptAgentSecretsBlob(current, plain)
	if err != nil {
		t.Fatal(err)
	}
	got, usedPrevious, err := decryptSecretBlobWithKeys(newBlob, current, []string{previous})
	if err != nil || usedPrevious || !bytes.Equal(got, plain) {
		t.Fatalf("re-encrypted blob should use current key only: usedPrevious=%v err=%v", usedPrevious, err)
	}
}
