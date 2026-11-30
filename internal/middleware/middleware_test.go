package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/beego/beego/v2/server/web"
	beegoctx "github.com/beego/beego/v2/server/web/context"

	"airtime_payment_service/internal/trace"
	"airtime_payment_service/internal/tracectx"
)

// captureLogs redirects the default slog logger into a buffer for the duration
// of a test and returns a function that restores the previous logger and
// returns everything that was written.
func captureLogs(t *testing.T) func() *bytes.Buffer {
	t.Helper()
	prev := slog.Default()
	buf := bytes.NewBuffer(nil) // already a *bytes.Buffer
	slog.SetDefault(slog.New(slog.NewJSONHandler(buf, nil)))
	return func() *bytes.Buffer {
		slog.SetDefault(prev)
		return buf
	}
}

// accessLines returns the parsed JSON objects whose msg is "access".
func accessLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	dec := json.NewDecoder(bytes.NewReader(buf.Bytes()))
	for {
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			break
		}
		if msg, _ := m["msg"].(string); msg == "access" {
			out = append(out, m)
		}
	}
	return out
}

// Every response must carry X-Request-Id and X-Trace-Id, and must NEVER echo
// X-Session-Id back to the client.
func TestResponseHeaders(t *testing.T) {
	restore := captureLogs(t)
	h := NewWrap()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))

	req := httptest.NewRequest("GET", "/v1/health", nil)
	req.Header.Set("X-Request-Id", "req-12345678")
	req.Header.Set("X-Trace-Id", "trace-12345678")
	req.Header.Set("X-Session-Id", "sess-12345678")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	restore()

	if got := rec.Header().Get("X-Request-Id"); got != "req-12345678" {
		t.Errorf("X-Request-Id = %q", got)
	}
	if got := rec.Header().Get("X-Trace-Id"); got != "trace-12345678" {
		t.Errorf("X-Trace-Id = %q", got)
	}
	if got := rec.Header().Get("X-Session-Id"); got != "" {
		t.Errorf("X-Session-Id must not be echoed, got %q", got)
	}
}

// Headerless direct calls (health checks) must keep working: IDs are generated
// and trace id falls back to the request id.
func TestResponseHeaders_Headerless(t *testing.T) {
	restore := captureLogs(t)
	h := NewWrap()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest("GET", "/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	restore()

	reqID := rec.Header().Get("X-Request-Id")
	traceID := rec.Header().Get("X-Trace-Id")
	if !trace.IsValidID(reqID) {
		t.Errorf("generated X-Request-Id %q invalid", reqID)
	}
	if traceID != reqID {
		t.Errorf("X-Trace-Id = %q, want fallback to %q", traceID, reqID)
	}
}

// Exactly ONE access line per request, at info level, with the service and
// trace identifiers attached.
func TestAccessLog_SingleLinePerRequest(t *testing.T) {
	restore := captureLogs(t)
	h := NewWrap()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("hello"))
	}))
	req := httptest.NewRequest("POST", "/v1/requests/buy-airtime", nil)
	req.Header.Set("X-Request-Id", "req-access-1")
	req.Header.Set("X-Session-Id", "sess-access-1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	buf := restore()

	lines := accessLines(t, buf)
	if len(lines) != 1 {
		t.Fatalf("want exactly 1 access line, got %d\n%s", len(lines), buf.String())
	}
	l := lines[0]
	if l["service"] != tracectx.ServiceName {
		t.Errorf("service = %v", l["service"])
	}
	if l["request_id"] != "req-access-1" {
		t.Errorf("request_id = %v", l["request_id"])
	}
	if l["session_id"] != "sess-access-1" {
		t.Errorf("session_id = %v (internal only — must be in the log, not the response)", l["session_id"])
	}
	if l["trace_id"] != "req-access-1" {
		t.Errorf("trace_id = %v, want fallback to the request id", l["trace_id"])
	}
	if st, _ := l["status"].(float64); int(st) != 200 {
		t.Errorf("status = %v", l["status"])
	}
	if l["method"] != "POST" {
		t.Errorf("method = %v", l["method"])
	}
	if lvl, _ := l["level"].(string); lvl != "INFO" {
		t.Errorf("access line level = %q, want INFO", lvl)
	}
}

