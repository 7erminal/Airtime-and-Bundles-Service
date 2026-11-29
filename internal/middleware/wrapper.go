package middleware

import (
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"airtime_payment_service/internal/trace"
	"airtime_payment_service/internal/tracectx"
)

// NewWrap returns the outer middleware used with beego.BeeApp.Run("", NewWrap()).
// It runs around the entire Beego handler and is responsible for:
//   - ensuring every response carries X-Request-Id and X-Trace-Id (never X-Session-Id),
//   - resolving trace IDs once so response headers, access log and application
//     logs all share the same request id (the BeforeRouter filter reuses them),
//   - emitting exactly ONE structured access-log line per request at INFO level,
//     including for 404s, static files, OPTIONS/CORS preflight, early exits and
//     panics (the per-request RecoverFunc writes the 500 body; this still logs).
func NewWrap() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()

			// Derive IDs from the inbound headers (deterministic, matches the filter).
			ids := tracectx.ResolveIDs(r)
			st := &trace.State{}
			r = r.WithContext(trace.WithState(trace.WithIDs(r.Context(), ids), st))

			// Response headers: only request id + trace id. Session id is internal and
			// must never be echoed to clients.
			if ids.RequestID != "" {
				w.Header().Set(trace.HeaderRequestID, ids.RequestID)
			}
			if ids.TraceID != "" {
				w.Header().Set(trace.HeaderTraceID, ids.TraceID)
			}

			rec := &responseRecorder{ResponseWriter: w}
			next.ServeHTTP(rec, r)

			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}

			matched := st.MatchedRoute
			if matched == "" && status == http.StatusNotFound {
				matched = "unmatched"
			}

			trace.AccessLog(r.Context(), trace.AccessRecord{
				Service:          tracectx.ServiceName,
				Method:           r.Method,
				Path:             redactDigitRuns(r.URL.Path),
				MatchedRoute:     matched,
				UpstreamService:  st.UpstreamService,
				UpstreamStatus:   st.UpstreamStatus,
				UpstreamDuration: st.UpstreamDuration,
				Duration:         time.Since(start),
				Bytes:            rec.bytes,
				RemoteIP:         clientIPFromRequest(r),
				UserAgent:        r.UserAgent(),
				Status:           status,
				Outcome:          st.Outcome,
				ErrorType:        st.ErrorType,
				Attempt:          st.Attempt,
				Panic:            st.Panic,
			})
		})
	}
}

// longDigitRun matches runs of 7 or more digits — long enough to be a phone
// number or account number, short enough to keep transaction references visible
// only when they are shorter (business IDs are logged explicitly elsewhere).
var longDigitRun = regexp.MustCompile(`\d{7,}`)

// redactDigitRuns removes long digit runs (7+ digits — phone/account-number
// shaped) from a string before it is logged. Used for the access log's raw
// path (route params such as :destinationPhoneNumber, and paths of requests
// that never matched a route) and for leftover beego logs.* messages (the DEV
// per-request line embeds the raw URL path).
func redactDigitRuns(s string) string {
	if s == "" {
		return s
	}
	return longDigitRun.ReplaceAllString(s, "[redacted]")
}

// responseRecorder captures the status code and number of bytes written.
type responseRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *responseRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *responseRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

// Flush implements http.Flusher when the underlying writer supports it.
func (w *responseRecorder) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// clientIP returns the best-effort client IP, preferring the first X-Forwarded-For
// hop and falling back to the connection remote address.
func clientIPFromRequest(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		if idx := strings.IndexByte(fwd, ','); idx >= 0 {
			return strings.TrimSpace(fwd[:idx])
		}
		return strings.TrimSpace(fwd)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
