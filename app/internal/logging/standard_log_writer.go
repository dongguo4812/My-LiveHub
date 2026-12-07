package logging

import (
	"io"
	"log/slog"
	"strings"
)

// StandardLogWriter adapts the process-wide Go standard logger to the shared
// structured application logger. Component tags such as [WebView2] are kept as
// structured attributes instead of being left in the message text.
type StandardLogWriter struct {
	writer *Writer
}

func NewStandardLogWriter(handler slog.Handler, module string, level slog.Level) io.Writer {
	return &StandardLogWriter{writer: NewProcessOutputWriter(handler, module, level)}
}

func (w *StandardLogWriter) Write(data []byte) (int, error) {
	if w == nil || w.writer == nil {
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
		if strings.HasPrefix(line, "[") {
			if end := strings.IndexByte(line, ']'); end > 1 {
				component := strings.TrimSpace(line[1:end])
				message := strings.TrimSpace(line[end+1:])
				if component != "" && message != "" {
					w.writer.logger = w.writer.logger.With("component", component)
					_, err := w.writer.Write([]byte(message + "\n"))
					w.writer.logger = w.writer.logger.With("component", "")
					if err != nil {
						return 0, err
					}
					continue
				}
			}
		}
		if _, err := w.writer.Write([]byte(line + "\n")); err != nil {
			return 0, err
		}
	}
	return len(data), nil
}
