package tools

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Raw document I/O against GhostVault.
//
// The ordinary vault helpers (doJSON / doBytes) funnel a non-JSON response
// through nonJSONBody, which deliberately DISCARDS binary bytes and returns a
// {binary:true, sha256, bytes} descriptor instead — the right call for a tool
// result, since raw bytes in an LLM message are invalid UTF-8 and get rejected
// by providers. But an email attachment needs the actual bytes, server-side,
// without ever showing them to the model. That is what this file is for.
//
// Nothing here may reach a types.ToolResult. Callers base64 the bytes straight
// into an outbound HTTP body, or write them into the vault, and report only a
// path and a size.

// vaultRawDoc is a document's stored blob plus the metadata a caller needs to
// attach or re-store it.
type vaultRawDoc struct {
	Bytes    []byte
	MimeType string
	SHA256   string
}

// vaultDocStat is the subset of version metadata used to vet a document before
// its bytes are pulled.
type vaultDocStat struct {
	MimeType    string
	SizeBytes   int64
	IsEncrypted bool
}

// statDoc reads a document's version metadata (?content=metadata).
//
// It exists so a caller can check size and encryption BEFORE pulling bytes:
// GhostVault accepts documents up to 64 MiB, four times what the mail service will
// accept as an attachment, and base64 inflates by 4/3 on top of that. One
// extra round-trip avoids buffering ~85 MiB just to reject it.
func (vc *VaultContext) statDoc(ctx context.Context, collectionID, path string) (*vaultDocStat, error) {
	endpoint := "/v1/tenants/" + vc.TenantID + "/collections/" + collectionID + "/paths/" + encodePath(path) + "?content=metadata"
	out, err := vc.doJSON(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	version, _ := out["version"].(map[string]any)
	if version == nil {
		return nil, fmt.Errorf("vault: no version metadata for %q", path)
	}
	// gvsvd marshals store.DocumentVersion without JSON tags, so the keys are
	// Go field names ("MimeType"). Snake_case is accepted too so this keeps
	// working if the server ever grows tags.
	return &vaultDocStat{
		MimeType:    versionString(version, "MimeType", "mime_type"),
		SizeBytes:   versionInt64(version, "SizeBytes", "size_bytes"),
		IsEncrypted: versionBool(version, "IsEncrypted", "is_encrypted"),
	}, nil
}

func versionString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func versionInt64(m map[string]any, keys ...string) int64 {
	for _, k := range keys {
		if f, ok := m[k].(float64); ok {
			return int64(f)
		}
	}
	return 0
}

func versionBool(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if b, ok := m[k].(bool); ok {
			return b
		}
	}
	return false
}

// doRaw fetches a document's original blob bytes (?content=raw).
//
// Unlike doJSON/doBytes it does NOT route the body through nonJSONBody, so
// binary content survives intact. The returned Bytes must never be placed in a
// tool result. maxBytes bounds the read: the body is pulled through a
// LimitReader so an oversize blob is refused rather than fully buffered.
func (vc *VaultContext) doRaw(ctx context.Context, collectionID, path string, maxBytes int64) (*vaultRawDoc, error) {
	endpoint := "/v1/tenants/" + vc.TenantID + "/collections/" + collectionID + "/paths/" + encodePath(path) + "?content=raw"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, vc.apiURL(endpoint), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+vc.APIKey)
	resp, err := vc.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	// Read one byte past the cap so an over-limit body is detectable without
	// holding all of it.
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("vault http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if int64(len(b)) > maxBytes {
		return nil, fmt.Errorf("vault: %q exceeds the %d byte limit", path, maxBytes)
	}
	return &vaultRawDoc{
		Bytes:    b,
		MimeType: strings.TrimSpace(resp.Header.Get("Content-Type")),
		SHA256:   strings.TrimSpace(resp.Header.Get("X-Vault-Sha256")),
	}, nil
}

// putRawDoc stores bytes as a binary document.
//
// content_format=binary is not optional. handlePutDocument rejects a write
// whose resolved format is not binary unless the MIME is extractable, and the
// server's binary sniff is only a NUL-in-first-512-bytes check — so a NUL-free
// binary (some .svg, a .pem, a small .zip) would 415, and a PDF would 503 when
// no extractor is installed. Forcing the format takes the override branch and
// skips the extract gate entirely. wait=false because binary is never indexed,
// so waiting only buys a timeout.
func (vc *VaultContext) putRawDoc(ctx context.Context, collectionID, path, mime string, data []byte) error {
	if strings.TrimSpace(mime) == "" {
		mime = "application/octet-stream"
	}
	endpoint := "/v1/tenants/" + vc.TenantID + "/collections/" + collectionID + "/paths/" + encodePath(path) +
		"?mime=" + url.QueryEscape(mime) + "&content_format=binary&wait=false"
	_, err := vc.doBytes(ctx, http.MethodPost, endpoint, data, mime)
	return err
}
