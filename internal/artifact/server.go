package artifact

import (
	"context"
	"log/slog"
	"net/http"
	"time"
)

type ServerConfig struct {
	ListenAddr      string
	ReposDir        string
	TemplatesDir    string
	ReseedTemplates bool // replace template bare repos from TEMPLATES_DIR on each startup
}

type Server struct {
	cfg     ServerConfig
	repo    *RepoManager
	storage *Storage
	mux     *http.ServeMux
}

func NewServer(cfg ServerConfig) *Server {
	storage := NewStorage(cfg.ReposDir, cfg.TemplatesDir)
	repo := NewRepoManager(storage, cfg.ReseedTemplates)
	s := &Server{cfg: cfg, repo: repo, storage: storage, mux: http.NewServeMux()}
	s.registerRoutes()
	return s
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)

	s.mux.HandleFunc("GET /api/v1/repos", s.handleListRepos)
	s.mux.HandleFunc("POST /api/v1/repos", s.handleInitRepo)
	s.mux.HandleFunc("DELETE /api/v1/repos/{repoID}", s.handleDeleteRepo)
	s.mux.HandleFunc("GET /api/v1/repos/{repoID}/status", s.handleRepoStatus)

	s.mux.HandleFunc("GET /api/v1/repos/{repoID}/tree", s.handleGetTree)
	s.mux.HandleFunc("GET /api/v1/repos/{repoID}/files/{path...}", s.handleGetFile)
	s.mux.HandleFunc("GET /api/v1/repos/{repoID}/log", s.handleLog)
	s.mux.HandleFunc("GET /api/v1/repos/{repoID}/diff", s.handleDiff)
	s.mux.HandleFunc("GET /api/v1/repos/{repoID}/commits/{sha}", s.handleGetCommit)

	s.mux.HandleFunc("POST /api/v1/repos/{repoID}/rollback", s.handleRollback)
	s.mux.HandleFunc("POST /api/v1/repos/{repoID}/commit", s.handleCommit)
}

func (s *Server) Init() error {
	if err := s.storage.EnsureBaseDir(); err != nil {
		return err
	}
	if s.cfg.ReseedTemplates {
		slog.Info("RESEED_TEMPLATES enabled: template bare repos will be rebuilt from TEMPLATES_DIR on startup")
	}
	if err := s.repo.SeedTemplates(); err != nil {
		return err
	}
	// Fix permissions on all existing repos so per-agent sandbox users can push.
	if err := s.storage.FixAllRepoPermissions(); err != nil {
		slog.Warn("failed to fix repo permissions on startup", "error", err)
	}
	return nil
}

func (s *Server) Run(ctx context.Context) error {
	srv := &http.Server{
		Addr:         s.cfg.ListenAddr,
		Handler:      s.mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("artifact-server listening", "addr", s.cfg.ListenAddr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}
