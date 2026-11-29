package controllers

import (
	thirdparty "airtime_payment_service/controllers/thirdParty"
	"airtime_payment_service/helpers"
	"airtime_payment_service/models"
	"airtime_payment_service/structs/requests"
	"airtime_payment_service/structs/responses"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	beego "github.com/beego/beego/v2/server/web"

	"airtime_payment_service/internal/trace"
	"airtime_payment_service/internal/tracectx"
)

// RequestController operations for Request
type RequestController struct {
	beego.Controller
}

// URLMapping ...
func (c *RequestController) URLMapping() {
	c.Mapping("BuyAirtime", c.BuyAirtime)
	c.Mapping("BuyDataBundle", c.BuyDataBundle)
	c.Mapping("GetBundles", c.GetBundles)
	c.Mapping("BilTransactions", c.BilTransactions)
	c.Mapping("Put", c.Put)
	c.Mapping("Delete", c.Delete)
}

// Post ...
// @Title Post
// @Description create Request
// @Param	PhoneNumber		header 	string true		"header for Customer's phone number"
// @Param	SourceSystem		header 	string true		"header for Source system"
// @Param	body		body 	requests.AirtimeRequest	true		"body for Request content"
// @Success 201 {int} models.Request
// @Failure 403 body is empty
// @router /buy-airtime [post]
func (c *RequestController) BuyAirtime() {
	var req requests.AirtimeRequest
	json.Unmarshal(c.Ctx.Input.RequestBody, &req)
	ctx := c.Ctx.Request.Context()
	log := trace.Logger(ctx, tracectx.ServiceName)

	// Validate the request
	phoneNumber := c.Ctx.Input.Header("PhoneNumber")
	// sourceSystem := c.Ctx.Input.Header("SourceSystem")

	// NOTE: the phone number and request/response bodies are NEVER logged.
	log.Info("buy airtime request received",
		"transaction_id", req.TransactionId,
		"network", req.Network)

	responseCode := false
	responseMessage := "Request not processed"

	// Create the response object
	airtimeResponse := responses.AirtimeResponseResult{
		PhoneNumber:       phoneNumber,
		Amount:            req.Amount,
		Network:           req.Network,
		Destination:       req.Destination,
		TransactionStatus: "PENDING",
		TransactionDate:   time.Now().Format(time.RFC3339),
	}

	// txnIdIn, err := strconv.ParseInt(req.TransactionId, 10, 64)
	// if err != nil {
	// 	log.Error("invalid transaction id", "error", err.Error())
	// }

	// RETRY / DUPLICATE-PURCHASE RISK: a retry of the same TransactionRefNumber
	// (gateway or client) re-enters here and proceeds to call the provider again —
	// there is no idempotency guard on transaction status. See REPORT.md finding
	// "retry could duplicate a purchase" before adding any client-side retries.
	if transaction, err := models.GetBil_transactionsByTransactionRefNum(ctx, req.TransactionId); err == nil {
		// Go to fulfillment
		clientId, _ := strconv.ParseInt(req.ClientId, 10, 64)
		if corpInfo, err := models.GetCorporateinfoById(ctx, clientId); err == nil {
			callbackurl := ""
			if cbr, err := models.GetApplication_propertyByCode(ctx, "AIRTIME_CALLBACK_URL"); err == nil {
				log.Info("airtime callback url property loaded", "property_code", cbr.PropertyCode)
				callbackurl = cbr.PropertyValue
			} else {
				log.Error("failed to get callback url", "error", err.Error())
			}

			billerCode := "AIRTIME"
			biller, err := models.GetBillerByCode(ctx, billerCode)

			networkCode := helpers.GetNetworkCode(req.Network, billerCode)

			log.Info("network code resolved", "network_code", networkCode)

			if err == nil {
				authkey := helpers.ConvertToBase64(corpInfo.ApiId + ":" + corpInfo.ApiKey)
				// Formulate the request to send to the third-party service
				tReq := requests.AirtimeThirdPartyRequest{
					PhoneNumber:   phoneNumber,
					Amount:        req.Amount,
					Destination:   req.Destination,
					Network:       networkCode,                      // Assuming service name is used as network
					TransactionId: transaction.TransactionRefNumber, // Use the request ID as the transaction ID
					CallbackUrl:   callbackurl,                      // Optional field for callback URL
					PrepaidId:     corpInfo.PrepaidId,
					AuthKey:       authkey,
				}

				// Insert in INS Transactions table
				reqText, err := json.Marshal(tReq)
				if err != nil {
					log.Error("failed to marshal airtime request",
						"transaction_id", req.TransactionId,
						"error", err.Error())
				}

				insTransaction := models.Bil_ins_transactions{
					BilTransactionId:       transaction,
					Amount:                 req.Amount,
					Biller:                 biller,
					SenderAccountNumber:    phoneNumber,
					RecipientAccountNumber: req.Destination,
					Status:                 transaction.Status,
					Network:                billerCode,
					Request:                string(reqText),
					DateCreated:            time.Now(),
					DateModified:           time.Now(),
					CreatedBy:              1,
					ModifiedBy:             1,
					Active:                 1,
				}

				if _, err := models.AddBil_ins_transactions(ctx, &insTransaction); err != nil {
					log.Error("failed to create ins transaction record",
						"transaction_id", req.TransactionId,
						"error", err.Error())
					responseCode = false
					responseMessage = "Failed to create INS transaction record"
				}

				// Call the third-party service to process the request.
				// NOTE: tReq/reqText (phone, destination, auth key) are NEVER logged.
				log.Info("processing airtime request with third-party service",
					"transaction_id", req.TransactionId)
				if thirdPartyResponse, err := thirdparty.ProcessAirtime(&c.Controller, tReq); err == nil {

					if thirdPartyResponse.ResponseCode == "0001" {
						// Transaction is pending
						// Update the transaction status to pending
						responseCode = true
						responseMessage = "Request is being processed"
						if status, err := models.GetStatus_codesByCode(ctx, "PENDING"); err == nil {
							transaction.Status = status
							if err := models.UpdateBil_transactionsById(ctx, transaction); err != nil {
								log.Error("failed to update transaction status",
									"transaction_id", req.TransactionId,
									"error", err.Error())
								responseCode = false
								responseMessage = "PENDING:: Failed to update transaction status"
							} else {
								// Prepare the response
								log.Info("transaction is pending", "transaction_id", req.TransactionId)
								responseCode = true
								responseMessage = "Request is being processed"
							}
						} else {
							log.Error("failed to get status for pending transaction",
								"transaction_id", req.TransactionId,
								"error", err.Error())
							responseCode = false
							responseMessage = "PENDING: Failed to get status for pending transaction"
						}
					} else if thirdPartyResponse.ResponseCode == "0000" {
						// Transaction is successful
						// Update the transaction status to successful
						responseCode = true
						responseMessage = "Request is successful"
						if status, err := models.GetStatus_codesByCode(ctx, "SUCCESS"); err == nil {
							transaction.Status = status
							if err := models.UpdateBil_transactionsById(ctx, transaction); err != nil {
								log.Error("failed to update transaction status",
									"transaction_id", req.TransactionId,
									"error", err.Error())
								responseCode = false
								responseMessage = "SUCCESS:: Failed to update transaction status"
							} else {
								// Prepare the response
								log.Info("transaction successful", "transaction_id", req.TransactionId)
								responseCode = true
								responseMessage = "Transaction successful"
							}
						} else {
							log.Error("failed to get status for successful transaction",
								"transaction_id", req.TransactionId,
								"error", err.Error())
							responseCode = false
							responseMessage = "SUCCESS:: Failed to get status for successful transaction"
						}
					} else {
						// Transaction failed
						// Update the transaction status to failed
						responseCode = false
						responseMessage = "Transaction failed"
						if status, err := models.GetStatus_codesByCode(ctx, "FAILED"); err == nil {
							transaction.Status = status
							if err := models.UpdateBil_transactionsById(ctx, transaction); err != nil {
								log.Error("failed to update transaction status",
									"transaction_id", req.TransactionId,
									"error", err.Error())
								responseCode = false
								responseMessage = "FAILED:: Failed to update transaction status"
							}
						} else {
							log.Error("failed to get status for failed transaction",
								"transaction_id", req.TransactionId,
								"error", err.Error())
							responseCode = false
							responseMessage = "FAILED:: Failed to get status for failed transaction"
						}
					}
					// Update requests response
					resText, err := json.Marshal(thirdPartyResponse)
					if err != nil {
						log.Error("failed to marshal response text",
							"transaction_id", req.TransactionId,
							"error", err.Error())
					}

					if v, err := models.GetRequestById(ctx, transaction.Request.RequestId); err == nil {
						v.RequestResponse = string(resText)
						v.DateModified = time.Now()
						if err := models.UpdateRequestById(ctx, v); err != nil {
							log.Error("failed to update request response",
								"request_id", strconv.FormatInt(v.RequestId, 10),
								"error", err.Error())
							responseCode = true
							responseMessage = "Success response:: Failed to update request response"
						} else {
							log.Info("request response updated successfully",
								"transaction_id", req.TransactionId)
						}
					} else {
						log.Error("failed to get request by id",
							"transaction_id", req.TransactionId,
							"error", err.Error())
					}
					c.Ctx.Output.SetStatus(200)

					if status, err := models.GetStatus_codesByCode(ctx, "IN_PROGRESS"); err == nil {
						airtimeResponse = responses.AirtimeResponseResult{
							PhoneNumber:       phoneNumber,
							Amount:            req.Amount,
							Network:           req.Network,
							Destination:       req.Destination,
							TransactionStatus: status.StatusDescription,
							TransactionDate:   time.Now().Format(time.RFC3339),
						}
					}
					// Prepare the response
					response := responses.AirtimeResponse{
						StatusCode:    responseCode,
						StatusMessage: responseMessage,
						Result:        &airtimeResponse,
					}
					c.Data["json"] = response
				} else {
					log.Error("failed to process third-party request",
						"transaction_id", req.TransactionId,
						"error", err.Error())
					responseCode = false
					responseMessage = "Failed to process third-party request"
				}
			} else {
				log.Error("failed to get biller",
					"transaction_id", req.TransactionId,
					"error", err.Error())
				responseCode = false
				responseMessage = "Failed to get biller"
			}
		} else {
			log.Error("failed to get corporate info",
				"transaction_id", req.TransactionId,
				"error", err.Error())
			responseCode = false
		}
	} else {
		log.Error("failed to get transaction by id",
			"transaction_id", req.TransactionId,
			"error", err.Error())
		responseCode = false
		responseMessage = "Failed to get transaction by ID"
	}

	response := responses.AirtimeResponse{
		StatusCode:    responseCode,
		StatusMessage: responseMessage,
		Result:        &airtimeResponse,
	}
	c.Data["json"] = response
	c.ServeJSON()
}

