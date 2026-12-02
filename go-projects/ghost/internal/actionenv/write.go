package actionenv

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/promptdebug"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

const (
	defaultMaxBundleBytes = 200 * 1024 * 1024
)

// WriteParams drives a single action-env capture after a terminal think–act run.
type WriteParams struct {
	Pool         *pgxpool.Pool
	Agent        *store.Agent
	Debug        *store.AgentRuntimeDebug
	GhostVersion string

	RunPrefix string
	Trigger   string
	Terminal  string // SUC or FAILED
	TaskID    string
	UserText  string

	PromptDebugDir string
	WorkspaceDir   string
}

// Write creates an action-env bundle under the prompt-debug root
// ({PromptDebugDir}/agent-environment/<agent_id>/<run_id>/), same top-level as llm/ and cursor-cli/.
// If PromptDebugDir is empty, nothing is written (aligns with other prompt debug dumps).
func Write(ctx context.Context, p WriteParams) error {
	if p.Debug == nil || !p.Debug.DeepDebugEnabled {
		return nil
	}
	if p.RunPrefix == "" {
		return nil
	}
	if strings.TrimSpace(p.PromptDebugDir) == "" {
		return nil
	}
	if p.Agent == nil || p.Agent.ID == "" {
		return nil
	}
	dayKey := p.RunPrefix
	if len(dayKey) >= 8 {
		dayKey = dayKey[:8]
	} else {
		dayKey = time.Now().Format("20060102")
	}
	runID := p.RunPrefix
	d := strings.TrimSpace(p.PromptDebugDir)
	dir := filepath.Join(d, promptdebug.AgentEnvironmentSubdir, p.Agent.ID, runID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	maxB := int64(p.Debug.MaxBundleBytes)
	if maxB <= 0 {
		maxB = int64(defaultMaxBundleBytes)
	}

	m := ManifestV1{
		Schema:            1,
		Bundle:            "action-env",
		Build:             p.GhostVersion,
		RunID:             runID,
		AgentID:           p.Agent.ID,
		WorldID:           p.Agent.WorldID,
		OwnerID:           p.Agent.OwnerID,
		TaskID:            p.TaskID,
		Trigger:           p.Trigger,
		Terminal:          p.Terminal,
		CapturedAtRFC3339: time.Now().UTC().Format(time.RFC3339),
		PromptDebugDir:    p.PromptDebugDir,
		DreadShot:         "ghost_pg",
		UserInput:         &UserInputV1{Message: p.UserText},
		Export: ManifestExportV1{
			DBFormat: "postgres_json_per_table",
		},
	}

	dbDir := filepath.Join(dir, "db")
	if p.Pool != nil {
		tbls, derr := ExportPostgresJSON(ctx, p.Pool, p.Agent.ID, dbDir, p.Debug)
		m.Export.DatabaseOK = derr == nil
		if derr != nil {
			m.Export.DatabaseError = derr.Error()
		}
		m.Export.Tables = tbls
	} else {
		m.Export.DatabaseError = "no postgres pool configured"
	}

	wsDir := filepath.Join(dir, "workspace")
	wsBytes, werr := copyWorkspaceLimited(p.WorkspaceDir, wsDir, maxB)
	m.Export.WorkspaceOK = werr == nil
	m.Export.WorkspaceBytes = wsBytes
	if werr != nil {
		m.Export.WorkspaceError = werr.Error()
	}

	manifestData, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), manifestData, 0o644); err != nil {
		return err
	}
	userData, _ := json.MarshalIndent(m.UserInput, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "user_input.json"), userData, 0o644); err != nil {
		return err
	}

	var filename string
	if p.Terminal == "SUC" {
		filename = fmt.Sprintf("%s-SUC.json", runID)
	} else {
		filename = fmt.Sprintf("%s-FAILED.json", runID)
	}
	llmRel := filepath.ToSlash(filepath.Join(promptdebug.LLMSubdir, p.Agent.ID, dayKey, filename))
	links := LinksV1{
		RunID:          runID,
		AgentID:        p.Agent.ID,
		DayKey:         dayKey,
		LLMFilename:    filename,
		LLMRelative:    llmRel,
		PromptDebugDir: p.PromptDebugDir,
	}
	linksData, _ := json.MarshalIndent(links, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "links.json"), linksData, 0o644); err != nil {
		return err
	}
	return nil
}

func copyWorkspaceLimited(src, dst string, maxBytes int64) (written int64, err error) {
	if strings.TrimSpace(src) == "" {
		return 0, fmt.Errorf("empty workspace path")
	}
	st, serr := os.Stat(src)
	if serr != nil {
		return 0, serr
	}
	if !st.IsDir() {
		return 0, fmt.Errorf("workspace is not a directory")
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return 0, err
	}
	err = filepath.Walk(src, func(path string, info os.FileInfo, werr error) error {
		if werr != nil {
			return werr
		}
		rel, _ := filepath.Rel(src, path)
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if info.Size() > 10*1024*1024 {
			return nil
		}
		if written+info.Size() > maxBytes {
			return fmt.Errorf("max_bundle_bytes exceeded while copying workspace")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, oerr := os.Open(path)
		if oerr != nil {
			return oerr
		}
		defer func() { _ = in.Close() }()
		out, oerr := os.Create(target)
		if oerr != nil {
			return oerr
		}
		n, cerr := io.Copy(out, in)
		_ = out.Close()
		if cerr != nil {
			return cerr
		}
		written += n
		return nil
	})
	if err != nil {
		return written, err
	}
	return written, nil
}

// VersionString returns a build/version string for manifests.
func VersionString() string {
	return strings.TrimSpace(runtime.Version())
}
