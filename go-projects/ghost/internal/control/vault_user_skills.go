package control

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/skills"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

func (p *Plane) loadVaultUserSkills(ctx context.Context, agentID string) []*skills.Skill {
	vc := p.buildVaultContext(agentID)
	if vc == nil {
		return nil
	}
	cid, err := vc.ResolveCollectionByName(ctx, skills.VaultUserSkillsCollection)
	if err != nil {
		return nil
	}
	paths, err := listVaultCollectionPaths(vc, cid)
	if err != nil {
		return nil
	}
	var out []*skills.Skill
	for _, path := range paths {
		text, err := readVaultPathText(vc, cid, path)
		if err != nil || text == "" {
			continue
		}
		sk, err := skills.ParseVaultSkillContent(text)
		if err != nil {
			continue
		}
		out = append(out, sk)
	}
	return out
}

func listVaultCollectionPaths(vc *tools.VaultContext, collectionID string) ([]string, error) {
	endpoint := "/v1/tenants/" + vc.TenantID + "/collections/" + collectionID + "/paths"
	out, err := vc.DoJSON(context.Background(), http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	raw, _ := out["paths"].([]any)
	var paths []string
	for _, item := range raw {
		switch v := item.(type) {
		case string:
			paths = append(paths, v)
		case map[string]any:
			if p, ok := v["path"].(string); ok {
				paths = append(paths, p)
			}
		}
	}
	return paths, nil
}

func readVaultPathText(vc *tools.VaultContext, collectionID, path string) (string, error) {
	endpoint := "/v1/tenants/" + vc.TenantID + "/collections/" + collectionID + "/paths/" + encodeVaultPath(path) + "?content=text"
	out, err := vc.DoJSON(context.Background(), http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	if text, ok := out["text"].(string); ok {
		return text, nil
	}
	return "", fmt.Errorf("no text in vault read response")
}

func encodeVaultPath(p string) string {
	p = strings.TrimLeft(p, "/")
	if p == "" {
		return ""
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}
