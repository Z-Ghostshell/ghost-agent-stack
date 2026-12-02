import {
  apiFetch,
  apiFetchWithBearer,
  apiGetJson,
  getStoredBearer,
  readProblemDetail,
} from "./client";
import type {
  AdminConfig,
  Collection,
  CollectionStatsResponse,
  CreateCollectionBody,
  CreateTenantResponse,
  Document,
  FailedVersionRow,
  GetDocumentMetadataResponse,
  GetDocumentTextResponse,
  MintKeyResponse,
  OrphanCollection,
  PutDocumentResponse,
  SearchHit,
  SearchMode,
  Tenant,
  UserWithGrants,
} from "./types";

export function tenantPath(tenantId: string, suffix: string): string {
  const base = `/v1/tenants/${tenantId}`;
  return suffix.startsWith("/") ? `${base}${suffix}` : `${base}/${suffix}`;
}

export function encodeDocPath(docPath: string): string {
  return docPath
    .split("/")
    .map((s) => encodeURIComponent(s))
    .join("/");
}

export function documentPathUrl(
  tenantId: string,
  collectionId: string,
  docPath: string,
): string {
  return tenantPath(
    tenantId,
    `collections/${collectionId}/paths/${encodeDocPath(docPath)}`,
  );
}

export async function listAdminTenants(): Promise<Tenant[]> {
  const data = await apiGetJson<{ tenants: Tenant[] }>("/v1/admin/tenants");
  return data.tenants ?? [];
}