// DataBundles ...
// @Title Buy Data
// @Description create Request
// @Param	PhoneNumber		header 	string true		"header for Customer's phone number"
// @Param	SourceSystem		header 	string true		"header for Source system"
// @Param	body		body 	requests.DataBundleRequest	true		"body for Request content"
// @Success 201 {int} models.Request
// @Failure 403 body is empty
// @router /buy-bundle [post]
func (c *RequestController) BuyDataBundle() {
	var req requests.DataBundleRequest
	json.Unmarshal(c.Ctx.Input.RequestBody, &req)
	ctx := c.Ctx.Request.Context()
	log := trace.Logger(ctx, tracectx.ServiceName)

	// Validate the request

	// authorization := ctx.Input.Header("Authorization")
	phoneNumber := c.Ctx.Input.Header("PhoneNumber")
	// sourceSystem := c.Ctx.Input.Header("SourceSystem")

	responseCode := false
	responseMessage := "Request not processed"
	bundleResponse := responses.DataBundleResponseResult{
		PhoneNumber:       phoneNumber,
		Amount:            req.Amount,
		Network:           req.Network,
		Destination:       req.Destination,
		TransactionStatus: "PENDING",
		TransactionDate:   time.Now().Format(time.RFC3339),
	}

	// txnId, err := strconv.ParseInt(req.TransactionId, 10, 64)
	// if err != nil {
	// 	log.Error("invalid transaction id", "error", err.Error())
	// }

	// RETRY / DUPLICATE-PURCHASE RISK: same as BuyAirtime — a retry of the same
	// TransactionRefNumber re-invokes the provider with no idempotency guard.
	if transaction, err := models.GetBil_transactionsByTransactionRefNum(ctx, req.TransactionId); err == nil {
		// Go to fulfillment
		clientId, _ := strconv.ParseInt(req.ClientId, 10, 64)
		if corpInfo, err := models.GetCorporateinfoById(ctx, clientId); err == nil {
			// Formulate the request to send to the third-party service
			selectedBundle := requests.BundleKeyRequest{
				Bundle: req.BundleId,
			}

			callbackurl := ""
			if cbr, err := models.GetApplication_propertyByCode(ctx, "DATA_BUNDLE_CALLBACK_URL"); err == nil {
				callbackurl = cbr.PropertyValue
			} else {
				log.Error("failed to get callback url", "error", err.Error())
			}

			billerCode := "DATA_BUNDLE"
			biller, err := models.GetBillerByCode(ctx, billerCode)

			networkCode := helpers.GetNetworkCode(req.Network, billerCode)

			if err == nil {
				authkey := helpers.ConvertToBase64(corpInfo.ApiId + ":" + corpInfo.ApiKey)
				tReq := requests.DataBundleThirdPartyRequest{
					PhoneNumber:     phoneNumber,
					Amount:          req.Amount,
					Destination:     req.Destination,
					Network:         networkCode,                      // Assuming service name is used as network
					ClientReference: transaction.TransactionRefNumber, // Use the request ID as the transaction ID
					CallbackUrl:     callbackurl,                      // Optional field for callback URL
					ExtraData:       selectedBundle,                   // Assuming this is the bundle key request
					BundleId:        req.BundleId,                     // Assuming this is the bundle ID
					PrepaidId:       corpInfo.PrepaidId,
					AuthKey:         authkey,
				}

				// Insert in INS Transactions table
				reqText, err := json.Marshal(tReq)
				if err != nil {
					log.Error("failed to marshal data bundle request",
						"transaction_id", req.TransactionId,
						"error", err.Error())
				}

				insTransaction := models.Bil_ins_transactions{
					BilTransactionId:       transaction,
					Amount:                 req.Amount,
					Biller:                 biller,
					SenderAccountNumber:    phoneNumber,
					RecipientAccountNumber: req.Destination,
					Status:                 transaction.Status,
					Network:                billerCode,
					Request:                string(reqText),
					DateCreated:            time.Now(),
					DateModified:           time.Now(),
					CreatedBy:              1,
					ModifiedBy:             1,
					Active:                 1,
				}

				if _, err := models.AddBil_ins_transactions(ctx, &insTransaction); err != nil {
					log.Error("failed to create ins transaction record",
						"transaction_id", req.TransactionId,
						"error", err.Error())
					responseCode = false
					responseMessage = "Failed to create INS transaction record"
				}

				// Call the third-party service to process the request.
				// NOTE: tReq/reqText (phone, destination, auth key) are NEVER logged.
				log.Info("processing bundle request with third-party service",
					"transaction_id", req.TransactionId)
				if thirdPartyResponse, err := thirdparty.ProcessDataBundlePurchase(&c.Controller, tReq); err == nil {
					log.Info("third-party response received",
						"transaction_id", req.TransactionId,
						"response_code", thirdPartyResponse.ResponseCode)

					if thirdPartyResponse.ResponseCode == "0001" {
						// Transaction is pending
						// Update the transaction status to pending
						log.Info("transaction is pending, updating status to PENDING",
							"transaction_id", req.TransactionId)
						responseCode = true
						responseMessage = "Request is being processed"
						if status, err := models.GetStatus_codesByCode(ctx, "PENDING"); err == nil {
							transaction.Status = status
							if err := models.UpdateBil_transactionsById(ctx, transaction); err != nil {
								log.Error("failed to update transaction status",
									"transaction_id", req.TransactionId,
									"error", err.Error())
								responseCode = false
								responseMessage = "PENDING:: Failed to update transaction status"
							} else {
								log.Info("transaction status updated to pending",
									"transaction_id", req.TransactionId)
								responseCode = true
								responseMessage = "Request is being processed"
							}
						} else {
							log.Error("failed to get status for pending transaction",
								"transaction_id", req.TransactionId,
								"error", err.Error())
							responseCode = false
							responseMessage = "PENDING: Failed to get status for pending transaction"
						}
					} else if thirdPartyResponse.ResponseCode == "0000" {
						// Transaction is successful
						// Update the transaction status to successful
						responseCode = true
						responseMessage = "Request is successful"
						if status, err := models.GetStatus_codesByCode(ctx, "SUCCESS"); err == nil {
							transaction.Status = status
							if err := models.UpdateBil_transactionsById(ctx, transaction); err != nil {
								log.Error("failed to update transaction status",
									"transaction_id", req.TransactionId,
									"error", err.Error())
								responseCode = false
								responseMessage = "SUCCESS:: Failed to update transaction status"
							} else {
								// Prepare the response
								log.Info("transaction successful", "transaction_id", req.TransactionId)
								responseCode = true
								responseMessage = "Transaction successful"
							}
						} else {
							log.Error("failed to get status for successful transaction",
								"transaction_id", req.TransactionId,
								"error", err.Error())
							responseCode = false
							responseMessage = "SUCCESS:: Failed to get status for successful transaction"
						}
					} else {
						// Transaction failed
						// Update the transaction status to failed
						responseCode = false
						responseMessage = "Transaction failed"
						if status, err := models.GetStatus_codesByCode(ctx, "FAILED"); err == nil {
							transaction.Status = status
							if err := models.UpdateBil_transactionsById(ctx, transaction); err != nil {
								log.Error("failed to update transaction status",
									"transaction_id", req.TransactionId,
									"error", err.Error())
								responseCode = false
								responseMessage = "FAILED:: Failed to update transaction status"
							} else {
								log.Info("transaction status updated to failed",
									"transaction_id", req.TransactionId)
								responseCode = true
								responseMessage = "Transaction failed"
							}
						} else {
							log.Error("failed to get status for failed transaction",
								"transaction_id", req.TransactionId,
								"error", err.Error())
							responseCode = false
							responseMessage = "FAILED:: Failed to get status for failed transaction"
						}
					}

					resText, err := json.Marshal(thirdPartyResponse)
					if err != nil {
						log.Error("failed to marshal response text",
							"transaction_id", req.TransactionId,
							"error", err.Error())
					}
					if v, err := models.GetRequestById(ctx, transaction.Request.RequestId); err == nil {
						v.RequestResponse = string(resText)
						v.DateModified = time.Now()
						if err := models.UpdateRequestById(ctx, v); err != nil {
							log.Error("failed to update request response",
								"request_id", strconv.FormatInt(v.RequestId, 10),
								"error", err.Error())
							responseCode = false
							responseMessage = "Success response:: Failed to update request response"
						} else {
							log.Info("request response updated successfully",
								"transaction_id", req.TransactionId)
						}
					} else {
						log.Error("failed to get request by id",
							"transaction_id", req.TransactionId,
							"error", err.Error())
					}

					c.Ctx.Output.SetStatus(200)
					// Prepare the response

					if status, err := models.GetStatus_codesByCode(ctx, "IN_PROGRESS"); err == nil {
						// Create the response object
						bundleResponse = responses.DataBundleResponseResult{
							PhoneNumber:       phoneNumber,
							Amount:            req.Amount,
							Network:           req.Network,
							Destination:       req.Destination,
							TransactionStatus: status.StatusDescription,
							TransactionDate:   time.Now().Format(time.RFC3339),
						}
					}

					log.Info("bundle response built",
						"transaction_id", req.TransactionId,
						"status_message", responseMessage)
					response := responses.DataBundleResponse{
						StatusCode:    responseCode,
						StatusMessage: responseMessage,
						Result:        &bundleResponse,
					}
					c.Data["json"] = response
				} else {
					log.Error("failed to process third-party request",
						"transaction_id", req.TransactionId,
						"error", err.Error())
					responseCode = false
					responseMessage = "Failed to process third-party request"
					resp := responses.DataBundleResponse{
						StatusCode:    responseCode,
						StatusMessage: responseMessage,
						Result:        nil,
					}
					c.Data["json"] = resp
				}
			} else {
				log.Error("failed to create transaction record",
					"transaction_id", req.TransactionId,
					"error", err.Error())
				responseCode = false
				responseMessage = "Failed to create transaction record"
				resp := responses.DataBundleResponse{
					StatusCode:    responseCode,
					StatusMessage: responseMessage,
					Result:        nil,
				}
				c.Data["json"] = resp
			}
		} else {
			log.Error("failed to get corporate info",
				"transaction_id", req.TransactionId,
				"error", err.Error())
			responseCode = false
			responseMessage = "Failed to get corporate info"
		}
	}
	response := responses.DataBundleResponse{
		StatusCode:    responseCode,
		StatusMessage: responseMessage,
		Result:        nil,
	}
	c.Data["json"] = response

	log.Info("response sent",
		"transaction_id", req.TransactionId,
		"status_message", responseMessage)
	c.ServeJSON()
}

