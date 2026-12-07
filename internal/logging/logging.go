// Package logging builds the process-wide structured logger.
package logging

import (
	"io"
	"log/slog"

	"github.com/kernaxis/ctrld-ai/internal/config"
)

// New returns a slog logger writing to w in the requested format. Unknown
// formats fall back to JSON; config.Load has already rejected them.
func New(w io.Writer, format config.LogFormat, level slog.Level) *slog.Logger {
	opts := &slog.HandlerOptions{Level: level}
	if format == config.LogFormatText {
		return slog.New(slog.NewTextHandler(w, opts))
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}
