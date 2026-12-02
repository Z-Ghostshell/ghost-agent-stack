package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/cloudlog"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost-artifact/internal/artifact"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger, logShutdown, err := cloudlog.Init(ctx)
	if err != nil {
		slog.Error("failed to initialize cloudlog", "error", err)
		os.Exit(1)
	}
	defer logShutdown()
	slog.SetDefault(logger)

	cfg := artifact.ServerConfig{
		ListenAddr:      envOr("LISTEN_ADDR", ":2369"),
		ReposDir:        envOr("REPOS_DIR", "/mnt/repos"),
		TemplatesDir:    envOr("TEMPLATES_DIR", "/app/templates"),
		ReseedTemplates: envBool("RESEED_TEMPLATES", false),
	}

	srv := artifact.NewServer(cfg)
	if err := srv.Init(); err != nil {
		slog.Error("initialization failed", "error", err)
		os.Exit(1)
	}

	backupCfg := artifact.BackupConfig{
		Bucket:   os.Getenv("GCS_BACKUP_BUCKET"),
		Interval: parseDuration(os.Getenv("GCS_BACKUP_INTERVAL"), time.Hour),
	}
	go artifact.RunBackupLoop(ctx, backupCfg, cfg.ReposDir)

	if err := srv.Run(ctx); err != nil {
		slog.Error("server error", "error", err)
		os.Exit(1)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func parseDuration(s string, fallback time.Duration) time.Duration {
	if s == "" {
		return fallback
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return fallback
	}
	return d
}
