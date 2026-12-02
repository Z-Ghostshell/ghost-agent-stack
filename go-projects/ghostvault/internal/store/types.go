package store

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type Tenant struct {
	IncarnationID      uuid.UUID
	ID                 uuid.UUID
	Name               string
	QuotaBytes         int64
	RetentionKeepLastN int
	CreatedAt          time.Time
	DeletedAt          *time.Time
}

type User struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	Handle    string
	CreatedAt time.Time
}

type APIKey struct {
	ID         uuid.UUID
	TenantID   uuid.UUID
	UserID     uuid.UUID
	Prefix     string
	KeyHash    []byte
	LastUsedAt *time.Time
	RevokedAt  *time.Time
	CreatedAt  time.Time
}

type Collection struct {
	ID             uuid.UUID
	TenantID       uuid.UUID
	Name           string
	EmbeddingModel string
	EmbeddingDim   int
	ChunkSize      int
	ChunkOverlap   int
	MarkdownAware  bool
	MaxChunkBytes  int
	ForgetPolicy   json.RawMessage
	CreatedAt      time.Time
}

// ForgetPolicy describes per-collection document retention.
// Stored as JSONB on collections.forget_policy; nil means no calendar expiry.
type ForgetPolicy struct {
	Kind       string `json:"kind"`        // "ttl"
	TTLSeconds int64  `json:"ttl_seconds"` // required when kind == "ttl"
}

// CreateCollectionInput is the frozen indexing snapshot applied at collection create.
type CreateCollectionInput struct {
	Name           string
	EmbeddingModel string
	EmbeddingDim   int
	ChunkSize      int
	ChunkOverlap   int
	MarkdownAware  bool
	MaxChunkBytes  int
	ForgetPolicy   json.RawMessage
}

type Document struct {
	ID               uuid.UUID
	IncarnationID    uuid.UUID
	RevisionSeq      int64
	TenantID         uuid.UUID
	CollectionID     uuid.UUID
	Path             string
	CurrentVersionID *uuid.UUID
	CreatedAt        time.Time
	DeletedAt        *time.Time
	ExpiresAt        *time.Time
}

type VersionStatus string

const (
	VersionPending VersionStatus = "pending"
	VersionReady   VersionStatus = "ready"
	VersionFailed  VersionStatus = "failed"
)

type DocumentVersion struct {
	ID            uuid.UUID
	DocumentID    uuid.UUID
	TenantID      uuid.UUID
	ContentSHA256 string
	SizeBytes     int64
	MimeType      string
	ContentFormat string
	BlobPath      string
	Metadata      map[string]any
	IsEncrypted   bool
	Status        VersionStatus
	Error         *string
	IndexedAt     *time.Time
	CreatedBy     uuid.UUID
	CreatedAt     time.Time
	DeletedAt     *time.Time
}

// DocumentListRow is returned by ListDocuments with encryption state from current version.
type DocumentListRow struct {
	ID               uuid.UUID
	IncarnationID    uuid.UUID
	RevisionSeq      int64
	TenantID         uuid.UUID
	CollectionID     uuid.UUID
	Path             string
	CurrentVersionID *uuid.UUID
	IsEncrypted      bool
	CreatedAt        time.Time
	DeletedAt        *time.Time
	ExpiresAt        *time.Time
}

type Chunk struct {
	ID           uuid.UUID
	VersionID    uuid.UUID
	TenantID     uuid.UUID
	CollectionID uuid.UUID
	Ord          int
	Text         string
}

