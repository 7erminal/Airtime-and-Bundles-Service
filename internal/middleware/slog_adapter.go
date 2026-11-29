package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"path"

	"github.com/beego/beego/v2/core/logs"

	"airtime_payment_service/internal/tracectx"
)

// SlogAdapter routes Beego's core/logs calls through the application's slog logger
// so that all logging (including leftover logs.* calls) ends up as structured JSON
// on stdout. Leftover calls are emitted with the service name; they do not carry
// per-request trace IDs (those are added by migrating call sites to trace.Logger).
//
// This replaces the previous file logger (../logs/airtime-payment-service.log),
// which has been removed.
type SlogAdapter struct{}

func (s *SlogAdapter) Init(config string) error { return nil }
func (s *SlogAdapter) Destroy()                 {}
func (s *SlogAdapter) Flush()                   {}

// SetFormatter is part of logs.Logger; formatting is handled by the slog JSON
// handler, so custom beego formatters are ignored.
func (s *SlogAdapter) SetFormatter(f logs.LogFormatter) {}

func (s *SlogAdapter) WriteMsg(lm *logs.LogMsg) error {
	var lvl slog.Level
	switch lm.Level {
	case logs.LevelEmergency, logs.LevelAlert, logs.LevelCritical, logs.LevelError:
		lvl = slog.LevelError
	case logs.LevelWarning:
		lvl = slog.LevelWarn
	case logs.LevelNotice, logs.LevelInformational:
		lvl = slog.LevelInfo
	case logs.LevelDebug:
		lvl = slog.LevelDebug
	default:
		lvl = slog.LevelInfo
	}

	msg := lm.Msg
	if len(lm.Args) > 0 {
		msg = fmt.Sprintf(lm.Msg, lm.Args...)
	}
	// Beego's DEV per-request line embeds the raw URL path (which can contain
	// phone-number path params); strip long digit runs from leftover messages.
	msg = redactDigitRuns(msg)

	attrs := []slog.Attr{
		slog.String("service", tracectx.ServiceName),
	}
	// Beego captures the original call site; surface it as file:line so leftover
	// logs.* calls remain attributable after the move off the file logger.
	if lm.FilePath != "" {
		attrs = append(attrs, slog.String("file", path.Base(lm.FilePath)))
	}
	if lm.LineNumber > 0 {
		attrs = append(attrs, slog.Int("line", lm.LineNumber))
	}

	slog.LogAttrs(context.Background(), lvl, msg, attrs...)
	return nil
}
