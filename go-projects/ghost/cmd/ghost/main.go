package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/cloudlog"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/api"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/channel"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/control"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/events"
	ghostotel "github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/otel"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store/pgstore"
)

var version = "dev"

func main() {
	worldConfig := flag.String("world-config", "", "path to world YAML (optional; idle if unset and GHOST_CONFIG empty)")
	legacyConfig := flag.String("config", "", "deprecated: alias for --world-config")
	flag.Parse()

	configPath := strings.TrimSpace(*worldConfig)
	if *legacyConfig != "" {
		if configPath != "" {
			slog.Error("cannot use both --world-config and --config")
			os.Exit(1)
		}
		configPath = strings.TrimSpace(*legacyConfig)
	}
	if configPath == "" {
		configPath = strings.TrimSpace(os.Getenv("GHOST_CONFIG"))
	}

	var cfg config.WorldCfg
	if configPath == "" {
		cfg = config.IdleWorldCfg()
	} else {
		var err error
		cfg, err = config.LoadWorldCfg(configPath)
		if err != nil {
			slog.Error("failed to load world config", "path", configPath, "error", err)
			os.Exit(1)
		}
	}

	config.ApplyEnvOverrides(&cfg)
	config.ApplyWorldIDStoragePaths(&cfg)

	level := parseLogLevel(cfg.Server.LogLevel)

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger, logShutdown, err := cloudlog.Init(ctx, cloudlog.WithLevel(level))
	if err != nil {
		slog.Error("failed to initialize cloudlog", "error", err)
		os.Exit(1)
	}
	defer logShutdown()
	slog.SetDefault(logger)

	logCfgPath := configPath
	if logCfgPath == "" {
		logCfgPath = "(idle)"
	}
	slog.Info("starting ghost",
		"version", version,
		"config", logCfgPath,
		"world", cfg.World,
		"world_id", cfg.WorldID,
		"addr", cfg.Server.Addr,
		"data_dir", cfg.Paths.Data,
		"workspace", cfg.Paths.Workspace,
	)

	otelShutdown, err := ghostotel.Init(ctx, version)
	if err != nil {
		slog.Error("failed to initialize opentelemetry", "error", err)
		os.Exit(1)
	}
	defer func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutCancel()
		if err := otelShutdown(shutCtx); err != nil {
			slog.Error("otel shutdown error", "error", err)
		}
	}()

	dbURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dbURL == "" {
		slog.Error("DATABASE_URL is required: PostgreSQL is mandatory (file-only / DB-less mode is removed)")
		os.Exit(1)
	}
	pgStore, err := pgstore.New(ctx, dbURL)
	if err != nil {
		slog.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	if err := pgStore.Migrate(ctx); err != nil {
		slog.Error("database migration failed", "error", err)
		pgStore.Close()
		os.Exit(1)
	}
	slog.Info("database connected and migrated")
	defer pgStore.Close()

	if err := control.ApplyGlobalGhostEnvOverlay(ctx, pgStore.DevtoolsSecrets, os.Getenv("SESSION_SECRET"), control.ParseSessionSecretPrevious(os.Getenv("SESSION_SECRET_PREVIOUS"))); err != nil {
		slog.Warn("ghost process env overlay failed", "error", err)
	}

	sessionSecret := os.Getenv("SESSION_SECRET")
	sessionSecretPrevious := control.ParseSessionSecretPrevious(os.Getenv("SESSION_SECRET_PREVIOUS"))
	cp, err := control.New(ctx, control.ConfigFromWorldCfg(
		&cfg,
		pgStore,
		parseSharedDirs(os.Getenv("WORKSPACE_SHARED_DIRS")),
		os.Getenv("REQUIRE_REMOTE_DEVTOOLS") == "true",
		sessionSecret,
		sessionSecretPrevious,
	))
	if err != nil {
		slog.Error("failed to initialize control plane", "error", err)
		os.Exit(1)
	}

	switch os.Getenv("GIS_EVENT_PUBLISHER") {
	case "nats":
		natsURL := os.Getenv("GIS_NATS_URL")
		if natsURL == "" {
			natsURL = "nats://localhost:4222"
		}
		pub, err := events.NewNATSPublisher(ctx, events.NATSConfig{
			URL:    natsURL,
			Stream: os.Getenv("GIS_NATS_STREAM"),
		})
		if err != nil {
			slog.Error("failed to connect NATS publisher", "error", err)
		} else {
			cp.SetEventPublisher(pub)
			defer func() { _ = pub.Close() }()
		}
	case "pubsub":
		project := os.Getenv("GIS_PUBSUB_PROJECT")
		topic := os.Getenv("GIS_PUBSUB_TOPIC")
		if project == "" || topic == "" {
			slog.Error("GIS_EVENT_PUBLISHER=pubsub requires GIS_PUBSUB_PROJECT and GIS_PUBSUB_TOPIC")
		} else {
			pub, err := events.NewPubSubPublisher(ctx, events.PubSubConfig{
				ProjectID: project,
				TopicID:   topic,
			})
			if err != nil {
				slog.Error("failed to connect Google Pub/Sub publisher", "error", err)
			} else {
				cp.SetEventPublisher(pub)
				defer func() { _ = pub.Close() }()
			}
		}
	}

	var sessionCfg *api.SessionConfig
	if secret := os.Getenv("SESSION_SECRET"); secret != "" {
		ttl := 30 * time.Minute
		if v := os.Getenv("SESSION_TTL_SECONDS"); v != "" {
			if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
				ttl = time.Duration(secs) * time.Second
			}
		}
		sessionCfg = &api.SessionConfig{Secret: secret, TTL: ttl}
		slog.Info("session auth enabled", "ttl", ttl)
	}

	shutdownTimeout := time.Duration(cfg.Server.ShutdownTimeout) * time.Second
	adminGW := parseAdminGatewayConfig()
	if adminGW != nil && adminGW.APIKey != "" {
		slog.Info("GIS admin API key protection enabled for /api/*")
	}
	if adminGW != nil && len(adminGW.CORSOrigins) > 0 {
		slog.Info("GIS admin CORS origins configured", "count", len(adminGW.CORSOrigins))
	}
	srv := api.NewServer(cfg.Server.Addr, cp, shutdownTimeout, sessionCfg, adminGW)
	srv.SetBaseContext(ctx)

	if cfg.Channels.Slack.Enabled && cfg.World != "" && cfg.Paths.Worlds != "" {
		botToken := os.Getenv("SLACK_API_KEY")
		appToken := os.Getenv("SLACK_BOT_APP_TOKEN")
		if botToken == "" || appToken == "" {
			slog.Warn("slack channel enabled but SLACK_API_KEY or SLACK_BOT_APP_TOKEN missing, skipping")
		} else {
			slackCh := channel.NewSlackChannel(channel.SlackConfig{
				BotToken: botToken,
				AppToken: appToken,
				AgentID:  cfg.Channels.Slack.AgentID,
			}, cp)
			srv.RegisterChannel(slackCh)
			slog.Info("slack channel registered", "agent_id", cfg.Channels.Slack.AgentID)
		}
	}

	serverDone := make(chan error, 1)
	go func() {
		serverDone <- srv.Run(ctx)
	}()

	bootWorld := cfg.World != "" && cfg.Paths.Worlds != ""
	if bootWorld {
		if err := cp.BootWorld(); err != nil {
			cancel()
			slog.Error("failed to boot world", "error", err)
			os.Exit(1)
		}

		if err := cp.BootFromStore(ctx); err != nil {
			slog.Error("failed to restore agents from store", "error", err)
		}

		cp.StartScheduler(ctx)

		rel := ""
		if configPath != "" {
			rel = filepath.Base(configPath)
		}
		cp.MarkWorldRuntimeAfterBoot(rel, cfg.World)
	}

	if err := <-serverDone; err != nil {
		slog.Error("server exited with error", "error", err)
		os.Exit(1)
	}

	slog.Info("ghost shut down cleanly")
}

