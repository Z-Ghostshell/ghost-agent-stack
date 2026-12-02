package passwordbook

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

const testPassphrase = "a-long-enough-passphrase1"

func TestKeyring_sealOpenRoundTrip(t *testing.T) {
	kr, err := NewKeyring(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	active, err := kr.Active()
	if err != nil {
		t.Fatal(err)
	}

	sealed, err := kr.Seal(testPassphrase)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	// The data key must not be recoverable from the stored blob.
	if bytes.Contains(sealed.Ciphertext, active.Bytes()) {
		t.Fatal("ciphertext contains the raw data key")
	}

	got, err := OpenKeyring(sealed.Ciphertext, sealed.Envelope, testPassphrase)
	if err != nil {
		t.Fatalf("OpenKeyring: %v", err)
	}
	if got.ActiveDEKID != kr.ActiveDEKID {
		t.Fatalf("ActiveDEKID = %q, want %q", got.ActiveDEKID, kr.ActiveDEKID)
	}
	gotActive, err := got.Active()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotActive.Bytes(), active.Bytes()) {
		t.Fatal("data key did not survive the round trip")
	}
}

// The keyring guards every credential the user owns, so it enforces a stricter
// passphrase floor than a single encrypted note.
func TestKeyring_Seal_enforcesKeyringPassphraseFloor(t *testing.T) {
	kr, err := NewKeyring(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := kr.Seal("hunter2"); !errors.Is(err, vaultcrypto.ErrPasswordTooShort) {
		t.Fatalf("7-char passphrase: err = %v, want ErrPasswordTooShort", err)
	}
	if _, err := kr.Seal(""); !errors.Is(err, vaultcrypto.ErrPasswordRequired) {
		t.Fatalf("empty passphrase: err = %v, want ErrPasswordRequired", err)
	}
	if _, err := kr.Seal(strings.Repeat("a", vaultcrypto.KeyringProfile.MinSecretLen)); err != nil {
		t.Fatalf("minimum-length passphrase rejected: %v", err)
	}
}

func TestOpenKeyring_wrongPassphrase(t *testing.T) {
	kr, _ := NewKeyring(time.Now())
	sealed, err := kr.Seal(testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenKeyring(sealed.Ciphertext, sealed.Envelope, testPassphrase+"x"); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("err = %v, want ErrWrongPassphrase", err)
	}
}

func TestOpenKeyring_corruptBody(t *testing.T) {
	// Authenticated by GCM but structurally wrong: this is damage, not a bad
	// passphrase, and the caller must be able to tell them apart.
	for name, body := range map[string]string{
		"not json":         "definitely not json",
		"wrong version":    `{"v":99,"verifier":"` + vaultcrypto.KeyringVerifier + `"}`,
		"wrong verifier":   `{"v":1,"verifier":"something-else"}`,
		"bad key encoding": `{"v":1,"verifier":"` + vaultcrypto.KeyringVerifier + `","active_dek_id":"d","deks":[{"id":"d","key":"!!!"}]}`,
		"short key":        `{"v":1,"verifier":"` + vaultcrypto.KeyringVerifier + `","active_dek_id":"d","deks":[{"id":"d","key":"c2hvcnQ"}]}`,
		"active missing":   `{"v":1,"verifier":"` + vaultcrypto.KeyringVerifier + `","active_dek_id":"nope","deks":[]}`,
	} {
		sealed, err := vaultcrypto.Seal([]byte(body), testPassphrase, vaultcrypto.KeyringProfile)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := OpenKeyring(sealed.Ciphertext, sealed.Envelope, testPassphrase); !errors.Is(err, ErrCorruptKeyring) {
			t.Errorf("%s: err = %v, want ErrCorruptKeyring", name, err)
		}
	}
}

// Rotating the passphrase must leave the data keys untouched, so no entry needs
// rewriting. This is the entire reason for wrapping a data key rather than
// deriving per-entry keys from the passphrase.
func TestKeyring_passphraseRotationLeavesDataKeysIntact(t *testing.T) {
	kr, _ := NewKeyring(time.Now())
	dek := testDEK(t)
	kr.DEKs["dek-fixed"] = dek
	kr.ActiveDEKID = "dek-fixed"

	first, err := kr.Seal(testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenKeyring(first.Ciphertext, first.Envelope, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}

	const next = "an-entirely-different-passphrase1"
	rewrapped, err := reopened.Seal(next)
	if err != nil {
		t.Fatal(err)
	}

	// A rewrap must change the stored bytes. GhostVault addresses versions by
	// content hash and would silently keep the old version — and therefore the old
	// envelope — if the ciphertext were identical, making rotation a no-op that
	// still reported success.
	if bytes.Equal(first.Ciphertext, rewrapped.Ciphertext) {
		t.Fatal("rewrap produced identical ciphertext; the new envelope would never persist")
	}

	after, err := OpenKeyring(rewrapped.Ciphertext, rewrapped.Envelope, next)
	if err != nil {
		t.Fatalf("open with new passphrase: %v", err)
	}
	got, err := after.Active()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), dek.Bytes()) {
		t.Fatal("data key changed across passphrase rotation; every entry would be unreadable")
	}
	if _, err := OpenKeyring(rewrapped.Ciphertext, rewrapped.Envelope, testPassphrase); err == nil {
		t.Fatal("old passphrase still opens the keyring")
	}
}