// Unmatched routes (404) still produce exactly one access line, marked unmatched.
func TestAccessLog_404Unmatched(t *testing.T) {
	restore := captureLogs(t)
	h := NewWrap()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	req := httptest.NewRequest("GET", "/no/such/route", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	buf := restore()

	lines := accessLines(t, buf)
	if len(lines) != 1 {
		t.Fatalf("want 1 access line, got %d", len(lines))
	}
	if lines[0]["matched_route"] != "unmatched" {
		t.Errorf("matched_route = %v, want unmatched", lines[0]["matched_route"])
	}
	if st, _ := lines[0]["status"].(float64); int(st) != 404 {
		t.Errorf("status = %v", lines[0]["status"])
	}
}

// Early exits (handler returns without writing) still log one access line.
func TestAccessLog_EarlyExit(t *testing.T) {
	restore := captureLogs(t)
	h := NewWrap()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	req := httptest.NewRequest("GET", "/v1/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	buf := restore()

	lines := accessLines(t, buf)
	if len(lines) != 1 {
		t.Fatalf("want 1 access line, got %d", len(lines))
	}
	if st, _ := lines[0]["status"].(float64); int(st) != 200 {
		t.Errorf("status = %v", lines[0]["status"])
	}
}

// A panic inside the handler produces the standard 500 envelope with the
// request id, no stack/error page, and still exactly one access line.
func TestPanic_StandardEnvelopeAndAccessLog(t *testing.T) {
	restore := captureLogs(t)
	h := NewWrap()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := beegoctx.NewContext()
		c.Reset(w, r)
		defer RecoverPanic(c, &web.Config{RecoverPanic: true})
		panic("secret stack detail boom")
	}))
	req := httptest.NewRequest("GET", "/v1/requests/buy-airtime", nil)
	req.Header.Set("X-Request-Id", "req-panic-1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	buf := restore()

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	body := rec.Body.String()
	var env trace.ErrorBody
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("body is not the standard envelope: %s", body)
	}
	if env.Error.Code != "internal_error" {
		t.Errorf("code = %q, want internal_error", env.Error.Code)
	}
	if env.Error.RequestID != "req-panic-1" {
		t.Errorf("request_id = %q", env.Error.RequestID)
	}
	if strings.Contains(body, "secret stack detail") || strings.Contains(body, "goroutine") || strings.Contains(body, "stack") {
		t.Errorf("panic value or stack leaked to client: %s", body)
	}
	if got := rec.Header().Get("X-Request-Id"); got != "req-panic-1" {
		t.Errorf("X-Request-Id = %q", got)
	}

	lines := accessLines(t, buf)
	if len(lines) != 1 {
		t.Fatalf("want 1 access line for panic, got %d\n%s", len(lines), buf.String())
	}
	if st, _ := lines[0]["status"].(float64); int(st) != 500 {
		t.Errorf("access status = %v, want 500", lines[0]["status"])
	}
	if p, _ := lines[0]["panic"].(bool); !p {
		t.Errorf("access panic flag = %v, want true", lines[0]["panic"])
	}
	// The panic itself must be logged (with stack) at error level for operators.
	if !strings.Contains(buf.String(), "panic recovered") {
		t.Errorf("panic not logged for operators:\n%s", buf.String())
	}
}

// A panic AFTER the response started: log, but do not replace the response.
func TestPanic_AfterResponseStarted(t *testing.T) {
	restore := captureLogs(t)
	h := NewWrap()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := beegoctx.NewContext()
		c.Reset(w, r)
		// Write through beego's ResponseWriter so Started becomes visible to
		// RecoverPanic, exactly as a controller would.
		c.ResponseWriter.WriteHeader(http.StatusOK)
		_, _ = c.ResponseWriter.Write([]byte(`{"partial":true}`))
		defer RecoverPanic(c, &web.Config{RecoverPanic: true})
		panic("late boom")
	}))
	req := httptest.NewRequest("GET", "/v1/x", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	buf := restore()

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want the original 200 preserved", rec.Code)
	}
	if got := rec.Body.String(); got != `{"partial":true}` {
		t.Errorf("body = %q, must not be replaced after start", got)
	}
	lines := accessLines(t, buf)
	if len(lines) != 1 {
		t.Fatalf("want 1 access line, got %d", len(lines))
	}
	if p, _ := lines[0]["panic"].(bool); !p {
		t.Errorf("panic flag not set on access line")
	}
	if !strings.Contains(buf.String(), "panic recovered") {
		t.Errorf("late panic not logged")
	}
}

// StopRun()/Abort() (ErrAbort) must stay unchanged: swallowed, no 500 envelope.
func TestPanic_ErrAbortUnchanged(t *testing.T) {
	restore := captureLogs(t)
	h := NewWrap()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("stopped"))
		c := beegoctx.NewContext()
		c.Reset(w, r)
		defer RecoverPanic(c, &web.Config{RecoverPanic: true})
		panic(web.ErrAbort)
	}))
	req := httptest.NewRequest("GET", "/v1/x", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	restore()

	if rec.Code != http.StatusAccepted {
		t.Errorf("status = %d, want 202 preserved", rec.Code)
	}
	if rec.Body.String() != "stopped" {
		t.Errorf("body = %q, want unchanged", rec.Body.String())
	}
}

// Recovery disabled in config keeps beego's re-panic behaviour.
func TestPanic_RecoverDisabledRepanics(t *testing.T) {
	restore := captureLogs(t)
	defer restore()
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected re-panic when cfg.RecoverPanic is false")
		}
	}()
	func() {
		c := beegoctx.NewContext()
		c.Reset(httptest.NewRecorder(), httptest.NewRequest("GET", "/x", nil))
		defer RecoverPanic(c, &web.Config{RecoverPanic: false})
		panic("raw")
	}()
}

// Path parameters such as phone numbers must never reach the access log raw.
func TestAccessLog_PathRedacted(t *testing.T) {
	restore := captureLogs(t)
	h := NewWrap()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest("GET", "/v1/requests/bundles/5/0244123456", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	buf := restore()

	if strings.Contains(buf.String(), "0244123456") {
		t.Errorf("phone number leaked into access log:\n%s", buf.String())
	}
	lines := accessLines(t, buf)
	if len(lines) != 1 {
		t.Fatalf("want 1 access line, got %d", len(lines))
	}
	if p, _ := lines[0]["path"].(string); !strings.Contains(p, "[redacted]") {
		t.Errorf("path = %q, want redacted", p)
	}
}