func parseLogLevel(s string) slog.Level {
	switch s {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// parseSharedDirs parses a comma-separated list of "name:path" pairs into a map.
func parseSharedDirs(raw string) map[string]string {
	if raw == "" {
		return nil
	}
	dirs := make(map[string]string)
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		parts := strings.SplitN(entry, ":", 2)
		if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
			dirs[parts[0]] = parts[1]
		}
	}
	if len(dirs) == 0 {
		return nil
	}
	return dirs
}

// parseAdminGatewayConfig reads LOCAL_GHOST_SERVER_ADMIN_KEY (or GIS_ADMIN_API_KEY) and GIS_ADMIN_CORS_ORIGINS for browser dashboard access.
func parseAdminGatewayConfig() *api.AdminGatewayConfig {
	key := strings.TrimSpace(os.Getenv("LOCAL_GHOST_SERVER_ADMIN_KEY"))
	if key == "" {
		key = strings.TrimSpace(os.Getenv("GIS_ADMIN_API_KEY"))
	}
	corsRaw := os.Getenv("GIS_ADMIN_CORS_ORIGINS")
	var origins []string
	if corsRaw != "" {
		for _, p := range strings.Split(corsRaw, ",") {
			if t := strings.TrimSpace(p); t != "" {
				origins = append(origins, t)
			}
		}
	}
	if key == "" && len(origins) == 0 {
		return nil
	}
	return &api.AdminGatewayConfig{APIKey: key, CORSOrigins: origins}
}
