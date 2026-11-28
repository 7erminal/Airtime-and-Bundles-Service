package test

import (
	"testing"

	"airtime_payment_service/internal/middleware"
	"github.com/msys/go-common/trace"
)

func TestResolveTraceIDs_Valid(t *testing.T) {
	ids := middleware.ResolveTraceIDs("sess-12345678", "req-1234567890", "trc-1234567890")
	if ids.SessionID != "sess-12345678" || ids.RequestID != "req-1234567890" || ids.TraceID != "trc-1234567890" {
		t.Fatalf("unexpected ids: %+v", ids)
	}
}

func TestResolveTraceIDs_MissingRequestGenerates(t *testing.T) {
	ids := middleware.ResolveTraceIDs("", "", "")
	if ids.RequestID == "" {
		t.Fatal("request id must be generated when missing")
	}
	if ids.TraceID != ids.RequestID {
		t.Fatalf("trace id should fall back to request id, got trace=%q req=%q", ids.TraceID, ids.RequestID)
	}
	if ids.SessionID != "" {
		t.Fatalf("session should be empty, got %q", ids.SessionID)
	}
	if !trace.IsValidID(ids.RequestID) {
		t.Fatalf("generated request id is not valid: %q", ids.RequestID)
	}
}

func TestResolveTraceIDs_InvalidDiscarded(t *testing.T) {
	// header-injection attempt and an over-long / illegal value; session is valid.
	ids := middleware.ResolveTraceIDs("ok-session123", "evil\r\nX-Injected:1", "a")
	if ids.RequestID != "" {
		t.Fatalf("invalid request id must be discarded, got %q", ids.RequestID)
	}
	if ids.TraceID != ids.RequestID {
		t.Fatalf("trace should equal the regenerated request id")
	}
	if ids.SessionID != "ok-session123" {
		t.Fatalf("valid session must be kept, got %q", ids.SessionID)
	}
}

func TestResolveTraceIDs_MissingTraceFallsBack(t *testing.T) {
	ids := middleware.ResolveTraceIDs("", "req-1234567890", "")
	if ids.TraceID != ids.RequestID {
		t.Fatalf("trace should equal request id when missing")
	}
	if ids.RequestID != "req-1234567890" {
		t.Fatalf("request id should be preserved, got %q", ids.RequestID)
	}
}
