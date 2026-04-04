package artifact

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type BackupConfig struct {
	Bucket   string
	Interval time.Duration
}

// RunBackupLoop periodically tars and uploads shard directories to GCS.
// Blocks until ctx is cancelled. A zero-value BackupConfig disables backup.
func RunBackupLoop(ctx context.Context, cfg BackupConfig, reposDir string) {
	if cfg.Bucket == "" {
		slog.Info("GCS backup disabled (no bucket configured)")
		return
	}
	if cfg.Interval <= 0 {
		cfg.Interval = time.Hour
	}
	slog.Info("GCS backup enabled", "bucket", cfg.Bucket, "interval", cfg.Interval)

	ticker := time.NewTicker(cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			if err := runBackup(ctx, cfg.Bucket, reposDir); err != nil {
				slog.Error("backup failed", "error", err)
			}
		case <-ctx.Done():
			return
		}
	}
}

func runBackup(ctx context.Context, bucket, reposDir string) error {
	timestamp := time.Now().UTC().Format("2006-01-02T15-04-05")
	archiveName := fmt.Sprintf("artifact-repos-%s.tar.gz", timestamp)
	archivePath := filepath.Join(os.TempDir(), archiveName)
	defer func() { _ = os.Remove(archivePath) }()

	slog.Info("starting backup", "archive", archiveName)

	tarCmd := exec.CommandContext(ctx, "tar", "czf", archivePath, "-C", reposDir, ".")
	if out, err := tarCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("tar: %w: %s", err, string(out))
	}

	gcsPath := fmt.Sprintf("gs://%s/artifact-backups/%s", bucket, archiveName)
	gsutilCmd := exec.CommandContext(ctx, "gsutil", "-q", "cp", archivePath, gcsPath)
	if out, err := gsutilCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("gsutil: %w: %s", err, string(out))
	}

	slog.Info("backup complete", "destination", gcsPath)
	return nil
}