// GetBundles ...
// @Title Get Bundles
// @Description get data Bundles
// @Param	PhoneNumber		header 	string true		"header for Customer's phone number"
// @Param	SourceSystem		header 	string true		"header for Source system"
// @Param	networkId		path 	string	true		"The key for staticblock"
// @Param	destinationPhoneNumber		path 	string	true		"The key for staticblock"
// @Success 200 {object} models.Request
// @Failure 403 :network is empty
// @router /bundles/:networkId/:destinationPhoneNumber [get]
func (c *RequestController) GetBundles() {
	// idStr := c.Ctx.Input.Param(":id")

	// var sourceSystemQuery string
	phoneNumber := c.Ctx.Input.Header("PhoneNumber")
	sourceSystem := c.Ctx.Input.Header("SourceSystem")
	clientId := c.Ctx.Input.Header("ClientId")
	ctx := c.Ctx.Request.Context()
	log := trace.Logger(ctx, tracectx.ServiceName)
	// id, _ := strconv.ParseInt(idStr, 0, 64)
	// var network string
	// NOTE: phone numbers and the third-party auth key are NEVER logged.
	log.Info("get bundles request received", "source_system", sourceSystem)

	// if sourceSystemQuery != "" {
	// 	sourceSystemQuery = sourceSystemQuery + ","
	// }
	// sourceSystemQuery = sourceSystemQuery + "Operator__operator_name:" + sourceSystem

	// log.Info("about to query with source system", "source_system", sourceSystem)
	// if v := sourceSystemQuery; v != "" {
	// 	for _, cond := range strings.Split(v, ",") {
	// 		kv := strings.SplitN(cond, ":", 2)
	// 		if len(kv) != 2 {
	// 			log.Error("invalid query key/value pair")
	// 			c.Data["json"] = errors.New("error: invalid query key/value pair")
	// 			c.ServeJSON()
	// 			return
	// 		}
	// 		k, v := kv[0], kv[1]
	// 		query[k] = v
	// 	}
	// }

	responseCode := false
	responseMessage := "Request not processed"

	statusCode := "PENDING"

	networkIdStr := c.Ctx.Input.Param(":networkId")
	networkId, err := strconv.ParseInt(networkIdStr, 10, 64)
	if err != nil {
		log.Error("error converting network id", "error", err.Error())
	}
	destinationPhoneNumber := c.Ctx.Input.Param(":destinationPhoneNumber")
	proceed := false
	service := models.Services{}
	serviceName := "DATA_BUNDLE"
	if service_, err := models.GetServicesByCode(serviceName); err == nil {
		service = *service_
		proceed = true
	} else {
		log.Error("failed to get service", "error", err.Error())
		responseCode = false
		responseMessage = "Failed to get service"
		c.Data["json"] = responses.GetBundlesResponse{
			StatusCode:    responseCode,
			StatusMessage: responseMessage,
			Result:        nil,
		}

	}

	network := models.Networks{}
	if proceed {
		proceed = false
		if network_, err := models.GetNetworksById(networkId); err != nil {
			log.Error("an error occurred getting networks", "error", err.Error())
			c.Data["json"] = err.Error()
			if network_, err := models.GetNetworksByCode(ctx, networkIdStr+"_"+service.ServiceCode); err != nil {
				log.Error("an error occurred getting networks", "error", err.Error())
				c.Data["json"] = err.Error()
			} else {
				log.Info("network found by code", "network_code", network_.NetworkCode)
				network = *network_
				proceed = true

			}
		} else {
			network = *network_
			proceed = true
		}
	}

	if proceed {
		if cust, err := models.GetCustomerByPhoneNumber(phoneNumber); err == nil {
			if status, err := models.GetStatus_codesByCode(ctx, statusCode); err == nil {
				serviceName := "FETCH"
				if service, err := models.GetServicesByName(serviceName); err == nil {
					v := models.Request{
						CustId:          cust,
						Request:         "/" + networkIdStr + "/" + destinationPhoneNumber,
						RequestType:     service.ServiceName,
						RequestStatus:   status.StatusDescription,
						RequestAmount:   0.0,
						RequestResponse: "",
						RequestDate:     time.Now(),
						DateCreated:     time.Now(),
						DateModified:    time.Now(),
					}
					if _, err := models.AddRequest(ctx, &v); err == nil {
						// Assuming the networkId is passed as a query parameter
						clientId_, _ := strconv.ParseInt(clientId, 10, 64)
						if corpInfo, err := models.GetCorporateinfoById(ctx, clientId_); err == nil {
							thirdPartyNetworkId := network.NetworkReferenceId

							// call the third-party service to get bundles
							if thirdPartyNetworkId == "" {
								c.Data["json"] = "Network not found"
								c.ServeJSON()
								return
							}
							// networkCode := helpers.GetNetworkCode(req.Network, service.ServiceCode)
							authkey := helpers.ConvertToBase64(corpInfo.ApiId + ":" + corpInfo.ApiKey)
							// NOTE: the auth key is a SECRET and is never logged.
							log.Info("fetching bundles for network", "network_ref", thirdPartyNetworkId)
							bundles, err := thirdparty.GetDataBundles(&c.Controller, thirdPartyNetworkId, destinationPhoneNumber, corpInfo.PrepaidId, authkey)

							if err == nil {
								if bundles.ResponseCode == "0000" {
									// Transaction is successful
									// Update the transaction status to successful
									responseCode = true
									responseMessage = "Request is successful"
									// Prepare the response
									log.Info("bundles fetched successfully",
										"response_code", bundles.ResponseCode)
									resp := responses.GetBundlesResponse{
										StatusCode:    responseCode,
										StatusMessage: responseMessage,
										Result:        bundles.Data,
									}
									c.Data["json"] = resp
								} else {
									// Transaction failed
									// Update the transaction status to failed
									responseCode = false
									responseMessage = "Transaction failed"
									// NOTE: bundles.Message may echo the destination
									// phone number — only the response code is logged.
									log.Error("failed to fetch bundles",
										"response_code", bundles.ResponseCode)
									// c.Data["json"] = bundles
									resp := responses.GetBundlesResponse{
										StatusCode:    responseCode,
										StatusMessage: responseMessage,
										Result:        nil,
									}
									c.Data["json"] = resp
								}
							} else {
								log.Error("failed to fetch bundles", "error", err.Error())
								responseCode = false
								responseMessage = "Failed to fetch bundles"
								c.Data["json"] = responses.GetBundlesResponse{
									StatusCode:    responseCode,
									StatusMessage: responseMessage,
									Result:        nil,
								}
							}
						} else {
							log.Error("failed to get corporate info", "error", err.Error())
							responseCode = false
							responseMessage = "Failed to get corporate info"
						}
					} else {
						log.Error("adding request failed", "error", err.Error())
						responseCode = false
						responseMessage = "Failed to add request"
						resp := responses.GetBundlesResponse{
							StatusCode:    responseCode,
							StatusMessage: responseMessage,
							Result:        nil,
						}
						c.Data["json"] = resp
					}
				} else {
					log.Error("failed to get service", "error", err.Error())
					responseCode = false
					responseMessage = "Failed to get service"
					c.Data["json"] = responses.GetBundlesResponse{
						StatusCode:    responseCode,
						StatusMessage: responseMessage,
						Result:        nil,
					}

				}
			} else {
				log.Error("failed to create transaction record", "error", err.Error())
				responseCode = false
				responseMessage = "Failed to create transaction record"
				resp := responses.GetBundlesResponse{
					StatusCode:    responseCode,
					StatusMessage: responseMessage,
					Result:        nil,
				}
				c.Data["json"] = resp
			}
		} else {
			log.Error("customer not found", "error", err.Error())
			responseCode = false
			responseMessage = "Failed to create transaction record"
			resp := responses.GetBundlesResponse{
				StatusCode:    responseCode,
				StatusMessage: responseMessage,
				Result:        nil,
			}
			c.Data["json"] = resp
		}
	} else {
		// NOTE: the outer err here may be nil (e.g. network-id parse succeeded but
		// a lookup inside the branch failed) — do not dereference it.
		log.Error("failed to get networks")
		responseCode = false
		responseMessage = "Failed to get networks"
		c.Data["json"] = responses.GetBundlesResponse{
			StatusCode:    responseCode,
			StatusMessage: responseMessage,
			Result:        nil,
		}
	}

	c.ServeJSON()
}

