package vaultcrypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"
)

const testPassphrase = "correct horse battery staple"

func TestSealOpen_roundTrip(t *testing.T) {
	plain := []byte(`{"deks":[{"id":"dek-1"}]}`)
	res, err := Seal(plain, testPassphrase, KeyringProfile)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if bytes.Contains(res.Ciphertext, plain) {
		t.Fatal("ciphertext contains plaintext")
	}
	got, err := Open(res.Ciphertext, res.Envelope, testPassphrase)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("round trip = %q, want %q", got, plain)
	}
}

func TestOpen_wrongPassphrase(t *testing.T) {
	res, err := Seal([]byte("secret"), testPassphrase, KeyringProfile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(res.Ciphertext, res.Envelope, testPassphrase+"x"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("err = %v, want ErrWrongPassword", err)
	}
}

// Sealing identical input twice MUST produce different ciphertext.
//
// This is load-bearing well beyond the usual semantic-security argument.
// GhostVault addresses versions by content hash and, on a hash collision,
// repoints the current version *without rewriting metadata*. Rotating a
// passphrase re-seals the same data keys — so if sealing were deterministic the
// hash would be unchanged, the new envelope would never be persisted, and
// rotation would silently no-op while reporting success. A future "cache the
// nonce" optimization would reintroduce exactly that bug, which is why this is
// asserted rather than left implicit.
func TestSeal_neverDeterministic(t *testing.T) {
	plain := []byte("same plaintext every time")
	a, err := Seal(plain, testPassphrase, KeyringProfile)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Seal(plain, testPassphrase, KeyringProfile)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a.Ciphertext, b.Ciphertext) {
		t.Fatal("ciphertext is deterministic; passphrase rotation would silently no-op")
	}
	if a.Envelope.Salt == b.Envelope.Salt {
		t.Fatal("salt reused across seals")
	}
	if a.Envelope.Nonce == b.Envelope.Nonce {
		t.Fatal("nonce reused across seals")
	}
}

