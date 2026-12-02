package crypto

import (
	"bytes"
	"testing"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	t.Parallel()
	plain := []byte("# Secret note\n\nHello world.")
	res, err := EncryptNote(plain, "hunter2!!")
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecryptNote(res.Ciphertext, res.Envelope, "hunter2!!")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(plain, got) {
		t.Fatalf("plaintext mismatch")
	}
}

func TestWrongPassword(t *testing.T) {
	t.Parallel()
	res, err := EncryptNote([]byte("x"), "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	_, err = DecryptNote(res.Ciphertext, res.Envelope, "wrong-password")
	if err != ErrWrongPassword {
		t.Fatalf("got %v want ErrWrongPassword", err)
	}
}

func TestPasswordTooShort(t *testing.T) {
	t.Parallel()
	_, err := EncryptNote([]byte("x"), "short")
	if err != ErrPasswordTooShort {
		t.Fatalf("got %v want ErrPasswordTooShort", err)
	}
}

func TestTamperedCiphertext(t *testing.T) {
	t.Parallel()
	res, err := EncryptNote([]byte("data"), "long-enough")
	if err != nil {
		t.Fatal(err)
	}
	res.Ciphertext[0] ^= 0xff
	_, err = DecryptNote(res.Ciphertext, res.Envelope, "long-enough")
	if err != ErrWrongPassword {
		t.Fatalf("got %v want ErrWrongPassword", err)
	}
}

func TestEnvelopeFromMetadata(t *testing.T) {
	t.Parallel()
	res, err := EncryptNote([]byte("x"), "password123")
	if err != nil {
		t.Fatal(err)
	}
	md := EnvelopeToMetadata(res.Envelope)
	env, err := EnvelopeFromMetadata(md)
	if err != nil {
		t.Fatal(err)
	}
	if env.Salt != res.Envelope.Salt || env.Nonce != res.Envelope.Nonce {
		t.Fatal("envelope round-trip mismatch")
	}
}
