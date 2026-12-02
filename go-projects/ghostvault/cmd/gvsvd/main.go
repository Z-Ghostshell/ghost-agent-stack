package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/db"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/api"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/blob"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/embed"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/extract"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/index"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/retention"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/search"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func main() {
	cfgPath := flag.String("config", os.Getenv("GV_CONFIG_FILE"), "path to gvsvd.yaml (optional)")
	flag.Parse()

	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := migrateWithRetry(ctx, cfg.DatabaseURL); err != nil {
		log.Fatalf("migrate: %v", err)
	}

	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	defer st.Close()

	if err := ensureEmbeddingDim(ctx, st, cfg.Embedding.Dim); err != nil {
		log.Fatalf("embedding dim: %v", err)
	}

	bs, err := blob.New(cfg.BlobRoot)
	if err != nil {
		log.Fatalf("blob: %v", err)
	}

	exCfg := extract.Config{
		Enabled:         cfg.Extract.Enabled,
		PDFToText:       cfg.Extract.PDFToText,
		PDFToPPM:        cfg.Extract.PDFToPPM,
		PDFInfo:         cfg.Extract.PDFInfo,
		Tesseract:       cfg.Extract.Tesseract,
		OCRLangs:        cfg.Extract.OCRLangs,
		PDFMaxPages:     cfg.Extract.PDFMaxPages,
		MinCharsPerPage: cfg.Extract.MinCharsPerPage,
		Timeout:         cfg.Extract.Timeout,
	}
	ex := extract.NewRegistry(exCfg)
	if ex.HasPDFTools() && cfg.Worker.WaitTimeout < 120*time.Second {
		cfg.Worker.WaitTimeout = 120 * time.Second
	}

	cc, err := st.BootstrapClusterConfig(ctx, cfg)
	if err != nil {
		log.Fatalf("cluster config: %v", err)
	}
	cfg.OpenAIBaseURL = cc.EmbeddingBaseURL
	cfg.OpenAIAPIKey = cc.EmbeddingAPIKey
	cfg.Embedding.Model = cc.EmbeddingModel
	cfg.Embedding.Dim = cc.EmbeddingDim

	emRuntime := embed.NewRuntime(embed.NewOpenAI(cfg.OpenAIBaseURL, cfg.OpenAIAPIKey, cfg.Embedding.Model, cfg.Embedding.Dim))
	idx := index.New(st, bs, ex, emRuntime, cfg.Chunker, cfg.Embedding, cfg.Worker)
	sr := search.New(st, emRuntime, cfg.Search, cfg.Embedding)

	srv := api.New(cfg, st, bs, idx, sr, emRuntime)

	hostname, _ := os.Hostname()
	idx.RunWorkers(ctx, "gvsvd-"+hostname)
	go retention.New(st, bs, cfg.Retention).Run(ctx)
	go retention.NewForget(st, bs, cfg.Retention).Run(ctx)
	go runSchemaGuardian(ctx, cfg.DatabaseURL, schemaGuardianInterval)

	server := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		slog.Info("gvsvd listening", "addr", cfg.ListenAddr, "blob_root", cfg.BlobRoot, "embedding_model", cfg.Embedding.Model, "embedding_dim", cfg.Embedding.Dim, "worker_concurrency", cfg.Worker.Concurrency)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	slog.Info("shutting down")
	cancel()
	shutdownCtx, c2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer c2()
	_ = server.Shutdown(shutdownCtx)
}

// ensureEmbeddingDim alters chunk_embeddings.embedding to match the configured
// dim. Safe when the table is empty; will fail if dim changes after data exists.
func ensureEmbeddingDim(ctx context.Context, st *store.Store, dim int) error {
	if dim <= 0 {
		return nil
	}
	var cur int
	err := st.Pool.QueryRow(ctx, `
		SELECT atttypmod FROM pg_attribute
		WHERE attrelid = 'chunk_embeddings'::regclass AND attname = 'embedding'
	`).Scan(&cur)
	if err == nil && cur == dim {
		return nil
	}
	_, err = st.Pool.Exec(ctx, "ALTER TABLE chunk_embeddings ALTER COLUMN embedding TYPE vector("+itoa(dim)+")")
	return err
}

func itoa(n int) string {
	if n <= 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// coreGooseTables are tables created by migration 00001 that all later
// migrations depend on. If goose thinks migrations are applied but these
// are missing, the schema is drifted and we need to reset goose state.
var coreGooseTables = []string{
	"tenants", "users", "documents", "document_versions",
	"chunks", "chunk_embeddings", "index_jobs",
}

// requiredColumn is a column later migrations add that the running code depends
// on. These are re-verified after migrations and continuously by the schema
// guardian, so a schema regression surfaces immediately instead of as cryptic
// "column does not exist" errors on every request.
type requiredColumn struct{ table, column string }

var requiredColumns = []requiredColumn{
	{table: "document_versions", column: "is_encrypted"},
	{table: "shares", column: "source_path"},
}

// schemaGuardianInterval controls how often the guardian re-checks that the
// required schema is still present after startup.
const schemaGuardianInterval = 30 * time.Second

func migrateWithRetry(ctx context.Context, dsn string) error {
	var lastErr error
	for attempt := 1; attempt <= 30; attempt++ {
		lastErr = migrate(ctx, dsn)
		if lastErr == nil {
			return nil
		}
		if isSchemaDriftErr(lastErr) || isPermanentMigrationErr(lastErr) {
			slog.Error("migrate failed with non-transient error, not retrying",
				"attempt", attempt, "err", lastErr)
			return lastErr
		}
		slog.Warn("migrate failed, retrying", "attempt", attempt, "err", lastErr)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return lastErr
}

var errSchemaDrift = errors.New("goose version drift: migrations recorded as applied but core tables missing")

func migrate(ctx context.Context, dsn string) error {
	dbConn, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer func() { _ = dbConn.Close() }()
	goose.SetBaseFS(db.Migrations)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}

	if err := checkSchemaDrift(ctx, dbConn); err != nil {
		return err
	}

	if err := goose.UpContext(ctx, dbConn, "migrations"); err != nil {
		return err
	}

	missing, err := missingRequiredColumns(ctx, dbConn)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		// Treated as transient so migrateWithRetry keeps trying: this happens
		// when goose.Up runs against a postgres that reverts to older data
		// during pod init churn.
		return fmt.Errorf("required columns missing after migrations: %s", strings.Join(missing, ", "))
	}
	slog.Info("migrations up to date; required schema present")
	return nil
}

