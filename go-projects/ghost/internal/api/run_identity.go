package api

import (
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/session"
)

func (s *Server) requestSessionIdentity(r *http.Request, agentID string) (string, error) {
	token := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(token), "bearer ") {
		token = strings.TrimSpace(token[len("bearer "):])
	} else {
		token = ""
	}
	if token == "" {
		token = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	if token != "" && s.sessionSecret != "" {
		identity, err := session.Parse(s.sessionSecret, token, agentID)
		if err != nil {
			return "", err
		}
		return identity.SessionID, nil
	}

	ownerHeaders := r.Header.Values(ownerSessionHeader)
	if len(ownerHeaders) == 1 && s.adminAPIKey != "" && adminKeyMatches(r, s.adminAPIKey) {
		owner := strings.TrimSpace(ownerHeaders[0])
		if owner != "" && owner == ownerHeaders[0] && len(owner) <= session.MaxSessionIDBytes {
			return owner, nil
		}
	}
	if s.sessionSecret == "" {
		return "local", nil
	}
	return "", session.ErrInvalidToken
}
