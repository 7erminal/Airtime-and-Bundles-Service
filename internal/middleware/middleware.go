// Package middleware wires request tracing, structured access logging and safe
// panic recovery into the Beego server.
//
// Entry point: RunWithMiddleWares, which must replace beego.Run() in main. It
//   1. installs a BeforeRouter filter that reads/validates the gateway trace
//      headers, generates missing IDs, stores them in the request context and
//      echoes X-Request-Id / X-Trace-Id on the response (never X-Session-Id);
//   2. installs a FinishRouter filter that emits exactly one http_request access
//      line per request (including on panics and early responses);
//   3. overrides beego's RecoverFunc with a structured 500 envelope that logs
//      with trace IDs + stack and never leaks the stack to the client.
package middleware

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	beego "github.com/beego/beego/v2/server/web"
	"github.com/beego/beego/v2/server/web/context"
	"github.com/msys/go-common/trace"

	"airtime_payment_service/internal/logging"
)

const serviceName = logging.ServiceName

// RunWithMiddleWares starts the server with the trace filter, the access-log
// filter and the safe panic recover installed. Call this instead of beego.Run().
func RunWithMiddleWares(addr ...string) {
	// Disable beego's built-in access logs so we emit exactly one access line.
	beego.BConfig.WebConfig.AccessLogs = false

	// Safe panic recovery with a structured envelope.
	beego.BConfig.RecoverPanic = true
	beego.BConfig.RecoverFunc = recoverFunc

	beego.InsertFilter("/*", beego.BeforeRouter, traceFilter)
	beego.InsertFilter("/*", beego.FinishRouter, accessLogFilter)

	beego.Run(addr...)
}

// ---------------------------------------------------------------------------
// Filters
// ---------------------------------------------------------------------------

func traceFilter(ctx *context.Context) {
	req := ctx.Request
	h := req.Header

	ids := ResolveTraceIDs(
		h.Get(trace.HeaderSessionID),
		h.Get(trace.HeaderRequestID),
		h.Get(trace.HeaderTraceID),
	)

	c := req.Context()
	c = trace.WithIDs(c, ids)
	c = trace.WithState(c, &trace.State{})
	c = logging.WithBusiness(c)
	ctx.Request = req.WithContext(c)

	// Echo only X-Request-Id and X-Trace-Id on the response. Never X-Session-Id.
	ctx.ResponseWriter.Header().Set(trace.HeaderRequestID, ids.RequestID)
	ctx.ResponseWriter.Header().Set(trace.HeaderTraceID, ids.TraceID)

	// Count response bytes for the access log.
	cw := &countingWriter{ResponseWriter: ctx.ResponseWriter.ResponseWriter}
	ctx.ResponseWriter.ResponseWriter = cw
	ctx.Input.SetData("counting_writer", cw)

	// Record start time for duration measurement.
	ctx.Input.SetData("trace_start", time.Now())
}

// ResolveTraceIDs validates the three inbound trace headers and applies the
// defensive defaults:
//   - each value is sanitized (8-64 chars of [A-Za-z0-9_-]); invalid values are
//     discarded and never logged;
//   - a missing request id is generated;
//   - a missing trace id falls back to the request id;
//   - session id may legitimately be empty (callbacks, health checks, direct calls).
func ResolveTraceIDs(sessionID, requestID, traceID string) trace.IDs {
	sessionID = trace.SanitizeHeader(trace.HeaderSessionID, sessionID)
	requestID = trace.SanitizeHeader(trace.HeaderRequestID, requestID)
	traceID = trace.SanitizeHeader(trace.HeaderTraceID, traceID)

	if requestID == "" {
		requestID = trace.NewID()
	}
	if traceID == "" {
		traceID = requestID
	}
	return trace.IDs{SessionID: sessionID, TraceID: traceID, RequestID: requestID}
}