// A recovery phrase wraps the same data keys, so a forgotten passphrase does not
// mean a lost book.
func TestKeyring_recoveryPhraseUnwrapsSameDataKey(t *testing.T) {
	kr, _ := NewKeyring(time.Now())
	active, _ := kr.Active()

	phrase, err := NewRecoveryPhrase()
	if err != nil {
		t.Fatal(err)
	}
	byPassphrase, err := kr.Seal(testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	byRecovery, err := kr.Seal(NormalizeRecoveryPhrase(phrase))
	if err != nil {
		t.Fatal(err)
	}

	fromRecovery, err := OpenKeyring(byRecovery.Ciphertext, byRecovery.Envelope, NormalizeRecoveryPhrase(phrase))
	if err != nil {
		t.Fatalf("open with recovery phrase: %v", err)
	}
	recovered, _ := fromRecovery.Active()
	if !bytes.Equal(recovered.Bytes(), active.Bytes()) {
		t.Fatal("recovery phrase yielded a different data key")
	}
	// The two wraps are independent; neither secret opens the other's blob.
	if _, err := OpenKeyring(byPassphrase.Ciphertext, byPassphrase.Envelope, NormalizeRecoveryPhrase(phrase)); err == nil {
		t.Fatal("recovery phrase opened the passphrase wrap")
	}
}

func TestRecoveryPhrase_shape(t *testing.T) {
	phrase, err := NewRecoveryPhrase()
	if err != nil {
		t.Fatal(err)
	}
	words := strings.Fields(phrase)
	if len(words) != RecoveryPhraseWords {
		t.Fatalf("got %d words, want %d: %q", len(words), RecoveryPhraseWords, phrase)
	}
	// BIP-39 phrases are lowercase and space-separated — the opposite shape from
	// the dash-grouped code this replaced.
	if phrase != strings.ToLower(phrase) || strings.Contains(phrase, "-") {
		t.Errorf("phrase should be lowercase and dash-free: %q", phrase)
	}
	if err := ValidateRecoveryPhrase(phrase); err != nil {
		t.Errorf("freshly generated phrase failed validation: %v", err)
	}
	second, err := NewRecoveryPhrase()
	if err != nil {
		t.Fatal(err)
	}
	if second == phrase {
		t.Fatal("recovery phrases are not random")
	}
}

func TestNormalizeRecoveryPhrase(t *testing.T) {
	phrase, err := NewRecoveryPhrase()
	if err != nil {
		t.Fatal(err)
	}
	// However the user retypes or pastes it, normalization must land on the exact
	// canonical form — an uppercase phrase fails BIP-39 validation outright, so
	// this is required for correctness, not just politeness.
	for name, variant := range map[string]string{
		"upper":            strings.ToUpper(phrase),
		"padded":           "   " + phrase + "   ",
		"double spaces":    strings.ReplaceAll(phrase, " ", "  "),
		"newlines":         strings.ReplaceAll(phrase, " ", "\n"),
		"tabs":             strings.ReplaceAll(phrase, " ", "\t"),
		"trailing newline": phrase + "\n",
	} {
		if got := NormalizeRecoveryPhrase(variant); got != phrase {
			t.Errorf("%s: normalized to %q", name, got)
		}
		if err := ValidateRecoveryPhrase(NormalizeRecoveryPhrase(variant)); err != nil {
			t.Errorf("%s: valid phrase rejected after normalization: %v", name, err)
		}
	}
}

// The checksum is the entire reason for BIP-39 here: a mistyped word must be
// caught locally, so the user is told "check your words" rather than the
// ambiguous "wrong secret" at the worst possible moment.
func TestValidateRecoveryPhrase_catchesTypos(t *testing.T) {
	phrase, err := NewRecoveryPhrase()
	if err != nil {
		t.Fatal(err)
	}
	words := strings.Fields(phrase)

	swapped := append([]string{}, words...)
	// "zoo" is a real wordlist entry, so this fails the checksum rather than the
	// word lookup — the case a naive dictionary check would miss.
	if swapped[0] == "zoo" {
		swapped[0] = "zone"
	} else {
		swapped[0] = "zoo"
	}
	if err := ValidateRecoveryPhrase(strings.Join(swapped, " ")); !errors.Is(err, ErrInvalidRecoveryPhrase) {
		t.Errorf("swapped word: err = %v, want ErrInvalidRecoveryPhrase", err)
	}

	bogus := append([]string{}, words...)
	bogus[3] = "notarealword"
	if err := ValidateRecoveryPhrase(strings.Join(bogus, " ")); !errors.Is(err, ErrInvalidRecoveryPhrase) {
		t.Errorf("bogus word: err = %v, want ErrInvalidRecoveryPhrase", err)
	}

	short := strings.Join(words[:12], " ")
	if err := ValidateRecoveryPhrase(short); !errors.Is(err, ErrInvalidRecoveryPhrase) {
		t.Errorf("12 words: err = %v, want ErrInvalidRecoveryPhrase", err)
	}

	if err := ValidateRecoveryPhrase(""); !errors.Is(err, vaultcrypto.ErrPasswordRequired) {
		t.Errorf("empty: err = %v, want ErrPasswordRequired", err)
	}
}

// A data-key rotation is not atomic — there is no cross-document transaction in
// the vault — so the keyring must hold both keys while entries migrate, and every
// entry must stay readable throughout.
func TestKeyring_mixedDEKsRemainReadable(t *testing.T) {
	kr, _ := NewKeyring(time.Now())
	oldID := kr.ActiveDEKID
	oldDEK, _ := kr.Active()

	oldPath := "entries/old-11111111"
	oldEntry, err := BuildEntry(EntryInput{Account: "old@example.com", Secret: "old-secret"}, oldDEK, oldID, oldPath, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}

	newID, err := kr.AddDEK()
	if err != nil {
		t.Fatal(err)
	}
	if kr.ActiveDEKID != newID {
		t.Fatal("AddDEK did not make the new key active")
	}
	if len(kr.DEKs) != 2 {
		t.Fatalf("keyring holds %d keys mid-rotation, want 2", len(kr.DEKs))
	}
	newDEK, _ := kr.Active()

	newPath := "entries/new-22222222"
	newEntry, err := BuildEntry(EntryInput{Account: "new@example.com", Secret: "new-secret"}, newDEK, newID, newPath, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Simulates a rotation interrupted halfway: one entry migrated, one not.
	// Both must still open, each via the key it names.
	for _, tc := range []struct {
		entry *Entry
		path  string
		want  string
	}{
		{oldEntry, oldPath, "old-secret"},
		{newEntry, newPath, "new-secret"},
	} {
		dek, ok := kr.DEKs[tc.entry.DEKID]
		if !ok {
			t.Fatalf("keyring lost the key %q that entry %s needs", tc.entry.DEKID, tc.path)
		}
		got, _, err := tc.entry.Reveal(dek, tc.path)
		if err != nil {
			t.Fatalf("%s: Reveal: %v", tc.path, err)
		}
		if got != tc.want {
			t.Fatalf("%s: secret = %q, want %q", tc.path, got, tc.want)
		}
	}

	// Once every entry is migrated, the old key is dropped and zeroed.
	retained := oldDEK.Bytes()
	kr.PruneDEKs(newID)
	if len(kr.DEKs) != 1 || kr.ActiveDEKID != newID {
		t.Fatalf("after prune: %d keys, active %q", len(kr.DEKs), kr.ActiveDEKID)
	}
	if !bytes.Equal(retained, make([]byte, len(retained))) {
		t.Error("pruned key was not zeroed")
	}
	if _, ok := kr.DEKs[oldID]; ok {
		t.Error("pruned key is still present")
	}
}

func TestKeyring_Zero(t *testing.T) {
	kr, _ := NewKeyring(time.Now())
	active, _ := kr.Active()
	retained := active.Bytes()

	kr.Zero()
	if !bytes.Equal(retained, make([]byte, len(retained))) {
		t.Error("Zero did not wipe the data key")
	}
	if len(kr.DEKs) != 0 {
		t.Error("Zero left keys in the map")
	}
	if _, err := kr.Active(); !errors.Is(err, ErrCorruptKeyring) {
		t.Errorf("Active on a zeroed keyring: err = %v", err)
	}
}

func TestKeyring_Sessions(t *testing.T) {
	kr, _ := NewKeyring(time.Now())
	m := kr.Sessions()
	if len(m) != len(kr.DEKs) {
		t.Fatalf("Sessions returned %d keys, want %d", len(m), len(kr.DEKs))
	}
	for id, d := range kr.DEKs {
		if !bytes.Equal(m[id].Bytes(), d.Bytes()) {
			t.Fatalf("key %q differs", id)
		}
	}
}
