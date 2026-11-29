package middleware

import (
	"context"
	"log/slog"
)

// NewLevelRouter returns a slog handler that routes records by message:
//
//   - "access" lines (the single per-request access record, emitted at INFO by
//     trace.AccessLog) always go to the info handler, so they are NEVER filtered
//     by LOG_LEVEL — an operator setting LOG_LEVEL=warn/error still gets one
//     access line per request;
//   - every other record goes to the primary handler and is subject to LOG_LEVEL.
//
// Both handlers write to the same writer (stdout JSON).
func NewLevelRouter(primary, info slog.Handler) slog.Handler {
	return levelRouter{primary: primary, info: info}
}

type levelRouter struct {
	primary slog.Handler
	info    slog.Handler
}

func (l levelRouter) Enabled(ctx context.Context, lvl slog.Level) bool {
	// Enabled cannot see the message, so allow anything the info handler would
	// take; Handle re-applies the primary (LOG_LEVEL) filter to non-access records.
	return lvl >= slog.LevelInfo || l.primary.Enabled(ctx, lvl)
}

func (l levelRouter) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == "access" {
		return l.info.Handle(ctx, r)
	}
	if !l.primary.Enabled(ctx, r.Level) {
		return nil
	}
	return l.primary.Handle(ctx, r)
}

func (l levelRouter) WithAttrs(attrs []slog.Attr) slog.Handler {
	return levelRouter{
		primary: l.primary.WithAttrs(attrs),
		info:    l.info.WithAttrs(attrs),
	}
}

func (l levelRouter) WithGroup(name string) slog.Handler {
	return levelRouter{
		primary: l.primary.WithGroup(name),
		info:    l.info.WithGroup(name),
	}
}
