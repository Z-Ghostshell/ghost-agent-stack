package control

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

// ghostProcessEnvAllowlist keys merged into the Ghost process environment from global devtools_secrets.
// Values from the database override container environment variables.
var ghostProcessEnvAllowlist = map[string]struct{}{
	"GOOGLE_API_KEY":           {},
	"GEMINI_API_BASE":          {},
	"GEMINI_BASE_URL":          {},
	"OPENAI_API_KEY":           {},
	"OPENAI_BASE_URL":          {},
	"ANTHROPIC_API_KEY":        {},
	"ANTHROPIC_BASE_URL":       {},
	"SLACK_API_KEY":            {},
	"SLACK_BOT_APP_TOKEN":      {},
	"CURSOR_API_KEY":           {},
	"GH_TOKEN":                 {},
	"GITHUB_TOKEN":             {},
	"SERPAPI_API_KEY":          {},
	"SERPAPI_BASE_URL":         {},
	"GIS_TTS_ROUTER_BASE_URL":  {},
	"GIS_TTS_ROUTER_API_KEY":   {},
	"LLM_ROUTER_BASE_URL": {},
	"LLM_ROUTER_API_KEY":  {},
}

// IsGhostProcessEnvKey reports whether k is applied to the Ghost process env from global devtools secrets.
func IsGhostProcessEnvKey(k string) bool {
	_, ok := ghostProcessEnvAllowlist[strings.TrimSpace(k)]
	return ok
}

// ApplyGlobalGhostEnvOverlay loads global devtools_secrets rows on the allowlist and calls os.Setenv.
// masterKey must match SESSION_SECRET (devtools encryption). previousKeys may hold SESSION_SECRET_PREVIOUS.
// When masterKey is empty or ds is nil, overlay is skipped.
func ApplyGlobalGhostEnvOverlay(ctx context.Context, ds store.DevtoolsSecretsStore, masterKey string, previousKeys []string) error {
	masterKey = strings.TrimSpace(masterKey)
	if ds == nil {
		return nil
	}
	if masterKey == "" {
		slog.Warn("ghost process env overlay skipped: SESSION_SECRET is empty; global devtools secrets (e.g. GEMINI_API_BASE) are not applied at startup — set SESSION_SECRET or use env_file / compose")
		return nil
	}
	rows, err := ds.ListAll(ctx)
	if err != nil {
		return fmt.Errorf("ghost process env overlay: list devtools secrets: %w", err)
	}
	var applied int
	for _, r := range rows {
		if r == nil || r.Scope != "global" || len(r.ValueEnc) == 0 {
			continue
		}
		if !IsGhostProcessEnvKey(r.SecretKey) {
			continue
		}
		plain, _, err := decryptSecretBlobWithKeys(r.ValueEnc, masterKey, previousKeys)
		if err != nil {
			slog.Warn("ghost process env overlay: skip key", "secret_key", r.SecretKey, "error", err)
			continue
		}
		if err := os.Setenv(r.SecretKey, string(plain)); err != nil {
			return fmt.Errorf("ghost process env overlay: setenv %s: %w", r.SecretKey, err)
		}
		applied++
	}
	if applied > 0 {
		slog.Info("ghost process env overlay applied from global devtools secrets", "count", applied)
	}
	return nil
}

// ApplyGhostProcessEnvFromKeyValue sets process env when key is on the allowlist (e.g. after POST /api/secrets).
func ApplyGhostProcessEnvFromKeyValue(key, value string) error {
	key = strings.TrimSpace(key)
	if key == "" || !IsGhostProcessEnvKey(key) {
		return nil
	}
	return os.Setenv(key, value)
}

// ApplyGhostProcessEnvUnset removes a process env key when it is on the allowlist (e.g. after global devtools delete).
func ApplyGhostProcessEnvUnset(key string) error {
	key = strings.TrimSpace(key)
	if key == "" || !IsGhostProcessEnvKey(key) {
		return nil
	}
	return os.Unsetenv(key)
}
