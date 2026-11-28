package tracectx

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"airtime_payment_service/internal/trace"
)

func TestResolveIDs_AllValid(t *testing.T) {
	r := httptest.NewRequest("GET", "/v1/x", nil)
	r.Header.Set("X-Request-Id", "req-abc_123")
	r.Header.Set("X-Trace-Id", "trace-def_456")
	r.Header.Set("X-Session-Id", "sess-ghi_789")

	ids := ResolveIDs(r)
	if ids.RequestID != "req-abc_123" {
		t.Errorf("RequestID = %q", ids.RequestID)
	}
	if ids.TraceID != "trace-def_456" {
		t.Errorf("TraceID = %q", ids.TraceID)
	}
	if ids.SessionID != "sess-ghi_789" {
		t.Errorf("SessionID = %q", ids.SessionID)
	}
}

// Headerless direct calls (health checks, internal probes) must keep working:
// a request id is generated and the trace id falls back to it.
func TestResolveIDs_Headerless(t *testing.T) {
	r := httptest.NewRequest("GET", "/health", nil)
	ids := ResolveIDs(r)
	if !trace.IsValidID(ids.RequestID) {
		t.Errorf("generated RequestID %q is not a valid id", ids.RequestID)
	}
	if ids.TraceID != ids.RequestID {
		t.Errorf("TraceID %q should fall back to RequestID %q", ids.TraceID, ids.RequestID)
	}
	if ids.SessionID != "" {
		t.Errorf("SessionID must stay empty when not supplied, got %q", ids.SessionID)
	}
}

// Invalid values are discarded (never returned) and never logged raw.
func TestResolveIDs_InvalidDiscarded(t *testing.T) {
	cases := map[string]string{
		"too short":     "abc",
		"too long":      strings.Repeat("a", 65),
		"bad chars":     "has spaces and:colons!",
		"control chars": "line\nbreak",
	}
	for name, raw := range cases {
		r := httptest.NewRequest("GET", "/v1/x", nil)
		r.Header.Set("X-Session-Id", raw)
		r.Header.Set("X-Request-Id", raw)
		r.Header.Set("X-Trace-Id", raw)

		ids := ResolveIDs(r)
		if ids.SessionID != "" {
			t.Errorf("%s: invalid session id was not discarded: %q", name, ids.SessionID)
		}
		// Request id must be regenerated (valid), not the raw value.
		if ids.RequestID == raw || !trace.IsValidID(ids.RequestID) {
			t.Errorf("%s: invalid request id not replaced: %q", name, ids.RequestID)
		}
		// Trace id falls back to the generated request id, never the raw value.
		if ids.TraceID == raw || ids.TraceID != ids.RequestID {
			t.Errorf("%s: invalid trace id not replaced: %q", name, ids.TraceID)
		}
	}
}

func TestResolveIDs_TraceFallsBackToRequestID(t *testing.T) {
	r := httptest.NewRequest("GET", "/v1/x", nil)
	r.Header.Set("X-Request-Id", "req-fixed-1")
	ids := ResolveIDs(r)
	if ids.TraceID != "req-fixed-1" {
		t.Errorf("TraceID = %q, want fallback to request id", ids.TraceID)
	}
}

func TestShouldForward_Allowlist(t *testing.T) {
	defer SetInternalTraceHosts(nil)
	SetInternalTraceHosts([]string{"internal-api.svc", "https://ledger.internal:8443"})

	cases := []struct {
		url  string
		want bool
	}{
		{"https://internal-api.svc/path", true},
		{"http://internal-api.svc:8080/path", true},
		{"https://ledger.internal/api", true}, // port stripped
		{"https://cs.hubtel.com/commissionservices", false}, // third party (Hubtel)
		{"https://airtime-processor.example.com/buy", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := ShouldForward(tc.url); got != tc.want {
			t.Errorf("ShouldForward(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

func TestReadCtxWriteCtx(t *testing.T) {
	// ReadCtx: bounded timeout, cancellable with parent.
	rc, cancelR := ReadCtx(context.Background())
	defer cancelR()
	if _, ok := rc.Deadline(); !ok {
		t.Error("ReadCtx must set a deadline")
	}

	// WriteCtx: bounded timeout AND detached from request cancellation.
	parent, cancelParent := context.WithCancel(context.Background())
	wc, cancelW := WriteCtx(parent)
	defer cancelW()
	cancelParent() // cancel the "request" — write ctx must survive
	select {
	case <-wc.Done():
		t.Error("WriteCtx must not be cancelled by the parent request context")
	default:
	}
	if _, ok := wc.Deadline(); !ok {
		t.Error("WriteCtx must set a deadline")
	}
}
