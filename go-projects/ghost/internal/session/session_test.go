package session

import (
	"testing"
	"time"
)

func TestCreateAndValidate(t *testing.T) {
	secret := "test-secret"
	agentID := "engineer-acme"
	ttl := 30 * time.Minute

	token, expiresAt, err := Create(secret, agentID, "session-1", ttl)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if token == "" {
		t.Fatal("expected non-empty token")
	}
	if time.Until(expiresAt) < 29*time.Minute {
		t.Fatalf("expiresAt too soon: %v", expiresAt)
	}

	identity, err := Parse(secret, token, agentID)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if identity.SessionID != "session-1" {
		t.Fatalf("SessionID = %q, want session-1", identity.SessionID)
	}
	if err := Validate(secret, token, agentID); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestValidateWrongSecret(t *testing.T) {
	token, _, _ := Create("secret-a", "agent-1", "session-1", time.Hour)
	if err := Validate("secret-b", token, "agent-1"); err != ErrInvalidToken {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}
}

func TestValidateExpired(t *testing.T) {
	token, _, _ := Create("secret", "agent-1", "session-1", -time.Second)
	if err := Validate("secret", token, "agent-1"); err != ErrExpiredToken {
		t.Fatalf("expected ErrExpiredToken, got %v", err)
	}
}

func TestValidateWrongAgent(t *testing.T) {
	token, _, _ := Create("secret", "agent-1", "session-1", time.Hour)
	if err := Validate("secret", token, "agent-2"); err != ErrAgentMismatch {
		t.Fatalf("expected ErrAgentMismatch, got %v", err)
	}
}

func TestValidateMalformed(t *testing.T) {
	if err := Validate("secret", "not-a-token", "agent-1"); err != ErrInvalidToken {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}
	if err := Validate("secret", "bad.token", "agent-1"); err != ErrInvalidToken {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}
}

func TestCreateRejectsInvalidIdentity(t *testing.T) {
	for _, sessionID := range []string{"", " session-1", string(make([]byte, MaxSessionIDBytes+1))} {
		if _, _, err := Create("secret", "agent-1", sessionID, time.Hour); err != ErrInvalidToken {
			t.Fatalf("Create session %q error = %v, want ErrInvalidToken", sessionID, err)
		}
	}
}
