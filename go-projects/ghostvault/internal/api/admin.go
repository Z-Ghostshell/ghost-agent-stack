package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/auth"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

type createTenantReq struct {
	Name              string `json:"name"`
	QuotaBytes        int64  `json:"quota_bytes,omitempty"`
	RetentionKeepLast int    `json:"retention_keep_last_n,omitempty"`
	AdminUserHandle   string `json:"admin_user_handle,omitempty"`
}

type createTenantResp struct {
	Tenant   *store.Tenant `json:"tenant"`
	User     *store.User   `json:"admin_user"`
	APIKey   string        `json:"admin_api_key"`
	APIKeyID uuid.UUID     `json:"admin_api_key_id"`
}

func (s *Server) handleAdminCreateTenant(w http.ResponseWriter, r *http.Request) {
	var req createTenantReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if req.Name == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "name is required")
		return
	}
	if req.QuotaBytes <= 0 {
		req.QuotaBytes = s.Cfg.Quota.DefaultBytes
	}
	if req.RetentionKeepLast <= 0 {
		req.RetentionKeepLast = s.Cfg.Retention.KeepLastNDefault
	}
	handle := req.AdminUserHandle
	if handle == "" {
		handle = "admin"
	}

	t, err := s.Store.CreateTenant(r.Context(), req.Name, req.QuotaBytes, req.RetentionKeepLast)
	if err != nil {
		writeErr(w, err)
		return
	}
	u, err := s.Store.CreateUser(r.Context(), t.ID, handle)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Store.SetGrants(r.Context(), t.ID, u.ID, []string{string(auth.CapAdmin), string(auth.CapRead), string(auth.CapWrite)}); err != nil {
		writeErr(w, err)
		return
	}
	token, prefix, hash, err := auth.MintKey()
	if err != nil {
		writeErr(w, err)
		return
	}
	key, err := s.Store.CreateAPIKey(r.Context(), t.ID, u.ID, prefix, hash)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.Store.AuditEvent(r.Context(), &t.ID, &u.ID, "tenant.create", t.ID.String(), nil)
	writeJSON(w, http.StatusCreated, createTenantResp{Tenant: t, User: u, APIKey: token, APIKeyID: key.ID})
}

func (s *Server) handleAdminListTenants(w http.ResponseWriter, r *http.Request) {
	ts, err := s.Store.ListTenants(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tenants": ts})
}

type patchTenantReq struct {
	QuotaBytes        *int64 `json:"quota_bytes,omitempty"`
	RetentionKeepLast *int   `json:"retention_keep_last_n,omitempty"`
}

func (s *Server) handleAdminPatchTenant(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "tenantID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	var req patchTenantReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	t, err := s.Store.UpdateTenantQuota(r.Context(), id, req.QuotaBytes, req.RetentionKeepLast)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

type patchCollectionReq struct {
	ForgetPolicy json.RawMessage `json:"forget_policy"`
}

func (s *Server) handleAdminPatchCollectionForgetPolicy(w http.ResponseWriter, r *http.Request) {
	tid, err := uuid.Parse(chi.URLParam(r, "tenantID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	name := chi.URLParam(r, "name")
	if name == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "name is required")
		return
	}
	var req patchCollectionReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	c, err := s.Store.UpdateCollectionForgetPolicy(r.Context(), tid, name, req.ForgetPolicy)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.Store.AuditEvent(r.Context(), &tid, nil, "collection.forget_policy", c.Name, map[string]any{"forget_policy": req.ForgetPolicy})
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleAdminDeleteTenant(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "tenantID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.Store.SoftDeleteTenant(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminRestoreTenant(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "tenantID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.Store.RestoreTenant(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	s.Store.AuditEvent(r.Context(), &id, nil, "tenant.restore", id.String(), nil)
	t, err := s.Store.GetTenant(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// handleAdminListOrphanCollections lists collections whose owning tenant is
// soft-deleted. These are invisible to the tenant-scoped dashboard, so they are
// surfaced here for cleanup.
func (s *Server) handleAdminListOrphanCollections(w http.ResponseWriter, r *http.Request) {
	orphans, err := s.Store.ListOrphanCollections(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"orphans": orphans})
}

// handleAdminDeleteOrphanCollection hard-deletes a stranded collection by id,
// cascading its documents, versions, chunks and embeddings.
func (s *Server) handleAdminDeleteOrphanCollection(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "collectionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.Store.DeleteCollectionByID(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	s.Store.AuditEvent(r.Context(), nil, nil, "collection.purge", id.String(), nil)
	w.WriteHeader(http.StatusNoContent)
}

var _ = errors.New
