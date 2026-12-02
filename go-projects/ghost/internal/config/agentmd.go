package config

import (
	"bufio"
	"strconv"
	"strings"
	"time"
)

// AgentMD holds structured fields parsed from agent.md.
type AgentMD struct {
	Provider                       string
	Model                          string
	WhisperModel                   string
	WhisperContext                 string
	WhisperFingerprintSkipDisabled bool
	WhisperMinIntervalSec          int
	MaxTokens                      int
	MaxIterations                  int
	MaxActionPoints                int
	Temperature                    float64
	Tick                           time.Duration
	TickMessage                    string
	ConsolidationInterval          time.Duration
	Privileged                     bool
	MemoryMB                       int64
	CPUPercent                     int
	MaxPIDs                        int
	Vision                         *bool // nil = default (on), explicit false = disabled
	DialogContext                  bool
	GlobalMemoryContext            *bool    // nil = default (on) when applying to AgentConfig
	DefaultSkills                  []string // alias for CoreSkills (backward compat)
	CoreSkills                     []string
	AvailableSkills                []string
	HasAvailableSkills             bool // true when skills_available is declared, including an empty allowlist
	HasToolAccess                  bool // true when ## Tool Access section is present (even if empty)
	PrivilegeGroups                []string
	OverrideTools                  []string
	Toolbox                        []ToolboxRef
}

// ParseAgentMD extracts structured configuration from agent.md content.
// All section fields use key: value format. Comma-separated values are
// split for list-valued keys (skills, privilege_groups, tools).
func ParseAgentMD(content string) AgentMD {
	var am AgentMD
	if content == "" {
		return am
	}

	var section string
	var curToolbox *ToolboxRef
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		if strings.HasPrefix(line, "## ") {
			if curToolbox != nil && curToolbox.Source != "" {
				am.Toolbox = append(am.Toolbox, *curToolbox)
				curToolbox = nil
			}

			heading := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "## ")))
			switch heading {
			case "skills":
				section = "skills"
			case "tool access":
				section = "tool_access"
				am.HasToolAccess = true
			case "toolbox":
				section = "toolbox"
				curToolbox = &ToolboxRef{}
			default:
				section = ""
			}
			continue
		}

		switch section {
		case "skills":
			if strings.HasPrefix(line, "skills_available:") {
				am.HasAvailableSkills = true
			}
			if key, value, ok := parseKV(line); ok {
				switch key {
				case "skills", "skills_core":
					appendCSV(&am.CoreSkills, value)
				case "skills_available":
					am.HasAvailableSkills = true
					appendCSV(&am.AvailableSkills, value)
				}
			}
		case "tool_access":
			if key, value, ok := parseKV(line); ok {
				switch key {
				case "privilege_groups":
					appendCSV(&am.PrivilegeGroups, value)
				case "tools":
					appendCSV(&am.OverrideTools, value)
				}
			}
		case "toolbox":
			if key, value, ok := parseKV(line); ok {
				switch key {
				case "source":
					curToolbox.Source = value
				case "tools":
					appendCSV(&curToolbox.Tools, value)
				}
			}
		default:
			key, value, ok := parseKV(line)
			if !ok {
				continue
			}
			switch key {
			case "provider":
				am.Provider = value
			case "model":
				am.Model = value
			case "whisper_model", "whisperModel":
				am.WhisperModel = value
			case "whisper_context", "whisperContext":
				am.WhisperContext = value
			case "whisper_skip_unchanged", "whisperSkipUnchanged":
				if value == "false" || value == "no" || value == "0" {
					am.WhisperFingerprintSkipDisabled = true
				}
			case "whisper_min_interval_sec", "whisperMinIntervalSec":
				if n, err := strconv.Atoi(value); err == nil && n >= 0 {
					am.WhisperMinIntervalSec = n
				}
			case "max_tokens":
				if n, err := strconv.Atoi(value); err == nil {
					am.MaxTokens = n
				}
			case "max_iterations":
				if n, err := strconv.Atoi(value); err == nil {
					am.MaxIterations = n
				}
			case "max_action_points":
				if n, err := strconv.Atoi(value); err == nil {
					am.MaxActionPoints = n
				}
			case "temperature":
				if f, err := strconv.ParseFloat(value, 64); err == nil {
					am.Temperature = f
				}
			case "interval":
				if d, err := time.ParseDuration(value); err == nil {
					am.Tick = d
				}
			case "tick_message":
				am.TickMessage = value
			case "consolidation_interval":
				if d, err := time.ParseDuration(value); err == nil {
					am.ConsolidationInterval = d
				}
			case "privileged":
				am.Privileged = value == "true" || value == "yes"
			case "memory_mb":
				if n, err := strconv.Atoi(value); err == nil {
					am.MemoryMB = int64(n)
				}
			case "cpu_percent":
				if n, err := strconv.Atoi(value); err == nil {
					am.CPUPercent = n
				}
			case "max_pids":
				if n, err := strconv.Atoi(value); err == nil {
					am.MaxPIDs = n
				}
			case "vision":
				if value == "false" || value == "no" {
					f := false
					am.Vision = &f
				}
			case "dialog_context", "dialogContext":
				if b, ok := parseBool(value); ok {
					am.DialogContext = b
				}
			case "global_memory_context", "globalMemoryContext":
				if b, ok := parseBool(value); ok {
					am.GlobalMemoryContext = &b
				}
			}
		}
	}

	if curToolbox != nil && curToolbox.Source != "" {
		am.Toolbox = append(am.Toolbox, *curToolbox)
	}

	if len(am.CoreSkills) > 0 {
		am.DefaultSkills = append([]string(nil), am.CoreSkills...)
	}

	return am
}

// appendCSV splits a comma-separated value string and appends non-empty
// trimmed items to dst.
func appendCSV(dst *[]string, csv string) {
	for _, s := range strings.Split(csv, ",") {
		s = strings.TrimSpace(s)
		if s != "" {
			*dst = append(*dst, s)
		}
	}
}

func parseBool(value string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "yes", "1":
		return true, true
	case "false", "no", "0":
		return false, true
	default:
		return false, false
	}
}

func parseKV(line string) (string, string, bool) {
	if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") || strings.HasPrefix(line, "|") {
		return "", "", false
	}
	idx := strings.Index(line, ":")
	if idx < 1 {
		return "", "", false
	}
	key := strings.TrimSpace(line[:idx])
	if strings.Contains(key, " ") {
		return "", "", false
	}
	value := strings.TrimSpace(line[idx+1:])
	return key, value, value != ""
}
