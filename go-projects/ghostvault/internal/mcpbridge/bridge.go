package mcpbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/vaultclient"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Config struct {
	BaseURL           string
	Token             string
	TenantID          string
	DefaultCollection string
	Transport         string // "stdio" or "http"
}

func LoadConfigFromEnv() Config {
	return Config{
		BaseURL:           env("GV_URL", "http://localhost:8080"),
		Token:             os.Getenv("GV_TOKEN"),
		TenantID:          os.Getenv("GV_TENANT_ID"),
		DefaultCollection: env("GV_DEFAULT_COLLECTION", "memories"),
		Transport:         env("GV_MCP_TRANSPORT", "http"),
	}
}

func Run(addr string, cfg Config) error {
	if cfg.TenantID == "" || cfg.Token == "" {
		return errors.New("gvmcp: GV_TENANT_ID and GV_TOKEN must be set")
	}
	server := buildServer(cfg)
	switch cfg.Transport {
	case "stdio":
		return server.Run(context.Background(), &mcp.StdioTransport{})
	default:
		handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server { return server }, nil)
		log.Printf("gvmcp listening on %s (tenant=%s collection=%s)", addr, cfg.TenantID, cfg.DefaultCollection)
		s := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
		return s.ListenAndServe()
	}
}

func buildServer(cfg Config) *mcp.Server {
	c := vaultclient.New(cfg.BaseURL, cfg.Token)
	srv := mcp.NewServer(&mcp.Implementation{Name: "ghostvault", Version: "v2"}, nil)

	type searchArgs struct {
		Query       string   `json:"query"`
		Collections []string `json:"collections,omitempty"`
		Mode        string   `json:"mode,omitempty"`
		K           int      `json:"k,omitempty"`
		PathPrefix  string   `json:"path_prefix,omitempty"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vault_search",
		Description: "Search the vault using hybrid (default), dense, lexical, grep, or exact mode.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args searchArgs) (*mcp.CallToolResult, any, error) {
		if args.Query == "" {
			return nil, nil, errors.New("query is required")
		}
		if len(args.Collections) == 0 && cfg.DefaultCollection != "" {
			args.Collections = []string{cfg.DefaultCollection}
		}
		body := map[string]any{"query": args.Query}
		if args.Mode != "" {
			body["mode"] = args.Mode
		}
		if args.K > 0 {
			body["k"] = args.K
		}
		if len(args.Collections) > 0 {
			body["collections"] = args.Collections
		}
		if args.PathPrefix != "" {
			body["path_prefix"] = args.PathPrefix
		}
		out, err := c.Do(ctx, http.MethodPost, "/v1/tenants/"+cfg.TenantID+"/search", body)
		if err != nil {
			return nil, nil, err
		}
		return textResult(out), nil, nil
	})

	type readArgs struct {
		Collection string `json:"collection,omitempty"`
		Path       string `json:"path"`
		Content    string `json:"content,omitempty"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vault_read",
		Description: "Read a document by path. content=metadata|text returns JSON; raw streams binary.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args readArgs) (*mcp.CallToolResult, any, error) {
		col := args.Collection
		if col == "" {
			col = cfg.DefaultCollection
		}
		colID, err := c.ResolveCollection(ctx, cfg.TenantID, col)
		if err != nil {
			return nil, nil, err
		}
		mode := args.Content
		if mode == "" {
			mode = "text"
		}
		path := "/v1/tenants/" + cfg.TenantID + "/collections/" + colID + "/paths/" + args.Path + "?content=" + mode
		out, err := c.Do(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, nil, err
		}
		return textResult(out), nil, nil
	})

	type writeArgs struct {
		Collection string `json:"collection,omitempty"`
		Path       string `json:"path"`
		Mime       string `json:"mime,omitempty"`
		Content    string `json:"content"`
		Wait       bool   `json:"wait,omitempty"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vault_write",
		Description: "Write a document at path. content is a string body (markdown/text/html/code).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args writeArgs) (*mcp.CallToolResult, any, error) {
		col := args.Collection
		if col == "" {
			col = cfg.DefaultCollection
		}
		colID, err := c.ResolveCollection(ctx, cfg.TenantID, col)
		if err != nil {
			return nil, nil, err
		}
		mime := args.Mime
		if mime == "" {
			mime = "text/markdown"
		}
		q := "?mime=" + mime
		if args.Wait {
			q += "&wait=true"
		}
		path := "/v1/tenants/" + cfg.TenantID + "/collections/" + colID + "/paths/" + args.Path + q
		out, err := c.DoBytes(ctx, http.MethodPost, path, []byte(args.Content), mime)
		if err != nil {
			return nil, nil, err
		}
		return textResult(out), nil, nil
	})

	type listArgs struct {
		Collection string `json:"collection,omitempty"`
		Prefix     string `json:"prefix,omitempty"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vault_list",
		Description: "List documents in a collection by path prefix.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args listArgs) (*mcp.CallToolResult, any, error) {
		col := args.Collection
		if col == "" {
			col = cfg.DefaultCollection
		}
		colID, err := c.ResolveCollection(ctx, cfg.TenantID, col)
		if err != nil {
			return nil, nil, err
		}
		path := "/v1/tenants/" + cfg.TenantID + "/collections/" + colID + "/list"
		if args.Prefix != "" {
			path += "?prefix=" + args.Prefix
		}
		out, err := c.Do(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, nil, err
		}
		return textResult(out), nil, nil
	})

	type deleteArgs struct {
		Collection string `json:"collection,omitempty"`
		Path       string `json:"path"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "vault_delete",
		Description: "Soft-delete a document at path.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args deleteArgs) (*mcp.CallToolResult, any, error) {
		col := args.Collection
		if col == "" {
			col = cfg.DefaultCollection
		}
		colID, err := c.ResolveCollection(ctx, cfg.TenantID, col)
		if err != nil {
			return nil, nil, err
		}
		path := "/v1/tenants/" + cfg.TenantID + "/collections/" + colID + "/paths/" + args.Path
		_, err = c.Do(ctx, http.MethodDelete, path, nil)
		if err != nil {
			return nil, nil, err
		}
		return textResult(map[string]any{"deleted": args.Path}), nil, nil
	})

	return srv
}

func textResult(v any) *mcp.CallToolResult {
	b, _ := json.MarshalIndent(v, "", "  ")
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

var _ = fmt.Sprintf
