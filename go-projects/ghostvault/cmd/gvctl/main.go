package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type cli struct {
	baseURL string
	token   string
	http    *http.Client
}

func newCLI() *cli {
	base := strings.TrimRight(env("GV_URL", "http://localhost:8080"), "/")
	tok := env("GV_TOKEN", "")
	return &cli{
		baseURL: base,
		token:   tok,
		http:    &http.Client{Timeout: 60 * time.Second},
	}
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	c := newCLI()
	cmd := os.Args[1]
	args := os.Args[2:]
	var err error
	switch cmd {
	case "health":
		err = c.health()
	case "tenant-create":
		err = c.tenantCreate(args)
	case "tenant-list":
		err = c.tenantList()
	case "tenant-patch":
		err = c.tenantPatch(args)
	case "user-create":
		err = c.userCreate(args)
	case "user-grants":
		err = c.userGrants(args)
	case "user-key":
		err = c.userKey(args)
	case "collection-create":
		err = c.collectionCreate(args)
	case "collection-list":
		err = c.collectionList(args)
	case "doc-write":
		err = c.docWrite(args)
	case "doc-read":
		err = c.docRead(args)
	case "doc-list":
		err = c.docList(args)
	case "doc-delete":
		err = c.docDelete(args)
	case "sync-dir":
		err = c.syncDir(args)
	case "search":
		err = c.search(args)
	case "stats":
		err = c.stats(args)
	case "jobs":
		err = c.jobs(args)
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `gvctl — GhostVault CLI

Env:
  GV_URL=http://localhost:8080  (default)
  GV_TOKEN=<bearer>             (admin or user key)

Commands:
  health
  tenant-create -name <name> [-quota <bytes>] [-retention <n>] [-handle <admin>]
  tenant-list
  tenant-patch <tenant_id> [-quota <bytes>] [-retention <n>]
  user-create <tenant_id> <handle>
  user-grants <tenant_id> <user_id> <caps,comma,sep>
  user-key <tenant_id> <user_id>
  collection-create <tenant_id> <name>
  collection-list <tenant_id>
  doc-write <tenant_id> <collection> <path> <file> [-mime <type>] [-wait]
  doc-read <tenant_id> <collection> <path> [-content raw|text]
  doc-list <tenant_id> <collection> [-prefix <p>]
  doc-delete <tenant_id> <collection> <path>
  sync-dir <tenant_id> <collection> <source_dir> -prefix <managed_prefix> [-create-collection] [-prune] [-wait] [-dry-run]
  search <tenant_id> <query> [-mode hybrid|dense|lexical|grep|exact] [-k 10] [-collection name] [-prefix p]
  stats <tenant_id>
  jobs <tenant_id> [-status pending|running|done|failed]`)
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func (c *cli) do(method, path string, body any) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		switch v := body.(type) {
		case []byte:
			rdr = bytes.NewReader(v)
		case io.Reader:
			rdr = v
		default:
			b, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			rdr = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequest(method, c.baseURL+path, rdr)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if body != nil {
		if _, isBytes := body.([]byte); !isBytes {
			req.Header.Set("Content-Type", "application/json")
		}
	}
	return c.http.Do(req)
}

func (c *cli) request(method, path string, body any) (map[string]any, error) {
	resp, err := c.do(method, path, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var out map[string]any
	if len(b) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return map[string]any{"raw": string(b)}, nil
	}
	return out, nil
}

func print(v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
}

func (c *cli) health() error {
	resp, err := c.do(http.MethodGet, "/healthz", nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if _, err := io.Copy(os.Stdout, resp.Body); err != nil {
		return err
	}
	fmt.Println()
	return nil
}

func (c *cli) tenantCreate(args []string) error {
	fs := flag.NewFlagSet("tenant-create", flag.ExitOnError)
	name := fs.String("name", "", "tenant name")
	quota := fs.Int64("quota", 0, "quota bytes")
	retention := fs.Int("retention", 0, "keep last N versions")
	handle := fs.String("handle", "", "admin user handle")
	_ = fs.Parse(args)
	if *name == "" {
		return fmt.Errorf("-name required")
	}
	body := map[string]any{"name": *name}
	if *quota > 0 {
		body["quota_bytes"] = *quota
	}
	if *retention > 0 {
		body["retention_keep_last_n"] = *retention
	}
	if *handle != "" {
		body["admin_user_handle"] = *handle
	}
	out, err := c.request(http.MethodPost, "/v1/admin/tenants", body)
	if err != nil {
		return err
	}
	print(out)
	return nil
}

func (c *cli) tenantList() error {
	out, err := c.request(http.MethodGet, "/v1/admin/tenants", nil)
	if err != nil {
		return err
	}
	print(out)
	return nil
}

func (c *cli) tenantPatch(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: tenant-patch <tenant_id> [-quota n] [-retention n]")
	}
	tid := args[0]
	fs := flag.NewFlagSet("tenant-patch", flag.ExitOnError)
	quota := fs.Int64("quota", -1, "")
	retention := fs.Int("retention", -1, "")
	_ = fs.Parse(args[1:])
	body := map[string]any{}
	if *quota >= 0 {
		body["quota_bytes"] = *quota
	}
	if *retention >= 0 {
		body["retention_keep_last_n"] = *retention
	}
	out, err := c.request(http.MethodPatch, "/v1/admin/tenants/"+tid, body)
	if err != nil {
		return err
	}
	print(out)
	return nil
}

func (c *cli) userCreate(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: user-create <tenant_id> <handle>")
	}
	out, err := c.request(http.MethodPost, "/v1/tenants/"+args[0]+"/users", map[string]any{"handle": args[1]})
	if err != nil {
		return err
	}
	print(out)
	return nil
}

