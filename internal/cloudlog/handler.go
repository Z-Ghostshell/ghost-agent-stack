package cloudlog

import (
	"context"
	"log/slog"
	"time"

	"cloud.google.com/go/logging"
)

// CloudHandler implements slog.Handler by forwarding records to GCP Cloud Logging.
type CloudHandler struct {
	logger *logging.Logger
	level  slog.Leveler
	attrs  []slog.Attr
	groups []string
	labels map[string]string
}

// NewCloudHandler creates a handler that sends slog records to the given
// Cloud Logging logger. Only records at or above level are forwarded.
// Labels are attached to every Cloud Logging entry for GCP Logs Explorer filtering.
func NewCloudHandler(logger *logging.Logger, level slog.Leveler, labels map[string]string) *CloudHandler {
	return &CloudHandler{logger: logger, level: level, labels: labels}
}

func (h *CloudHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level.Level()
}

func (h *CloudHandler) Handle(_ context.Context, r slog.Record) error {
	payload := make(map[string]any, r.NumAttrs()+len(h.attrs)+1)
	payload["message"] = r.Message

	for _, a := range h.attrs {
		addAttr(payload, h.groups, a)
	}
	r.Attrs(func(a slog.Attr) bool {
		addAttr(payload, h.groups, a)
		return true
	})

	ts := r.Time
	if ts.IsZero() {
		ts = time.Now()
	}

	h.logger.Log(logging.Entry{
		Severity:  mapSeverity(r.Level),
		Payload:   payload,
		Timestamp: ts,
		Labels:    h.labels,
	})
	return nil
}

func (h *CloudHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	newAttrs := make([]slog.Attr, len(h.attrs), len(h.attrs)+len(attrs))
	copy(newAttrs, h.attrs)
	newAttrs = append(newAttrs, attrs...)
	return &CloudHandler{
		logger: h.logger,
		level:  h.level,
		attrs:  newAttrs,
		groups: h.groups,
		labels: h.labels,
	}
}

func (h *CloudHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	newGroups := make([]string, len(h.groups), len(h.groups)+1)
	copy(newGroups, h.groups)
	newGroups = append(newGroups, name)
	return &CloudHandler{
		logger: h.logger,
		level:  h.level,
		attrs:  h.attrs,
		groups: newGroups,
		labels: h.labels,
	}
}

func mapSeverity(level slog.Level) logging.Severity {
	switch {
	case level >= slog.LevelError:
		return logging.Error
	case level >= slog.LevelWarn:
		return logging.Warning
	case level >= slog.LevelInfo:
		return logging.Info
	default:
		return logging.Debug
	}
}

func addAttr(payload map[string]any, groups []string, a slog.Attr) {
	if a.Equal(slog.Attr{}) {
		return
	}
	a.Value = a.Value.Resolve()

	target := payload
	for _, g := range groups {
		sub, ok := target[g].(map[string]any)
		if !ok {
			sub = make(map[string]any)
			target[g] = sub
		}
		target = sub
	}

	if a.Value.Kind() == slog.KindGroup {
		for _, ga := range a.Value.Group() {
			addAttr(target, []string{a.Key}, ga)
		}
		return
	}

	target[a.Key] = a.Value.Any()
}
