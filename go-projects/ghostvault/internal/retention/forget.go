package retention

import (
	"context"
	"log/slog"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/blob"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

// ForgetService runs a periodic worker that hard-deletes documents whose
// expires_at has passed. It is a sibling of the version-retention GC ticker
// in retention.go and uses the same store/blob plumbing. There is no API
// surface for forget: collections opt in via forget_policy on create.
type ForgetService struct {
	Store *store.Store
	Blob  *blob.Store
	Cfg   config.RetentionConfig
}

func NewForget(st *store.Store, b *blob.Store, cfg config.RetentionConfig) *ForgetService {
	return &ForgetService{Store: st, Blob: b, Cfg: cfg}
}

func (s *ForgetService) Run(ctx context.Context) {
	interval := s.Cfg.ForgetTickInterval
	if interval <= 0 {
		interval = time.Hour
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	s.tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.tick(ctx)
		}
	}
}

// ForceTick runs a single forget pass synchronously. Intended for tests and
// admin-triggered runs; the main loop uses tick via Run.
func (s *ForgetService) ForceTick(ctx context.Context) { s.tick(ctx) }

func (s *ForgetService) tick(ctx context.Context) {
	const batch = 200
	for {
		expired, err := s.Store.FindExpiredDocuments(ctx, batch)
		if err != nil {
			slog.Error("forget find expired", "err", err)
			return
		}
		if len(expired) == 0 {
			return
		}
		for _, doc := range expired {
			var live int64
			for _, v := range doc.Versions {
				live += v.SizeBytes
			}
			if err := s.Store.HardDeleteDocument(ctx, doc.DocumentID, doc.TenantID, live); err != nil {
				slog.Error("forget hard delete", "document_id", doc.DocumentID, "err", err)
				continue
			}
			for _, v := range doc.Versions {
				if v.BlobPath == "" {
					continue
				}
				if err := s.Blob.Remove(v.BlobPath); err != nil {
					slog.Error("forget remove blob", "blob_path", v.BlobPath, "err", err)
				}
			}
			tid := doc.TenantID
			s.Store.AuditEvent(ctx, &tid, nil, "forget.document", doc.Path, map[string]any{
				"document_id":     doc.DocumentID,
				"versions":        len(doc.Versions),
				"bytes_reclaimed": live,
			})
		}
		if len(expired) < batch {
			return
		}
	}
}
