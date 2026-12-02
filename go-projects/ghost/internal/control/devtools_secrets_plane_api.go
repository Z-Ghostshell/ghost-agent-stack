package control

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// DevtoolsSecretMaskedRow is returned by ListDevtoolsSecretsMasked (values are never plaintext).
type DevtoolsSecretMaskedRow struct {
	ID            string    `json:"id"`
	Scope         string    `json:"scope"`
	TeamID        string    `json:"team_id,omitempty"`
	AgentID       string    `json:"agent_id,omitempty"`
	SecretKey     string    `json:"secret_key"`
	MaskedValue   string    `json:"masked_value"`
	Undecryptable bool      `json:"undecryptable,omitempty"`
	DecryptError  string    `json:"decrypt_error,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (p *Plane) ListDevtoolsSecretsMasked(ctx context.Context) ([]DevtoolsSecretMaskedRow, error) {
	if strings.TrimSpace(p.cfg.SecretsMasterKey) == "" {
		return nil, fmt.Errorf("secrets storage is not configured")
	}
	if p.cfg.PGStore == nil || p.cfg.PGStore.DevtoolsSecrets == nil {
		return nil, fmt.Errorf("devtools secrets store is not available")
	}
	rows, err := p.cfg.PGStore.DevtoolsSecrets.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]DevtoolsSecretMaskedRow, 0, len(rows))
	for _, r := range rows {
		plain, usedPrevious, err := p.decryptSecretBlob(r.ValueEnc)
		if err != nil {
			out = append(out, DevtoolsSecretMaskedRow{
				ID:            r.ID,
				Scope:         r.Scope,
				TeamID:        r.TeamID,
				AgentID:       r.AgentID,
				SecretKey:     r.SecretKey,
				Undecryptable: true,
				DecryptError:  err.Error(),
				CreatedAt:     r.CreatedAt,
				UpdatedAt:     r.UpdatedAt,
			})
			continue
		}
		if usedPrevious {
			if err := p.maybeReencryptPGSecret(ctx, r, plain, usedPrevious); err != nil {
				slog.Warn("lazy re-encrypt devtools secret failed", "id", r.ID, "secret_key", r.SecretKey, "error", err)
			}
		}
		out = append(out, DevtoolsSecretMaskedRow{
			ID:          r.ID,
			Scope:       r.Scope,
			TeamID:      r.TeamID,
			AgentID:     r.AgentID,
			SecretKey:   r.SecretKey,
			MaskedValue: maskSecretPreview(string(plain)),
			CreatedAt:   r.CreatedAt,
			UpdatedAt:   r.UpdatedAt,
		})
	}
	return out, nil
}

func (p *Plane) UpsertScopedDevtoolsSecret(ctx context.Context, scope, teamID, agentID, key, value string) (string, error) {
	if strings.TrimSpace(p.cfg.SecretsMasterKey) == "" {
		return "", fmt.Errorf("secrets storage is not configured")
	}
	if p.cfg.PGStore == nil || p.cfg.PGStore.DevtoolsSecrets == nil {
		return "", fmt.Errorf("devtools secrets store is not available")
	}
	if err := validateDevtoolsSecretKey(key); err != nil {
		return "", err
	}
	if err := validateDevtoolsSecretValue(value); err != nil {
		return "", err
	}
	scope = strings.TrimSpace(scope)
	switch scope {
	case "global":
		teamID, agentID = "", ""
	case "team":
		teamID = strings.TrimSpace(teamID)
		if teamID == "" {
			return "", fmt.Errorf("team_id is required for team scope")
		}
		agentID = ""
	case "agent":
		agentID = strings.TrimSpace(agentID)
		if agentID == "" {
			return "", fmt.Errorf("agent_id is required for agent scope")
		}
		teamID = ""
	default:
		return "", fmt.Errorf("invalid scope %q", scope)
	}
	blob, err := encryptAgentSecretsBlob(p.cfg.SecretsMasterKey, []byte(value))
	if err != nil {
		return "", err
	}
	id, err := p.cfg.PGStore.DevtoolsSecrets.Upsert(ctx, scope, teamID, agentID, key, blob)
	if err != nil {
		return "", err
	}
	if scope == "global" {
		if err := ApplyGhostProcessEnvFromKeyValue(key, value); err != nil {
			return "", err
		}
	}
	p.RefreshDevtoolsEnvAfterScopedSecretChange(ctx, scope, teamID, agentID)
	return id, nil
}

func (p *Plane) DeleteDevtoolsSecretByID(ctx context.Context, id string) error {
	if p.cfg.PGStore == nil || p.cfg.PGStore.DevtoolsSecrets == nil {
		return fmt.Errorf("devtools secrets store is not available")
	}
	scope, teamID, agentID, secretKey, err := p.cfg.PGStore.DevtoolsSecrets.Delete(ctx, id)
	if err != nil {
		return err
	}
	if scope == "global" {
		if err := ApplyGhostProcessEnvUnset(secretKey); err != nil {
			return err
		}
	}
	p.RefreshDevtoolsEnvAfterScopedSecretChange(ctx, scope, teamID, agentID)
	return nil
}