func (c *cli) userGrants(args []string) error {
	if len(args) < 3 {
		return fmt.Errorf("usage: user-grants <tenant_id> <user_id> <caps>")
	}
	caps := strings.Split(args[2], ",")
	out, err := c.request(http.MethodPut, "/v1/tenants/"+args[0]+"/users/"+args[1]+"/grants", map[string]any{"capabilities": caps})
	if err != nil {
		return err
	}
	print(out)
	return nil
}

func (c *cli) userKey(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: user-key <tenant_id> <user_id>")
	}
	out, err := c.request(http.MethodPost, "/v1/tenants/"+args[0]+"/users/"+args[1]+"/keys", nil)
	if err != nil {
		return err
	}
	print(out)
	return nil
}

func (c *cli) collectionCreate(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: collection-create <tenant_id> <name>")
	}
	out, err := c.request(http.MethodPost, "/v1/tenants/"+args[0]+"/collections", map[string]any{"name": args[1]})
	if err != nil {
		return err
	}
	print(out)
	return nil
}

func (c *cli) collectionList(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: collection-list <tenant_id>")
	}
	out, err := c.request(http.MethodGet, "/v1/tenants/"+args[0]+"/collections", nil)
	if err != nil {
		return err
	}
	print(out)
	return nil
}

func (c *cli) docWrite(args []string) error {
	if len(args) < 4 {
		return fmt.Errorf("usage: doc-write <tenant_id> <collection_id_or_name> <path> <file> [-mime t] [-wait]")
	}
	tid, col, path, file := args[0], args[1], args[2], args[3]
	fs := flag.NewFlagSet("doc-write", flag.ExitOnError)
	mime := fs.String("mime", "", "mime type")
	wait := fs.Bool("wait", false, "block until indexed")
	_ = fs.Parse(args[4:])

	colID, err := c.resolveCollection(tid, col)
	if err != nil {
		return err
	}

	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	q := url.Values{}
	if *mime != "" {
		q.Set("mime", *mime)
	}
	if *wait {
		q.Set("wait", "true")
	}
	endpoint := "/v1/tenants/" + tid + "/collections/" + colID + "/paths/" + path
	if len(q) > 0 {
		endpoint += "?" + q.Encode()
	}
	resp, err := c.do(http.MethodPost, endpoint, data)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	fmt.Println(string(b))
	return nil
}

