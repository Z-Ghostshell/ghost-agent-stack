package promptdebug

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// EnvRetentionDays is the Helm/kube env that enables daily GC. 0 or unset disables deletion.
	EnvRetentionDays = "GHOST_PROMPT_DEBUG_RETENTION_DAYS"
	// StampName is written in the prompt-debug root after a successful sweep.
	StampName = ".prompt-debug-gc"
	// MinInterval is the hard floor between sweeps (once a day).
	MinInterval = 24 * time.Hour
	// startupDelay lets the HTTP server and volume mounts come up before the first sweep.
	startupDelay = time.Minute
)

var sweepMu sync.Mutex

// Result is the JSON body for POST /api/admin/prompts/cleanup and operator logs.
type Result struct {
	RetentionDays int       `json:"retention_days"`
	CutoffDay     string    `json:"cutoff_day,omitempty"`
	DeletedDirs   int       `json:"deleted_dirs"`
	Skipped       bool      `json:"skipped"`
	SkipReason    string    `json:"skip_reason,omitempty"`
	SweptAt       time.Time `json:"swept_at"`
}

type stampFile struct {
	SweptAt time.Time `json:"swept_at"`
}

// SweepOptions controls a single sweep. Zero MinInterval means MinInterval (24h).
type SweepOptions struct {
	Now           time.Time
	RetentionDays int
	MinInterval   time.Duration
}

// RetentionDaysFromEnv parses GHOST_PROMPT_DEBUG_RETENTION_DAYS. Invalid values disable GC.
func RetentionDaysFromEnv() int {
	v := strings.TrimSpace(os.Getenv(EnvRetentionDays))
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0
	}
	const maxDays = 3650
	if n > maxDays {
		return maxDays
	}
	return n
}

// RunDaily sweeps once shortly after boot, then at most once per MinInterval until ctx ends.
func RunDaily(ctx context.Context, root string) {
	days := RetentionDaysFromEnv()
	root = strings.TrimSpace(root)
	if days <= 0 || root == "" {
		return
	}
	slog.Info("prompt debug retention enabled", "days", days, "root", root, "interval", MinInterval)
	timer := time.NewTimer(startupDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			res, err := Sweep(root, SweepOptions{Now: time.Now(), RetentionDays: days})
			if err != nil {
				slog.Warn("prompt debug retention sweep failed", "error", err, "deleted_dirs", res.DeletedDirs)
			} else if res.Skipped {
				slog.Info("prompt debug retention sweep skipped", "reason", res.SkipReason)
			} else {
				slog.Info("prompt debug retention sweep complete", "cutoff_day", res.CutoffDay, "deleted_dirs", res.DeletedDirs)
			}
			timer.Reset(MinInterval)
		}
	}
}

// Sweep deletes day directories (and action-env run dirs) older than RetentionDays
// local calendar days. It is a no-op when RetentionDays <= 0 or a sweep ran inside MinInterval.
func Sweep(root string, opt SweepOptions) (Result, error) {
	sweepMu.Lock()
	defer sweepMu.Unlock()

	now := opt.Now
	if now.IsZero() {
		now = time.Now()
	}
	res := Result{RetentionDays: opt.RetentionDays, SweptAt: now.UTC()}
	if opt.RetentionDays <= 0 {
		res.Skipped = true
		res.SkipReason = "retention disabled"
		return res, nil
	}
	root = filepath.Clean(strings.TrimSpace(root))
	if root == "" || root == "." {
		res.Skipped = true
		res.SkipReason = "prompt debug directory not available"
		return res, nil
	}
	st, err := os.Lstat(root)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		res.Skipped = true
		res.SkipReason = "prompt debug directory not available"
		return res, nil
	}

	minInterval := opt.MinInterval
	if minInterval <= 0 {
		minInterval = MinInterval
	}
	if last, ok := readStamp(root); ok && now.Sub(last) < minInterval {
		res.Skipped = true
		res.SkipReason = "already swept within 24h"
		res.SweptAt = last.UTC()
		return res, nil
	}

	cutoff := cutoffDay(now, opt.RetentionDays)
	res.CutoffDay = cutoff

	deleted := 0
	var firstErr error
	record := func(n int, err error) {
		deleted += n
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	record(sweepDatedTree(root, filepath.Join(root, LLMSubdir), cutoff))
	record(sweepDatedTree(root, filepath.Join(root, CursorCLISubdir), cutoff))
	record(sweepActionEnv(root, filepath.Join(root, AgentEnvironmentSubdir), cutoff))
	record(sweepLegacyRoot(root, cutoff))

	res.DeletedDirs = deleted
	if firstErr != nil {
		return res, firstErr
	}
	if err := writeStamp(root, now); err != nil {
		return res, err
	}
	return res, nil
}

