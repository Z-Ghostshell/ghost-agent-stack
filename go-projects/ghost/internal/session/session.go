package session

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrInvalidToken  = errors.New("invalid token")
	ErrExpiredToken  = errors.New("token expired")
	ErrAgentMismatch = errors.New("token agent_id does not match")
)

const MaxSessionIDBytes = 256

type Identity struct {
	AgentID   string `json:"agent_id"`
	SessionID string `json:"session_id"`
	Exp       int64  `json:"exp"`
}

// Create generates a signed session token scoped to agentID and sessionID.
// The token is base64url(json_payload).base64url(hmac_sha256(payload, secret)).
func Create(secret, agentID, sessionID string, ttl time.Duration) (token string, expiresAt time.Time, err error) {
	if !validIdentityPart(agentID) || !validIdentityPart(sessionID) {
		return "", time.Time{}, ErrInvalidToken
	}
	expiresAt = time.Now().Add(ttl)
	c := Identity{AgentID: agentID, SessionID: sessionID, Exp: expiresAt.Unix()}

	payload, err := json.Marshal(c)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("session: marshal claims: %w", err)
	}

	payloadEnc := base64.RawURLEncoding.EncodeToString(payload)
	sig := sign(secret, payloadEnc)
	return payloadEnc + "." + sig, expiresAt, nil
}

// Validate checks that token is well-formed, unexpired, and scoped to agentID.
func Validate(secret, token, agentID string) error {
	_, err := Parse(secret, token, agentID)
	return err
}

// Parse validates a token and returns its signed identity.
func Parse(secret, token, agentID string) (Identity, error) {
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return Identity{}, ErrInvalidToken
	}
	payloadEnc, sigGot := parts[0], parts[1]

	sigWant := sign(secret, payloadEnc)
	if !hmac.Equal([]byte(sigGot), []byte(sigWant)) {
		return Identity{}, ErrInvalidToken
	}

	payload, err := base64.RawURLEncoding.DecodeString(payloadEnc)
	if err != nil {
		return Identity{}, ErrInvalidToken
	}

	var c Identity
	if err := json.Unmarshal(payload, &c); err != nil {
		return Identity{}, ErrInvalidToken
	}

	if !validIdentityPart(c.AgentID) || !validIdentityPart(c.SessionID) || c.Exp <= 0 {
		return Identity{}, ErrInvalidToken
	}
	if time.Now().Unix() > c.Exp {
		return Identity{}, ErrExpiredToken
	}
	if c.AgentID != agentID {
		return Identity{}, ErrAgentMismatch
	}
	return c, nil
}

func validIdentityPart(value string) bool {
	return value == strings.TrimSpace(value) && value != "" && len(value) <= MaxSessionIDBytes
}

func sign(secret, payloadEnc string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payloadEnc))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
