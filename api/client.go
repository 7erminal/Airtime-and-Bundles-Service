package api

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/astaxie/beego/httplib"
	"log/slog"

	"airtime_payment_service/internal/trace"
	"airtime_payment_service/internal/tracectx"
)

type Client struct {
	Request *Request
	Type_   string
	// Ctx is the inbound request context. It carries the trace IDs (forwarded to
	// outbound calls ONLY when the destination host is on the INTERNAL_TRACE_HOSTS
	// allowlist — see tracectx.ShouldForward; third-party / processor hosts are
	// excluded) and the per-request State that records upstream timing/status for
	// the access log.
	Ctx context.Context
}

// requestLogger builds a slog logger annotated with the trace IDs carried on the
// request context. Outbound logs therefore include service/trace/request IDs
// without ever logging bodies, tokens, or phone numbers.
func (c *Client) requestLogger(ctx context.Context) *slog.Logger {
	return trace.Logger(ctx, tracectx.ServiceName)
}

func (c *Client) SendRequest() (*http.Response, error) {
	ctx := c.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ids := trace.FromContext(ctx)
	log := c.requestLogger(ctx)

	// TODO: BaseURLとPathのvalidation
	fullURL := c.Request.BaseURL + c.Request.Path
	host := hostOf(fullURL)

	beegoRequest := httplib.NewBeegoRequest(
		fullURL,
		c.Request.Method.String())

	// Apply any caller-supplied headers first.
	for key, value := range c.Request.HeaderField {
		beegoRequest.Header(key, value)
	}

	// Forward trace IDs to allowlisted internal hosts ONLY. Never to third parties
	// (e.g. airtime / bill processors). Hosts outside INTERNAL_TRACE_HOSTS receive
	// no trace headers at all.
	if tracectx.ShouldForward(fullURL) {
		trace.ApplyToRequest(c.Request.HeaderField, ids)
		for key, value := range c.Request.HeaderField {
			beegoRequest.Header(key, value)
		}
	}

	for key, value := range c.Request.FileField {
		fileInfo, err := os.Stat(value)
		if err != nil {
			value = ""
		} else {
			_ = fileInfo.Size()
		}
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

	// NOTE: httplib Debug(true) has been removed. It used to dump the full
	// request/response (including the Authorization header and bodies) to logs.

	log.Info("outbound request", "host", host, "method", c.Request.Method.String())

	start := time.Now()
	res, err := beegoRequest.Response()
	elapsed := time.Since(start)

	// Record upstream result on the request State (access log fields).
	if st := trace.FromState(ctx); st != nil {
		st.UpstreamService = host
		st.UpstreamDuration = elapsed
		st.Attempt++
		if res != nil {
			st.UpstreamStatus = res.StatusCode
		}
		if err != nil {
			outcome, errorType := trace.ClassifyError(err)
			st.Outcome = outcome
			st.ErrorType = errorType
		}
	}

	if err != nil {
		log.Error("outbound request failed", "host", host, "error", err.Error())
		return nil, err
	}
	log.Info("outbound response", "host", host, "status", res.StatusCode, "duration_ms", elapsed.Milliseconds())
	return res, nil
}

// hostOf returns the lowercase hostname for a base URL (scheme/port stripped).
func hostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	return u.Hostname()
}