func cutoffDay(now time.Time, days int) string {
	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	return today.AddDate(0, 0, -days).Format("20060102")
}

func validYMD(s string) bool {
	if len(s) != 8 {
		return false
	}
	for i := 0; i < 8; i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return false
		}
	}
	_, err := time.ParseInLocation("20060102", s, time.Local)
	return err == nil
}

func stampPath(root string) string {
	return filepath.Join(root, StampName)
}

func readStamp(root string) (time.Time, bool) {
	data, err := os.ReadFile(stampPath(root))
	if err != nil {
		return time.Time{}, false
	}
	var st stampFile
	if json.Unmarshal(data, &st) != nil || st.SweptAt.IsZero() {
		return time.Time{}, false
	}
	return st.SweptAt, true
}

func writeStamp(root string, at time.Time) error {
	data, err := json.MarshalIndent(stampFile{SweptAt: at.UTC()}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(stampPath(root), data, 0o600)
}

func sweepDatedTree(root, categoryRoot, cutoff string) (int, error) {
	agents, err := listRealDirs(categoryRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	deleted := 0
	var firstErr error
	for _, agentDir := range agents {
		days, err := listRealDirs(agentDir)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, dayDir := range days {
			day := filepath.Base(dayDir)
			if !validYMD(day) || day > cutoff {
				continue
			}
			if err := removeInsideRoot(root, dayDir); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			deleted++
		}
		removeEmptyDir(agentDir)
	}
	return deleted, firstErr
}

func sweepActionEnv(root, envRoot, cutoff string) (int, error) {
	agents, err := listRealDirs(envRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	deleted := 0
	var firstErr error
	for _, agentDir := range agents {
		runs, err := listRealDirs(agentDir)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, runDir := range runs {
			runID := filepath.Base(runDir)
			day := runID
			if len(runID) >= 8 {
				day = runID[:8]
			}
			if !validYMD(day) || day > cutoff {
				continue
			}
			if err := removeInsideRoot(root, runDir); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			deleted++
		}
		removeEmptyDir(agentDir)
	}
	return deleted, firstErr
}

func sweepLegacyRoot(root, cutoff string) (int, error) {
	ents, err := os.ReadDir(root)
	if err != nil {
		return 0, err
	}
	deleted := 0
	var firstErr error
	for _, ent := range ents {
		name := ent.Name()
		if name == LLMSubdir || name == CursorCLISubdir || name == AgentEnvironmentSubdir || name == StampName {
			continue
		}
		agentDir := filepath.Join(root, name)
		info, err := os.Lstat(agentDir)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		days, err := listRealDirs(agentDir)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		legacyDays := 0
		for _, dayDir := range days {
			day := filepath.Base(dayDir)
			if !validYMD(day) {
				continue
			}
			legacyDays++
			if day > cutoff {
				continue
			}
			if err := removeInsideRoot(root, dayDir); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			deleted++
		}
		if legacyDays > 0 {
			removeEmptyDir(agentDir)
		}
	}
	return deleted, firstErr
}

func listRealDirs(parent string) ([]string, error) {
	ents, err := os.ReadDir(parent)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, ent := range ents {
		p := filepath.Join(parent, ent.Name())
		info, err := os.Lstat(p)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

func removeInsideRoot(root, target string) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return fmt.Errorf("refusing to delete %q outside prompt debug root", target)
	}
	info, err := os.Lstat(absTarget)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("refusing to delete symlink")
	}
	return os.RemoveAll(absTarget)
}

func removeEmptyDir(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil || len(ents) > 0 {
		return
	}
	_ = os.Remove(dir)
}