// GetOne ...
// @Title Get One
// @Description get Request by id
// @Param	id		path 	string	true		"The key for staticblock"
// @Success 200 {object} models.Request
// @Failure 403 :id is empty
// @router /:id [get]
func (c *RequestController) GetOne() {
	idStr := c.Ctx.Input.Param(":id")
	id, _ := strconv.ParseInt(idStr, 0, 64)
	v, err := models.GetRequestById(c.Ctx.Request.Context(), id)
	if err != nil {
		c.Data["json"] = err.Error()
	} else {
		c.Data["json"] = v
	}
	c.ServeJSON()
}

// BilTransactions ...
// @Title Airtime and Data Bundle Transactions
// @Description get Request
// @Param	query	query	string	false	"Filter. e.g. col1:v1,col2:v2 ..."
// @Param	fields	query	string	false	"Fields returned. e.g. col1,col2 ..."
// @Param	sortby	query	string	false	"Sorted-by fields. e.g. col1,col2 ..."
// @Param	order	query	string	false	"Order corresponding to each sortby field, if single value, apply to all sortby fields. e.g. desc,asc ..."
// @Param	limit	query	string	false	"Limit the size of result set. Must be an integer"
// @Param	offset	query	string	false	"Start position of result set. Must be an integer"
// @Success 200 {object} models.Request
// @Failure 403
// @router /bil-transactions/ [get]
func (c *RequestController) BilTransactions() {
	var fields []string
	var sortby []string
	var order []string
	var query = make(map[string]string)
	var limit int64 = 12
	var offset int64

	// fields: col1,col2,entity.col3
	if v := c.GetString("fields"); v != "" {
		fields = strings.Split(v, ",")
	}
	// limit: 10 (default is 10)
	if v, err := c.GetInt64("limit"); err == nil {
		limit = v
	}
	// offset: 0 (default is 0)
	if v, err := c.GetInt64("offset"); err == nil {
		offset = v
	}
	// sortby: col1,col2
	if v := c.GetString("sortby"); v != "" {
		sortby = strings.Split(v, ",")
	}
	// order: desc,asc
	if v := c.GetString("order"); v != "" {
		order = strings.Split(v, ",")
	}
	// query: k:v,k:v
	if v := c.GetString("query"); v != "" {
		for _, cond := range strings.Split(v, ",") {
			kv := strings.SplitN(cond, ":", 2)
			if len(kv) != 2 {
				c.Data["json"] = errors.New("error: invalid query key/value pair")
				c.ServeJSON()
				return
			}
			k, v := kv[0], kv[1]
			query[k] = v
		}
	}

	query["BilTransactionId__Service__ServiceCode__in"] = "AIRTIME,DATA_BUNDLE"

	statusCode := "500"
	statusMessage := "No records found"

	bilTransactions := []*responses.BilTransactionsData{}

	// NOTE: full records (which contain sender/recipient phone numbers) are
	// NEVER logged — only the mapped response is returned to the client.
	l, err := models.GetAllBil_ins_transactions(c.Ctx.Request.Context(), query, fields, sortby, order, offset, limit)
	if err != nil {
		c.Data["json"] = err.Error()

		statusCode = "500"
		statusMessage = "An error occurred" + err.Error()
	} else {
		if len(l) > 0 {
			for _, record := range l {
				bilTxn, ok := record.(models.Bil_ins_transactions)
				if ok {
					bilTransaction := responses.BilTransactionsData{
						TransactionId:        bilTxn.BilInsTransactionId,
						TransactionRefNumber: bilTxn.BilTransactionId.TransactionRefNumber,
						Service:              bilTxn.BilTransactionId.Service.ServiceName,
						TransactionBy:        bilTxn.BilTransactionId.TransactionBy.FullName,
						Amount:               bilTxn.BilTransactionId.Amount,
						TransactingCurrency:  bilTxn.BilTransactionId.TransactingCurrency,
						SourceChannel:        bilTxn.BilTransactionId.SourceChannel,
						Source:               bilTxn.SenderAccountNumber,
						Destination:          bilTxn.RecipientAccountNumber,
						Charge:               bilTxn.BilTransactionId.Charge,
						Status:               bilTxn.BilTransactionId.Status.StatusCode,
						DateCreated:          bilTxn.DateCreated.Format(time.RFC3339),
						DateModified:         bilTxn.DateModified.Format(time.RFC3339),
						CreatedBy:            bilTxn.CreatedBy,
						ModifiedBy:           bilTxn.ModifiedBy,
						Active:               bilTxn.Active,
						BillerName:           bilTxn.Biller.BillerName,
						NetworkName:          bilTxn.Network,
					}

					bilTransactions = append(bilTransactions, &bilTransaction)

				}
			}

			statusCode = "200"
			statusMessage = "Records found"
		} else {
			statusCode = "204"
			statusMessage = "No records found"
		}
	}

	response := responses.BilTransactionsListResponse{
		StatusCode:    statusCode,
		StatusMessage: statusMessage,
		Result:        bilTransactions,
	}
	c.Data["json"] = response
	c.ServeJSON()
}

