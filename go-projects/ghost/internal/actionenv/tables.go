package actionenv

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

// knownGhostTables is the allowlist of table names that may be exported (SQL injection safe).
var knownGhostTables = map[string]func(agentID string) (string, []any){
	"agents": func(agentID string) (string, []any) {
		return `SELECT coalesce(json_agg(t), '[]'::json) FROM (SELECT * FROM agents WHERE id = $1) t`, []any{agentID}
	},
	"memories": func(agentID string) (string, []any) {
		return `SELECT coalesce(json_agg(t), '[]'::json) FROM (SELECT * FROM memories WHERE agent_id = $1) t`, []any{agentID}
	},
	"agent_skills": func(agentID string) (string, []any) {
		return `SELECT coalesce(json_agg(t), '[]'::json) FROM (SELECT * FROM agent_skills WHERE agent_id = $1) t`, []any{agentID}
	},
	"tasks": func(agentID string) (string, []any) {
		return `SELECT coalesce(json_agg(t), '[]'::json) FROM (SELECT * FROM tasks WHERE owner_id = $1) t`, []any{agentID}
	},
	"schedules": func(agentID string) (string, []any) {
		return `SELECT coalesce(json_agg(t), '[]'::json) FROM (SELECT * FROM schedules WHERE agent_id = $1) t`, []any{agentID}
	},
	"knowledge": func(agentID string) (string, []any) {
		q := `SELECT coalesce(json_agg(t), '[]'::json) FROM (
			SELECT DISTINCT k.* FROM knowledge k
			WHERE k.owner_id = $1
			   OR k.id IN (SELECT knowledge_id FROM knowledge_access WHERE agent_id = $1)
		) t`
		return q, []any{agentID}
	},
	"knowledge_access": func(agentID string) (string, []any) {
		q := `SELECT coalesce(json_agg(t), '[]'::json) FROM (
			SELECT ka.* FROM knowledge_access ka
			WHERE ka.agent_id = $1
			   OR ka.knowledge_id IN (SELECT id FROM knowledge WHERE owner_id = $1)
		) t`
		return q, []any{agentID}
	},
}

// DefaultAllowlist is used when the agent's tables_allowlist is empty.
var DefaultAllowlist = []string{
	"agents", "memories", "agent_skills", "tasks", "knowledge", "knowledge_access", "schedules",
}

func resolveTables(allow []string) []string {
	if len(allow) == 0 {
		return append([]string(nil), DefaultAllowlist...)
	}
	var out []string
	for _, name := range allow {
		n := strings.TrimSpace(strings.ToLower(name))
		if _, ok := knownGhostTables[n]; ok {
			out = append(out, n)
		}
	}
	return out
}

// ExportPostgresJSON writes one JSON file per table under dbDir.
func ExportPostgresJSON(ctx context.Context, pool *pgxpool.Pool, agentID, dbDir string, settings *store.AgentRuntimeDebug) (tables []string, err error) {
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		return nil, err
	}
	var allow []string
	if settings != nil && len(settings.TablesAllowlist) > 0 {
		allow = resolveTables(settings.TablesAllowlist)
	} else {
		allow = resolveTables(nil)
	}
	for _, name := range allow {
		fn, args := knownGhostTables[name](agentID)
		var raw []byte
		qerr := pool.QueryRow(ctx, fn, args...).Scan(&raw)
		if qerr != nil {
			return tables, fmt.Errorf("export table %q: %w", name, qerr)
		}
		// normalize to indented JSON for readability
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return tables, fmt.Errorf("table %q json: %w", name, err)
		}
		out, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return tables, err
		}
		path := filepath.Join(dbDir, name+".json")
		if err := os.WriteFile(path, out, 0o644); err != nil {
			return tables, err
		}
		tables = append(tables, name)
	}
	return tables, nil
}
