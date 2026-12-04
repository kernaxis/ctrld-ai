package mcpserver

import (
	"context"
	"log/slog"
)

// sdkLogger hands the SDK a logger that demotes its records below warn to
// debug. In stateless mode the SDK reports a session connect and disconnect on
// every request, which would triple the info-level log volume; its warnings
// and errors stay visible.
func sdkLogger(logger *slog.Logger) *slog.Logger {
	return slog.New(demoteHandler{logger.Handler()})
}

type demoteHandler struct{ next slog.Handler }

func (h demoteHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, demote(level))
}

func (h demoteHandler) Handle(ctx context.Context, r slog.Record) error {
	r.Level = demote(r.Level)
	return h.next.Handle(ctx, r)
}

func (h demoteHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return demoteHandler{h.next.WithAttrs(attrs)}
}

func (h demoteHandler) WithGroup(name string) slog.Handler {
	return demoteHandler{h.next.WithGroup(name)}
}

func demote(level slog.Level) slog.Level {
	if level < slog.LevelWarn {
		return slog.LevelDebug
	}
	return level
}
