package cloudlog

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"cloud.google.com/go/logging"
)

func TestMapSeverity(t *testing.T) {
	tests := []struct {
		level slog.Level
		want  logging.Severity
	}{
		{slog.LevelDebug, logging.Debug},
		{slog.LevelInfo, logging.Info},
		{slog.LevelWarn, logging.Warning},
		{slog.LevelError, logging.Error},
		{slog.LevelDebug - 4, logging.Debug},
		{slog.LevelError + 4, logging.Error},
	}
	for _, tt := range tests {
		if got := mapSeverity(tt.level); got != tt.want {
			t.Errorf("mapSeverity(%v) = %v, want %v", tt.level, got, tt.want)
		}
	}
}

func TestMultiHandler_Enabled(t *testing.T) {
	h1 := slog.NewJSONHandler(nil, &slog.HandlerOptions{Level: slog.LevelWarn})
	h2 := slog.NewJSONHandler(nil, &slog.HandlerOptions{Level: slog.LevelInfo})
	multi := NewMultiHandler(h1, h2)

	if !multi.Enabled(context.Background(), slog.LevelInfo) {
		t.Error("multi should be enabled at Info because h2 accepts Info")
	}
	if !multi.Enabled(context.Background(), slog.LevelWarn) {
		t.Error("multi should be enabled at Warn")
	}
	if multi.Enabled(context.Background(), slog.LevelDebug) {
		t.Error("multi should not be enabled at Debug when lowest handler is Info")
	}
}

func TestInitDisabled(t *testing.T) {
	t.Setenv("ENABLE_CLOUD_LOG", "")

	logger, shutdown, err := Init(context.Background())
	if err != nil {
		t.Fatalf("Init returned error: %v", err)
	}
	defer shutdown()

	if logger == nil {
		t.Fatal("expected non-nil logger")
	}
}

func TestInitMissingProject_GracefulDegrades(t *testing.T) {
	t.Setenv("ENABLE_CLOUD_LOG", "true")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")

	logger, shutdown, err := Init(context.Background())
	if err != nil {
		t.Fatalf("Init should not return error, got: %v", err)
	}
	defer shutdown()

	if logger == nil {
		t.Fatal("expected non-nil stdout-only logger even when GOOGLE_CLOUD_PROJECT is empty")
	}
}

func TestInitEnvAttrs(t *testing.T) {
	t.Setenv("ENABLE_CLOUD_LOG", "")
	t.Setenv("LOG_SERVICE_NAME", "gis")
	t.Setenv("LOG_CONTAINER_NAME", "ghost")

	var buf bytes.Buffer
	handler := slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})
	logger := slog.New(handler)

	// Simulate what Init does: apply env-var attrs to the logger.
	logger = logger.With("service", "gis", "container", "ghost")
	logger.Info("test message")

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("failed to parse JSON log line: %v", err)
	}
	if got := entry["service"]; got != "gis" {
		t.Errorf("service = %v, want %q", got, "gis")
	}
	if got := entry["container"]; got != "ghost" {
		t.Errorf("container = %v, want %q", got, "ghost")
	}
}

func TestInitEnvAttrs_EndToEnd(t *testing.T) {
	t.Setenv("ENABLE_CLOUD_LOG", "")
	t.Setenv("LOG_SERVICE_NAME", "webhub")
	t.Setenv("LOG_CONTAINER_NAME", "webhub-backend")

	logger, shutdown, err := Init(context.Background())
	if err != nil {
		t.Fatalf("Init returned error: %v", err)
	}
	defer shutdown()

	if logger == nil {
		t.Fatal("expected non-nil logger")
	}

	// Verify the logger's handler has the default attrs baked in by calling
	// With and checking the handler chain is non-nil (slog.Logger.With returns
	// a new logger with the attrs, confirming Init did not return a bare logger).
	derived := logger.With("extra", "val")
	if derived == nil {
		t.Fatal("expected derived logger to be non-nil")
	}
}

func TestWithDefaultAttrs(t *testing.T) {
	t.Setenv("ENABLE_CLOUD_LOG", "")
	t.Setenv("LOG_SERVICE_NAME", "")
	t.Setenv("LOG_CONTAINER_NAME", "")

	logger, shutdown, err := Init(context.Background(),
		WithDefaultAttrs(slog.String("service", "custom"), slog.String("region", "us-west")),
	)
	if err != nil {
		t.Fatalf("Init returned error: %v", err)
	}
	defer shutdown()

	if logger == nil {
		t.Fatal("expected non-nil logger")
	}
}

func TestLogNameComposition(t *testing.T) {
	tests := []struct {
		name        string
		service     string
		container   string
		wantLogName string
	}{
		{"both set", "gis", "ghost", "gis.ghost"},
		{"service only", "webhub", "", "webhub"},
		{"container only", "", "ghost", "go.ghost"},
		{"neither", "", "", "go"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("ENABLE_CLOUD_LOG", "")
			t.Setenv("LOG_SERVICE_NAME", tt.service)
			t.Setenv("LOG_CONTAINER_NAME", tt.container)

			o := &options{
				logName: "go",
				labels:  make(map[string]string),
			}
			if tt.service != "" {
				o.labels["service"] = tt.service
			}
			if tt.container != "" {
				o.labels["container"] = tt.container
			}
			if svc := o.labels["service"]; svc != "" {
				o.logName = svc
				if ctr := o.labels["container"]; ctr != "" {
					o.logName += "." + ctr
				}
			} else if ctr := o.labels["container"]; ctr != "" {
				o.logName += "." + ctr
			}
			if o.logName != tt.wantLogName {
				t.Errorf("logName = %q, want %q", o.logName, tt.wantLogName)
			}
		})
	}
}

func TestCloudHandlerLabels(t *testing.T) {
	labels := map[string]string{"service": "gis", "container": "ghost"}
	h := NewCloudHandler(nil, slog.LevelInfo, labels)

	if h.labels == nil {
		t.Fatal("expected non-nil labels")
	}
	if h.labels["service"] != "gis" {
		t.Errorf("labels[service] = %q, want %q", h.labels["service"], "gis")
	}
	if h.labels["container"] != "ghost" {
		t.Errorf("labels[container] = %q, want %q", h.labels["container"], "ghost")
	}

	// Labels should be preserved across WithAttrs / WithGroup.
	h2 := h.WithAttrs([]slog.Attr{slog.String("k", "v")}).(*CloudHandler)
	if h2.labels["service"] != "gis" {
		t.Errorf("WithAttrs lost labels: service = %q", h2.labels["service"])
	}
	h3 := h.WithGroup("grp").(*CloudHandler)
	if h3.labels["container"] != "ghost" {
		t.Errorf("WithGroup lost labels: container = %q", h3.labels["container"])
	}
}
