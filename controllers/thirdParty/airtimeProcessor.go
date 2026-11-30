package thirdparty

import (
	"airtime_payment_service/api"
	"airtime_payment_service/helpers"
	"airtime_payment_service/structs/requests"
	"airtime_payment_service/structs/responses"
	"encoding/json"
	"io"

	beego "github.com/beego/beego/v2/server/web"

	"airtime_payment_service/internal/trace"
	"airtime_payment_service/internal/tracectx"
)

func ProcessAirtime(c *beego.Controller, req requests.AirtimeThirdPartyRequest) (responses.ThirdPartyAirtimeResponse, error) {
	ctx := c.Ctx.Request.Context()
	log := trace.Logger(ctx, tracectx.ServiceName)

	host, _ := beego.AppConfig.String("thirdPartyBaseUrl")
	prepaidId := req.PrepaidId
	authorizationKey := req.AuthKey

	// NOTE: phone number, callback URL, amount and full request/response bodies are
	// NEVER logged. Only business identifiers and status are logged.
	log.Info("airtime purchase request built",
		"transaction_id", req.TransactionId,
		"network", req.Network)

	serviceId, _ := helpers.GetServiceId(ctx, req.Network)

	request := api.NewRequest(
		host,
		"/"+prepaidId+"/"+serviceId,
		api.POST)
	request.HeaderField["Authorization"] = "Basic " + authorizationKey
	request.InterfaceParams["Destination"] = req.Destination
	request.InterfaceParams["Amount"] = req.Amount
	request.InterfaceParams["CallbackUrl"] = req.CallbackUrl
	request.InterfaceParams["ClientReference"] = req.TransactionId

	client := api.Client{
		Request: request,
		Type_:   "body",
		Ctx:     ctx,
	}
	// NOTE: transport/read failures return the error (the caller's existing
	// error branch responds; no transaction status is written). Previously these
	// paths panicked on a type assertion — see TRACE_REPORT.md open questions.
	var data responses.ThirdPartyAirtimeResponse
	res, err := client.SendRequest()
	if err != nil {
		log.Error("airtime provider call failed",
			"transaction_id", req.TransactionId,
			"error", err.Error())
		c.Data["json"] = err.Error()
		return data, err
	}
	if res != nil {
		defer res.Body.Close()
		read, rerr := io.ReadAll(res.Body)
		if rerr != nil {
			c.Data["json"] = rerr.Error()
			return data, rerr
		}
		json.Unmarshal(read, &data)
		c.Data["json"] = data
		// Provider reference is a business field; safe to log (not a secret/token).
		log.Info("airtime provider response",
			"transaction_id", req.TransactionId,
			"response_code", data.ResponseCode,
			"provider_reference", data.Data.ClientReference)
	}
	return data, nil
}
