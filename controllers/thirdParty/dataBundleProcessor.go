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

func ProcessDataBundlePurchase(c *beego.Controller, req requests.DataBundleThirdPartyRequest) (responses.ThirdPartyDataBundleResponse, error) {
	ctx := c.Ctx.Request.Context()
	log := trace.Logger(ctx, tracectx.ServiceName)

	host, _ := beego.AppConfig.String("thirdPartyBaseUrl")
	prepaidId := req.PrepaidId
	authorizationKey := req.AuthKey

	// NOTE: the Authorization key is a SECRET and is never logged. Phone numbers,
	// request/response bodies and amounts are also never logged.
	log.Info("data bundle purchase request built",
		"client_reference", req.ClientReference,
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
	request.InterfaceParams["ClientReference"] = req.ClientReference
	request.InterfaceParams["ExtraData"] = req.ExtraData

	client := api.Client{
		Request: request,
		Type_:   "body",
		Ctx:     ctx,
	}
	// NOTE: transport/read failures return the error (the caller's existing
	// error branch responds; no transaction status is written). Previously these
	// paths panicked on a type assertion — see TRACE_REPORT.md open questions.
	var data responses.ThirdPartyDataBundleResponse
	res, err := client.SendRequest()
	if err != nil {
		log.Error("data bundle provider call failed",
			"client_reference", req.ClientReference,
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
		log.Info("data bundle provider response",
			"client_reference", req.ClientReference,
			"response_code", data.ResponseCode,
			"provider_reference", data.Data.ClientReference)
	}
	return data, nil
}

func GetDataBundles(c *beego.Controller, networkCode string, destinationNumber string, prepaidId string, authKey string) (responses.ThirdPartyDataBundlesResponse, error) {
	ctx := c.Ctx.Request.Context()
	log := trace.Logger(ctx, tracectx.ServiceName)

	host, _ := beego.AppConfig.String("thirdPartyBaseUrl")

	// NOTE: authKey (secret) and destinationNumber are never logged.
	log.Info("get data bundles request built", "network_code", networkCode)

	request := api.NewRequest(
		host,
		"/"+prepaidId+"/"+networkCode+"?destination="+destinationNumber,
		api.GET)
	request.HeaderField["Authorization"] = "Basic " + authKey

	client := api.Client{
		Request: request,
		Type_:   "params",
		Ctx:     ctx,
	}
	// NOTE: transport/read failures return the error (the caller's existing
	// error branch responds). Previously these paths panicked on a type
	// assertion — see TRACE_REPORT.md open questions.
	var data responses.ThirdPartyDataBundlesResponse
	res, err := client.SendRequest()
	if err != nil {
		log.Error("get data bundles provider call failed",
			"network_code", networkCode,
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
		log.Info("get data bundles provider response",
			"network_code", networkCode,
			"response_code", data.ResponseCode)
	}
	return data, nil
}