// missingRequiredColumns returns the "table.column" entries from requiredColumns
// that are absent. A query error (e.g. postgres restarting) is returned so
// callers can distinguish "not reachable" from "genuinely missing".
func missingRequiredColumns(ctx context.Context, dbConn *sql.DB) ([]string, error) {
	var missing []string
	for _, rc := range requiredColumns {
		var exists bool
		if err := dbConn.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM information_schema.columns
				WHERE table_schema = 'public'
				  AND table_name = $1
				  AND column_name = $2
			)
		`, rc.table, rc.column).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			missing = append(missing, rc.table+"."+rc.column)
		}
	}
	return missing, nil
}

// runSchemaGuardian periodically re-verifies that the required schema is present
// and re-applies migrations if it regressed.
//
// Why this exists: postgres-ghostvault restarts once during pod init (the data
// directory lock file goes invalid ~60s after boot, forcing an immediate
// shutdown). ghostvault runs its one-shot migrations at process start, so if it
// migrates the pre-restart postgres, the restart reverts the schema and — since
// ghostvault itself never restarts (restarts=0) — it would serve forever against
// a stale schema, failing every query with "column ... does not exist". This
// loop detects that drift and re-migrates, self-healing without a pod restart.
func runSchemaGuardian(ctx context.Context, dsn string, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		dbConn, err := sql.Open("pgx", dsn)
		if err != nil {
			slog.Warn("schema guardian: open db failed", "err", err)
			continue
		}
		missing, err := missingRequiredColumns(ctx, dbConn)
		_ = dbConn.Close()
		if err != nil {
			// Postgres may be mid-restart; try again next tick.
			slog.Warn("schema guardian: schema check failed", "err", err)
			continue
		}
		if len(missing) == 0 {
			continue
		}

		slog.Error("schema guardian: required columns disappeared, re-applying migrations",
			"missing", strings.Join(missing, ", "))
		if err := migrateWithRetry(ctx, dsn); err != nil {
			slog.Error("schema guardian: re-migrate failed", "err", err)
			continue
		}
		slog.Info("schema guardian: schema reconciled after drift")
	}
}

// checkSchemaDrift detects when goose_db_version records migrations as applied
// but the actual tables they create are missing (e.g. PVC data loss, manual
// table drops). Fails fast with a clear message instead of letting later
// ALTER TABLE migrations fail cryptically.
func checkSchemaDrift(ctx context.Context, dbConn *sql.DB) error {
	var gooseVersion int64
	err := dbConn.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version`,
	).Scan(&gooseVersion)
	if err != nil {
		// goose_db_version doesn't exist yet — fresh DB, no drift possible.
		return nil
	}
	if gooseVersion < 1 {
		return nil
	}

	var missing []string
	for _, t := range coreGooseTables {
		var exists bool
		_ = dbConn.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM information_schema.tables
				WHERE table_schema = 'public' AND table_name = $1
			)
		`, t).Scan(&exists)
		if !exists {
			missing = append(missing, t)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("%w: goose reports version %d but missing tables: %s — "+
		"drop and recreate the database or truncate goose_db_version to recover",
		errSchemaDrift, gooseVersion, strings.Join(missing, ", "))
}

func isSchemaDriftErr(err error) bool {
	return errors.Is(err, errSchemaDrift)
}

// isPermanentMigrationErr returns true for postgres errors that will never
// succeed on retry (missing relations, duplicate columns, syntax errors).
// Transient errors (connection refused, timeout, lock contention, database
// not yet created by bootstrap SQL) return false.
func isPermanentMigrationErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()

	// "database ... does not exist" (SQLSTATE 3D000) is transient during pod
	// startup — postgres bootstrap SQL may not have run yet.
	if strings.Contains(msg, "3D000") || strings.Contains(msg, "database") && strings.Contains(msg, "does not exist") {
		return false
	}

	permanentPatterns := []string{
		"relation",
		"column",
		"constraint",
		"already exists",
		"syntax error",
		"permission denied",
	}
	for _, p := range permanentPatterns {
		if strings.Contains(msg, p) && strings.Contains(msg, "does not exist") {
			return true
		}
	}

	permanentExact := []string{
		"already exists",
		"syntax error",
		"permission denied",
		"violates check constraint",
	}
	for _, p := range permanentExact {
		if strings.Contains(msg, p) {
			return true
		}
	}
	return false
}
