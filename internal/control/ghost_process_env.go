package control

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/Z-Ghostshell/ghost/internal/store"
)

// ghostProcessEnvAllowlist keys merged into the Ghost process environment from global devtools_secrets.
// Values from the database override container environment variables.
var ghostProcessEnvAllowlist = map[string]struct{}{
	"GOOGLE_API_KEY":      {},
	"GEMINI_API_BASE":     {},
	"GEMINI_BASE_URL":     {},
	"OPENAI_API_KEY":      {},
	"OPENAI_BASE_URL":     {},
	"ANTHROPIC_API_KEY":   {},
	"ANTHROPIC_BASE_URL":  {},
	"SLACK_API_KEY":       {},
	"SLACK_BOT_APP_TOKEN": {},
	"CURSOR_API_KEY":      {},
	"GH_TOKEN":            {},
	"GITHUB_TOKEN":        {},
}

// IsGhostProcessEnvKey reports whether k is applied to the Ghost process env from global devtools secrets.
func IsGhostProcessEnvKey(k string) bool {
	_, ok := ghostProcessEnvAllowlist[strings.TrimSpace(k)]
	return ok
}

// ApplyGlobalGhostEnvOverlay loads global devtools_secrets rows on the allowlist and calls os.Setenv.
// masterKey must match SESSION_SECRET (devtools encryption). When empty or ds is nil, this is a no-op.
func ApplyGlobalGhostEnvOverlay(ctx context.Context, ds store.DevtoolsSecretsStore, masterKey string) error {
	masterKey = strings.TrimSpace(masterKey)
	if masterKey == "" || ds == nil {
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
		plain, err := decryptAgentSecretsBlob(masterKey, r.ValueEnc)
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
