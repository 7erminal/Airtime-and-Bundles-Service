package models

import (
	"context"
	"time"

	beego "github.com/beego/beego/v2/server/web"
)

// dbCtx returns a context suitable for an ORM operation.
//
//   - writes: detached from request cancellation via context.WithoutCancel, plus a
//     bounded timeout. This prevents a client disconnect from aborting a
//     partially-applied transaction.
//   - reads: derived from the request context plus a bounded timeout.
//
// The returned CancelFunc MUST be deferred by the caller.
func dbCtx(ctx context.Context, write bool) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if write {
		timeout := time.Duration(beego.AppConfig.DefaultInt("db_write_timeout_ms", 10000)) * time.Millisecond
		base := context.WithoutCancel(ctx)
		return context.WithTimeout(base, timeout)
	}
	timeout := time.Duration(beego.AppConfig.DefaultInt("db_read_timeout_ms", 5000)) * time.Millisecond
	return context.WithTimeout(ctx, timeout)
}
