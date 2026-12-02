package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// Capture is a bounded debugging session, not an archival writer. Stop writing
// after one hour or when the existing LLM tree plus new files reaches either
// cap. Never rotate/delete historical captures to make room. Operators must
// explicitly provision a fresh directory/session for further capture.
const (
	promptCaptureWindow   = time.Hour
	promptCaptureMaxFile  = 2 << 20
	promptCaptureMaxBytes = 32 << 20
	promptCaptureMaxFiles = 128
)

var promptCaptureMu sync.Mutex

func (a *Agent) dumpAuxiliaryPrompt(kind string, req *types.ChatRequest, resp *types.ChatResponse, errMsg string) {
	if a.promptDebugDir == "" {
		return
	}
	now := time.Now()
	debugReq := *req
	if a.toolRegistry != nil && sensitiveSpecs(a.toolRegistry.Specs()) {
		debugReq.Tools = a.toolRegistry.Specs()
	}
	messages, pr, sensitive := promptDiagnostics(&debugReq, resp, errMsg)
	status := "SUC"
	if errMsg != "" {
		status = "FAILED"
	}
	filename := fmt.Sprintf("%s-%s-%s.json", now.Format("20060102-150405.000000000"), kind, status)
	if kind == "consolidation" {
		filename = fmt.Sprintf("%s-consolidation.json", now.Format("20060102-150405.000000000"))
	}
	dump := promptDump{
		AgentID: a.ID + "/" + kind, Provider: kind, Model: req.Model,
		Timestamp: now, Status: status, MaxTokens: req.MaxTokens, Temperature: req.Temperature,
		Messages: messages, Response: pr, ResponseFormat: req.ResponseFormat,
	}
	if sensitive {
		dump.ResponseFormat = nil
	}
	a.writePromptCapture(a.promptDebugAgentDayDir(now.Format("20060102")), filename, dump)
}

func (a *Agent) writePromptCapture(dir, filename string, dump promptDump) bool {
	if a.promptDebugDir == "" {
		return false
	}
	promptCaptureMu.Lock()
	defer promptCaptureMu.Unlock()
	if a.promptCaptureStarted.IsZero() {
		a.promptCaptureStarted = time.Now()
	}
	if time.Since(a.promptCaptureStarted) >= promptCaptureWindow {
		return false
	}

	data, err := json.MarshalIndent(dump, "", "  ")
	if err != nil || len(data) > promptCaptureMaxFile {
		// Do not log encoder errors: custom marshalers may put a value in them.
		a.log.Warn("prompt debug: capture omitted (invalid or oversized)")
		return false
	}
	root, err := filepath.Abs(a.promptDebugDir)
	if err != nil {
		return false
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || !filepath.IsLocal(rel) || filepath.Base(filename) != filename {
		return false
	}
	// Refuse symlinked paths and insecure existing capture directories rather
	// than changing permissions or touching any historical file.
	if err := privateCaptureDir(root); err != nil {
		a.log.Warn("prompt debug: capture directory unavailable or not private")
		return false
	}
	llmRoot := filepath.Join(root, "llm")
	if err := privateCaptureDir(llmRoot); err != nil {
		return false
	}
	var count int
	var bytes int64
	err = filepath.WalkDir(llmRoot, func(_ string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.Type()&os.ModeSymlink != 0 {
			return errors.New("capture tree unavailable")
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("capture file unavailable")
		}
		count++
		bytes += info.Size()
		if count >= promptCaptureMaxFiles || bytes+int64(len(data)) > promptCaptureMaxBytes {
			return errors.New("capture limit")
		}
		return nil
	})
	if err != nil {
		return false
	}
	// Validate every capture subdirectory, not just the leaf: an existing
	// shared agent directory would let another user replace that leaf.
	current := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		if err := privateCaptureDir(current); err != nil {
			return false
		}
	}
	// O_EXCL prevents overwrites, including existing symlinks/hardlinks. A
	// collision is safely skipped; historical dumps are never removed.
	f, err := os.OpenFile(filepath.Join(dir, filename), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		a.log.Warn("prompt debug: capture write failed")
		return false
	}
	return true
}

// All newly-created directories are 0700. Existing ancestors outside the root
// may be shared, but none may be a symlink. The root and descendants must be
// private; otherwise fail closed without chmod-ing operator-owned paths.
func privateCaptureDir(dir string) error {
	info, err := os.Lstat(dir)
	if err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
			return errors.New("capture directory is not private")
		}
		return rejectSymlinkAncestors(filepath.Dir(dir))
	}
	if !os.IsNotExist(err) {
		return err
	}
	parent := filepath.Dir(dir)
	if _, err := os.Lstat(parent); os.IsNotExist(err) {
		if err := privateCaptureDir(parent); err != nil {
			return err
		}
	}
	if err := rejectSymlinkAncestors(parent); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	return privateCaptureDir(dir)
}

func rejectSymlinkAncestors(dir string) error {
	for {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("capture ancestor unavailable")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}
