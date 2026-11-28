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

func ProcessDataBundlePurchase(c *beego.Controller, req requests.DataBundleThirdPartyRequest) (responses.ThirdPartyDataBundleResponse, error) {
	ctx := c.Ctx.Request.Context()
	log := logging.L(ctx)

	host, _ := beego.AppConfig.String("thirdPartyBaseUrl")
	prepaidId := req.PrepaidId
	authorizationKey := req.AuthKey

	// NOTE: authorizationKey / AuthKey is a secret - never logged.
	log.Info("sending data bundle purchase request",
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
	request.InterfaceParams["ClientReference"] = req.ClientReference
	request.InterfaceParams["ExtraData"] = req.ExtraData

	client := api.Client{
		Request: request,
		Type_:   "body",
	}
	res, err := client.SendRequest(ctx)
	if err != nil {
		log.Error("data bundle provider request failed", slog.String("error", err.Error()))
		return responses.ThirdPartyDataBundleResponse{}, err
	}
	defer res.Body.Close()
	read, err := io.ReadAll(res.Body)
	if err != nil {
		log.Error("failed to read data bundle provider response", slog.String("error", err.Error()))
		return responses.ThirdPartyDataBundleResponse{}, err
	}

	var data responses.ThirdPartyDataBundleResponse
	_ = json.Unmarshal(read, &data)

	log.Info("data bundle provider call completed",
		slog.Int("status", res.StatusCode),
		slog.String("response_code", data.ResponseCode),
	)
	c.Data["json"] = data
	return data, nil
}

func GetDataBundles(c *beego.Controller, networkCode string, destinationNumber string, prepaidId string, authKey string) (responses.ThirdPartyDataBundlesResponse, error) {
	ctx := c.Ctx.Request.Context()
	log := logging.L(ctx)

	host, _ := beego.AppConfig.String("thirdPartyBaseUrl")

	// NOTE: authKey is a secret - never logged.
	log.Info("fetching data bundles",
		slog.String("network_code", networkCode),
		slog.String("destination", destinationNumber),
	)

	request := api.NewRequest(
		host,
		"/"+prepaidId+"/"+networkCode+"?destination="+destinationNumber,
		api.GET)
	request.HeaderField["Authorization"] = "Basic " + authKey

	client := api.Client{
		Request: request,
		Type_:   "params",
	}
	res, err := client.SendRequest(ctx)
	if err != nil {
		log.Error("data bundle list request failed", slog.String("error", err.Error()))
		return responses.ThirdPartyDataBundlesResponse{}, err
	}
	defer res.Body.Close()
	read, err := io.ReadAll(res.Body)
	if err != nil {
		log.Error("failed to read data bundle list response", slog.String("error", err.Error()))
		return responses.ThirdPartyDataBundlesResponse{}, err
	}

	var data responses.ThirdPartyDataBundlesResponse
	_ = json.Unmarshal(read, &data)

	log.Info("data bundle list call completed",
		slog.Int("status", res.StatusCode),
		slog.String("response_code", data.ResponseCode),
	)
	c.Data["json"] = data
	return data, nil
}
