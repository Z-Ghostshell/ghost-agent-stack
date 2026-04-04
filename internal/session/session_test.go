package session

import (
	"testing"
	"time"
)

func TestCreateAndValidate(t *testing.T) {
	secret := "test-secret"
	agentID := "engineer-acme"
	ttl := 30 * time.Minute

	token, expiresAt, err := Create(secret, agentID, ttl)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if token == "" {
		t.Fatal("expected non-empty token")
	}
	if time.Until(expiresAt) < 29*time.Minute {
		t.Fatalf("expiresAt too soon: %v", expiresAt)
	}

	if err := Validate(secret, token, agentID); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestValidateWrongSecret(t *testing.T) {
	token, _, _ := Create("secret-a", "agent-1", time.Hour)
	if err := Validate("secret-b", token, "agent-1"); err != ErrInvalidToken {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}
}

func TestValidateExpired(t *testing.T) {
	token, _, _ := Create("secret", "agent-1", -time.Second)
	if err := Validate("secret", token, "agent-1"); err != ErrExpiredToken {
		t.Fatalf("expected ErrExpiredToken, got %v", err)
	}
}

func TestValidateWrongAgent(t *testing.T) {
	token, _, _ := Create("secret", "agent-1", time.Hour)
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
