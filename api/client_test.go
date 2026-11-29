package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"airtime_payment_service/internal/trace"
	"airtime_payment_service/internal/tracectx"
)

// newCaptureServer returns a test server and a channel that receives the
// headers of every request the server saw.
func newCaptureServer(t *testing.T) (*httptest.Server, <-chan http.Header) {
	t.Helper()
	headers := make(chan http.Header, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers <- r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, headers
}

func sendTestRequest(t *testing.T, baseURL string, ids trace.IDs) {
	t.Helper()
	req := NewRequest(baseURL, "/buy", POST)
	req.HeaderField["Authorization"] = "Basic dXNlcjpwYXNz"
	c := &Client{
		Request: req,
		Type_:   "body",
		Ctx:     trace.WithIDs(context.Background(), ids),
	}
	if _, err := c.SendRequest(); err != nil {
		t.Fatalf("SendRequest: %v", err)
	}
}

// Trace headers must be forwarded ONLY to hosts on INTERNAL_TRACE_HOSTS.
func TestSendRequest_ForwardsToAllowlistedHost(t *testing.T) {
	srv, headers := newCaptureServer(t)
	defer func() { tracectx.SetInternalTraceHosts(nil) }()
	tracectx.SetInternalTraceHosts([]string{"127.0.0.1"})

	ids := trace.IDs{SessionID: "sess-allow-1", TraceID: "trace-allow-1", RequestID: "req-allow-1"}
	sendTestRequest(t, srv.URL, ids)

	got := <-headers
	if got.Get("X-Request-Id") != "req-allow-1" {
		t.Errorf("X-Request-Id = %q, want forwarded", got.Get("X-Request-Id"))
	}
	if got.Get("X-Trace-Id") != "trace-allow-1" {
		t.Errorf("X-Trace-Id = %q, want forwarded", got.Get("X-Trace-Id"))
	}
	if got.Get("X-Session-Id") != "sess-allow-1" {
		t.Errorf("X-Session-Id = %q, want forwarded to internal host", got.Get("X-Session-Id"))
	}
	// Caller-supplied headers are untouched by the gating.
	if got.Get("Authorization") != "Basic dXNlcjpwYXNz" {
		t.Errorf("Authorization = %q", got.Get("Authorization"))
	}
}

// Third parties / non-allowlisted hosts (e.g. airtime/bill processors, Hubtel)
// must NEVER receive trace headers.
func TestSendRequest_NoForwardingToThirdParties(t *testing.T) {
	srv, headers := newCaptureServer(t)
	defer func() { tracectx.SetInternalTraceHosts(nil) }()
	tracectx.SetInternalTraceHosts(nil) // default: empty allowlist

	ids := trace.IDs{SessionID: "sess-third-1", TraceID: "trace-third-1", RequestID: "req-third-1"}
	sendTestRequest(t, srv.URL, ids)

	got := <-headers
	if v := got.Get("X-Request-Id"); v != "" {
		t.Errorf("X-Request-Id leaked to non-allowlisted host: %q", v)
	}
	if v := got.Get("X-Trace-Id"); v != "" {
		t.Errorf("X-Trace-Id leaked to non-allowlisted host: %q", v)
	}
	if v := got.Get("X-Session-Id"); v != "" {
		t.Errorf("X-Session-Id leaked to non-allowlisted host: %q", v)
	}
	if got.Get("Authorization") != "Basic dXNlcjpwYXNz" {
		t.Errorf("Authorization = %q, business headers must still flow", got.Get("Authorization"))
	}
}
