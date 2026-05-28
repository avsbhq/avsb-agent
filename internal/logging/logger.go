// Package logging provides a structured JSON logger that mimics pino's
// stdout shape: one JSON object per line containing level, msg, time
// and any extra fields. Built on log/slog from the standard library so
// the agent stays dependency-free.
package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
)

// Logger wraps an slog.Logger with helpers that match the structured
// logger surface described in spec §2.13. The shape is intentionally
// minimal: every call takes a message and an optional set of key-value
// fields. Levels above the configured threshold are dropped.
type Logger struct {
	inner *slog.Logger
}

// New constructs a Logger writing JSON lines to w (typically os.Stdout)
// at the requested threshold. Unknown levels collapse to info.
func New(w io.Writer, level string) *Logger {
	if w == nil {
		w = os.Stdout
	}
	opts := &slog.HandlerOptions{Level: parseLevel(level)}
	h := slog.NewJSONHandler(w, opts)
	return &Logger{inner: slog.New(h)}
}

// Debug emits a debug-level entry with optional structured fields.
func (l *Logger) Debug(msg string, fields ...any) {
	l.inner.Debug(msg, fields...)
}

// Info emits an info-level entry.
func (l *Logger) Info(msg string, fields ...any) {
	l.inner.Info(msg, fields...)
}

// Warn emits a warn-level entry.
func (l *Logger) Warn(msg string, fields ...any) {
	l.inner.Warn(msg, fields...)
}

// Error emits an error-level entry.
func (l *Logger) Error(msg string, fields ...any) {
	l.inner.Error(msg, fields...)
}

// WithContext attaches request-scoped fields if the context carries
// them. Currently a placeholder for future tracing integration.
func (l *Logger) WithContext(_ context.Context) *Logger {
	return l
}

// With produces a child logger with the supplied fields permanently
// attached. Mirrors pino's child() and slog.Logger.With().
func (l *Logger) With(fields ...any) *Logger {
	return &Logger{inner: l.inner.With(fields...)}
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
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
