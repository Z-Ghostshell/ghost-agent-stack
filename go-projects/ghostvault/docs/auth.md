# Auth

Two principal kinds:

1. **Cluster root** — a single bearer string, env `GV_ADMIN_KEY`. Bypasses tenant ACLs. Used by operators (creating tenants, patching quota / retention, listing tenants). **Not** intended for application traffic.
2. **Per-user API keys** — `gvk_<prefix12>_<secret48hex>`. Scoped to one tenant. Capabilities granted via `grants(tenant_id, user_id, capability)`.

All `/v1/*` routes require a bearer; health probes (`/healthz`, `/readyz`) do not.

## Key format

```
gvk_<prefix>_<secret>
    │       │
    │       └── 24 random bytes hex-encoded → 48 chars
    └────────── 6  random bytes hex-encoded → 12 chars  (unique, stored plaintext)
```

The `prefix` is a stable lookup key — the SQL store has a unique index on `api_keys.prefix`. The `secret` is sha256'd before storage; comparison uses `crypto/subtle.ConstantTimeCompare`. Plaintext keys are returned **once** (at mint time) and never retrievable after.

Mint flow (admin endpoint):

```
POST /v1/tenants/{t}/users/{u}/keys
→ 201 { "api_key": "gvk_4f9a2c81b3d5_b7c1...", "key_id": "...", "prefix": "4f9a2c81b3d5" }
```

Revocation is soft: `api_keys.revoked_at = now()` and the prefix lookup filters revoked rows. The actual row is preserved for audit purposes.

## Resolution

`internal/auth.Resolver.Resolve` pipeline:

1. Reject if the `Authorization` header is missing or not `Bearer …`.
2. Constant-time-compare the token against `GV_ADMIN_KEY` → `Principal{IsRoot: true}`.
3. Otherwise `ParseKey` to split prefix/secret.
4. Look up `api_keys` by prefix (unique, ignores revoked). Reject if not found.
5. Constant-time-compare `sha256(secret)` against `key_hash`. Reject on mismatch.
6. Load grants for `(tenant_id, user_id)`, load the user record, asynchronously update `last_used_at`.
7. Build `Principal{TenantID, UserID, Handle, Caps}` and stash it on the request context.

## Capabilities

| Capability | Implies | Used by |
|------------|---------|---------|
| `read` | — | `/search`, `GET` document, version history, `/list`, `/stats`, `/jobs` |
| `write` | — | `POST`/`DELETE` document or version |
| `admin` | `read` + `write` (in `Principal.Has`) | tenant management routes (users, keys, grants, collections) |
| (root) | all | `/v1/admin/*` |

The `Principal.Has(c)` helper short-circuits on `IsRoot` and on any explicit `admin` grant, so an admin user does not need to be granted `read` and `write` separately.

Tenant scoping is enforced by the `bindTenant` middleware: `{tenantID}` from the URL must equal the principal's `TenantID` (or the principal must be root). Mismatches return `403 forbidden`.

## Recommended deployment patterns

- **One Vault user per Ghost agent** is the v2 plan, but v1 ships with a single per-world admin user (one `GHOST_VAULT_KEY` env var, mounted from a Kubernetes secret). All agents in that world share the key.
- **MCP bridge** uses a single tenant API key from env (`GV_TOKEN`) — one `gvmcp` instance ↔ one tenant identity. Run a separate bridge per tenant.
- **`gvctl` operators** use the cluster root key only when creating tenants. Day-to-day operations (mint a new user key, list collections) use a tenant admin key.
- Rotate keys by minting a new one, updating clients, then revoking the old `key_id`.
