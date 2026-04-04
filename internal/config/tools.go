package config

import (
	"bufio"
	"strconv"
	"strings"
)

// ToolboxRef points to an external toolbox manifest and optionally
// filters which tools from that manifest to load.
type ToolboxRef struct {
	Source string   // path to toolbox.yaml
	Tools  []string // optional filter; empty = load all
}

// ToolsMD holds structured fields parsed from tools.md.
// Tools is the single allow-list from the "## Tools" section.
type ToolsMD struct {
	Tools   []string // from "## Tools" section
	Config  ToolConfigs
	Toolbox []ToolboxRef
	Skills  string // remaining markdown sections (command patterns, usage guides)
}

// AllTools returns the tool allow-list (Tools).
func (tm ToolsMD) AllTools() []string {
	return tm.Tools
}

type ToolConfigs struct {
	CLI     CLIConfig
	Browser BrowserConfig
}

type CLIConfig struct {
	Shell          string
	TimeoutSec     int
	MaxOutputBytes int
}

func DefaultCLIConfig() CLIConfig {
	return CLIConfig{
		Shell:          "/bin/bash",
		TimeoutSec:     30,
		MaxOutputBytes: 65536,
	}
}

type BrowserConfig struct {
	Headless   bool
	TimeoutSec int
}

func DefaultBrowserConfig() BrowserConfig {
	return BrowserConfig{
		Headless:   true,
		TimeoutSec: 60,
	}
}

// ParseToolsMD extracts structured configuration from tools.md content.
// Parses tool names from "## Tools", per-tool config from "## CLI Configuration"
// and "## Browser Configuration", and collects all other sections as raw skill knowledge.
func ParseToolsMD(content string) ToolsMD {
	tm := ToolsMD{
		Config: ToolConfigs{
			CLI:     DefaultCLIConfig(),
			Browser: DefaultBrowserConfig(),
		},
	}
	if content == "" {
		return tm
	}

	scanner := bufio.NewScanner(strings.NewReader(content))
	var section string
	var skills strings.Builder
	var curToolbox *ToolboxRef

	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)

		if strings.HasPrefix(trimmed, "## ") {
			// Flush any pending toolbox before switching sections.
			if curToolbox != nil && curToolbox.Source != "" {
				tm.Toolbox = append(tm.Toolbox, *curToolbox)
				curToolbox = nil
			}

			heading := strings.ToLower(strings.TrimPrefix(trimmed, "## "))
			switch heading {
			case "tools":
				section = "tools"
			case "cli configuration":
				section = "cli_config"
			case "browser configuration":
				section = "browser_config"
			case "toolbox":
				section = "toolbox"
				curToolbox = &ToolboxRef{}
			default:
				section = "skills"
				skills.WriteString(line)
				skills.WriteByte('\n')
			}
			continue
		}

		switch section {
		case "tools":
			if name, ok := parseToolListItem(trimmed); ok {
				tm.Tools = append(tm.Tools, name)
			}
		case "cli_config":
			key, value, ok := parseKV(trimmed)
			if !ok {
				continue
			}
			switch key {
			case "shell":
				tm.Config.CLI.Shell = value
			case "timeout_sec":
				if n, err := strconv.Atoi(value); err == nil {
					tm.Config.CLI.TimeoutSec = n
				}
			case "max_output_bytes":
				if n, err := strconv.Atoi(value); err == nil {
					tm.Config.CLI.MaxOutputBytes = n
				}
			}
		case "browser_config":
			key, value, ok := parseKV(trimmed)
			if !ok {
				continue
			}
			switch key {
			case "headless":
				tm.Config.Browser.Headless = value == "true"
			case "timeout_sec":
				if n, err := strconv.Atoi(value); err == nil {
					tm.Config.Browser.TimeoutSec = n
				}
			}
		case "toolbox":
			if key, value, ok := parseKV(trimmed); ok {
				if key == "source" {
					curToolbox.Source = value
				}
			} else if name, ok := parseToolListItem(trimmed); ok {
				curToolbox.Tools = append(curToolbox.Tools, name)
			}
		case "skills":
			skills.WriteString(line)
			skills.WriteByte('\n')
		}
	}

	// Flush trailing toolbox if the file ended while in a toolbox section.
	if curToolbox != nil && curToolbox.Source != "" {
		tm.Toolbox = append(tm.Toolbox, *curToolbox)
	}

	tm.Skills = strings.TrimSpace(skills.String())
	return tm
}

func parseToolListItem(line string) (string, bool) {
	if !strings.HasPrefix(line, "- ") {
		return "", false
	}
	item := strings.TrimPrefix(line, "- ")
	if idx := strings.Index(item, ":"); idx > 0 {
		item = strings.TrimSpace(item[:idx])
	}
	if item == "" {
		return "", false
	}
	return item, true
}

// ParseTools is a convenience wrapper kept for backward compatibility.
// Deprecated: use ParseToolsMD instead.
func ParseTools(content string) ParsedTools {
	tm := ParseToolsMD(content)
	return ParsedTools{Enabled: tm.Tools, System: nil}
}

// ParsedTools holds tool names extracted from tools.md.
// Deprecated: use ToolsMD instead.
type ParsedTools struct {
	Enabled []string
	System  []string
}
