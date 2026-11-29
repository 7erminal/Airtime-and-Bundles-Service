package middleware

import (
	beegoctx "github.com/beego/beego/v2/server/web/context"

	"airtime_payment_service/internal/trace"
	"airtime_payment_service/internal/tracectx"
)

// TraceFilter is a Beego BeforeRouter filter. It reads and validates the gateway
// trace headers, generates any missing IDs, and stores the resulting IDs plus a
// per-request State in the request context so controllers, DB calls, and outbound
// calls can read them via trace.FromContext / trace.FromState.
//
// It is idempotent: when the outer Wrap middleware has already resolved IDs
// (normal server path), those IDs are reused so the response headers, access log
// and application logs all carry the SAME request id. When the service is invoked
// without the wrapper (e.g. tests), this filter resolves them itself.
//
// It also sets X-Request-Id and X-Trace-Id on the response (never X-Session-Id),
// per the gateway contract; the outer Wrap guarantees the same headers even for
// requests that never reach this filter (404, static, pre-router aborts).
func TraceFilter(ctx *beegoctx.Context) {
	reqCtx := ctx.Request.Context()

	ids := trace.FromContext(reqCtx)
	if ids.RequestID == "" {
		ids = tracectx.ResolveIDs(ctx.Request)
	}
	st := trace.FromState(reqCtx)
	if st == nil {
		st = &trace.State{}
	}
	ctx.Request = ctx.Request.WithContext(
		trace.WithState(trace.WithIDs(reqCtx, ids), st))

	h := ctx.ResponseWriter.Header()
	if ids.RequestID != "" {
		h.Set(trace.HeaderRequestID, ids.RequestID)
	}
	if ids.TraceID != "" {
		h.Set(trace.HeaderTraceID, ids.TraceID)
	}
}

// RouteFilter is a Beego BeforeExec filter. Beego stores the matched route
// pattern ("RouterPattern") just before BeforeExec runs; capturing it into the
// request State lets the access log record a PII-free matched_route (patterns
// contain :param placeholders, never values such as phone numbers).
func RouteFilter(ctx *beegoctx.Context) {
	pat, _ := ctx.Input.GetData("RouterPattern").(string)
	if pat == "" {
		return
	}
	if st := trace.FromState(ctx.Request.Context()); st != nil {
		st.MatchedRoute = pat
	}
}
