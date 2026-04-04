package control

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func (p *Plane) agentSecretsPath(agentID string) string {
	return filepath.Join(p.cfg.DataDir, "agent-secrets", agentID+".enc")
}

func deriveSecretsAESKey(master string) []byte {
	sum := sha256.Sum256([]byte(master))
	return sum[:]
}

func encryptAgentSecretsBlob(masterKey string, plaintext []byte) ([]byte, error) {
	key := deriveSecretsAESKey(masterKey)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, plaintext, nil)
	return append(nonce, ct...), nil
}

func decryptAgentSecretsBlob(masterKey string, data []byte) ([]byte, error) {
	key := deriveSecretsAESKey(masterKey)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(data) < ns {
		return nil, errors.New("ciphertext too short")
	}
	nonce, ct := data[:ns], data[ns:]
	return gcm.Open(nil, nonce, ct, nil)
}

func (p *Plane) readDecryptedAgentSecrets(agentID string) (map[string]string, error) {
	if strings.TrimSpace(p.cfg.SecretsMasterKey) == "" {
		return nil, fmt.Errorf("secrets storage is not configured")
	}
	path := p.agentSecretsPath(agentID)
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	raw, err := decryptAgentSecretsBlob(p.cfg.SecretsMasterKey, b)
	if err != nil {
		return nil, fmt.Errorf("decrypt agent secrets: %w", err)
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("decode agent secrets: %w", err)
	}
	if m == nil {
		m = map[string]string{}
	}
	return m, nil
}

func (p *Plane) writeEncryptedAgentSecrets(agentID string, m map[string]string) error {
	if strings.TrimSpace(p.cfg.SecretsMasterKey) == "" {
		return fmt.Errorf("secrets storage is not configured")
	}
	dir := filepath.Dir(p.agentSecretsPath(agentID))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	blob, err := encryptAgentSecretsBlob(p.cfg.SecretsMasterKey, raw)
	if err != nil {
		return err
	}
	path := p.agentSecretsPath(agentID)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, blob, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func maskSecretPreview(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if len(v) <= 8 {
		if len(v) <= 4 {
			return "****"
		}
		return v[:4] + "****"
	}
	return v[:4] + "****" + v[len(v)-4:]
}

// GetAgentSecretsMasked returns agent-scoped secret keys with masked values (PG agent rows override legacy file keys).
func (p *Plane) GetAgentSecretsMasked(ctx context.Context, agentID string) (map[string]string, error) {
	if strings.TrimSpace(p.cfg.SecretsMasterKey) == "" {
		return nil, fmt.Errorf("secrets storage is not configured")
	}
	out := make(map[string]string)
	if p.cfg.PGStore != nil && p.cfg.PGStore.DevtoolsSecrets != nil {
		rows, err := p.cfg.PGStore.DevtoolsSecrets.ListForAgent(ctx, "", agentID)
		if err != nil {
			return nil, err
		}
		master := strings.TrimSpace(p.cfg.SecretsMasterKey)
		for _, r := range rows {
			if r.Scope != "agent" {
				continue
			}
			plain, err := decryptAgentSecretsBlob(master, r.ValueEnc)
			if err != nil {
				return nil, fmt.Errorf("decrypt agent secret %q: %w", r.SecretKey, err)
			}
			out[r.SecretKey] = maskSecretPreview(string(plain))
		}
	}
	m, err := p.readDecryptedAgentSecrets(agentID)
	if err != nil {
		return nil, err
	}
	for k, v := range m {
		if _, ok := out[k]; ok {
			continue
		}
		out[k] = maskSecretPreview(v)
	}
	return out, nil
}

// MergeAgentSecrets persists encrypted secrets and refreshes devtools env for a running agent.
// When PostgreSQL devtools_secrets is available, secrets are upserted as agent scope only (legacy .enc is not written).
func (p *Plane) MergeAgentSecrets(ctx context.Context, agentID string, secrets map[string]string) ([]string, error) {
	if strings.TrimSpace(p.cfg.SecretsMasterKey) == "" {
		return nil, fmt.Errorf("secrets storage is not configured")
	}
	norm := make(map[string]string, len(secrets))
	for k, v := range secrets {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if err := validateDevtoolsSecretKey(k); err != nil {
			return nil, err
		}
		if err := validateDevtoolsSecretValue(v); err != nil {
			return nil, err
		}
		norm[k] = v
	}
	if len(norm) == 0 {
		return nil, fmt.Errorf("secrets must not be empty")
	}
	stored := make([]string, 0, len(norm))
	for k := range norm {
		stored = append(stored, k)
	}

	if p.cfg.PGStore != nil && p.cfg.PGStore.DevtoolsSecrets != nil {
		master := strings.TrimSpace(p.cfg.SecretsMasterKey)
		for k, v := range norm {
			blob, err := encryptAgentSecretsBlob(master, []byte(v))
			if err != nil {
				return nil, err
			}
			if _, err := p.cfg.PGStore.DevtoolsSecrets.Upsert(ctx, "agent", "", agentID, k, blob); err != nil {
				return nil, err
			}
		}
		p.mu.RLock()
		ma := p.agents[agentID]
		p.mu.RUnlock()
		if ma != nil {
			if err := p.refreshManagedAgentPersistentDevtoolsEnv(ma, agentID); err != nil {
				return nil, err
			}
		}
		return stored, nil
	}

	existing, err := p.readDecryptedAgentSecrets(agentID)
	if err != nil {
		return nil, err
	}
	for k, v := range norm {
		existing[k] = v
	}
	mergeGitHubTokenAliases(existing)
	if err := p.writeEncryptedAgentSecrets(agentID, existing); err != nil {
		return nil, err
	}
	p.mu.RLock()
	ma := p.agents[agentID]
	p.mu.RUnlock()
	if ma != nil {
		if err := p.refreshManagedAgentPersistentDevtoolsEnv(ma, agentID); err != nil {
			return nil, err
		}
	}
	return stored, nil
}

func (p *Plane) applyStoredSecretsToManagedAgent(ma *managedAgent, agentID string) error {
	if strings.TrimSpace(p.cfg.SecretsMasterKey) == "" {
		return nil
	}
	return p.refreshManagedAgentPersistentDevtoolsEnv(ma, agentID)
}
