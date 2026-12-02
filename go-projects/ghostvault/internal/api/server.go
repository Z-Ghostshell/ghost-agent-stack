package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/auth"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/blob"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/embed"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/index"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/search"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

type Server struct {
	Cfg          config.Config
	Store        *store.Store
	Blob         *blob.Store
	Index        *index.Indexer
	Search       *search.Service
	EmbedRuntime *embed.Runtime
	Resolver     *auth.Resolver
}

func New(cfg config.Config, st *store.Store, bs *blob.Store, ix *index.Indexer, sr *search.Service, em *embed.Runtime) *Server {
	return &Server{
		Cfg:          cfg,
		Store:        st,
		Blob:         bs,
		Index:        ix,
		Search:       sr,
		EmbedRuntime: em,
		Resolver:     &auth.Resolver{Store: st, AdminKey: cfg.AdminKey},
	}
}

func (s *Server) Routes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Compress(5))
	r.Use(slogRequestLogger)

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Store.Ping(r.Context()); err != nil {
			writeProblem(w, http.StatusServiceUnavailable, "db_down", err.Error())
			return
		}
		_, _ = w.Write([]byte("ok"))
	})

	r.Route("/v1/public/shares", func(r chi.Router) {
		r.Get("/{handle}/{token}/meta", s.handlePublicShareMeta)
		r.Post("/{handle}/{token}/unlock", s.handlePublicShareUnlock)
	})

	r.Route("/v1", func(r chi.Router) {
		r.Use(s.authMiddleware)

		r.Route("/admin", func(r chi.Router) {
			r.Use(s.requireRoot)
			r.Post("/tenants", s.handleAdminCreateTenant)
			r.Get("/tenants", s.handleAdminListTenants)
			r.Patch("/tenants/{tenantID}", s.handleAdminPatchTenant)
			r.Delete("/tenants/{tenantID}", s.handleAdminDeleteTenant)
			r.Post("/tenants/{tenantID}/restore", s.handleAdminRestoreTenant)
			r.Patch("/tenants/{tenantID}/collections/{name}", s.handleAdminPatchCollectionForgetPolicy)
			r.Get("/orphan-collections", s.handleAdminListOrphanCollections)
			r.Delete("/orphan-collections/{collectionID}", s.handleAdminDeleteOrphanCollection)
			r.Get("/config", s.handleAdminGetConfig)
			r.Patch("/config", s.handleAdminPatchConfig)
			r.Get("/shares/{handle}/{token}/files/*", s.handleAdminGetShareFile)
			r.Get("/shares/{token}/files/*", s.handleAdminGetShareFile)
		})

		r.Route("/tenants/{tenantID}", func(r chi.Router) {
			r.Use(s.bindTenant)

			r.Get("/stats", s.handleStats)
			r.Get("/jobs", s.handleListJobs)
			r.With(s.requireAdmin).Post("/reindex", s.handleReindex)

			r.With(s.requireAdmin).Route("/users", func(r chi.Router) {
				r.Post("/", s.handleCreateUser)
				r.Get("/", s.handleListUsers)
				r.Delete("/{userID}", s.handleDeleteUser)
				r.Put("/{userID}/grants", s.handlePutGrants)
				r.Post("/{userID}/keys", s.handleMintKey)
				r.Get("/{userID}/keys", s.handleListKeys)
				r.Delete("/{userID}/keys/{keyID}", s.handleRevokeKey)
			})

			r.Route("/collections", func(r chi.Router) {
				r.With(s.requireAdmin).Post("/", s.handleCreateCollection)
				r.With(s.requireRead).Get("/", s.handleListCollections)
				r.With(s.requireRead).Get("/{collectionID}/stats", s.handleCollectionStats)
				r.With(s.requireRead).Get("/{collectionID}/failed", s.handleListFailedVersions)
				r.With(s.requireAdmin).Delete("/{collectionID}", s.handleDeleteCollection)
			})

			r.Route("/collections/{collectionID}/paths", func(r chi.Router) {
				r.With(s.requireWrite).Post("/*", s.handlePutDocument)
				r.With(s.requireRead).Get("/*", s.handleGetDocument)
				r.With(s.requireWrite).Delete("/*", s.handleDeleteDocument)
				r.With(s.requireRead).Get("/_versions/*", s.handleListVersions)
			})

			r.With(s.requireRead).Get("/collections/{collectionID}/list", s.handleListDocuments)
			r.With(s.requireRead).Get("/collections/{collectionID}/bulk", s.handleBulkRead)
			r.With(s.requireWrite).Post("/collections/{collectionID}/organize", s.handleOrganize)
			r.With(s.requireWrite).Post("/collections/{collectionID}/rename-prefix", s.handleRenamePrefix)
			r.With(s.requireWrite).Post("/collections/{collectionID}/expiry", s.handleUpdateExpiryByPrefix)

			r.With(s.requireRead).Get("/versions/{versionID}", s.handleGetVersion)
			r.With(s.requireWrite).Delete("/versions/{versionID}", s.handleDeleteVersion)

			r.With(s.requireRead).Post("/search", s.handleSearch)

			r.Route("/dialogs/{dialogID}", func(r chi.Router) {
				r.With(s.requireWrite).Post("/proposals", s.handleCreateProposal)
				r.With(s.requireRead).Get("/proposals", s.handleListProposals)
				r.With(s.requireRead).Get("/collections/{collectionID}/paths/*", s.handleReadActiveDraft)
			})

			r.Route("/proposals/{proposalID}", func(r chi.Router) {
				r.With(s.requireRead).Get("/", s.handleGetProposal)
				r.With(s.requireWrite).Post("/commit_all", s.handleCommitAllDrafts)
				r.With(s.requireWrite).Post("/discard", s.handleDiscardProposal)
				r.With(s.requireRead).Get("/paths/*", s.handleGetDraftPath)
				// chi requires '*' as the final segment; commit/discard are parsed
				// from the wildcard suffix in handleProposalPathPost.
				r.With(s.requireWrite).Post("/paths/*", s.handleProposalPathPost)
			})

			r.With(s.requireWrite).Post("/shares", s.handleCreateShare)
			r.With(s.requireRead).Get("/shares", s.handleListShares)
			r.With(s.requireRead).Get("/shares/token-availability", s.handleShareTokenAvailability)
			r.With(s.requireWrite).Post("/shares/owner-handle", s.handleUpdateShareOwnerHandle)
			r.With(s.requireWrite).Delete("/shares/{shareID}", s.handleRevokeShare)
		})
	})
	return r
}

