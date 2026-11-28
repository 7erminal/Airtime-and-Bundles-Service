package api

import (
	"context"
	"net/http"
	"time"

	"github.com/astaxie/beego/httplib"
	beego "github.com/beego/beego/v2/server/web"

	"airtime_payment_service/internal/outbound"
)

type Client struct {
	Request *Request
	Type_   string
}

// SendRequest issues the configured HTTP request.
//
// Security / observability notes:
//   - Trace headers are forwarded ONLY to allowlisted internal hosts
//     (outbound.ForwardToRequest). Third-party processors never receive them and
//     no new request IDs are minted.
//   - httplib v1.12.3 has no Context() support, so request cancellation is not
//     propagated; the bounded SetTimeout() below is the enforced deadline.
//   - Debug logging and request/response body logging have been removed; neither
//     headers (Authorization) nor payloads are written to logs.
func (c *Client) SendRequest(ctx context.Context) (*http.Response, error) {
	fullURL := c.Request.BaseURL + c.Request.Path

	outbound.ForwardToRequest(outbound.HostOf(c.Request.BaseURL), c.Request.HeaderField, ctx)

	connect, rw := outboundTimeouts(c.Type_)
	beegoRequest := httplib.NewBeegoRequest(fullURL, c.Request.Method.String())
	beegoRequest.SetTimeout(connect, rw)

	for key, value := range c.Request.HeaderField {
		beegoRequest.Header(key, value)
	}
	for key, value := range c.Request.FileField {
		beegoRequest.PostFile(key, value)
	}
	if c.Type_ == "params" {
		for key, value := range c.Request.Params {
			beegoRequest.Param(key, value)
		}
	} else if c.Type_ == "body" {
		if c.Request.InterfaceParams == nil {
			beegoRequest.JSONBody(c.Request.Params)
		} else {
			beegoRequest.JSONBody(c.Request.InterfaceParams)
		}
	}

	return beegoRequest.Response()
}

// outboundTimeouts returns (connect, readWrite) deadlines. Reads (Type_ "params")
// use the read profile; everything else (writes / state-changing calls) uses the
// provider profile.
func outboundTimeouts(t string) (time.Duration, time.Duration) {
	if t == "params" {
		connect := time.Duration(beego.AppConfig.DefaultInt("read_connect_timeout_ms", 5000)) * time.Millisecond
		rw := time.Duration(beego.AppConfig.DefaultInt("read_readwrite_timeout_ms", 10000)) * time.Millisecond
		return connect, rw
	}
	connect := time.Duration(beego.AppConfig.DefaultInt("provider_connect_timeout_ms", 5000)) * time.Millisecond
	rw := time.Duration(beego.AppConfig.DefaultInt("provider_readwrite_timeout_ms", 30000)) * time.Millisecond
	return connect, rw
}
