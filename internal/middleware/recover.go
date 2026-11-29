package middleware

import (
	"encoding/json"
	"net/http"
	"runtime/debug"

	"github.com/beego/beego/v2/server/web"
	beegoctx "github.com/beego/beego/v2/server/web/context"
	"log/slog"

	"airtime_payment_service/internal/trace"
	"airtime_payment_service/internal/tracectx"
)

// RecoverPanic is installed as beego.BConfig.RecoverFunc. It mirrors Beego's
// defaultRecoverPanic semantics (ErrAbort/StopRun are swallowed, a disabled
// RecoverPanic re-panics) but logs with the request's trace IDs and stack via
// slog and returns the standard 500 envelope:
//
//	{"error": {"code": "internal_error", "message": "...", "request_id": "..."}}
//
// The stack trace and any error page are NEVER sent to the client (dev or prod).
// If the response has already started (panic after the headers/body were
// written), we log only and do not attempt to replace the response.
//
// Note: beego's EnableErrorsShow/ErrorMaps error pages are intentionally NOT
// replicated — this service never renders HTML error pages.
func RecoverPanic(c *beegoctx.Context, cfg *web.Config) {
	err := recover()
	if err == nil {
		return
	}
	// StopRun()/Abort() panic with ErrAbort after the response was written by the
	// controller; beego swallows it and so do we (unchanged behaviour).
	if err == web.ErrAbort {
		return
	}
	// If panic recovery is disabled in config, keep beego's re-panic behaviour.
	if cfg != nil && !cfg.RecoverPanic {
		panic(err)
	}

	ctx := c.Request.Context()
	ids := trace.FromContext(ctx)
	logger := trace.Logger(ctx, tracectx.ServiceName)
	logger.Log(ctx, slog.LevelError, "panic recovered",
		slog.Any("panic", err),
		slog.String("stack", string(debug.Stack())),
	)

	// Mark the access log (emitted by Wrap) that this request ended in a panic.
	if st := trace.FromState(ctx); st != nil {
		st.Panic = true
	}

	if c.ResponseWriter.Started {
		// Response already on the wire; we cannot safely rewrite it. It is logged above.
		return
	}

	body, mErr := json.Marshal(trace.StandardError("internal_error", "internal server error", ids.RequestID))
	if mErr != nil {
		// Fallback: write a minimal safe envelope (never the panic value).
		body = []byte(`{"error":{"code":"internal_error","message":"internal server error","request_id":""}}`)
	}
	c.ResponseWriter.Header().Set("Content-Type", "application/json")
	c.ResponseWriter.WriteHeader(http.StatusInternalServerError)
	_, _ = c.ResponseWriter.Write(body)
}