// Put ...
// @Title Put
// @Description update the Request
// @Param	id		path 	string	true		"The id you want to update"
// @Param	body		body 	models.Request	true		"body for Request content"
// @Success 200 {object} models.Request
// @Failure 403 :id is not int
// @router /:id [put]
func (c *RequestController) Put() {
	idStr := c.Ctx.Input.Param(":id")
	id, _ := strconv.ParseInt(idStr, 0, 64)
	v := models.Request{RequestId: id}
	json.Unmarshal(c.Ctx.Input.RequestBody, &v)
	if err := models.UpdateRequestById(c.Ctx.Request.Context(), &v); err == nil {
		c.Data["json"] = "OK"
	} else {
		c.Data["json"] = err.Error()
	}
	c.ServeJSON()
}

// Delete ...
// @Title Delete
// @Description delete the Request
// @Param	id		path 	string	true		"The id you want to delete"
// @Success 200 {string} delete success!
// @Failure 403 id is empty
// @router /:id [delete]
func (c *RequestController) Delete() {
	idStr := c.Ctx.Input.Param(":id")
	id, _ := strconv.ParseInt(idStr, 0, 64)
	if err := models.DeleteRequest(id); err == nil {
		c.Data["json"] = "OK"
	} else {
		c.Data["json"] = err.Error()
	}
	c.ServeJSON()
}
