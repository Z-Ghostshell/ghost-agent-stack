package retention

import (
	"context"
	"log"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/blob"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

type Service struct {
	Store *store.Store
	Blob  *blob.Store
	Cfg   config.RetentionConfig
}

func New(st *store.Store, b *blob.Store, cfg config.RetentionConfig) *Service {
	return &Service{Store: st, Blob: b, Cfg: cfg}
}

func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(s.Cfg.GCInterval)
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

func (s *Service) tick(ctx context.Context) {
	tenants, err := s.Store.ListActiveTenantIDs(ctx)
	if err != nil {
		log.Printf("[retention] list tenants: %v", err)
		return
	}
	for _, tid := range tenants {
		t, err := s.Store.GetTenant(ctx, tid)
		if err != nil {
			continue
		}
		keep := t.RetentionKeepLastN
		if keep <= 0 {
			keep = s.Cfg.KeepLastNDefault
		}
		victims, err := s.Store.FindRetentionVictims(ctx, tid, keep)
		if err != nil {
			log.Printf("[retention] victims for %s: %v", tid, err)
			continue
		}
		for _, v := range victims {
			if err := s.Store.SoftDeleteVersion(ctx, tid, v.VersionID); err != nil {
				log.Printf("[retention] soft delete %s: %v", v.VersionID, err)
			}
		}
	}
	hard, err := s.Store.FindHardDeleteCandidates(ctx, s.Cfg.GCGrace)
	if err != nil {
		log.Printf("[retention] hard candidates: %v", err)
	} else {
		for _, c := range hard {
			if err := s.Store.HardDeleteVersion(ctx, c.VersionID, c.TenantID, c.SizeBytes); err != nil {
				log.Printf("[retention] hard delete %s: %v", c.VersionID, err)
				continue
			}
			if err := s.Blob.Remove(c.BlobPath); err != nil {
				log.Printf("[retention] remove blob %s: %v", c.BlobPath, err)
			}
		}
	}
	if n, err := s.Store.ExpireProposals(ctx); err != nil {
		log.Printf("[retention] expire proposals: %v", err)
	} else if n > 0 {
		log.Printf("[retention] expired %d draft ops", n)
	}
	if n, err := s.Store.RequeueStuckJobs(ctx, s.Cfg.StuckJobTimeout); err != nil {
		log.Printf("[retention] requeue stuck: %v", err)
	} else if n > 0 {
		log.Printf("[retention] requeued %d stuck jobs", n)
	}
}