func accessLogFilter(ctx *context.Context) {
	start, _ := ctx.Input.GetData("trace_start").(time.Time)
	dur := time.Since(start)

	ids := trace.FromContext(ctx.Request.Context())
	st := trace.FromState(ctx.Request.Context())
	method := ctx.Request.Method
	path := ctx.Request.URL.Path
	status := ctx.ResponseWriter.Status
	ua := ctx.Request.UserAgent()
	remote := clientIP(ctx)

	matchedRoute := "unmatched"
	if rp, ok := ctx.Input.GetData("RouterPattern").(string); ok && rp != "" {
		matchedRoute = rp
	} else if status != http.StatusNotFound {
		matchedRoute = path
	}

	bizCode, bizID := logging.GetBusiness(ctx.Request.Context())

	outcome, errorType := "", ""
	if st != nil {
		outcome = st.Outcome
		errorType = st.ErrorType
	}

	bytes := 0
	if cw, ok := ctx.Input.GetData("counting_writer").(*countingWriter); ok {
		bytes = cw.bytes
	}

	lvl := slog.LevelInfo
	if status >= 500 || outcome != "" || (st != nil && st.Panic) {
		lvl = slog.LevelError
	}

	logging.AccessLog.Log(ctx.Request.Context(), lvl, "http_request",
		slog.String("service", serviceName),
		slog.String("session_id", ids.SessionID),
		slog.String("trace_id", ids.TraceID),
		slog.String("request_id", ids.RequestID),
		slog.String("method", method),
		slog.String("path", path),
		slog.String("matched_route", matchedRoute),
		slog.Int("status", status),
		slog.Int64("duration_ms", dur.Milliseconds()),
		slog.Int("bytes", bytes),
		slog.String("remote_ip", remote),
		slog.String("user_agent", ua),
		slog.String("business_code", bizCode),
		slog.String("business_id", bizID),
		slog.String("outcome", outcome),
		slog.String("error_type", errorType),
		slog.Bool("panic", st != nil && st.Panic),
	)
}

// ---------------------------------------------------------------------------
// Panic recovery (matches beego.BConfig.RecoverFunc)
// ---------------------------------------------------------------------------

func recoverFunc(ctx *context.Context, _ *beego.Config) {
	if r := recover(); r != nil {
		if isErrAbort(r) {
			// c.StopRun()/c.Abort() panic with ErrAbort; the response was
			// already rendered. Do not treat as a panic.
			return
		}
		requestCtx := ctx.Request.Context()
		ids := trace.FromContext(requestCtx)
		if st := trace.FromState(requestCtx); st != nil {
			st.Panic = true
		}
		log := logging.AccessLog.With(
			slog.String("service", serviceName),
			slog.String("session_id", ids.SessionID),
			slog.String("trace_id", ids.TraceID),
			slog.String("request_id", ids.RequestID),
		)
		if ctx.ResponseWriter.Started {
			// Response already started: cannot safely replace it. Log only.
			log.Log(requestCtx, slog.LevelError, "panic recovered after response started",
				slog.Any("panic", r),
				slog.String("stack", string(debug.Stack())),
			)
			return
		}
		trace.Recover(requestCtx, ctx.ResponseWriter, ids.RequestID, log)
	}
}

func isErrAbort(r interface{}) bool {
	if e, ok := r.(error); ok {
		return e.Error() == "User stop run"
	}
	if s, ok := r.(string); ok {
		return s == "User stop run"
	}
	return false
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func clientIP(ctx *context.Context) string {
	if xff := ctx.Request.Header.Get("X-Forwarded-For"); xff != "" {
		if idx := strings.IndexByte(xff, ','); idx >= 0 {
			return strings.TrimSpace(xff[:idx])
		}
		return strings.TrimSpace(xff)
	}
	host, _, err := net.SplitHostPort(ctx.Request.RemoteAddr)
	if err != nil {
		return ctx.Request.RemoteAddr
	}
	return host
}

// countingWriter wraps the underlying http.ResponseWriter to count bytes written.
type countingWriter struct {
	http.ResponseWriter
	bytes int
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.bytes += n
	return n, err
}
