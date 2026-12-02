package control

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

// ParseSessionSecretPrevious splits SESSION_SECRET_PREVIOUS (comma-separated, trimmed, deduped).
func ParseSessionSecretPrevious(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func decryptSecretBlobWithKeys(data []byte, current string, previous []string) (plain []byte, usedPrevious bool, err error) {
	current = strings.TrimSpace(current)
	var lastErr error
	if current != "" {
		plain, err = decryptAgentSecretsBlob(current, data)
		if err == nil {
			return plain, false, nil
		}
		lastErr = err
	}
	for _, prev := range previous {
		prev = strings.TrimSpace(prev)
		if prev == "" || prev == current {
			continue
		}
		plain, err = decryptAgentSecretsBlob(prev, data)
		if err == nil {
			return plain, true, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, false, lastErr
	}
	return nil, false, fmt.Errorf("secrets master key not configured")
}

func (p *Plane) decryptSecretBlob(data []byte) (plain []byte, usedPrevious bool, err error) {
	return decryptSecretBlobWithKeys(data, p.cfg.SecretsMasterKey, p.cfg.SecretsMasterKeyPrevious)
}

func (p *Plane) encryptSecretBlob(plain []byte) ([]byte, error) {
	master := strings.TrimSpace(p.cfg.SecretsMasterKey)
	if master == "" {
		return nil, fmt.Errorf("secrets master key not configured")
	}
	return encryptAgentSecretsBlob(master, plain)
}

func (p *Plane) maybeReencryptPGSecret(ctx context.Context, row *store.DevtoolsSecret, plain []byte, usedPrevious bool) error {
	if !usedPrevious || row == nil {
		return nil
	}
	if p.cfg.PGStore == nil || p.cfg.PGStore.DevtoolsSecrets == nil {
		return nil
	}
	blob, err := p.encryptSecretBlob(plain)
	if err != nil {
		return err
	}
	_, err = p.cfg.PGStore.DevtoolsSecrets.Upsert(ctx, row.Scope, row.TeamID, row.AgentID, row.SecretKey, blob)
	return err
}

// ReencryptUndecryptableRow is one devtools secret that could not be decrypted with any configured key.
type ReencryptUndecryptableRow struct {
	ID        string `json:"id,omitempty"`
	Scope     string `json:"scope,omitempty"`
	SecretKey string `json:"secret_key,omitempty"`
	AgentID   string `json:"agent_id,omitempty"`
	TeamID    string `json:"team_id,omitempty"`
	Error     string `json:"error"`
}

// ReencryptSecretsResult summarizes a re-encrypt sweep.
type ReencryptSecretsResult struct {
	Reencrypted   int                         `json:"reencrypted"`
	Skipped       int                         `json:"skipped"`
	Undecryptable []ReencryptUndecryptableRow `json:"undecryptable"`
}

// ReencryptAllDevtoolsSecrets re-encrypts PG devtools_secrets rows and legacy agent-secrets/*.enc
// that decrypt only under SESSION_SECRET_PREVIOUS.
func (p *Plane) ReencryptAllDevtoolsSecrets(ctx context.Context) (*ReencryptSecretsResult, error) {
	master := strings.TrimSpace(p.cfg.SecretsMasterKey)
	if master == "" {
		return nil, fmt.Errorf("secrets storage is not configured")
	}
	res := &ReencryptSecretsResult{}

	if p.cfg.PGStore != nil && p.cfg.PGStore.DevtoolsSecrets != nil {
		rows, err := p.cfg.PGStore.DevtoolsSecrets.ListAll(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if row == nil || len(row.ValueEnc) == 0 {
				res.Skipped++
				continue
			}
			plain, usedPrevious, err := p.decryptSecretBlob(row.ValueEnc)
			if err != nil {
				res.Undecryptable = append(res.Undecryptable, ReencryptUndecryptableRow{
					ID:        row.ID,
					Scope:     row.Scope,
					SecretKey: row.SecretKey,
					AgentID:   row.AgentID,
					TeamID:    row.TeamID,
					Error:     err.Error(),
				})
				continue
			}
			if !usedPrevious {
				res.Skipped++
				continue
			}
			if err := p.maybeReencryptPGSecret(ctx, row, plain, usedPrevious); err != nil {
				return nil, err
			}
			res.Reencrypted++
		}
	}

	secretsDir := filepath.Join(p.cfg.DataDir, "agent-secrets")
	entries, err := os.ReadDir(secretsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return res, nil
		}
		return nil, err
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".enc") {
			continue
		}
		agentID := strings.TrimSuffix(ent.Name(), ".enc")
		path := filepath.Join(secretsDir, ent.Name())
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		plain, usedPrevious, err := p.decryptSecretBlob(b)
		if err != nil {
			res.Undecryptable = append(res.Undecryptable, ReencryptUndecryptableRow{
				AgentID:   agentID,
				SecretKey: "(legacy file)",
				Error:     err.Error(),
			})
			continue
		}
		if !usedPrevious {
			res.Skipped++
			continue
		}
		blob, err := p.encryptSecretBlob(plain)
		if err != nil {
			return nil, err
		}
		if err := p.writeEncryptedAgentSecretsBytes(agentID, blob); err != nil {
			return nil, err
		}
		res.Reencrypted++
	}
	return res, nil
}

func (p *Plane) writeEncryptedAgentSecretsBytes(agentID string, blob []byte) error {
	dir := filepath.Dir(p.agentSecretsPath(agentID))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := p.agentSecretsPath(agentID)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, blob, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SweepReencryptSecretsAtBoot runs a one-shot re-encrypt when SESSION_SECRET_PREVIOUS is set.
func (p *Plane) SweepReencryptSecretsAtBoot(ctx context.Context) {
	if len(p.cfg.SecretsMasterKeyPrevious) == 0 {
		return
	}
	res, err := p.ReencryptAllDevtoolsSecrets(ctx)
	if err != nil {
		slog.Warn("devtools secrets boot re-encrypt sweep failed", "error", err)
		return
	}
	if res.Reencrypted > 0 || len(res.Undecryptable) > 0 {
		slog.Info("devtools secrets boot re-encrypt sweep",
			"reencrypted", res.Reencrypted,
			"skipped", res.Skipped,
			"undecryptable", len(res.Undecryptable),
		)
	}
}
