// Package vaultclient is a thin Go HTTP client for the GhostVault REST API.
// It is consumed by the MCP bridge and by Ghost's syscall.vault.* tools.
package vaultclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client

	collMu    sync.RWMutex
	collCache map[string]map[string]string
}

func New(baseURL, token string) *Client {
	return &Client{
		BaseURL:   strings.TrimRight(baseURL, "/"),
		Token:     token,
		HTTP:      &http.Client{Timeout: 60 * time.Second},
		collCache: map[string]map[string]string{},
	}
}

// Do issues a JSON request and decodes the JSON response.
func (c *Client) Do(ctx context.Context, method, path string, body any) (map[string]any, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("vault http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if len(b) == 0 {
		return nil, nil
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return map[string]any{"raw": string(b)}, nil
	}
	return out, nil
}

// DoBytes issues a request with raw bytes body (e.g. document upload).
func (c *Client) DoBytes(ctx context.Context, method, path string, body []byte, contentType string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("vault http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if len(b) == 0 {
		return nil, nil
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return map[string]any{"raw": string(b)}, nil
	}
	return out, nil
}

// ResolveCollection accepts a UUID or collection name and returns its UUID.
// Names are cached per-tenant so the MCP bridge does not lookup on every call.
func (c *Client) ResolveCollection(ctx context.Context, tenantID, ref string) (string, error) {
	if isUUID(ref) {
		return ref, nil
	}
	c.collMu.RLock()
	if cache, ok := c.collCache[tenantID]; ok {
		if id, ok := cache[ref]; ok {
			c.collMu.RUnlock()
			return id, nil
		}
	}
	c.collMu.RUnlock()
	out, err := c.Do(ctx, http.MethodGet, "/v1/tenants/"+tenantID+"/collections", nil)
	if err != nil {
		return "", err
	}
	cs, _ := out["collections"].([]any)
	cache := map[string]string{}
	for _, raw := range cs {
		m, _ := raw.(map[string]any)
		var id, name string
		if v, ok := m["ID"].(string); ok {
			id = v
		} else if v, ok := m["id"].(string); ok {
			id = v
		}
		if v, ok := m["Name"].(string); ok {
			name = v
		} else if v, ok := m["name"].(string); ok {
			name = v
		}
		if id != "" && name != "" {
			cache[name] = id
		}
	}
	c.collMu.Lock()
	c.collCache[tenantID] = cache
	c.collMu.Unlock()
	if id, ok := cache[ref]; ok {
		return id, nil
	}
	return "", fmt.Errorf("collection %q not found in tenant %s", ref, tenantID)
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
				return false
			}
		}
	}
	return true
}
