// Package outbound decides whether trace headers may be forwarded to a given
// upstream host.
//
// Per service policy, trace headers (X-Request-Id / X-Trace-Id / X-Session-Id)
// are forwarded ONLY to hosts on a configurable internal allowlist
// (INTERNAL_TRACE_HOSTS). Third-party processors (e.g. the airtime / data-bundle
// providers) and any external endpoint never receive these headers, and we never
// generate new request IDs for outbound calls - the inbound request/trace IDs are
// reused unchanged.
package outbound

import (
	"context"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/msys/go-common/trace"
)

var (
	mu           sync.RWMutex
	allowedHosts = map[string]bool{}
)

func init() {
	reload()
}

// Reload re-parses INTERNAL_TRACE_HOSTS. Exposed for tests and hot-reload.
func Reload() { reload() }

func reload() {
	raw := os.Getenv("INTERNAL_TRACE_HOSTS")
	m := map[string]bool{}
	for _, h := range strings.Split(raw, ",") {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" {
			m[h] = true
		}
	}
	mu.Lock()
	allowedHosts = m
	mu.Unlock()
}

// AllowedHost reports whether host (with or without port) is on the internal
// allowlist. An empty allowlist means nothing is allowlisted (safe default).
func AllowedHost(host string) bool {
	host = strings.ToLower(host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	mu.RLock()
	defer mu.RUnlock()
	return allowedHosts[host]
}

// HostOf returns the host portion of a raw URL (e.g. "https://x.com/path" -> "x.com").
func HostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		// fall back to stripping a path manually
		if i := strings.Index(rawURL, "/"); i >= 0 {
			return strings.ToLower(rawURL[:i])
		}
		return strings.ToLower(rawURL)
	}
	return u.Host
}

// ForwardToRequest applies the three trace headers to the outbound header map
// ONLY when targetHost is on the internal allowlist. For every other host
// (including all third parties) nothing is attached and no new IDs are created.
func ForwardToRequest(targetHost string, hdr map[string]string, ctx context.Context) {
	if !AllowedHost(targetHost) {
		return
	}
	trace.ApplyToRequest(hdr, trace.FromContext(ctx))
}

// ForwardToHeader is the http.Header variant of ForwardToRequest.
func ForwardToHeader(targetHost string, hdr interface {
	Set(string, string)
}, ctx context.Context) {
	if !AllowedHost(targetHost) {
		return
	}
	ids := trace.FromContext(ctx)
	h := map[string]string{}
	trace.ApplyToRequest(h, ids)
	for k, v := range h {
		hdr.Set(k, v)
	}
}
