// Package tracectx contains local, service-specific helpers that wrap the
// shared, source-pinned go-common/trace module. Nothing here edits the
// vendored module; it only composes it with this service's configuration.
package tracectx

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"airtime_payment_service/internal/trace"
)

// ServiceName is emitted on every structured log line so logs can be correlated
// across services. Override with the SERVICE_NAME environment variable.
var ServiceName = firstNonEmpty(os.Getenv("SERVICE_NAME"), "airtime_payment_service")

func firstNonEmpty(val, def string) string {
	if val == "" {
		return def
	}
	return val
}

// LogLevel maps the LOG_LEVEL environment variable to a slog.Level.
func LogLevel() slog.Level {
	switch strings.ToLower(os.Getenv("LOG_LEVEL")) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// DB read/write timeouts. Reads use the request context plus a bounded timeout;
// writes use context.WithoutCancel(ctx) plus a bounded timeout (see WriteCtx),
// so a cancelled request cannot abort an in-flight database write.
var (
	DBReadTimeout  = envDuration("DB_READ_TIMEOUT_SECONDS", 5*time.Second)
	DBWriteTimeout = envDuration("DB_WRITE_TIMEOUT_SECONDS", 10*time.Second)
)

func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
	}
	return def
}

// ReadCtx returns a context derived from ctx with a bounded timeout. Used for DB
// reads: it respects request cancellation but fails fast on a slow database.
func ReadCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, DBReadTimeout)
}

// WriteCtx returns a context derived from ctx with a bounded timeout that is
// detached from request cancellation (context.WithoutCancel). Used for DB
// writes/transactions so a client disconnect cannot roll back a committed write.
func WriteCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), DBWriteTimeout)
}

// ResolveIDs reads and validates the three gateway trace headers from an inbound
// HTTP request and returns a complete trace.IDs:
//   - X-Request-Id: sanitized; generated if missing.
//   - X-Trace-Id: sanitized; falls back to the request id if missing.
//   - X-Session-Id: sanitized; empty if missing or invalid (never generated).
//
// Invalid values are discarded and NEVER returned or logged — only the header
// NAME of a discarded value is reported, so operators can spot gateway issues
// without the raw value ever reaching the logs.
func ResolveIDs(r *http.Request) trace.IDs {
	reqID := sanitize(r, trace.HeaderRequestID)
	if reqID == "" {
		reqID = trace.NewID()
	}
	traceID := sanitize(r, trace.HeaderTraceID)
	if traceID == "" {
		traceID = reqID
	}
	sessID := sanitize(r, trace.HeaderSessionID)
	return trace.IDs{SessionID: sessID, TraceID: traceID, RequestID: reqID}
}

// sanitize validates one inbound trace header, logging (name only) when a
// present-but-invalid value had to be discarded.
func sanitize(r *http.Request, name string) string {
	raw := r.Header.Get(name)
	clean := trace.SanitizeHeader(name, raw)
	if raw != "" && clean == "" {
		slog.Warn("discarded invalid trace header", "header", name)
	}
	return clean
}

// ---------------------------------------------------------------------------
// Outbound trace forwarding allowlist (INTERNAL_TRACE_HOSTS).
//
// Trace IDs are forwarded to other services ONLY when the destination host is on
// this allowlist. Third-party / airtime / bill processors (e.g. Hubtel) are
// NEVER forwarded to, regardless of configuration. The allowlist is empty by
// default, so no outbound call receives trace headers until an operator opts in.
// ---------------------------------------------------------------------------

var (
	internalTraceHosts     map[string]bool
	internalTraceHostsOnce sync.Once
)

func stripSchemePort(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimPrefix(h, "http://")
	h = strings.TrimPrefix(h, "https://")
	if i := strings.IndexByte(h, ':'); i >= 0 {
		h = h[:i]
	}
	return h
}

func loadInternalTraceHosts() {
	m := map[string]bool{}
	raw := os.Getenv("INTERNAL_TRACE_HOSTS")
	for _, part := range strings.Split(raw, ",") {
		part = stripSchemePort(part)
		if part != "" {
			m[part] = true
		}
	}
	internalTraceHosts = m
}

// SetInternalTraceHosts overrides the allowlist (primarily for tests).
func SetInternalTraceHosts(hosts []string) {
	m := map[string]bool{}
	for _, h := range hosts {
		h = stripSchemePort(h)
		if h != "" {
			m[h] = true
		}
	}
	internalTraceHosts = m
	internalTraceHostsOnce.Do(func() {}) // ensure future reads use the override
}

// ShouldForward reports whether trace headers may be attached to an outbound call
// whose base URL is baseURL. It is host-based only; ports and schemes are ignored.
func ShouldForward(baseURL string) bool {
	internalTraceHostsOnce.Do(loadInternalTraceHosts)
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" {
		return false
	}
	return internalTraceHosts[strings.ToLower(u.Hostname())]
}
