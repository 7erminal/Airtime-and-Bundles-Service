package test

import (
	"context"
	"os"
	"testing"

	"airtime_payment_service/internal/outbound"
	"github.com/msys/go-common/trace"
)

func TestAllowedHost(t *testing.T) {
	os.Setenv("INTERNAL_TRACE_HOSTS", "internal-a.example.com, Internal-B.example.com")
	outbound.Reload()
	defer os.Unsetenv("INTERNAL_TRACE_HOSTS")

	if !outbound.AllowedHost("internal-a.example.com") {
		t.Fatal("internal-a should be allowed")
	}
	if !outbound.AllowedHost("internal-b.example.com") { // case-insensitive
		t.Fatal("internal-b (case) should be allowed")
	}
	if !outbound.AllowedHost("internal-b.example.com:8080") { // port stripped
		t.Fatal("port-stripped host should be allowed")
	}
	if outbound.AllowedHost("cs.hubtel.com") {
		t.Fatal("third party must NOT be allowed")
	}
	if outbound.AllowedHost("") {
		t.Fatal("empty host must not be allowed")
	}
}

func TestForwardToRequest_OnlyAllowlisted(t *testing.T) {
	os.Setenv("INTERNAL_TRACE_HOSTS", "internal.example.com")
	outbound.Reload()
	defer os.Unsetenv("INTERNAL_TRACE_HOSTS")

	ctx := trace.WithIDs(context.Background(), trace.IDs{
		SessionID: "sess-12345678", RequestID: "req-1234567890", TraceID: "trc-1234567890",
	})

	// External host: nothing attached, and crucially no new IDs are minted.
	ext := map[string]string{}
	outbound.ForwardToRequest("cs.hubtel.com", ext, ctx)
	if len(ext) != 0 {
		t.Fatalf("external host must not receive trace headers: %v", ext)
	}

	// Internal host: all three attached unchanged.
	in := map[string]string{}
	outbound.ForwardToRequest("internal.example.com", in, ctx)
	if in[trace.HeaderRequestID] != "req-1234567890" ||
		in[trace.HeaderTraceID] != "trc-1234567890" ||
		in[trace.HeaderSessionID] != "sess-12345678" {
		t.Fatalf("internal host must receive all trace headers: %v", in)
	}
}

func TestForwardToRequest_EmptyAllowlistForwardsNothing(t *testing.T) {
	os.Unsetenv("INTERNAL_TRACE_HOSTS")
	outbound.Reload()

	ctx := trace.WithIDs(context.Background(), trace.IDs{RequestID: "req-1234567890", TraceID: "trc-1234567890"})
	m := map[string]string{}
	outbound.ForwardToRequest("anything.example.com", m, ctx)
	if len(m) != 0 {
		t.Fatalf("with empty allowlist, no headers may be forwarded: %v", m)
	}
}
