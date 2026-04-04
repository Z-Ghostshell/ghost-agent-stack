package tools

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// cursorStreamEvent is the minimal subset of cursor's stream-json format
// needed to extract human-readable progress summaries.
type cursorStreamEvent struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype,omitempty"`

	// tool_call events
	ToolCall *struct {
		ShellToolCall *struct {
			Description string `json:"description"`
			Args        *struct {
				Command string `json:"command"`
			} `json:"args"`
			Result *struct {
				Success *struct {
					ExitCode int    `json:"exitCode"`
					Stdout   string `json:"stdout"`
				} `json:"success"`
			} `json:"result"`
		} `json:"shellToolCall"`
		Description string `json:"description"`
	} `json:"tool_call,omitempty"`

	// result event
	ResultText string `json:"result,omitempty"`
	IsError    bool   `json:"is_error,omitempty"`
}

// cursorExtractEvent captures the fields needed by ExtractCursorResult.
// Separate from cursorStreamEvent to keep the per-line streaming path lean.
type cursorExtractEvent struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype,omitempty"`

	ToolCall *struct {
		ReadToolCall *struct {
			Args *struct {
				Path string `json:"path"`
			} `json:"args"`
		} `json:"readToolCall"`
		EditToolCall *struct {
			Args *struct {
				Path string `json:"path"`
			} `json:"args"`
		} `json:"editToolCall"`
		WriteToolCall *struct {
			Args *struct {
				Path string `json:"path"`
			} `json:"args"`
		} `json:"writeToolCall"`
		ShellToolCall *struct {
			Args *struct {
				Command string `json:"command"`
			} `json:"args"`
		} `json:"shellToolCall"`
	} `json:"tool_call,omitempty"`

	ResultText string `json:"result,omitempty"`
	IsError    bool   `json:"is_error,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
	Usage      *struct {
		OutputTokens int `json:"outputTokens"`
	} `json:"usage,omitempty"`
}

// ParseCursorStreamLine parses one line of cursor's stream-json output
// and returns a human-readable summary if the event is worth reporting.
// Returns empty string for events that should be skipped (thinking deltas,
// assistant token deltas, etc.).
func ParseCursorStreamLine(line string) string {
	var evt cursorStreamEvent
	if err := json.Unmarshal([]byte(line), &evt); err != nil {
		return ""
	}

	switch evt.Type {
	case "tool_call":
		return parseCursorToolCall(evt)
	case "result":
		return parseCursorResult(evt)
	default:
		return ""
	}
}

func parseCursorToolCall(evt cursorStreamEvent) string {
	tc := evt.ToolCall
	if tc == nil {
		return ""
	}

	switch evt.Subtype {
	case "started":
		desc := tc.Description
		if desc == "" && tc.ShellToolCall != nil {
			desc = tc.ShellToolCall.Description
		}
		cmd := ""
		if tc.ShellToolCall != nil && tc.ShellToolCall.Args != nil {
			cmd = tc.ShellToolCall.Args.Command
		}
		if cmd != "" {
			if desc != "" {
				return "⚡ " + desc + "\n`" + truncateStr(cmd, 200) + "`"
			}
			return "⚡ Running: `" + truncateStr(cmd, 200) + "`"
		}
		if desc != "" {
			return "⚡ " + desc
		}
		return ""

	case "completed":
		if tc.ShellToolCall != nil && tc.ShellToolCall.Result != nil && tc.ShellToolCall.Result.Success != nil {
			res := tc.ShellToolCall.Result.Success
			if res.ExitCode == 0 {
				return "✓ Command completed"
			}
			return "✗ Command failed (exit " + itoa(res.ExitCode) + ")"
		}
		return ""

	default:
		return ""
	}
}

func parseCursorResult(evt cursorStreamEvent) string {
	if evt.IsError {
		return "❌ Error: " + truncateStr(evt.ResultText, 300)
	}
	return ""
}

func truncateStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	neg := false
	if n < 0 {
		neg = true
		n = -n
	}
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	if neg {
		s = "-" + s
	}
	return s
}

// ExtractCursorResult parses cursor's stream-json NDJSON output and returns
// a compact summary suitable for the orchestrator LLM. It extracts the final
// result event and a manifest of files touched, discarding thinking deltas,
// assistant streaming fragments, and echoed file contents.
//
// Returns "" if the input does not look like cursor stream-json (e.g. plain
// text from claude-agent), signaling the caller to use the raw output instead.
func ExtractCursorResult(ndjson string) string {
	lines := strings.Split(ndjson, "\n")

	var (
		filesRead    []string
		filesWritten []string
		shellCmds    []string
		resultText   string
		isError      bool
		durationMs   int64
		outputTokens int
		hasResult    bool
		parsed       int
	)

	readSeen := make(map[string]bool)
	writeSeen := make(map[string]bool)

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var evt cursorExtractEvent
		if err := json.Unmarshal([]byte(line), &evt); err != nil {
			continue
		}
		parsed++

		switch evt.Type {
		case "tool_call":
			if evt.Subtype != "started" || evt.ToolCall == nil {
				continue
			}
			if r := evt.ToolCall.ReadToolCall; r != nil && r.Args != nil && r.Args.Path != "" {
				p := shortPath(r.Args.Path)
				if !readSeen[p] {
					readSeen[p] = true
					filesRead = append(filesRead, p)
				}
			}
			if e := evt.ToolCall.EditToolCall; e != nil && e.Args != nil && e.Args.Path != "" {
				p := shortPath(e.Args.Path)
				if !writeSeen[p] {
					writeSeen[p] = true
					filesWritten = append(filesWritten, p)
				}
			}
			if w := evt.ToolCall.WriteToolCall; w != nil && w.Args != nil && w.Args.Path != "" {
				p := shortPath(w.Args.Path)
				if !writeSeen[p] {
					writeSeen[p] = true
					filesWritten = append(filesWritten, p)
				}
			}
			if s := evt.ToolCall.ShellToolCall; s != nil && s.Args != nil && s.Args.Command != "" {
				shellCmds = append(shellCmds, truncateStr(s.Args.Command, 120))
			}

		case "result":
			resultText = evt.ResultText
			isError = evt.IsError
			durationMs = evt.DurationMs
			if evt.Usage != nil {
				outputTokens = evt.Usage.OutputTokens
			}
			hasResult = true
		}
	}

	if parsed < 2 {
		return ""
	}

	var b strings.Builder

	if hasResult {
		if isError {
			b.WriteString("Cursor agent failed")
		} else {
			b.WriteString("Cursor agent completed successfully")
		}
		if durationMs > 0 {
			fmt.Fprintf(&b, " in %.1fs", float64(durationMs)/1000)
		}
		if outputTokens > 0 {
			fmt.Fprintf(&b, " (%d output tokens)", outputTokens)
		}
		b.WriteString(".\n")
	} else {
		b.WriteString("Cursor agent finished (no result event captured, stream may have been truncated).\n")
	}

	if len(filesRead) > 0 {
		b.WriteString("\nFiles read: ")
		b.WriteString(strings.Join(filesRead, ", "))
		b.WriteByte('\n')
	}
	if len(filesWritten) > 0 {
		b.WriteString("Files written: ")
		b.WriteString(strings.Join(filesWritten, ", "))
		b.WriteByte('\n')
	}
	if len(shellCmds) > 0 {
		b.WriteString("Shell commands: ")
		b.WriteString(strings.Join(shellCmds, "; "))
		b.WriteByte('\n')
	}

	if hasResult && resultText != "" {
		b.WriteString("\nResult:\n")
		b.WriteString(truncateStr(resultText, 4000))
		b.WriteByte('\n')
	}

	return strings.TrimRight(b.String(), "\n")
}

// shortPath strips common workspace prefixes to keep file paths concise.
func shortPath(p string) string {
	if i := strings.Index(p, "/artifact-repo/"); i >= 0 {
		return p[i+len("/artifact-repo/"):]
	}
	if i := strings.Index(p, "/workspace/"); i >= 0 {
		return p[i+len("/workspace/"):]
	}
	return filepath.Base(p)
}
