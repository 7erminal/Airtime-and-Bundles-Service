// Package logging configures structured JSON logging to stdout and bridges the
// legacy beego `logs` package onto slog so all output is unified and never
// written to a file.
//
// Two log streams are intentionally separated:
//   - Application logs (trace.Logger / logging.L) honour LOG_LEVEL.
//   - The per-request http_request record and panic recoveries (logging.AccessLog)
//     are always emitted at info and are NOT suppressed by LOG_LEVEL.
package logging

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path"
	"strconv"

	"github.com/beego/beego/v2/core/logs"
	"github.com/msys/go-common/trace"
)

// ServiceName is emitted in the "service" field of every structured log line.
const ServiceName = "airtime_payment_service"

// AccessLog always emits at info level and is independent of LOG_LEVEL.
// Used for the per-request access record and panic recoveries.
var AccessLog *slog.Logger

// Init configures structured JSON logging to stdout.
//
// App logs use the configured level (debug|info|warn|error). The access/panic
// logger is always at info so operational records are never dropped.
func Init(level string) {
	// Use the shared module to configure the default slog handler (stdout JSON).
	trace.Configure(level, "json")

	AccessLog = slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

// L returns a slog.Logger annotated with service + trace IDs taken from ctx.
// Use it for ordinary application logs.
func L(ctx context.Context) *slog.Logger {
	return trace.Logger(ctx, ServiceName)
}

// ---------------------------------------------------------------------------
// Business context (business_code / business_id) for the access record.
// Stored as a pointer so controllers can populate it after the request context
// has been established by the middleware filter.
// ---------------------------------------------------------------------------

type businessInfo struct {
	Code string
	ID   string
}

type bizCtxKey struct{}

// WithBusiness stores a mutable business-info holder in ctx.
func WithBusiness(ctx context.Context) context.Context {
	return context.WithValue(ctx, bizCtxKey{}, &businessInfo{})
}

// SetBusiness records the business operation code and/or business identifier
// (e.g. transaction reference) so the access log can include them. Either value
// may be empty to leave it unchanged.
func SetBusiness(ctx context.Context, code, id string) {
	if ctx == nil {
		return
	}
	if b, ok := ctx.Value(bizCtxKey{}).(*businessInfo); ok {
		if code != "" {
			b.Code = code
		}
		if id != "" {
			b.ID = id
		}
	}
}

// GetBusiness returns the recorded business code and id.
func GetBusiness(ctx context.Context) (code, id string) {
	if ctx == nil {
		return "", ""
	}
	if b, ok := ctx.Value(bizCtxKey{}).(*businessInfo); ok {
		return b.Code, b.ID
	}
	return "", ""
}

// ---------------------------------------------------------------------------
// Beego logs -> slog bridge.
//
// Leftover beego `logs.Info/Error(...)` calls are routed through slog so output
// is unified. Each line carries the level and the original call site (file:line);
// no extra sensitive structured data is added. The sensitive messages themselves
// are scrubbed at their call sites (see controllers/models edits).
// ---------------------------------------------------------------------------

// RegisterBeegoBridge installs a slog-backed beego log adapter as the sole
// beego logger. Call once at startup, after logging.Init.
func RegisterBeegoBridge() {
	logs.Register("slog", func() logs.Logger { return &slogBridge{} })
	logs.SetLogger("slog")
}

type slogBridge struct{}

func (s *slogBridge) Init(config string) error        { return nil }
func (s *slogBridge) Destroy()                        {}
func (s *slogBridge) Flush()                          {}
func (s *slogBridge) SetFormatter(f logs.LogFormatter) {}

func (s *slogBridge) WriteMsg(lm *logs.LogMsg) error {
	lvl := toSlogLevel(lm.Level)
	if !slog.Default().Enabled(context.Background(), lvl) {
		return nil
	}
	msg := lm.Msg
	if len(lm.Args) > 0 {
		msg = fmt.Sprintf(lm.Msg, lm.Args...)
	}
	src := ""
	if lm.FilePath != "" {
		src = path.Base(lm.FilePath) + ":" + strconv.Itoa(lm.LineNumber)
	}
	slog.Log(context.Background(), lvl, msg, slog.String("source", src))
	return nil
}

func toSlogLevel(level int) slog.Level {
	switch level {
	case 0, 1, 2, 3: // emergency, alert, critical, error
		return slog.LevelError
	case 4: // warning
		return slog.LevelWarn
	case 5, 6: // notice, info
		return slog.LevelInfo
	default: // 7 debug / trace
		return slog.LevelDebug
	}
}
