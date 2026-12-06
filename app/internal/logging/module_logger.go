package logging

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"fmt"
	"os"
)

// Logger is the application-wide logging contract used by every module.
// Module identity is attached once through WithModule/NewModuleLogger; callers
// should not encode it into message text.
type Logger interface {
	Debug(message string, args ...any)
	Info(message string, args ...any)
	Warn(message string, args ...any)
	Error(message string, args ...any)
	With(args ...any) Logger
	Polling() Logger
	Printf(format string, args ...any)
}

var defaultHandlerMu sync.RWMutex
var defaultHandler slog.Handler = slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug, AddSource: true})

// SetDefaultHandler changes the process-wide fallback handler. It should be
// called once during application bootstrap before services are constructed.
func SetDefaultHandler(handler slog.Handler) {
	if handler == nil { return }
	defaultHandlerMu.Lock()
	defaultHandler = handler
	defaultHandlerMu.Unlock()
}

func currentDefaultHandler() slog.Handler {
	defaultHandlerMu.RLock()
	handler := defaultHandler
	defaultHandlerMu.RUnlock()
	return handler
}

// SlogLogger is the shared structured logger implementation.
type SlogLogger struct {
	logger *slog.Logger
}

// NewModuleLogger creates a module-scoped logger that shares the supplied
// handler (and therefore the same output, filters, and rate limiter).
func NewModuleLogger(handler slog.Handler, module string) Logger {
	if handler == nil {
		handler = currentDefaultHandler()
	}
	if strings.TrimSpace(module) == "" {
		module = "unknown"
	}
	return &SlogLogger{logger: slog.New(handler).With("module", module)}
}

// NewHandler creates the one shared JSON log handler used by the application.
func NewHandler(output io.Writer, level slog.Level) slog.Handler {
	if output == nil {
		output = io.Discard
	}
	return NewRateLimitedHandler(slog.NewJSONHandler(output, &slog.HandlerOptions{
		Level: level,
		AddSource: true,
	}))
}

func (l *SlogLogger) Debug(message string, args ...any) {
	if l != nil && l.logger != nil { l.logger.Debug(message, args...) }
}

func (l *SlogLogger) Info(message string, args ...any) {
	if l != nil && l.logger != nil { l.logger.Info(message, args...) }
}

func (l *SlogLogger) Warn(message string, args ...any) {
	if l != nil && l.logger != nil { l.logger.Warn(message, args...) }
}

func (l *SlogLogger) Error(message string, args ...any) {
	if l != nil && l.logger != nil { l.logger.Error(message, args...) }
}

func (l *SlogLogger) With(args ...any) Logger {
	if l == nil || l.logger == nil { return l }
	return &SlogLogger{logger: l.logger.With(args...)}
}

// Polling returns a derived logger whose records alone are eligible for
// duplicate suppression. Warnings and errors are never suppressed.
func (l *SlogLogger) Polling() Logger {
	return l.With("polling", true)
}

func (l *SlogLogger) Printf(format string, args ...any) {
	if l != nil && l.logger != nil { l.logger.Info(fmt.Sprintf(format, args...)) }
}

// Writer adapts legacy log.Logger output to the same structured handler.
// Each complete line becomes one JSON log record with a stable module field.
type Writer struct {
	logger *slog.Logger
	level slog.Level
}

func NewWriter(handler slog.Handler, module string, level slog.Level) *Writer {
	if handler == nil {
		handler = currentDefaultHandler()
	}
	if strings.TrimSpace(module) == "" { module = "unknown" }
	return &Writer{logger: slog.New(handler).With("module", module), level: level}
}

func (w *Writer) Write(data []byte) (int, error) {
	if w == nil || w.logger == nil { return len(data), nil }
	text := strings.TrimSpace(strings.ReplaceAll(string(data), "\r", ""))
	if text == "" { return len(data), nil }
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" { continue }
		switch {
		case w.level >= slog.LevelError: w.logger.Error(line)
		case w.level >= slog.LevelWarn: w.logger.Warn(line)
		case w.level >= slog.LevelInfo: w.logger.Info(line)
		default: w.logger.Debug(line)
		}
	}
	return len(data), nil
}

// WithModule is a convenience alias for call sites that prefer explicit naming.
func WithModule(logger Logger, module string) Logger {
	if logger == nil { return NewModuleLogger(nil, module) }
	return logger.With("module", module)
}

// ContextLogger provides the module logger from a context when work crosses
// goroutine/service boundaries.
type contextLoggerKey struct{}

func WithContext(ctx context.Context, logger Logger) context.Context {
	if ctx == nil { ctx = context.Background() }
	return context.WithValue(ctx, contextLoggerKey{}, logger)
}

func FromContext(ctx context.Context, fallback Logger) Logger {
	if ctx != nil {
		if logger, ok := ctx.Value(contextLoggerKey{}).(Logger); ok && logger != nil { return logger }
	}
	return fallback
}


// NewPollingWriter adapts legacy log.Logger output and marks every emitted
// record as polling. Use it only for a logger dedicated to a polling loop.
func NewPollingWriter(handler slog.Handler, module string, level slog.Level) *Writer {
	writer := NewWriter(handler, module, level)
	writer.logger = writer.logger.With("polling", true)
	return writer
}