type Job struct {
	ID          uuid.UUID
	VersionID   uuid.UUID
	TenantID    uuid.UUID
	Status      string
	Attempts    int
	Error       *string
	LockedBy    *string
	LockedAt    *time.Time
	AvailableAt time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type Stats struct {
	BytesUsed      int64
	DocumentCount  int64
	VersionCount   int64
	ChunkCount     int64
	EmbeddingCount int64
	PendingJobs    int64
	FailedJobs     int64
}

type ShareType string

const (
	ShareTypeSingleFile   ShareType = "single_file"
	ShareTypeHTMLPackage  ShareType = "html_package"
	ShareTypePhotoGallery ShareType = "photo_gallery"
)

type Share struct {
	ID              uuid.UUID
	TenantID        uuid.UUID
	CollectionID    uuid.UUID
	CreatedByUserID uuid.UUID
	OwnerHandle     string
	ShareToken      string
	AccessCodeHash  *string
	ShareType       ShareType
	DisplayName     string
	EntryPath       string
	SourcePath      *string
	ExpiresAt       *time.Time
	RevokedAt       *time.Time
	CreatedAt       time.Time
}

type ShareFile struct {
	ID              uuid.UUID
	ShareID         uuid.UUID
	Path            string
	SourceVersionID uuid.UUID
	BlobPath        string
	MimeType        string
	SizeBytes       int64
	Ordinal         int
}

type CreateShareInput struct {
	ID              uuid.UUID
	TenantID        uuid.UUID
	CollectionID    uuid.UUID
	CreatedByUserID uuid.UUID
	OwnerHandle     string
	ShareToken      string
	AccessCodeHash  *string
	ShareType       ShareType
	DisplayName     string
	EntryPath       string
	SourcePath      string
	ExpiresAt       *time.Time
	Files           []CreateShareFileInput
}

type ReplaceShareInput struct {
	CollectionID    uuid.UUID
	ShareType       ShareType
	DisplayName     string
	EntryPath       string
	SourcePath      string
	ExpiresAt       *time.Time
	AccessCodeHash  *string
	ClearAccessCode bool
	Files           []CreateShareFileInput
}

type CreateShareFileInput struct {
	Path            string
	SourceVersionID uuid.UUID
	BlobPath        string
	MimeType        string
	SizeBytes       int64
	Ordinal         int
}

type ProposalStatus string

const (
	ProposalOpen   ProposalStatus = "open"
	ProposalClosed ProposalStatus = "closed"
)

type DraftOpKind string

const (
	DraftOpCreate DraftOpKind = "create"
	DraftOpUpdate DraftOpKind = "update"
	DraftOpDelete DraftOpKind = "delete"
	DraftOpRename DraftOpKind = "rename"
)

type DraftOpStatus string

const (
	DraftOpActive     DraftOpStatus = "active"
	DraftOpSuperseded DraftOpStatus = "superseded"
	DraftOpCommitted  DraftOpStatus = "committed"
	DraftOpDiscarded  DraftOpStatus = "discarded"
	DraftOpStale      DraftOpStatus = "stale"
	DraftOpExpired    DraftOpStatus = "expired"
)

const (
	MaxActiveDraftsPerDialog = 50
	ProposalTTL              = 7 * 24 * time.Hour
)

type VaultProposal struct {
	ID           uuid.UUID
	TenantID     uuid.UUID
	DialogID     string
	AgentID      *string
	CollectionID uuid.UUID
	Status       ProposalStatus
	ExpiresAt    time.Time
	CreatedAt    time.Time
}

type VaultDraftOp struct {
	ID            uuid.UUID
	ProposalID    uuid.UUID
	TenantID      uuid.UUID
	CollectionID  uuid.UUID
	DialogID      string
	Path          string
	ToPath        *string
	Op            DraftOpKind
	ContentSHA256 *string
	BlobPath      *string
	SizeBytes     *int64
	MimeType      *string
	ContentFormat *string
	BaseVersionID *uuid.UUID
	Status        DraftOpStatus
	SupersededBy  *uuid.UUID
	CreatedAt     time.Time
}

type DraftOpInput struct {
	Op            DraftOpKind
	Path          string
	ToPath        string
	Content       []byte
	MimeType      string
	ContentFormat string
	BlobPath      string
	ContentSHA256 string
	SizeBytes     int64
	BaseVersionID *uuid.UUID
}

type CreateProposalInput struct {
	TenantID     uuid.UUID
	DialogID     string
	AgentID      string
	CollectionID uuid.UUID
	Ops          []DraftOpInput
}
