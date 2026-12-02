/** GhostVault v2 REST types (PascalCase JSON from Go structs). */

export interface Tenant {
  ID: string;
  Name: string;
  QuotaBytes: number;
  RetentionKeepLastN: number;
  CreatedAt: string;
  DeletedAt?: string | null;
}

export interface CreateTenantResponse {
  tenant: Tenant;
  admin_user: User;
  admin_api_key: string;
  admin_api_key_id: string;
}

export interface User {
  ID: string;
  TenantID: string;
  Handle: string;
  CreatedAt: string;
}

export interface UserWithGrants {
  user: User;
  grants: string[];
}

export interface Collection {
  ID: string;
  TenantID: string;
  Name: string;
  EmbeddingModel: string;
  EmbeddingDim: number;
  ChunkSize: number;
  ChunkOverlap: number;
  MarkdownAware: boolean;
  MaxChunkBytes: number;
  CreatedAt: string;
}

/**
 * A collection whose owning tenant has been soft-deleted, so it no longer
 * appears through any tenant-scoped listing. TenantName/TenantDeletedAt
 * describe the dead tenant for labeling and the restore action.
 */
export interface OrphanCollection extends Collection {
  TenantName: string;
  TenantDeletedAt: string;
}

export interface ForgetPolicy {
  kind: "ttl";
  ttl_seconds: number;
}

export interface CreateCollectionBody {
  name: string;
  embedding_model?: string;
  chunk_size?: number;
  chunk_overlap?: number;
  markdown_aware?: boolean;
  forget_policy?: ForgetPolicy;
}

export interface AdminConfig {
  embedding: {
    base_url: string;
    api_key_set: boolean;
    model: string;
    dim: number;
    configured: boolean;
  };
  chunker: {
    size: number;
    overlap: number;
    markdown_aware: boolean;
    max_chunk_bytes: number;
  };
}

export interface Document {
  ID: string;
  TenantID: string;
  CollectionID: string;
  Path: string;
  CurrentVersionID?: string;
  CreatedAt: string;
  DeletedAt?: string | null;
}

export interface Version {
  ID: string;
  DocumentID: string;
  ContentSHA256: string;
  SizeBytes: number;
  MimeType: string;
  ContentFormat: string;
  Status: string;
  Error?: string;
  IndexedAt?: string;
  CreatedAt: string;
}

export interface PutDocumentResponse {
  document: Document;
  version: Version;
  created: boolean;
  status: string;
}

export interface MintKeyResponse {
  api_key: string;
  key_id: string;
  prefix: string;
}

export interface TenantUsage {
  BytesUsed: number;
  DocumentCount: number;
  VersionCount: number;
  ChunkCount: number;
  EmbeddingCount: number;
  PendingJobs: number;
  FailedJobs: number;
}

export interface CollectionUsage {
  DocumentCount: number;
  VersionCount: number;
  ChunkCount: number;
  EmbeddingCount: number;
  BytesUsed: number;
  PendingJobs: number;
  FailedJobs: number;
  VersionsReady: number;
  VersionsPending: number;
  VersionsFailed: number;
}

export interface FailedVersionRow {
  document_id: string;
  version_id: string;
  path: string;
  status: string;
  error?: string | null;
  created_at: string;
  indexed_at?: string | null;
}

export interface CollectionStatsResponse {
  collection: Collection;
  usage: CollectionUsage;
}

export interface StatsResponse {
  tenant: Tenant;
  usage: TenantUsage;
}

export interface ProblemDetail {
  title?: string;
  status?: number;
  detail?: string;
}

export type SearchMode = "hybrid" | "dense" | "lexical" | "grep" | "exact";

export interface SearchHit {
  chunk_id: string;
  version_id: string;
  document_id: string;
  path: string;
  ord: number;
  score: number;
  snippet?: string;
  text?: string;
  mime_type?: string;
}

export interface GetDocumentTextResponse {
  document: Document;
  version: Version;
  text: string;
  language?: string;
}

export interface GetDocumentMetadataResponse {
  document: Document;
  version: Version;
}
