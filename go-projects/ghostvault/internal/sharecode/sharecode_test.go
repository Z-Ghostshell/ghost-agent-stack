package sharecode

import "testing"

func TestValidate(t *testing.T) {
	if err := Validate("AB23"); err != nil {
		t.Fatalf("Validate(AB23) = %v", err)
	}
	if err := Validate("ABCD"); err != nil {
		t.Fatalf("Validate(ABCD) = %v", err)
	}
	if err := Validate("ABC"); err == nil {
		t.Fatal("expected error for short code")
	}
	if err := Validate("ABCDEFGHJKLMNPQRS"); err == nil {
		t.Fatal("expected error for long code")
	}
	if err := Validate("ABC0"); err == nil {
		t.Fatal("expected error for disallowed character 0")
	}
}

func TestFromPlainNormalizes(t *testing.T) {
	plain, hash, err := FromPlain(" ab23 ")
	if err != nil {
		t.Fatalf("FromPlain: %v", err)
	}
	if plain != "AB23" {
		t.Fatalf("plain = %q, want AB23", plain)
	}
	if hash == "" {
		t.Fatal("expected hash")
	}
	if !Verify("ab23", hash) {
		t.Fatal("Verify failed for normalized code")
	}
}