type ctxKey int

const (
	ctxKeyTenantID ctxKey = iota
)

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr := r.Header.Get("Authorization")
		p, err := s.Resolver.Resolve(r.Context(), hdr)
		if err != nil {
			writeProblem(w, http.StatusUnauthorized, "unauthorized", err.Error())
			return
		}
		ctx := auth.WithPrincipal(r.Context(), p)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) requireRoot(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFrom(r.Context())
		if p == nil || !p.IsRoot {
			writeProblem(w, http.StatusForbidden, "forbidden", "admin key required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) bindTenant(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := chi.URLParam(r, "tenantID")
		tid, err := uuid.Parse(raw)
		if err != nil {
			writeProblem(w, http.StatusBadRequest, "bad_tenant_id", err.Error())
			return
		}
		p, _ := auth.PrincipalFrom(r.Context())
		if p == nil {
			writeProblem(w, http.StatusUnauthorized, "unauthorized", "no principal")
			return
		}
		if !p.IsRoot && p.TenantID != tid {
			writeProblem(w, http.StatusForbidden, "forbidden", "tenant mismatch")
			return
		}
		ctx := context.WithValue(r.Context(), ctxKeyTenantID, tid)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return s.requireCap(auth.CapAdmin)(next)
}

func (s *Server) requireWrite(next http.Handler) http.Handler {
	return s.requireCap(auth.CapWrite)(next)
}

func (s *Server) requireRead(next http.Handler) http.Handler {
	return s.requireCap(auth.CapRead)(next)
}

func (s *Server) requireCap(c auth.Capability) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, _ := auth.PrincipalFrom(r.Context())
			if p == nil || !p.Has(c) {
				writeProblem(w, http.StatusForbidden, "forbidden", "missing capability: "+string(c))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func tenantIDFrom(r *http.Request) uuid.UUID {
	if v, ok := r.Context().Value(ctxKeyTenantID).(uuid.UUID); ok {
		return v
	}
	return uuid.Nil
}

// docPathFromURL pulls the document path captured by chi's "/*" wildcard.
func docPathFromURL(r *http.Request) string {
	p := chi.URLParam(r, "*")
	return strings.TrimPrefix(p, "/")
}
