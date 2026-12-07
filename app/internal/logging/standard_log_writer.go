package logging

import (
	"io"
	"log/slog"
	"strings"
)

// StandardLogWriter adapts the process-wide Go standard logger to the shared
// structured application logger. Component tags such as [WebView2] become
// structured attributes rather than remaining in message text.
type StandardLogWriter struct {
	logger *slog.Logger
	level slog.Level
}

func NewStandardLogWriter(handler slog.Handler, module string, level slog.Level) io.Writer {
	if handler == nil {
		handler = currentDefaultHandler()
	}
	if strings.TrimSpace(module) == "" {
		module = "unknown"
	}
	return &StandardLogWriter{logger: slog.New(handler).With("module", module), level: level}
}

func (w *StandardLogWriter) Write(data []byte) (int, error) {
	if w == nil || w.logger == nil {
		return len(data), nil
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return len(data), nil
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		logger := w.logger
		if strings.HasPrefix(line, "[") {
			if end := strings.IndexByte(line, ']'); end > 1 {
				component := strings.TrimSpace(line[1:end])
				message := strings.TrimSpace(line[end+1:])
				if component != "" && message != "" {
					logger = logger.With("component", component)
					line = message
				}
			}
		}
		switch {
		case w.level >= slog.LevelError:
			logger.Error(line)
		case w.level >= slog.LevelWarn:
			logger.Warn(line)
		case w.level >= slog.LevelInfo:
			logger.Info(line)
		default:
			logger.Debug(line)
		}
	}
	return len(data), nil
}
