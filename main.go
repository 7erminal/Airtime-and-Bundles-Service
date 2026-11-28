package main

import (
	_ "airtime_payment_service/routers"

	"github.com/beego/beego/v2/client/orm"
	"github.com/beego/beego/v2/server/web/filter/cors"
	beego "github.com/beego/beego/v2/server/web"

	"airtime_payment_service/internal/logging"
	"airtime_payment_service/internal/middleware"
)

func main() {
	sqlConn, _ := beego.AppConfig.String("sqlconn")

	// Structured JSON logging to stdout only. No file logger.
	level := beego.AppConfig.DefaultString("loglevel", "info")
	logging.Init(level)
	logging.RegisterBeegoBridge()

	// ORM debugging off; never enable in production (leaks SQL and row data).
	orm.Debug = false

	if beego.BConfig.RunMode == "dev" {
		beego.BConfig.WebConfig.DirectoryIndex = true
		beego.BConfig.WebConfig.StaticDir["/swagger"] = "swagger"
	}

	orm.RegisterDataBase("default", "mysql", sqlConn)

	beego.InsertFilter("*", beego.BeforeRouter, cors.Allow(&cors.Options{
		AllowOrigins:     []string{"http://localhost:5173", "http://localhost:5174", "https://api.amc-flowpos.com", "https://amc-flowpos.com"},
		AllowMethods:     []string{"PUT", "PATCH", "POST", "GET", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "X-Requested-With", "Authorization"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
	}))

	// Single entry point: installs the trace filter, access-log filter and safe
	// panic recovery, then starts the server.
	middleware.RunWithMiddleWares()
}
