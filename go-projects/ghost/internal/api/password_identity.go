package api

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
)

const passwordHumanHeader = "X-Ghost-Human-Assertion"

type passwordHumanClaims struct {
	Version   int    `json:"v"`
	Type      string `json:"typ"`
	Audience  string `json:"aud"`
	Subject   string `json:"sub"`
	SessionID string `json:"sid"`
	AgentID   string `json:"agent_id"`
	Method    string `json:"method"`
	Path      string `json:"path"`
	BodyHash  string `json:"body_sha256"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
	Nonce     string `json:"jti"`
}

// The verifier receives only a public key. Possessing the engine admin key is
// deliberately insufficient to mint a human assertion or approve a credential.
// Configuration is process-start-only, never an agent secret/admin API value.
type passwordHumanVerifier struct {
	key  ed25519.PublicKey
	mu   sync.Mutex
	used map[string]int64
	now  func() time.Time
}

func newPasswordHumanVerifier(encoded string) *passwordHumanVerifier {
	key, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil
	}
	return &passwordHumanVerifier{key: key, used: make(map[string]int64), now: time.Now}
}

func (v *passwordHumanVerifier) verify(r *http.Request, body []byte) (passwordbook.Identity, bool) {
	if v == nil {
		return passwordbook.Identity{}, false
	}
	raw := r.Header.Get(passwordHumanHeader)
	if len(raw) == 0 || len(raw) > 8192 {
		return passwordbook.Identity{}, false
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 2 {
		return passwordbook.Identity{}, false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(v.key, []byte(parts[0]), sig) {
		return passwordbook.Identity{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return passwordbook.Identity{}, false
	}
	var claims passwordHumanClaims
	if json.Unmarshal(payload, &claims) != nil {
		return passwordbook.Identity{}, false
	}
	now := v.now().Unix()
	hash := sha256.Sum256(body)
	if claims.Version != 1 || claims.Type != "ghost-password-human" || claims.Audience != "ghost-password-api" ||
		claims.Subject == "" || len(claims.Subject) > 256 || claims.SessionID == "" || len(claims.SessionID) > 256 ||
		claims.AgentID != r.PathValue("id") || claims.AgentID == "" || claims.Method != r.Method ||
		claims.Path != r.URL.EscapedPath() || claims.BodyHash != hex.EncodeToString(hash[:]) ||
		claims.IssuedAt > now+5 || claims.IssuedAt < now-30 || claims.ExpiresAt <= now ||
		claims.ExpiresAt <= claims.IssuedAt || claims.ExpiresAt-claims.IssuedAt > 30 || len(claims.Nonce) != 32 {
		return passwordbook.Identity{}, false
	}
	if _, err := hex.DecodeString(claims.Nonce); err != nil {
		return passwordbook.Identity{}, false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	for nonce, expiry := range v.used {
		if expiry <= now {
			delete(v.used, nonce)
		}
	}
	if _, exists := v.used[claims.Nonce]; exists || len(v.used) >= 10000 {
		return passwordbook.Identity{}, false
	}
	v.used[claims.Nonce] = claims.ExpiresAt
	return passwordbook.Identity{PrincipalID: claims.Subject, SessionID: claims.SessionID}, true
}

func passwordNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func passwordUpgradeRequired(w http.ResponseWriter) {
	writeJSON(w, http.StatusUpgradeRequired, map[string]any{
		"error": "secure password features require an updated app and trusted human-session configuration",
		"code":  "secure_upgrade_required",
	})
}

func (s *Server) passwordRoute(sensitive bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		passwordNoStore(w)
		// The protocol marker is a downgrade guard, not authentication. New client
		// execution must use versioned routes even if a stale worker is selected.
		if sensitive && !strings.Contains(r.URL.Path, "/password/v2/") {
			passwordUpgradeRequired(w)
			return
		}
		if sensitive && (s.passwordHuman == nil || s.adminAPIKey == "") {
			passwordUpgradeRequired(w)
			return
		}
		if sensitive || r.Header.Get(passwordHumanHeader) != "" {
			if s.adminAPIKey == "" || !adminKeyMatches(r, s.adminAPIKey) {
				passwordUpgradeRequired(w)
				return
			}
			if r.Body == nil {
				r.Body = http.NoBody
			}
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
			if err != nil {
				writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
				return
			}
			defer clear(body)
			identity, ok := s.passwordHuman.verify(r, body)
			if !ok {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "trusted human session required", "code": "human_session_required"})
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			r = r.WithContext(passwordbook.WithIdentity(r.Context(), identity))
		}
		next(w, r)
	}
}

// Apply outside authentication, so even rejected/unknown password routes never
// acquire cacheable response bodies. It does not inspect or log request bodies.
func withPasswordNoStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/agents/") && strings.Contains(r.URL.Path, "/password/") {
			passwordNoStore(w)
		}
		next.ServeHTTP(w, r)
	})
}
