# MCP bridge (`gvmcp`)

`gvmcp` exposes Vault operations as MCP tools so Cursor and Claude can index and retrieve documents directly.

It is a **thin shim** over the REST API — one `gvmcp` instance is bound to **one tenant** identity (one API key) at process start.

## Configuration

Env:

| Var | Required | Notes |
|-----|----------|-------|
| `GV_URL` | yes | Base URL of `gvsvd` (e.g. `http://gvsvd:8080`) |
| `GV_TOKEN` | yes | Per-user API key (minted via `POST /v1/tenants/{t}/users/{u}/keys`) — must have at least `read` and ideally `write` |
| `GV_TENANT_ID` | yes | The tenant the bridge is bound to |
| `GV_DEFAULT_COLLECTION` | no | Used when a tool call omits `collection` (default `memories`) |
| `GV_MCP_TRANSPORT` | no | `http` (default) or `stdio` |

Run from CLI:

```sh
bin/gvmcp -listen :3751
```

When `GV_MCP_TRANSPORT=stdio`, the `-listen` flag is ignored and the bridge speaks the MCP stdio framing on stdin/stdout. Useful for desktop clients that spawn MCP servers as subprocesses.

When `http` (default), `gvmcp` exposes a single MCP-streamable HTTP endpoint at `/`. Point a client at `http://gvmcp:3751/`.

## Tools

Mirrors the Ghost `syscall.vault.*` surface:

| Tool | Description |
|------|-------------|
| `vault_search` | Hybrid (default) / dense / lexical / grep / exact search across bound collections |
| `vault_read` | Read by path; `content=text` returns extracted plaintext, `content=metadata` returns the version row |
| `vault_write` | Write a string body. `mime` defaults to `text/markdown`. `wait=true` blocks until indexed. |
| `vault_list` | List documents in a collection by path prefix |
| `vault_delete` | Soft-delete a document |

All tool outputs are JSON-encoded inside an MCP `TextContent` block, ready to be inspected by the calling LLM.

Collection arguments accept either a UUID or a name; names are cached per-tenant after the first resolve.

## Cursor / Claude wiring

For Cursor:

```json
{
  "mcpServers": {
    "ghostvault": {
      "url": "http://localhost:3751/",
      "headers": {}
    }
  }
}
```

For Claude desktop (stdio transport):

```json
{
  "mcpServers": {
    "ghostvault": {
      "command": "/usr/local/bin/gvmcp",
      "env": {
        "GV_URL": "http://localhost:8080",
        "GV_TENANT_ID": "5f9d...",
        "GV_TOKEN": "gvk_...",
        "GV_MCP_TRANSPORT": "stdio",
        "GV_DEFAULT_COLLECTION": "memories"
      }
    }
  }
}
```

For multiple tenants, run multiple `gvmcp` processes — one per tenant — and register each as a separate MCP server. There is intentionally no per-call tenant override; the bridge is the principal boundary.
