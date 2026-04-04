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

type claims struct {
	AgentID string `json:"agent_id"`
	Exp     int64  `json:"exp"`
}

// Create generates a signed session token scoped to agentID.
// The token is base64url(json_payload).base64url(hmac_sha256(payload, secret)).
func Create(secret, agentID string, ttl time.Duration) (token string, expiresAt time.Time, err error) {
	expiresAt = time.Now().Add(ttl)
	c := claims{AgentID: agentID, Exp: expiresAt.Unix()}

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
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return ErrInvalidToken
	}
	payloadEnc, sigGot := parts[0], parts[1]

	sigWant := sign(secret, payloadEnc)
	if !hmac.Equal([]byte(sigGot), []byte(sigWant)) {
		return ErrInvalidToken
	}

	payload, err := base64.RawURLEncoding.DecodeString(payloadEnc)
	if err != nil {
		return ErrInvalidToken
	}

	var c claims
	if err := json.Unmarshal(payload, &c); err != nil {
		return ErrInvalidToken
	}

	if time.Now().Unix() > c.Exp {
		return ErrExpiredToken
	}
	if c.AgentID != agentID {
		return ErrAgentMismatch
	}
	return nil
}

func sign(secret, payloadEnc string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payloadEnc))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
