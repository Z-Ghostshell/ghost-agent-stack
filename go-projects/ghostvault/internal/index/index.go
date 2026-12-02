package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/blob"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/chunker"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/embed"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/extract"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/format"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

type Indexer struct {
	Store     *store.Store
	Blob      *blob.Store
	Extract   *extract.Registry
	Embed     *embed.Runtime
	ChunkCfg  config.ChunkerConfig
	EmbedCfg  config.EmbeddingConfig
	WorkerCfg config.WorkerConfig

	mu      sync.Mutex
	waiters map[uuid.UUID][]chan struct{}
}

func New(st *store.Store, b *blob.Store, ex *extract.Registry, em *embed.Runtime, cc config.ChunkerConfig, ec config.EmbeddingConfig, wc config.WorkerConfig) *Indexer {
	return &Indexer{
		Store:     st,
		Blob:      b,
		Extract:   ex,
		Embed:     em,
		ChunkCfg:  cc,
		EmbedCfg:  ec,
		WorkerCfg: wc,
		waiters:   map[uuid.UUID][]chan struct{}{},
	}
}

// IndexVersion runs the synchronous extract+chunk+embed pipeline for a single version.
func (i *Indexer) IndexVersion(ctx context.Context, versionID uuid.UUID) error {
	v, err := i.getVersion(ctx, versionID)
	if err != nil {
		return err
	}
	if v.DeletedAt != nil {
		return nil
	}
	if v.IsEncrypted {
		_ = i.Store.DeleteChunksForVersion(ctx, versionID)
		if err := i.Store.UpdateVersionStatus(ctx, versionID, store.VersionReady, nil); err != nil {
			return err
		}
		i.signal(versionID)
		return nil
	}

	data, err := i.Blob.Read(v.BlobPath)
	if err != nil {
		return i.fail(ctx, versionID, fmt.Errorf("read blob: %w", err))
	}
	// Binary files are stored but never indexed: no extraction, chunks, embeddings,
	// or full-text. Sniff the bytes as well as trusting content_format so that
	// versions stored before this fix (still marked "plain") recover on reindex
	// instead of failing on the NUL byte in to_tsvector.
	if format.ContentFormat(v.ContentFormat) == format.FormatBinary || format.IsBinary(data) {
		if err := i.Store.DeleteChunksForVersion(ctx, versionID); err != nil {
			return i.fail(ctx, versionID, err)
		}
		if err := i.Store.UpdateVersionStatus(ctx, versionID, store.VersionReady, nil); err != nil {
			return err
		}
		i.signal(versionID)
		return nil
	}
	res, err := i.Extract.ExtractWithContext(ctx, data, v.MimeType)
	if err != nil {
		return i.fail(ctx, versionID, fmt.Errorf("extract: %w", err))
	}
	if res.Stats != nil {
		_ = i.Store.MergeVersionMetadata(ctx, versionID, map[string]any{
			"extract": map[string]any{
				"engine":    res.Stats.Engine,
				"pages":     res.Stats.Pages,
				"ocr_pages": res.Stats.OCRPages,
				"chars":     res.Stats.Chars,
			},
		})
	}
	collectionID := getCollectionIDForDocument(ctx, i.Store, v.DocumentID)
	var col *store.Collection
	if collectionID != uuid.Nil {
		var err error
		col, err = i.Store.GetCollection(ctx, v.TenantID, collectionID)
		if err != nil {
			return i.fail(ctx, versionID, fmt.Errorf("collection: %w", err))
		}
	}
	chunkOpts := chunker.Options{
		Size:          i.ChunkCfg.Size,
		Overlap:       i.ChunkCfg.Overlap,
		MarkdownAware: false,
		MaxBytes:      i.ChunkCfg.MaxChunkBytes,
	}
	embedModel := i.EmbedCfg.Model
	colMarkdownAware := i.ChunkCfg.MarkdownAware
	if col != nil {
		chunkOpts.Size = col.ChunkSize
		chunkOpts.Overlap = col.ChunkOverlap
		chunkOpts.MaxBytes = col.MaxChunkBytes
		colMarkdownAware = col.MarkdownAware
		embedModel = col.EmbeddingModel
	}
	if format.SelectSplitMode(format.ContentFormat(v.ContentFormat), colMarkdownAware) == format.SplitMarkdownAware {
		chunkOpts.MarkdownAware = true
	}
	lang := format.ChunkLanguage(format.ContentFormat(v.ContentFormat), res.Language)
	chunks := chunker.Chunk(res.Text, chunkOpts, lang)
	if len(chunks) == 0 {
		if err := i.Store.DeleteChunksForVersion(ctx, versionID); err != nil {
			return i.fail(ctx, versionID, err)
		}
		if err := i.Store.UpdateVersionStatus(ctx, versionID, store.VersionReady, nil); err != nil {
			return err
		}
		i.signal(versionID)
		return nil
	}

	if err := i.Store.DeleteChunksForVersion(ctx, versionID); err != nil {
		return i.fail(ctx, versionID, err)
	}

	cf := format.ContentFormat(v.ContentFormat)
	if !format.Embeddable(cf) {
		rows := make([]store.ChunkTextInsert, len(chunks))
		for k, c := range chunks {
			rows[k] = store.ChunkTextInsert{Ord: c.Ord, Text: c.Text}
		}
		if err := i.Store.InsertChunksTextOnly(ctx, v.TenantID, collectionID, versionID, rows); err != nil {
			return i.fail(ctx, versionID, fmt.Errorf("insert chunks: %w", err))
		}
		if err := i.Store.UpdateVersionStatus(ctx, versionID, store.VersionReady, nil); err != nil {
			return err
		}
		i.signal(versionID)
		return nil
	}

	texts := make([]string, len(chunks))
	for k, c := range chunks {
		texts[k] = c.Text
	}
	if i.Embed == nil {
		return i.fail(ctx, versionID, errors.New("no embedding provider"))
	}
	embeds, err := i.Embed.Embed(ctx, embedModel, texts)
	if err != nil {
		return i.fail(ctx, versionID, fmt.Errorf("embed: %w", err))
	}
	if len(embeds) != len(chunks) {
		return i.fail(ctx, versionID, fmt.Errorf("embedding count mismatch: %d vs %d", len(embeds), len(chunks)))
	}
	rows := make([]store.ChunkInsert, len(chunks))
	for k, c := range chunks {
		rows[k] = store.ChunkInsert{Ord: c.Ord, Text: c.Text, Embedding: embeds[k]}
	}

	if err := i.Store.InsertChunks(ctx, v.TenantID, collectionID, versionID, embedModel, rows); err != nil {
		return i.fail(ctx, versionID, fmt.Errorf("insert chunks: %w", err))
	}
	if err := i.Store.UpdateVersionStatus(ctx, versionID, store.VersionReady, nil); err != nil {
		return err
	}
	i.signal(versionID)
	return nil
}

