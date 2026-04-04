package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Z-Ghostshell/ghost/internal/api"
	"github.com/Z-Ghostshell/ghost/internal/channel"
	"github.com/Z-Ghostshell/ghost/internal/cloudlog"
	"github.com/Z-Ghostshell/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost/internal/control"
	"github.com/Z-Ghostshell/ghost/internal/events"
	ghostotel "github.com/Z-Ghostshell/ghost/internal/otel"
	"github.com/Z-Ghostshell/ghost/internal/scheduler"
	"github.com/Z-Ghostshell/ghost/internal/store/pgstore"
)

var version = "dev"

func main() {
	configPath := flag.String("config", envOr("GHOST_CONFIG", "config/world-config.yaml"), "path to world-config.yaml")
	flag.Parse()

	cfg, err := config.LoadWorldCfg(*configPath)
	if err != nil {
		// Not fatal — fall back to defaults so the binary works without a config file
		slog.Warn("failed to load config, using defaults", "path", *configPath, "error", err)
		cfg = config.DefaultWorldCfg()
	}

	applyEnvOverrides(&cfg)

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

	slog.Info("starting ghost",
		"version", version,
		"config", *configPath,
		"world", cfg.World,
		"addr", cfg.Server.Addr,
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

	var pgStore *pgstore.Store
	if dbURL := os.Getenv("DATABASE_URL"); dbURL != "" {
		pgStore, err = pgstore.New(ctx, dbURL)
		if err != nil {
			slog.Error("failed to connect to database, falling back to file storage", "error", err)
		} else {
			if err := pgStore.Migrate(ctx); err != nil {
				slog.Error("database migration failed", "error", err)
				pgStore.Close()
				pgStore = nil
			} else {
				slog.Info("database connected and migrated")
				defer pgStore.Close()
			}
		}
	}

	cp, err := control.New(ctx, control.Config{
		DataDir:               cfg.Paths.Data,
		WorkspaceDir:          cfg.Paths.Workspace,
		AgentsDir:             cfg.Paths.Agents,
		SkillsDir:             cfg.Paths.Skills,
		SkillsExtra:           cfg.Paths.SkillsExtra,
		TasksDir:              cfg.Paths.Tasks,
		WorldsDir:             cfg.Paths.Worlds,
		SnippetsDir:           cfg.Paths.Snippets,
		BasesDir:              cfg.Paths.Bases,
		World:                 cfg.World,
		Agents:                cfg.Agents,
		Toolboxes:             cfg.Toolboxes,
		WorldState:            cfg.WorldState,
		Syscalls:              cfg.Syscalls,
		ToolCosts:             cfg.ToolCosts,
		ToolPrivileges:        cfg.ToolPrivileges,
		CLIPolicy:             cfg.CLIPolicy,
		SharedChat:            cfg.SharedChat,
		ArtifactReposDir:      os.Getenv("ARTIFACT_REPOS_DIR"),
		PGStore:               pgStore,
		PromptDebugDir:        cfg.Paths.PromptDebug,
		SharedDirs:            parseSharedDirs(os.Getenv("WORKSPACE_SHARED_DIRS")),
		RequireRemoteDevtools: os.Getenv("REQUIRE_REMOTE_DEVTOOLS") == "true",
		SecretsMasterKey:      os.Getenv("SESSION_SECRET"),
	})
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

	if cfg.Channels.Slack.Enabled {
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

	// Start HTTP/WebSocket API before world boot so /healthz and dashboards work while
	// CreateAgent / BootWorld are still running (boot can block for a long time).
	serverDone := make(chan error, 1)
	go func() {
		serverDone <- srv.Run(ctx)
	}()

	if err := cp.BootWorld(); err != nil {
		cancel()
		slog.Error("failed to boot world", "error", err)
		os.Exit(1)
	}

	if err := cp.BootFromStore(ctx); err != nil {
		slog.Error("failed to restore agents from store", "error", err)
	}

	if ss := cp.ScheduleStore(); ss != nil {
		sched := scheduler.New(ss, cp, cp.EventEmitter(), 5*time.Second)
		go func() {
			if err := sched.Run(ctx); err != nil {
				slog.Error("scheduler exited with error", "error", err)
			}
		}()
	}

	if err := <-serverDone; err != nil {
		slog.Error("server exited with error", "error", err)
		os.Exit(1)
	}

	slog.Info("ghost shut down cleanly")
}

// applyEnvOverrides lets environment variables override config file values.
func applyEnvOverrides(cfg *config.WorldCfg) {
	if v := os.Getenv("GHOST_ADDR"); v != "" {
		cfg.Server.Addr = v
	}
	if v := os.Getenv("GHOST_LOG_LEVEL"); v != "" {
		cfg.Server.LogLevel = v
	}
	if v := os.Getenv("GHOST_WORLD"); v != "" {
		cfg.World = v
	}
	if v := os.Getenv("GHOST_DATA_DIR"); v != "" {
		cfg.Paths.Data = v
	}
	if v := os.Getenv("WORKSPACE_DIR"); v != "" {
		cfg.Paths.Workspace = v
	}
	if v := os.Getenv("GHOST_AGENTS_DIR"); v != "" {
		cfg.Paths.Agents = v
	}
	if v := os.Getenv("GHOST_SKILLS_DIR"); v != "" {
		cfg.Paths.Skills = v
	}
	if v := os.Getenv("GHOST_WORLDS_DIR"); v != "" {
		cfg.Paths.Worlds = v
	}
	if v := os.Getenv("GHOST_PROMPT_DEBUG_DIR"); v != "" {
		cfg.Paths.PromptDebug = v
	}
	if v := os.Getenv("SLACK_AGENT_ID"); v != "" {
		cfg.Channels.Slack.AgentID = v
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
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
// Example: "sites-template:/mnt/shared/sites-template,prompts:/mnt/shared/prompts"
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