// Rotating the passphrase must rewrap the *same* data keys: entries encrypted
// under them stay readable and are never touched. This is the whole payoff of
// wrapping a data key instead of deriving per-entry keys from the passphrase.
func TestPassphraseRotation_preservesDataKey(t *testing.T) {
	dek, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := Seal(dek, testPassphrase, KeyringProfile)
	if err != nil {
		t.Fatal(err)
	}

	unwrapped, err := Open(sealed.Ciphertext, sealed.Envelope, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	const newPassphrase = "an entirely different passphrase"
	rewrapped, err := Seal(unwrapped, newPassphrase, KeyringProfile)
	if err != nil {
		t.Fatal(err)
	}

	after, err := Open(rewrapped.Ciphertext, rewrapped.Envelope, newPassphrase)
	if err != nil {
		t.Fatalf("Open after rotation: %v", err)
	}
	if !bytes.Equal(after, dek) {
		t.Fatal("data key changed across passphrase rotation; entries would be unreadable")
	}
	if _, err := Open(rewrapped.Ciphertext, rewrapped.Envelope, testPassphrase); !errors.Is(err, ErrWrongPassword) {
		t.Fatal("old passphrase still unwraps the keyring after rotation")
	}
}

func TestSealField_roundTripAndAADBinding(t *testing.T) {
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte("hunter2")
	aad := []byte("dek-1\x00entries/gmail\x00secret")

	ct, nonce, err := SealField(key, plain, aad)
	if err != nil {
		t.Fatalf("SealField: %v", err)
	}
	got, err := OpenField(key, ct, nonce, aad)
	if err != nil {
		t.Fatalf("OpenField: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("round trip = %q, want %q", got, plain)
	}

	// A ciphertext must not be relocatable to another entry or another field —
	// otherwise an attacker with write access could move a known password onto a
	// different account, or swap the TOTP seed into the password slot.
	for _, other := range [][]byte{
		[]byte("dek-1\x00entries/github\x00secret"),
		[]byte("dek-1\x00entries/gmail\x00totp"),
		[]byte("dek-2\x00entries/gmail\x00secret"),
		nil,
	} {
		if _, err := OpenField(key, ct, nonce, other); err == nil {
			t.Errorf("OpenField accepted mismatched aad %q", other)
		}
	}

	if wrong, _ := NewKey(); true {
		if _, err := OpenField(wrong, ct, nonce, aad); err == nil {
			t.Error("OpenField accepted the wrong key")
		}
	}
}

func TestSealField_rejectsBadKeyLength(t *testing.T) {
	if _, _, err := SealField(make([]byte, 16), []byte("x"), nil); !errors.Is(err, ErrBadKeyLength) {
		t.Fatalf("err = %v, want ErrBadKeyLength", err)
	}
	if _, err := OpenField(make([]byte, 16), []byte("x"), make([]byte, NonceLen), nil); !errors.Is(err, ErrBadKeyLength) {
		t.Fatalf("err = %v, want ErrBadKeyLength", err)
	}
}

func TestProfile_Validate(t *testing.T) {
	if err := KeyringProfile.Validate(""); !errors.Is(err, ErrPasswordRequired) {
		t.Errorf("empty: err = %v, want ErrPasswordRequired", err)
	}
	// A keyring guards every credential the user owns, so it holds a stricter
	// floor than a single note.
	if err := KeyringProfile.Validate("hunt2!"); !errors.Is(err, ErrPasswordTooShort) {
		t.Errorf("6 chars: err = %v, want ErrPasswordTooShort", err)
	}
	if err := KeyringProfile.Validate("hunter2!"); err != nil {
		t.Errorf("8 chars: unexpected error %v", err)
	}
	if err := NoteProfile.Validate("hunter"); err != nil {
		t.Errorf("note profile 6 chars: unexpected error %v", err)
	}
}

func TestValidateKeyringPassphrase(t *testing.T) {
	if err := ValidateKeyringPassphrase(""); !errors.Is(err, ErrPasswordRequired) {
		t.Errorf("empty: err = %v, want ErrPasswordRequired", err)
	}
	if err := ValidateKeyringPassphrase("short1!"); !errors.Is(err, ErrPasswordTooShort) {
		t.Errorf("7 chars: err = %v, want ErrPasswordTooShort", err)
	}
	if err := ValidateKeyringPassphrase("longenough"); !errors.Is(err, ErrPasswordNeedsDigit) {
		t.Errorf("letters only: err = %v, want ErrPasswordNeedsDigit", err)
	}
	if err := ValidateKeyringPassphrase("longenough1"); !errors.Is(err, ErrPasswordNeedsPunct) {
		t.Errorf("no punct: err = %v, want ErrPasswordNeedsPunct", err)
	}
	// Spaces are not punctuation; underscore / hyphen / comma are.
	if err := ValidateKeyringPassphrase("long enough 1"); !errors.Is(err, ErrPasswordNeedsPunct) {
		t.Errorf("space only: err = %v, want ErrPasswordNeedsPunct", err)
	}
	for _, ok := range []string{"pass-word1", "pass_word1", "pass,word1", "password1!", "Aa1-aaaa"} {
		if err := ValidateKeyringPassphrase(ok); err != nil {
			t.Errorf("%q: unexpected error %v", ok, err)
		}
	}
}

// Note envelopes written before parameters were explicit carry zero values;
// those must keep deriving the historical note key or every old note breaks.
func TestDeriveKey_zeroParamsFallBackToNoteProfile(t *testing.T) {
	salt := bytes.Repeat([]byte{7}, SaltLen)
	got := DeriveKey(testPassphrase, salt, KDFParams{})
	want := DeriveKey(testPassphrase, salt, NoteProfile.Params)
	if !bytes.Equal(got, want) {
		t.Fatal("zero KDFParams did not fall back to NoteProfile")
	}
	if len(got) != KeyLen {
		t.Fatalf("key length = %d, want %d", len(got), KeyLen)
	}
}

func TestEnvelopeMetadataRoundTrip(t *testing.T) {
	env := Envelope{
		V: EnvelopeVersion, Cipher: CipherAESGCM, KDF: KDFArgon2id,
		KDFParams: KeyringProfile.Params, Salt: "c2FsdA", Nonce: "bm9uY2U",
	}
	got, err := EnvelopeFromMetadata(EnvelopeToMetadata(env))
	if err != nil {
		t.Fatalf("EnvelopeFromMetadata: %v", err)
	}
	if got != env {
		t.Fatalf("round trip = %+v, want %+v", got, env)
	}
	if _, err := EnvelopeFromMetadata(map[string]any{}); !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("missing key: err = %v, want ErrInvalidEnvelope", err)
	}
}

func TestOpen_rejectsUnknownAlgorithms(t *testing.T) {
	res, err := Seal([]byte("x"), testPassphrase, KeyringProfile)
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(e Envelope) Envelope{
		"version": func(e Envelope) Envelope { e.V = 99; return e },
		"cipher":  func(e Envelope) Envelope { e.Cipher = "des"; return e },
		"kdf":     func(e Envelope) Envelope { e.KDF = "pbkdf2"; return e },
		"salt":    func(e Envelope) Envelope { e.Salt = "!!not base64!!"; return e },
		"nonce":   func(e Envelope) Envelope { e.Nonce = "c2hvcnQ"; return e },
	} {
		if _, err := Open(res.Ciphertext, mutate(res.Envelope), testPassphrase); !errors.Is(err, ErrInvalidEnvelope) {
			t.Errorf("%s: err = %v, want ErrInvalidEnvelope", name, err)
		}
	}
}

// This writer deliberately does NOT call Seal/DeriveKey/newGCM. It reproduces
// the old format independently so changing both production paths together
// cannot make a broken compatibility round trip appear to pass.
func historicalEnvelope(t *testing.T, plain []byte, secret string, persisted, effective KDFParams) *Result {
	t.Helper()
	salt := bytes.Repeat([]byte{0x41}, 16)
	nonce := bytes.Repeat([]byte{0x72}, 12)
	key := argon2.IDKey([]byte(secret), salt, effective.Iterations, effective.MemoryKB, effective.Parallelism, 32)
	defer Zero(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	return &Result{
		Ciphertext: gcm.Seal(nil, nonce, plain, nil),
		Envelope: Envelope{
			V: 1, Cipher: "aes-256-gcm", KDF: "argon2id", KDFParams: persisted,
			Salt: base64.RawURLEncoding.EncodeToString(salt), Nonce: base64.RawURLEncoding.EncodeToString(nonce),
		},
	}
}

func TestOpen_HistoricalProfilesAndLegacyPassphrases(t *testing.T) {
	for _, tc := range []struct {
		name      string
		persisted KDFParams
		effective KDFParams
		secret    string
	}{
		{"note", KDFParams{64 * 1024, 3, 4}, KDFParams{64 * 1024, 3, 4}, "hunter"},
		{"keyring without new strength", KDFParams{256 * 1024, 3, 4}, KDFParams{256 * 1024, 3, 4}, "lettersalone"},
		{"all zero defaults", KDFParams{}, KDFParams{64 * 1024, 3, 4}, "legacy"},
		{"zero memory", KDFParams{0, 1, 1}, KDFParams{64 * 1024, 1, 1}, "legacy"},
		{"zero iterations", KDFParams{32, 0, 1}, KDFParams{32, 3, 1}, "legacy"},
		{"zero parallelism", KDFParams{32, 1, 0}, KDFParams{32, 1, 4}, "legacy"},
		{"legacy short secret", KDFParams{32, 1, 1}, KDFParams{32, 1, 1}, "x"},
		{"low memory clamping", KDFParams{1, 1, 4}, KDFParams{1, 1, 4}, "legacy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plain := []byte(`{"synthetic":"legacy stored book data"}`)
			legacy := historicalEnvelope(t, plain, tc.secret, tc.persisted, tc.effective)
			opened, err := Open(legacy.Ciphertext, legacy.Envelope, tc.secret)
			if err != nil || !bytes.Equal(opened, plain) {
				t.Fatalf("supported historical envelope no longer opens: %v", err)
			}
			Zero(opened)
		})
	}
}

func TestKDFBoundsPreserveSupportedProfiles(t *testing.T) {
	for _, tc := range []struct {
		name   string
		params KDFParams
		valid  bool
	}{
		{"zero", KDFParams{}, true},
		{"note", NoteProfile.Params, true},
		{"keyring", KeyringProfile.Params, true},
		{"low historical parameters", KDFParams{1, 1, 1}, true},
		{"maximum", KDFParams{MaxKDFMemoryKB, MaxKDFIterations, MaxKDFParallelism}, true},
		{"memory exceeded", KDFParams{MaxKDFMemoryKB + 1, 1, 1}, false},
		{"memory overflow", KDFParams{^uint32(0), 1, 1}, false},
		{"iterations exceeded", KDFParams{32, MaxKDFIterations + 1, 1}, false},
		{"iterations overflow", KDFParams{32, ^uint32(0), 1}, false},
		{"parallelism exceeded", KDFParams{32, 1, MaxKDFParallelism + 1}, false},
		{"parallelism overflow", KDFParams{32, 1, ^uint8(0)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := boundedKDFParams(tc.params); ok != tc.valid {
				t.Fatalf("boundedKDFParams accepted=%v, want %v", ok, tc.valid)
			}
			if tc.valid {
				return
			}
			// Invalid work must never acquire an Argon2 slot. Fill every slot:
			// validation ordering is now observable without allocating a huge KDF.
			for i := 0; i < cap(kdfSlots); i++ {
				kdfSlots <- struct{}{}
			}
			defer func() {
				for i := 0; i < cap(kdfSlots); i++ {
					<-kdfSlots
				}
			}()
			done := make(chan struct{})
			go func() {
				defer close(done)
				salt := bytes.Repeat([]byte{0x33}, SaltLen)
				if got := DeriveKey(testPassphrase, salt, tc.params); got != nil {
					Zero(got)
					t.Error("invalid direct derivation returned key")
				}
				if _, err := Seal([]byte("x"), testPassphrase, Profile{Params: tc.params}); !errors.Is(err, ErrInvalidEnvelope) {
					t.Errorf("invalid Seal = %v, want ErrInvalidEnvelope", err)
				}
				env := Envelope{
					V: 1, Cipher: CipherAESGCM, KDF: KDFArgon2id, KDFParams: tc.params,
					Salt: base64.RawURLEncoding.EncodeToString(salt), Nonce: base64.RawURLEncoding.EncodeToString(make([]byte, NonceLen)),
				}
				if _, err := Open(make([]byte, 16), env, testPassphrase); !errors.Is(err, ErrInvalidEnvelope) {
					t.Errorf("invalid Open = %v, want ErrInvalidEnvelope", err)
				}
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("invalid parameters reached blocked Argon2 work")
			}
		})
	}
}

func TestOpen_RejectsInvalidSaltAndNonceBeforeDerivation(t *testing.T) {
	valid := Envelope{
		V: 1, Cipher: CipherAESGCM, KDF: KDFArgon2id, KDFParams: KDFParams{32, 1, 1},
		Salt: base64.RawURLEncoding.EncodeToString(make([]byte, SaltLen)), Nonce: base64.RawURLEncoding.EncodeToString(make([]byte, NonceLen)),
	}
	for name, mutate := range map[string]func(*Envelope){
		"empty salt":      func(e *Envelope) { e.Salt = "" },
		"short salt":      func(e *Envelope) { e.Salt = base64.RawURLEncoding.EncodeToString(make([]byte, SaltLen-1)) },
		"long salt":       func(e *Envelope) { e.Salt = base64.RawURLEncoding.EncodeToString(make([]byte, SaltLen+1)) },
		"huge salt":       func(e *Envelope) { e.Salt = strings.Repeat("A", 1<<20) },
		"malformed salt":  func(e *Envelope) { e.Salt = strings.Repeat("!", len(e.Salt)) },
		"salt newlines":   func(e *Envelope) { e.Salt = strings.Repeat("\n", len(e.Salt)) },
		"huge nonce":      func(e *Envelope) { e.Nonce = strings.Repeat("A", 1<<20) },
		"nonce newlines":  func(e *Envelope) { e.Nonce = strings.Repeat("\n", len(e.Nonce)) },
		"malformed nonce": func(e *Envelope) { e.Nonce = strings.Repeat("!", len(e.Nonce)) },
	} {
		t.Run(name, func(t *testing.T) {
			env := valid
			mutate(&env)
			if _, err := Open(make([]byte, 16), env, testPassphrase); !errors.Is(err, ErrInvalidEnvelope) {
				t.Fatalf("err = %v, want ErrInvalidEnvelope", err)
			}
		})
	}
	for _, size := range []int{0, SaltLen - 1, SaltLen + 1, 1 << 20} {
		if key := DeriveKey(testPassphrase, make([]byte, size), KDFParams{32, 1, 1}); key != nil {
			Zero(key)
			t.Fatalf("direct DeriveKey accepted salt length %d", size)
		}
	}
}

func TestDeriveKeyConcurrencyLimitAndRelease(t *testing.T) {
	if cap(kdfSlots) != MaxConcurrentKDFs {
		t.Fatal("unexpected process-wide KDF concurrency cap")
	}
	for i := 0; i < cap(kdfSlots); i++ {
		kdfSlots <- struct{}{}
	}
	// Reserve all real slots. A valid derivation has to wait, proving the
	// exported API cannot bypass the same limiter used by Seal/Open.
	started := make(chan struct{})
	done := make(chan []byte, 1)
	go func() {
		close(started)
		done <- DeriveKey(testPassphrase, make([]byte, SaltLen), KDFParams{32, 1, 1})
	}()
	<-started
	select {
	case key := <-done:
		Zero(key)
		for i := 0; i < cap(kdfSlots); i++ {
			<-kdfSlots
		}
		t.Fatal("derivation bypassed exhausted process-wide slots")
	case <-time.After(30 * time.Millisecond):
	}
	for i := 0; i < cap(kdfSlots); i++ {
		<-kdfSlots
	}
	select {
	case key := <-done:
		if len(key) != KeyLen {
			t.Fatal("derivation did not resume after capacity released")
		}
		Zero(key)
	case <-time.After(5 * time.Second):
		t.Fatal("KDF remained blocked after slots released")
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sealed, err := Seal([]byte("concurrent canary"), testPassphrase, Profile{Params: KDFParams{32, 1, 1}})
			if err != nil {
				t.Error(err)
				return
			}
			plain, err := Open(sealed.Ciphertext, sealed.Envelope, testPassphrase)
			if err != nil || string(plain) != "concurrent canary" {
				t.Error("concurrent derivation changed a key or leaked a limiter slot")
			}
			Zero(plain)
		}()
	}
	wg.Wait()
	if len(kdfSlots) != 0 {
		t.Fatal("completed derivations leaked KDF slots")
	}
}

func TestZero(t *testing.T) {
	b := []byte{1, 2, 3, 4}
	Zero(b)
	if !bytes.Equal(b, make([]byte, 4)) {
		t.Fatalf("Zero left %v", b)
	}
}

func TestIsInternalPath(t *testing.T) {
	for _, p := range []string{KeyringPath, RecoveryPath, "/" + KeyringPath, "  " + RecoveryPath} {
		if !IsInternalPath(p) {
			t.Errorf("IsInternalPath(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"entries/gmail", "", "keyring", EntryPrefix + KeyringPath} {
		if IsInternalPath(p) {
			t.Errorf("IsInternalPath(%q) = true, want false", p)
		}
	}
}