func (c *cli) docRead(args []string) error {
	if len(args) < 3 {
		return fmt.Errorf("usage: doc-read <tenant_id> <collection> <path> [-content raw|text]")
	}
	tid, col, path := args[0], args[1], args[2]
	fs := flag.NewFlagSet("doc-read", flag.ExitOnError)
	content := fs.String("content", "", "raw|text")
	_ = fs.Parse(args[3:])
	colID, err := c.resolveCollection(tid, col)
	if err != nil {
		return err
	}
	q := url.Values{}
	if *content != "" {
		q.Set("content", *content)
	}
	endpoint := "/v1/tenants/" + tid + "/collections/" + colID + "/paths/" + path
	if len(q) > 0 {
		endpoint += "?" + q.Encode()
	}
	resp, err := c.do(http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if _, err := io.Copy(os.Stdout, resp.Body); err != nil {
		return err
	}
	fmt.Println()
	return nil
}

func (c *cli) docList(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: doc-list <tenant_id> <collection> [-prefix p]")
	}
	tid, col := args[0], args[1]
	fs := flag.NewFlagSet("doc-list", flag.ExitOnError)
	prefix := fs.String("prefix", "", "")
	_ = fs.Parse(args[2:])
	colID, err := c.resolveCollection(tid, col)
	if err != nil {
		return err
	}
	q := url.Values{}
	if *prefix != "" {
		q.Set("prefix", *prefix)
	}
	endpoint := "/v1/tenants/" + tid + "/collections/" + colID + "/list"
	if len(q) > 0 {
		endpoint += "?" + q.Encode()
	}
	out, err := c.request(http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	print(out)
	return nil
}

func (c *cli) docDelete(args []string) error {
	if len(args) < 3 {
		return fmt.Errorf("usage: doc-delete <tenant_id> <collection> <path>")
	}
	tid, col, path := args[0], args[1], args[2]
	colID, err := c.resolveCollection(tid, col)
	if err != nil {
		return err
	}
	resp, err := c.do(http.MethodDelete, "/v1/tenants/"+tid+"/collections/"+colID+"/paths/"+path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

func (c *cli) search(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: search <tenant_id> <query> [...]")
	}
	tid, query := args[0], args[1]
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	mode := fs.String("mode", "hybrid", "")
	k := fs.Int("k", 10, "")
	col := fs.String("collection", "", "comma-separated names")
	prefix := fs.String("prefix", "", "")
	_ = fs.Parse(args[2:])
	body := map[string]any{"query": query, "mode": *mode, "k": *k}
	if *col != "" {
		body["collections"] = strings.Split(*col, ",")
	}
	if *prefix != "" {
		body["path_prefix"] = *prefix
	}
	out, err := c.request(http.MethodPost, "/v1/tenants/"+tid+"/search", body)
	if err != nil {
		return err
	}
	print(out)
	return nil
}

func (c *cli) stats(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: stats <tenant_id>")
	}
	out, err := c.request(http.MethodGet, "/v1/tenants/"+args[0]+"/stats", nil)
	if err != nil {
		return err
	}
	print(out)
	return nil
}

func (c *cli) jobs(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: jobs <tenant_id> [-status s]")
	}
	fs := flag.NewFlagSet("jobs", flag.ExitOnError)
	status := fs.String("status", "", "")
	_ = fs.Parse(args[1:])
	q := url.Values{}
	if *status != "" {
		q.Set("status", *status)
	}
	endpoint := "/v1/tenants/" + args[0] + "/jobs"
	if len(q) > 0 {
		endpoint += "?" + q.Encode()
	}
	out, err := c.request(http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	print(out)
	return nil
}

// resolveCollection accepts either a UUID or a name and returns a UUID string.
func (c *cli) resolveCollection(tid, ref string) (string, error) {
	if isUUID(ref) {
		return ref, nil
	}
	out, err := c.request(http.MethodGet, "/v1/tenants/"+tid+"/collections", nil)
	if err != nil {
		return "", err
	}
	cs, _ := out["collections"].([]any)
	for _, raw := range cs {
		m, _ := raw.(map[string]any)
		if m["Name"] == ref || m["name"] == ref {
			if id, ok := m["ID"].(string); ok {
				return id, nil
			}
			if id, ok := m["id"].(string); ok {
				return id, nil
			}
		}
	}
	return "", fmt.Errorf("collection %q not found", ref)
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
