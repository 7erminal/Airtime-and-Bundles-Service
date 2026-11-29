package main

import (
	"log/slog"
	"os"

	_ "airtime_payment_service/routers"

	"github.com/beego/beego/v2/client/orm"
	"github.com/beego/beego/v2/core/logs"
	_ "github.com/go-sql-driver/mysql"

	beego "github.com/beego/beego/v2/server/web"
	"github.com/beego/beego/v2/server/web/filter/cors"

	"airtime_payment_service/internal/middleware"
	"airtime_payment_service/internal/tracectx"
)

func main() {
	// Structured JSON logging to stdout, level from LOG_LEVEL. Beego's logs are
	// routed through this slog handler via the SlogAdapter (no file logger).
	// The level router keeps the per-request "access" line unfiltered by
	// LOG_LEVEL (always at least INFO) while everything else follows LOG_LEVEL.
	slog.SetDefault(slog.New(middleware.NewLevelRouter(
		slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
			Level:     tracectx.LogLevel(),
			AddSource: true,
		}),
		slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
			Level: slog.LevelInfo,
		}),
	)))

	sqlConn, err := beego.AppConfig.String("sqlconn")
	if err != nil {
		slog.Error("sqlconn config missing", "error", err.Error())
	}

	if beego.BConfig.RunMode == "dev" {
		beego.BConfig.WebConfig.DirectoryIndex = true
		beego.BConfig.WebConfig.StaticDir["/swagger"] = "swagger"
	}

	// Disable Beego's built-in access logs (we emit our own single access line).
	beego.BConfig.Log.AccessLogs = false

	// Route ALL Beego (core/logs) output through slog; remove any file logger.
	logs.Reset()
	logs.Register("slog", func() logs.Logger { return &middleware.SlogAdapter{} })
	logs.SetLogger("slog", "")

	// ORM debugging off; never enable in production (leaks SQL and row data).
	orm.Debug = false

	orm.RegisterDataBase("default", "mysql", sqlConn)

	// Panic recovery: log with trace IDs + stack, return standard 500 envelope.
	beego.BConfig.RecoverFunc = middleware.RecoverPanic

	// Trace filter (BeforeRouter): validate headers, store IDs in request context.
	beego.InsertFilter("*", beego.BeforeRouter, middleware.TraceFilter)

	// Route filter (BeforeExec): capture beego's matched route pattern (contains
	// :param placeholders, never values) for the access log's matched_route field.
	beego.InsertFilter("*", beego.BeforeExec, middleware.RouteFilter)

	// CORS must remain; keep it as a BeforeRouter filter.
	beego.InsertFilter("*", beego.BeforeRouter, cors.Allow(&cors.Options{
		AllowOrigins:     []string{"http://localhost:5173", "http://localhost:5174", "https://api.amc-flowpos.com", "https://amc-flowpos.com"},
		AllowMethods:     []string{"PUT", "PATCH", "POST", "GET", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "X-Requested-With", "Authorization", "X-Session-Id", "X-Trace-Id", "X-Request-Id"},
		ExposeHeaders:    []string{"Content-Length", "X-Request-Id", "X-Trace-Id"},
		AllowCredentials: true,
	}))

	// Run with the outer middleware wrapper (handles access log + response headers).
	beego.BeeApp.Run("", middleware.NewWrap())
}
