package config

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// FrontMatter holds metadata parsed from YAML front-matter in .md files.
// Front-matter is delimited by --- on its own line at the start and end.
type FrontMatter struct {
	Extends string            `yaml:"extends,omitempty"`
	Params  map[string]string `yaml:"params,omitempty"`
}

// ParseFrontMatter splits YAML front-matter (delimited by ---) from the
// markdown body. Returns zero-value FrontMatter and the original content
// if no valid front-matter is present.
func ParseFrontMatter(content string) (FrontMatter, string) {
	var fm FrontMatter

	lines := strings.SplitAfter(content, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return fm, content
	}

	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			yamlBlock := strings.Join(lines[1:i], "")
			body := strings.Join(lines[i+1:], "")
			_ = yaml.Unmarshal([]byte(yamlBlock), &fm)
			return fm, body
		}
	}

	return fm, content
}