func (i *Indexer) fail(ctx context.Context, versionID uuid.UUID, err error) error {
	msg := err.Error()
	_ = i.Store.UpdateVersionStatus(ctx, versionID, store.VersionFailed, &msg)
	i.signal(versionID)
	return err
}

func (i *Indexer) getVersion(ctx context.Context, versionID uuid.UUID) (*store.DocumentVersion, error) {
	row, err := i.Store.Pool.Query(ctx, `
		SELECT v.id, v.document_id, v.tenant_id, v.content_sha256, v.size_bytes, v.mime_type, v.content_format, v.blob_path, v.metadata, v.is_encrypted, v.status, v.error, v.indexed_at, v.created_by, v.created_at, v.deleted_at
		FROM document_versions v WHERE v.id = $1
	`, versionID)
	if err != nil {
		return nil, err
	}
	defer row.Close()
	if !row.Next() {
		return nil, store.ErrNotFound
	}
	v := &store.DocumentVersion{}
	var mdJSON []byte
	if err := row.Scan(&v.ID, &v.DocumentID, &v.TenantID, &v.ContentSHA256, &v.SizeBytes, &v.MimeType, &v.ContentFormat, &v.BlobPath, &mdJSON, &v.IsEncrypted, &v.Status, &v.Error, &v.IndexedAt, &v.CreatedBy, &v.CreatedAt, &v.DeletedAt); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(mdJSON, &v.Metadata)
	return v, nil
}

func getCollectionIDForDocument(ctx context.Context, st *store.Store, docID uuid.UUID) uuid.UUID {
	var cid uuid.UUID
	_ = st.Pool.QueryRow(ctx, `SELECT collection_id FROM documents WHERE id=$1`, docID).Scan(&cid)
	return cid
}

// Wait blocks until version reaches ready/failed, the timeout elapses, or ctx is done.
func (i *Indexer) Wait(ctx context.Context, versionID uuid.UUID, timeout time.Duration) (store.VersionStatus, error) {
	if v, err := i.getVersion(ctx, versionID); err == nil {
		if v.Status == store.VersionReady || v.Status == store.VersionFailed {
			return v.Status, nil
		}
	}
	ch := make(chan struct{}, 1)
	i.mu.Lock()
	i.waiters[versionID] = append(i.waiters[versionID], ch)
	i.mu.Unlock()
	defer i.unregister(versionID, ch)

	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-t.C:
		return "", context.DeadlineExceeded
	case <-ch:
	}
	v, err := i.getVersion(ctx, versionID)
	if err != nil {
		return "", err
	}
	return v.Status, nil
}

func (i *Indexer) signal(versionID uuid.UUID) {
	i.mu.Lock()
	chs := i.waiters[versionID]
	delete(i.waiters, versionID)
	i.mu.Unlock()
	for _, ch := range chs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (i *Indexer) unregister(versionID uuid.UUID, ch chan struct{}) {
	i.mu.Lock()
	defer i.mu.Unlock()
	chs := i.waiters[versionID]
	out := chs[:0]
	for _, c := range chs {
		if c != ch {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		delete(i.waiters, versionID)
	} else {
		i.waiters[versionID] = out
	}
}

// RunWorkers starts N worker goroutines consuming index_jobs.
// They exit when ctx is canceled.
func (i *Indexer) RunWorkers(ctx context.Context, workerID string) {
	for k := 0; k < i.WorkerCfg.Concurrency; k++ {
		go i.workerLoop(ctx, fmt.Sprintf("%s-%d", workerID, k))
	}
}

func (i *Indexer) workerLoop(ctx context.Context, id string) {
	tick := time.NewTicker(i.WorkerCfg.PollPeriod)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		i.drain(ctx, id)
	}
}

func (i *Indexer) drain(ctx context.Context, id string) {
	for {
		j, err := i.Store.ClaimJob(ctx, id)
		if err != nil {
			log.Printf("[worker %s] claim error: %v", id, err)
			return
		}
		if j == nil {
			return
		}
		if err := i.IndexVersion(ctx, j.VersionID); err != nil {
			attempts := j.Attempts + 1
			backoff := time.Duration(attempts*attempts) * 5 * time.Second
			log.Printf("[worker %s] job %s failed (attempt %d): %v", id, j.ID, attempts, err)
			_ = i.Store.MarkJobFailed(ctx, j.ID, err.Error(), attempts, i.WorkerCfg.MaxAttempts, backoff)
			continue
		}
		_ = i.Store.MarkJobDone(ctx, j.ID)
	}
}