export async function createAdminTenant(body: {
  name: string;
  quota_bytes?: number;
  retention_keep_last_n?: number;
  admin_user_handle?: string;
}): Promise<CreateTenantResponse> {
  const res = await apiFetch("/v1/admin/tenants", {
    method: "POST",
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(await readProblemDetail(res));
  return res.json() as Promise<CreateTenantResponse>;
}

export async function patchAdminTenant(
  tenantId: string,
  body: { quota_bytes?: number; retention_keep_last_n?: number },
): Promise<Tenant> {
  const res = await apiFetch(`/v1/admin/tenants/${tenantId}`, {
    method: "PATCH",
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(await readProblemDetail(res));
  return res.json() as Promise<Tenant>;
}

export async function getAdminConfig(): Promise<AdminConfig> {
  return apiGetJson<AdminConfig>("/v1/admin/config");
}

export async function patchAdminConfig(body: {
  embedding_base_url?: string;
  embedding_api_key?: string;
  embedding_model?: string;
  embedding_dim?: number;
}): Promise<void> {
  const res = await apiFetch("/v1/admin/config", {
    method: "PATCH",
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(await readProblemDetail(res));
}

export async function deleteAdminTenant(tenantId: string): Promise<void> {
  const res = await apiFetch(`/v1/admin/tenants/${tenantId}`, {
    method: "DELETE",
  });
  if (!res.ok && res.status !== 204) {
    throw new Error(await readProblemDetail(res));
  }
}

// restoreAdminTenant clears a tenant's soft-delete, making it and its
// collections reachable again.
export async function restoreAdminTenant(tenantId: string): Promise<void> {
  const res = await apiFetch(`/v1/admin/tenants/${tenantId}/restore`, {
    method: "POST",
  });
  if (!res.ok) throw new Error(await readProblemDetail(res));
}

// listOrphanCollections returns collections whose owning tenant is
// soft-deleted (invisible to the tenant-scoped listings).
export async function listOrphanCollections(): Promise<OrphanCollection[]> {
  const data = await apiGetJson<{ orphans: OrphanCollection[] }>(
    "/v1/admin/orphan-collections",
  );
  return data.orphans ?? [];
}

// deleteOrphanCollection hard-deletes a stranded collection by id.
export async function deleteOrphanCollection(
  collectionId: string,
): Promise<void> {
  const res = await apiFetch(`/v1/admin/orphan-collections/${collectionId}`, {
    method: "DELETE",
  });
  if (!res.ok && res.status !== 204) {
    throw new Error(await readProblemDetail(res));
  }
}

function normalizeUserWithGrants(row: UserWithGrants): UserWithGrants {
  // gvsvd JSON-encodes an empty Go slice as `null`, not `[]`.
  return { user: row.user, grants: row.grants ?? [] };
}

export async function listUsers(tenantId: string): Promise<UserWithGrants[]> {
  const data = await apiGetJson<{ users: UserWithGrants[] }>(
    tenantPath(tenantId, "users"),
  );
  return (data.users ?? []).map(normalizeUserWithGrants);
}

export async function createUser(
  tenantId: string,
  handle: string,
): Promise<UserWithGrants["user"]> {
  const res = await apiFetch(tenantPath(tenantId, "users"), {
    method: "POST",
    body: JSON.stringify({ handle }),
  });
  if (!res.ok) throw new Error(await readProblemDetail(res));
  return res.json() as Promise<UserWithGrants["user"]>;
}

export async function listCollections(tenantId: string): Promise<Collection[]> {
  const data = await apiGetJson<{ collections: Collection[] }>(
    tenantPath(tenantId, "collections"),
  );
  return data.collections ?? [];
}

export async function getCollectionStats(
  tenantId: string,
  collectionId: string,
): Promise<CollectionStatsResponse> {
  return apiGetJson<CollectionStatsResponse>(
    tenantPath(tenantId, `collections/${collectionId}/stats`),
  );
}

export async function listFailedVersions(
  tenantId: string,
  collectionId: string,
): Promise<FailedVersionRow[]> {
  const data = await apiGetJson<{ failed: FailedVersionRow[] }>(
    tenantPath(tenantId, `collections/${collectionId}/failed`),
  );
  return data.failed ?? [];
}

export async function listDocuments(
  tenantId: string,
  collectionId: string,
  prefix = "",
): Promise<Document[]> {
  const params = new URLSearchParams();
  if (prefix.trim()) params.set("prefix", prefix.trim());
  const q = params.toString();
  const data = await apiGetJson<{ documents: Document[] }>(
    `${tenantPath(tenantId, `collections/${collectionId}/list`)}${q ? `?${q}` : ""}`,
  );
  return data.documents ?? [];
}

export async function createCollection(
  tenantId: string,
  body: CreateCollectionBody,
): Promise<Collection> {
  const res = await apiFetch(tenantPath(tenantId, "collections"), {
    method: "POST",
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(await readProblemDetail(res));
  return res.json() as Promise<Collection>;
}

// REQUIRED_COLLECTIONS is the canonical set of vault collections every
// provisioned tenant should have. Keep this aligned with the ghost-agent-app
// electron/provision.cjs::REQUIRED_COLLECTIONS list so a dashboard-driven
// reinit and an app-driven reinit converge on the same state.
export const REQUIRED_COLLECTIONS: CreateCollectionBody[] = [
  { name: "notes" },
  {
    // "__" prefix marks this as a system-internal collection; the
    // ghost-agent-app "Create collection" UI rejects names with this prefix.
    name: "__user_dialog",
    forget_policy: { kind: "ttl", ttl_seconds: 30 * 24 * 60 * 60 },
  },
];

// reinitRequiredCollections idempotently creates any required collections
// that are missing from the tenant. Returns the list of created collection
// names so callers can surface a confirmation message.
export async function reinitRequiredCollections(
  tenantId: string,
): Promise<string[]> {
  const existing = await listCollections(tenantId);
  const byName = new Set(existing.map((c) => c.Name));
  const created: string[] = [];
  for (const spec of REQUIRED_COLLECTIONS) {
    if (byName.has(spec.name)) continue;
    await createCollection(tenantId, spec);
    created.push(spec.name);
  }
  return created;
}

export async function deleteCollection(
  tenantId: string,
  collectionId: string,
): Promise<void> {
  const res = await apiFetch(
    tenantPath(tenantId, `collections/${collectionId}`),
    { method: "DELETE" },
  );
  if (!res.ok && res.status !== 204) {
    throw new Error(await readProblemDetail(res));
  }
}

export async function reindexVault(
  tenantId: string,
  body?: {
    scope?: "failed" | "all";
    collection_id?: string;
  },
): Promise<{ enqueued: number; scope: string; collection_id?: string }> {
  const res = await apiFetch(tenantPath(tenantId, "reindex"), {
    method: "POST",
    body: JSON.stringify(body ?? { scope: "failed" }),
  });
  if (!res.ok) throw new Error(await readProblemDetail(res));
  return res.json() as Promise<{
    enqueued: number;
    scope: string;
    collection_id?: string;
  }>;
}

export async function ensureUserWriteGrant(
  tenantId: string,
  userId: string,
  existingGrants: string[],
): Promise<void> {
  const caps = new Set(existingGrants);
  if (caps.has("write")) return;
  caps.add("read");
  caps.add("write");
  const res = await apiFetch(tenantPath(tenantId, `users/${userId}/grants`), {
    method: "PUT",
    body: JSON.stringify({ capabilities: [...caps] }),
  });
  if (!res.ok) throw new Error(await readProblemDetail(res));
}

export async function mintUserApiKey(
  tenantId: string,
  userId: string,
): Promise<MintKeyResponse> {
  const res = await apiFetch(tenantPath(tenantId, `users/${userId}/keys`), {
    method: "POST",
    body: "{}",
  });
  if (!res.ok) throw new Error(await readProblemDetail(res));
  return res.json() as Promise<MintKeyResponse>;
}

export async function putDocument(
  tenantId: string,
  collectionId: string,
  docPath: string,
  body: BodyInit,
  opts: {
    mime: string;
    content_format?: string;
    wait?: boolean;
    metadata?: Record<string, unknown>;
    bearer?: string;
  },
): Promise<PutDocumentResponse> {
  const params = new URLSearchParams();
  params.set("mime", opts.mime);
  if (opts.content_format) params.set("content_format", opts.content_format);
  if (opts.wait) params.set("wait", "true");
  if (opts.metadata && Object.keys(opts.metadata).length > 0) {
    params.set("metadata", JSON.stringify(opts.metadata));
  }
  const url = `${documentPathUrl(tenantId, collectionId, docPath)}?${params}`;

  const bearer = opts.bearer ?? getStoredBearer();
  if (!bearer) throw new Error("No API key for document upload");

  const res = await apiFetchWithBearer(
    url,
    {
      method: "POST",
      body,
      headers: { "Content-Type": opts.mime },
    },
    bearer,
  );
  if (!res.ok) throw new Error(await readProblemDetail(res));
  return res.json() as Promise<PutDocumentResponse>;
}

export async function searchVault(
  tenantId: string,
  body: {
    query: string;
    mode?: SearchMode;
    k?: number;
    collections?: string[];
    path_prefix?: string;
    return?: "metadata" | "full";
  },
): Promise<SearchHit[]> {
  const res = await apiFetch(tenantPath(tenantId, "search"), {
    method: "POST",
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(await readProblemDetail(res));
  const data = (await res.json()) as { hits?: SearchHit[] };
  return data.hits ?? [];
}

export async function getDocumentMetadata(
  tenantId: string,
  collectionId: string,
  docPath: string,
): Promise<GetDocumentMetadataResponse> {
  return apiGetJson<GetDocumentMetadataResponse>(
    `${documentPathUrl(tenantId, collectionId, docPath)}?content=metadata`,
  );
}

export async function getDocumentText(
  tenantId: string,
  collectionId: string,
  docPath: string,
): Promise<GetDocumentTextResponse> {
  return apiGetJson<GetDocumentTextResponse>(
    `${documentPathUrl(tenantId, collectionId, docPath)}?content=text`,
  );
}

export async function getDocumentRaw(
  tenantId: string,
  collectionId: string,
  docPath: string,
): Promise<{ bytes: ArrayBuffer; mime: string }> {
  const res = await apiFetch(
    `${documentPathUrl(tenantId, collectionId, docPath)}?content=raw`,
    { method: "GET" },
  );
  if (!res.ok) throw new Error(await readProblemDetail(res));
  const mime =
    res.headers.get("Content-Type")?.split(";")[0]?.trim() ??
    "application/octet-stream";
  return { bytes: await res.arrayBuffer(), mime };
}
