package tools

import (
	"regexp"
	"strings"
)

// Soft limit: content=raw HTML at or above this size is scanned for data: URIs
// even if the cheap "data:image" substring check misses an unusual MIME.
const vaultRawHTMLSoftLimit = 64 << 10 // 64 KiB

// Hard cap on what we return to the agent after sanitization. Organize / edit
// loops that still need the full blob should use a non-agent path; the vault
// source itself is never modified by this guard.
const vaultRawHTMLMaxReturn = 512 << 10 // 512 KiB

// dataURIRe matches data: URIs (typically base64 payloads in <img src> /
// CSS url()). Case-insensitive; stops at the first HTML/CSS delimiter.
var dataURIRe = regexp.MustCompile(`(?i)data:[a-z0-9.+/-]+;base64,[a-z0-9+/=_-]+`)

const dataURIPlaceholder = "data:application/octet-stream;base64,<omitted>"

// sanitizeVaultRawForAgent strips oversized inline data: URIs from content=raw
// HTML before the bytes reach the LLM. GhostVault already drops these for
// content=text / embeddings via extract.StripHTML; agents that request raw
// (e.g. organize-note) were stuffing multi-megabyte image digests into context
// and hitting provider context_length_exceeded.
//
// The on-disk / vault blob is unchanged. Binary descriptors are left alone.
func sanitizeVaultRawForAgent(out map[string]any) map[string]any {
	if out == nil {
		return out
	}
	if b, _ := out["binary"].(bool); b {
		return out
	}
	raw, ok := out["raw"].(string)
	if !ok || raw == "" {
		return out
	}
	if !looksLikeHTML(raw) {
		return out
	}
	lower := strings.ToLower(raw)
	hasDataURI := strings.Contains(lower, "data:image") ||
		strings.Contains(lower, "data:application/") ||
		(len(raw) >= vaultRawHTMLSoftLimit && dataURIRe.MatchString(raw))
	if !hasDataURI && len(raw) <= vaultRawHTMLMaxReturn {
		return out
	}

	stripped, n := stripDataURIs(raw)
	truncated := false
	if len(stripped) > vaultRawHTMLMaxReturn {
		stripped = stripped[:vaultRawHTMLMaxReturn] + "\n<!-- truncated: raw HTML exceeded agent return cap; use content=text -->"
		truncated = true
	}
	if n == 0 && !truncated {
		return out
	}

	sanitized := make(map[string]any, len(out)+3)
	for k, v := range out {
		sanitized[k] = v
	}
	sanitized["raw"] = stripped
	if n > 0 {
		sanitized["data_uris_stripped"] = n
	}
	if truncated {
		sanitized["truncated"] = true
	}
	sanitized["note"] = "inline data: URIs omitted from raw HTML (too large for agent context). " +
		"Vault source is unchanged. Prefer content=text for extracted prose (same path as embeddings)."
	return sanitized
}

func looksLikeHTML(s string) bool {
	if len(s) > 4096 {
		s = s[:4096]
	}
	lower := strings.ToLower(s)
	switch {
	case strings.Contains(lower, "<!doctype html"),
		strings.Contains(lower, "<html"),
		strings.Contains(lower, "<img"),
		strings.Contains(lower, "<head"),
		strings.Contains(lower, "<body"),
		strings.Contains(lower, "data-source=\"image-note\""),
		strings.Contains(lower, "data-source=\"sketch-note\""):
		return true
	default:
		return false
	}
}

func stripDataURIs(s string) (string, int) {
	n := 0
	out := dataURIRe.ReplaceAllStringFunc(s, func(string) string {
		n++
		return dataURIPlaceholder
	})
	return out, n
}
