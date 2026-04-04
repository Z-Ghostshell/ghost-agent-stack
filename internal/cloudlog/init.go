package cloudlog

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"time"

	"cloud.google.com/go/logging"
)

const defaultCloudInitTimeout = 15 * time.Second

type options struct {
	level            slog.Leveler
	logName          string
	cloudInitTimeout time.Duration
	defaultAttrs     []slog.Attr
	labels           map[string]string
}

// Option configures the logger returned by Init.
type Option func(*options)

// WithLevel overrides the default log level (slog.LevelInfo).
func WithLevel(level slog.Leveler) Option {
	return func(o *options) { o.level = level }
}

// WithLogName sets the Cloud Logging log name (default "go").
func WithLogName(name string) Option {
	return func(o *options) { o.logName = name }
}

// WithCloudInitTimeout overrides the timeout for cloud client creation
// (default 15 s). Set to 0 to wait indefinitely.
func WithCloudInitTimeout(d time.Duration) Option {
	return func(o *options) { o.cloudInitTimeout = d }
}

// WithDefaultAttrs adds persistent attributes that appear on every log record.
// Attrs set here override env-var defaults (LOG_SERVICE_NAME, LOG_CONTAINER_NAME)
// when they share the same key.
func WithDefaultAttrs(attrs ...slog.Attr) Option {
	return func(o *options) { o.defaultAttrs = append(o.defaultAttrs, attrs...) }
}

// Init creates an slog.Logger that always writes JSON to stdout.
//
// When ENABLE_CLOUD_LOG is "true" / "1" / "yes", it additionally attaches a
// GCP Cloud Logging handler so every record is written to both stdout and
// Cloud Logging. If the cloud client cannot be created, Init logs a warning
// and returns a stdout-only logger (never returns a nil logger).
//
// NOTE: In non-GCE environments (local Docker, CI, etc.) set
// GCE_METADATA_HOST=localhost:1 to avoid a multi-second stall caused by the
// GCP client library probing the GCE metadata server (169.254.169.254).
//
// Environment variables:
//   - ENABLE_CLOUD_LOG: enable Cloud Logging
//   - GOOGLE_CLOUD_PROJECT: required when cloud logging is enabled
//   - GOOGLE_APPLICATION_CREDENTIALS: SA key path (standard GCP ADC)
//   - CLOUD_LOG_INIT_TIMEOUT: override the default 15 s deadline (Go duration)
//   - GCE_METADATA_HOST: set to "localhost:1" outside GCE to skip metadata probe
//   - LOG_SERVICE_NAME: added as "service" attr on every record (and Cloud Logging label)
//   - LOG_CONTAINER_NAME: added as "container" attr on every record (and Cloud Logging label)
//
// The returned shutdown function flushes and closes the Cloud Logging client.
// Call it with defer in main(). When cloud logging is disabled or failed to
// initialise, shutdown is a no-op.
func Init(ctx context.Context, opts ...Option) (*slog.Logger, func(), error) {
	o := &options{
		level:            slog.LevelInfo,
		logName:          "go",
		cloudInitTimeout: defaultCloudInitTimeout,
		labels:           make(map[string]string),
	}
	for _, fn := range opts {
		fn(o)
	}

	if envTimeout := os.Getenv("CLOUD_LOG_INIT_TIMEOUT"); envTimeout != "" {
		if d, err := time.ParseDuration(envTimeout); err == nil && d > 0 {
			o.cloudInitTimeout = d
		}
	}

	// Env-var driven defaults are prepended so WithDefaultAttrs options win on
	// duplicate keys (slog uses last-writer-wins for attrs with the same key).
	var envAttrs []slog.Attr
	if v := os.Getenv("LOG_SERVICE_NAME"); v != "" {
		envAttrs = append(envAttrs, slog.String("service", v))
		o.labels["service"] = v
	}
	if v := os.Getenv("LOG_CONTAINER_NAME"); v != "" {
		envAttrs = append(envAttrs, slog.String("container", v))
		o.labels["container"] = v
	}
	o.defaultAttrs = append(envAttrs, o.defaultAttrs...)

	// Auto-compose logName from env vars when still at the default "go".
	// With service set: "{service}.{container}" e.g. "gis.ghost"
	// Without service: keeps "go" prefix, e.g. "go" or "go.ghost"
	if o.logName == "go" {
		if svc := o.labels["service"]; svc != "" {
			o.logName = svc
			if ctr := o.labels["container"]; ctr != "" {
				o.logName += "." + ctr
			}
		} else if ctr := o.labels["container"]; ctr != "" {
			o.logName += "." + ctr
		}
	}

	withDefaults := func(l *slog.Logger) *slog.Logger {
		if len(o.defaultAttrs) == 0 {
			return l
		}
		args := make([]any, 0, len(o.defaultAttrs))
		for _, a := range o.defaultAttrs {
			args = append(args, a)
		}
		return l.With(args...)
	}

	stdoutHandler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: o.level})
	stdoutLogger := slog.New(stdoutHandler)
	noop := func() {}

	enabled := strings.ToLower(os.Getenv("ENABLE_CLOUD_LOG"))
	if enabled != "true" && enabled != "1" && enabled != "yes" {
		stdoutLogger.Info("cloudlog: cloud logging disabled, writing to stdout only")
		return withDefaults(stdoutLogger), noop, nil
	}

	projectID := os.Getenv("GOOGLE_CLOUD_PROJECT")
	if projectID == "" {
		stdoutLogger.Warn("cloudlog: ENABLE_CLOUD_LOG is set but GOOGLE_CLOUD_PROJECT is empty, falling back to stdout only")
		return withDefaults(stdoutLogger), noop, nil
	}

	credPath := os.Getenv("GOOGLE_APPLICATION_CREDENTIALS")
	stdoutLogger.Info("cloudlog: initializing GCP Cloud Logging",
		"project", projectID,
		"logName", o.logName,
		"credentials", credPath,
	)

	initCtx := ctx
	if o.cloudInitTimeout > 0 {
		var cancel context.CancelFunc
		initCtx, cancel = context.WithTimeout(ctx, o.cloudInitTimeout)
		defer cancel()
	}

	client, err := logging.NewClient(initCtx, projectID)
	if err != nil {
		stdoutLogger.Warn("cloudlog: failed to create cloud logging client, falling back to stdout only",
			"project", projectID, "error", err,
		)
		return withDefaults(stdoutLogger), noop, nil
	}

	cloudHandler := NewCloudHandler(client.Logger(o.logName), o.level, o.labels)
	logger := slog.New(NewMultiHandler(stdoutHandler, cloudHandler))

	logger.Info("cloudlog: GCP Cloud Logging enabled", "project", projectID, "logName", o.logName)

	shutdown := func() {
		if err := client.Close(); err != nil {
			slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("cloudlog: flush failed", "error", err)
		}
	}

	return withDefaults(logger), shutdown, nil
}
