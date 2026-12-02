package pgstore

import (
	"context"
	"embed"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Store wraps a pgx connection pool and provides access to all sub-stores.
type Store struct {
	pool              *pgxpool.Pool
	Agents            *AgentStore
	Memory            *MemoryPGStore
	Skills            *SkillPGStore
	Knowledge         *KnowledgePGStore
	Tasks             *TaskPGStore
	Schedules         *SchedulePGStore
	ReminderReports   *ReminderReportPGStore
	Usage             *TokenUsagePGStore
	ToolUsage         *ToolUsagePGStore
	DevtoolsSecrets   *DevtoolsSecretsPGStore
	WorldLLMGlobal    *WorldLLMGlobalStore
	AgentRuntimeDebug *AgentRuntimeDebugStore
}

// New connects to PostgreSQL and returns a ready Store.
// Call Close when done.
func New(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("pgstore: connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("pgstore: ping: %w", err)
	}
	s := &Store{
		pool:              pool,
		Agents:            &AgentStore{pool: pool},
		Memory:            &MemoryPGStore{pool: pool},
		Skills:            &SkillPGStore{pool: pool},
		Knowledge:         &KnowledgePGStore{pool: pool},
		Tasks:             &TaskPGStore{pool: pool},
		Schedules:         &SchedulePGStore{pool: pool},
		ReminderReports:   &ReminderReportPGStore{pool: pool},
		Usage:             &TokenUsagePGStore{pool: pool},
		ToolUsage:         &ToolUsagePGStore{pool: pool},
		DevtoolsSecrets:   &DevtoolsSecretsPGStore{pool: pool},
		WorldLLMGlobal:    &WorldLLMGlobalStore{pool: pool},
		AgentRuntimeDebug: &AgentRuntimeDebugStore{pool: pool},
	}
	return s, nil
}

// Migrate applies all pending SQL migrations in order.
// Migrations are embedded from the migrations/ directory.
func (s *Store) Migrate(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)
	`)
	if err != nil {
		return fmt.Errorf("pgstore: create migrations table: %w", err)
	}

	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("pgstore: read embedded migrations: %w", err)
	}

	type migration struct {
		version int
		name    string
	}
	var ups []migration
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".up.sql") {
			continue
		}
		var ver int
		if _, err := fmt.Sscanf(e.Name(), "%03d_", &ver); err != nil {
			continue
		}
		ups = append(ups, migration{version: ver, name: e.Name()})
	}
	sort.Slice(ups, func(i, j int) bool { return ups[i].version < ups[j].version })

	for _, m := range ups {
		var exists bool
		err := s.pool.QueryRow(ctx,
			"SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = $1)", m.version,
		).Scan(&exists)
		if err != nil {
			return fmt.Errorf("pgstore: check migration %d: %w", m.version, err)
		}
		if exists {
			continue
		}

		sql, err := migrationFS.ReadFile("migrations/" + m.name)
		if err != nil {
			return fmt.Errorf("pgstore: read migration %s: %w", m.name, err)
		}

		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("pgstore: begin tx for migration %d: %w", m.version, err)
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("pgstore: apply migration %s: %w", m.name, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version) VALUES ($1)", m.version); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("pgstore: record migration %d: %w", m.version, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("pgstore: commit migration %d: %w", m.version, err)
		}
		slog.Info("migration applied", "version", m.version, "file", m.name)
	}
	return nil
}

// Close releases the connection pool.
func (s *Store) Close() {
	s.pool.Close()
}

// Pool returns the raw pgx pool (e.g. for action-env database export). Prefer higher-level
// store APIs for normal use.
func (s *Store) Pool() *pgxpool.Pool {
	return s.pool
}
