package thirdparty

import (
	"airtime_payment_service/api"
	"airtime_payment_service/helpers"
	"airtime_payment_service/internal/logging"
	"airtime_payment_service/structs/requests"
	"airtime_payment_service/structs/responses"
	"encoding/json"
	"io"
	"log/slog"

	beego "github.com/beego/beego/v2/server/web"
)

func ProcessAirtime(c *beego.Controller, req requests.AirtimeThirdPartyRequest) (responses.ThirdPartyAirtimeResponse, error) {
	ctx := c.Ctx.Request.Context()
	log := logging.L(ctx)

	host, _ := beego.AppConfig.String("thirdPartyBaseUrl")
	prepaidId := req.PrepaidId
	authorizationKey := req.AuthKey

	// NOTE: authorizationKey / AuthKey is a secret - never logged.
	log.Info("sending airtime request",
		slog.String("network", req.Network),
		slog.String("destination", req.Destination),
		slog.String("amount", req.Amount),
	)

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
	}
	res, err := client.SendRequest(ctx)
	if err != nil {
		log.Error("airtime provider request failed", slog.String("error", err.Error()))
		return responses.ThirdPartyAirtimeResponse{}, err
	}
	defer res.Body.Close()
	read, err := io.ReadAll(res.Body)
	if err != nil {
		log.Error("failed to read airtime provider response", slog.String("error", err.Error()))
		return responses.ThirdPartyAirtimeResponse{}, err
	}

	var data responses.ThirdPartyAirtimeResponse
	_ = json.Unmarshal(read, &data)

	log.Info("airtime provider call completed",
		slog.Int("status", res.StatusCode),
		slog.String("response_code", data.ResponseCode),
	)
	c.Data["json"] = data
	return data, nil
}
