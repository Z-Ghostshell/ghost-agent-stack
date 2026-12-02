package api

import (
	"context"
	"net/http"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

func (s *Server) registerPasswordRoutes(mux *http.ServeMux) {
	for _, prefix := range []string{"/api/agents/{id}/password/", "/api/agents/{id}/password/v2/"} {
		mux.HandleFunc("GET "+prefix+"status", s.passwordRoute(false, s.passwordStatus))
		mux.HandleFunc("GET "+prefix+"entries", s.passwordRoute(false, s.passwordList))
		mux.HandleFunc("POST "+prefix+"lock", s.passwordRoute(false, s.passwordLock))
		for name, handler := range map[string]http.HandlerFunc{
			"init": s.passwordInit, "unlock": s.passwordUnlock,
			"entry": s.passwordPutEntry, "entry/delete": s.passwordDeleteEntry,
			"rotate-passphrase": s.passwordRotatePassphrase,
			"reset-passphrase":  s.passwordResetPassphrase, "rotate-key": s.passwordRotateKey,
		} {
			mux.HandleFunc("POST "+prefix+name, s.passwordRoute(true, handler))
		}
	}
	mux.HandleFunc("POST /api/agents/{id}/password/reveal", s.passwordRoute(true, s.passwordReveal))
	const v2 = "/api/agents/{id}/password/v2/"
	mux.HandleFunc("GET "+v2+"capabilities", s.passwordRoute(false, s.passwordCapabilities))
	mux.HandleFunc("POST "+v2+"reveal", s.passwordRoute(true, s.passwordReveal))
	mux.HandleFunc("POST "+v2+"reveal-reference", s.passwordRoute(true, s.passwordRevealReference))
	mux.HandleFunc("POST "+v2+"totp", s.passwordRoute(true, s.passwordTOTP))
	mux.HandleFunc("POST "+v2+"generate", s.passwordRoute(true, s.passwordGenerate))
	mux.HandleFunc("GET "+v2+"requests", s.passwordRoute(true, s.passwordRequests))
	mux.HandleFunc("POST "+v2+"approve", s.passwordRoute(true, s.passwordApprove))
	mux.HandleFunc("POST "+v2+"cancel", s.passwordRoute(true, s.passwordCancel))
	mux.HandleFunc("GET "+v2+"bundles", s.passwordRoute(false, s.passwordListBundles))
	mux.HandleFunc("POST "+v2+"bundle", s.passwordRoute(true, s.passwordPutBundle))
	mux.HandleFunc("POST "+v2+"bundle/delete", s.passwordRoute(true, s.passwordDeleteBundle))
	// Internal gateway exchanges only; never register product shares or tools.
	mux.HandleFunc("POST "+v2+"sharing/key-info", s.passwordRoute(true, s.passwordSharingKeyInfo))
	mux.HandleFunc("POST "+v2+"sharing/prepare", s.passwordRoute(true, s.passwordSharingPrepare))
	mux.HandleFunc("POST "+v2+"sharing/decrypt", s.passwordRoute(true, s.passwordSharingDecrypt))
	mux.HandleFunc("POST "+v2+"sharing/validate-session", s.passwordRoute(true, s.passwordSharingValidateSession))
}

func (s *Server) passwordCapabilities(w http.ResponseWriter, _ *http.Request) {
	ready := s.passwordHuman != nil && s.adminAPIKey != ""
	writeJSON(w, http.StatusOK, map[string]any{
		"version": 2, "field_reveal": ready, "reference_reveal": ready, "broker": ready,
		"generation": ready, "session_scoped": ready, "password_sharing": 1, "bundles": 1, "mixed_bundles": 1,
	})
}

func (s *Server) passwordTOTP(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	body, ok := decodePasswordRequest(w, r)
	if !ok {
		return
	}
	code, err := svc.TOTP(r.Context(), body.Path)
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, code)
}

func (s *Server) passwordGenerate(w http.ResponseWriter, r *http.Request) {
	if s.passwordService(w, r) == nil {
		return
	}
	body, ok := decodePasswordRequest(w, r)
	if !ok {
		return
	}
	if body.Length != 0 && (body.Length < 16 || body.Length > 128) {
		writeJSON(w, http.StatusBadRequest, errorResp("password length must be between 16 and 128"))
		return
	}
	value, err := passwordbook.GeneratePassword(body.Length)
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"value": value})
}

func (s *Server) passwordRequests(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	requests, err := s.cp.PasswordBroker().List(r.Context(), svc)
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": requests})
}

func (s *Server) passwordApprove(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	body, ok := decodePasswordRequest(w, r)
	if !ok {
		return
	}
	status := 0
	err := s.cp.PasswordBroker().ApproveAndUse(r.Context(), svc, body.RequestID,
		func(ctx context.Context, request passwordbook.CredentialRequest, secret []byte) error {
			switch request.Operation {
			case "http_auth":
				var err error
				status, err = passwordbook.ExecuteCredentialHTTP(ctx, request, secret)
				return err
			case "browser_fill":
				if request.Browser == nil {
					return passwordbook.ErrInvalidOperation
				}
				target := request.Browser
				if err := tools.NewBrowserLiveTool(svc.AgentID).FillCredential(ctx, tools.BrowserCredentialTarget{
					ConnectionID: target.ConnectionID, TabID: target.TabID, FrameID: target.FrameID,
					DocumentID: target.DocumentID, ElementID: target.ElementID, Origin: target.Origin, FormAction: target.FormAction,
				}, secret); err != nil {
					return passwordbook.ErrCredentialTransport
				}
				return nil
			default:
				return passwordbook.ErrInvalidOperation
			}
		})
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	result := map[string]any{"status": "completed"}
	if status != 0 {
		result["http_status"] = status
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) passwordCancel(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	body, ok := decodePasswordRequest(w, r)
	if !ok {
		return
	}
	if err := s.cp.PasswordBroker().Cancel(r.Context(), svc, body.RequestID); err != nil {
		writePasswordErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "cancelled"})
}
