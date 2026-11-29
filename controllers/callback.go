package controllers

import (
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

// CallbackController operations for Callback
type CallbackController struct {
	beego.Controller
}

// URLMapping ...
func (c *CallbackController) URLMapping() {
	c.Mapping("Post", c.Post)
}

// Post ...
// @Title Create
// @Description create Callback
// @Param	body		body	requests.CallbackRequest	true		"body for Callback content"
// @Success 201 {object} responses.CallbackResponse
// @Failure 403 body is empty
// @router /process [post]
func (c *CallbackController) Post() {
	var v requests.CallbackRequest
	ctx := c.Ctx.Request.Context()
	log := trace.Logger(ctx, tracectx.ServiceName)

	// NOTE: the raw callback request/response payloads are NEVER logged (they may
	// contain PII / provider secrets). Only the resolved business identifiers are.
	log.Info("callback received")
	if err := json.Unmarshal(c.Ctx.Input.RequestBody, &v); err != nil {
		c.Data["json"] = map[string]string{"error": "Invalid request body"}
		c.Ctx.Output.SetStatus(400)
		c.ServeJSON()
		return
	}

	responseCode := false
	responseMessage := "Invalid request"

	// Handle successful callback
	transactionId := ""
	if v.Data.ClientReference != nil {
		log.Info("callback transaction reference", "transaction_ref", *v.Data.ClientReference)
		transactionId = *v.Data.ClientReference
	}
	log.Info("callback resolving transaction", "transaction_ref", transactionId)
	if resp, err := models.GetBil_transactionsByTransactionRefNum(ctx, transactionId); err == nil {
		log.Info("callback transaction resolved", "transaction_ref", transactionId, "request_id", resp.Request.RequestId)
		if resp != nil {
			// Update the transaction status
			statusCode := "SUCCESS"
			if v.ResponseCode == "0000" {
				statusCode = "SUCCESS"
			} else {
				// Handle error in callback
				statusCode = "FAILED"

			}

			status, err := models.GetStatus_codesByCode(ctx, statusCode)
			if err == nil {
				resp.Status = status
				resp.DateModified = time.Now()
				if v.Data.ExternalTransactionId != nil {
					resp.ExternalReferenceNumber = *v.Data.ExternalTransactionId
				}
				if v.Data.Meta != nil {
					commission, err := strconv.ParseFloat(v.Data.Meta.Commission, 64)
					if err != nil {
						c.Data["json"] = map[string]string{"error": "Invalid commission value"}
						c.Ctx.Output.SetStatus(400)
						c.ServeJSON()
						return
					}
					resp.Commission = commission
				}
			} else {
				c.Data["json"] = map[string]string{"error": "Status code not found"}
				c.Ctx.Output.SetStatus(404)
			}

			resText, err := json.Marshal(v)
			if err != nil {
				log.Error("callback marshal failed", "transaction_ref", transactionId, "error", err.Error())
			}

			if err := models.UpdateBil_transactionsById(ctx, resp); err != nil {
				log.Error("callback update transaction failed", "transaction_ref", transactionId, "error", err.Error())
				responseCode = false
				responseMessage = "Failed to update transaction status"
				resp := responses.CallbackResponse{
					StatusCode:    responseCode,
					StatusMessage: responseMessage,
					Result:        "FAILED",
				}
				c.Data["json"] = resp
				c.Ctx.Output.SetStatus(200)
			} else {
				// Update request with callback data

				var fields []string
				var sortby []string
				var order []string
				var query = make(map[string]string)
				var limit int64 = 10
				var offset int64

				billerCode := models.Billers{}

				query["BilTransactionId__TransactionId__in"] = strconv.FormatInt(resp.TransactionId, 10)
				if v := c.GetString("query"); v != "" {
					for _, cond := range strings.Split(v, ",") {
						kv := strings.SplitN(cond, ":", 2)
						if len(kv) != 2 {
							c.Data["json"] = errors.New("Error: invalid query key/value pair")
							c.ServeJSON()
							return
						}
						k, v := kv[0], kv[1]
						query[k] = v
					}
				}

				if insTransactions, err := models.GetAllBil_ins_transactions(ctx, query, fields, sortby, order, offset, limit); err == nil {
					for _, insTransaction := range insTransactions {
						insTrans := insTransaction.(models.Bil_ins_transactions)
						if insTrans.BilTransactionId != nil && insTrans.BilTransactionId.TransactionId == resp.TransactionId {
							log.Info("callback bill ins found", "bil_ins_id", insTrans.BilInsTransactionId)
							billInsTransaction := insTrans
							billInsTransaction.DateModified = time.Now()
							billInsTransaction.Response = string(resText)

							billerCode = *billInsTransaction.Biller
							if err := models.UpdateBil_ins_transactionsById(ctx, &billInsTransaction); err != nil {
								log.Error("callback update bill ins failed", "bil_ins_id", insTrans.BilInsTransactionId, "error", err.Error())
							} else {
								log.Info("callback bill ins updated", "bil_ins_id", insTrans.BilInsTransactionId)
							}
						}
					}
				} else {
					log.Error("callback retrieve bill ins failed", "transaction_ref", transactionId, "error", err.Error())
				}

				insTransaction := models.Bil_ins_transactions{
					BilTransactionId:       resp,
					Amount:                 v.Data.Amount,
					Biller:                 &billerCode,
					SenderAccountNumber:    resp.Source,
					RecipientAccountNumber: resp.Destination,
					Network:                billerCode.BillerCode,
					Request:                string(resText),
					DateCreated:            time.Now(),
					DateModified:           time.Now(),
					CreatedBy:              1,
					ModifiedBy:             1,
					Active:                 1,
				}

				if _, err := models.AddBil_ins_transactions(ctx, &insTransaction); err != nil {
					log.Error("callback add bill ins failed", "transaction_ref", transactionId, "error", err.Error())
				} else {
					log.Info("callback bill ins added", "transaction_ref", transactionId)
				}

				// Provider reference is a business field; safe to log (not a secret/token).
				providerRef := ""
				if v.Data.ExternalTransactionId != nil {
					providerRef = *v.Data.ExternalTransactionId
				}
				log.Info("callback provider reference", "transaction_ref", transactionId, "provider_reference", providerRef)
				if request, err := models.GetRequestById(ctx, resp.Request.RequestId); err == nil {
					log.Info("callback request resolved", "request_id", request.RequestId)
					request.CallbackResponse = string(resText)

					request.DateModified = time.Now()
					if err := models.UpdateRequestById(ctx, request); err != nil {
						log.Error("callback update request failed", "request_id", request.RequestId, "error", err.Error())
					} else {
						log.Info("callback request updated", "request_id", request.RequestId)
					}
				} else {
					log.Error("callback retrieve request failed", "request_id", resp.Request.RequestId, "error", err.Error())
				}

				responseCode = true
				responseMessage = "Transaction updated successfully"
				resp := responses.CallbackResponse{
					StatusCode:    responseCode,
					StatusMessage: responseMessage,
					Result:        "SUCCESS",
				}
				c.Data["json"] = resp
				c.Ctx.Output.SetStatus(200)
			}
		} else {
			log.Info("callback transaction not found", "transaction_ref", transactionId)
			responseCode = false
			responseMessage = "Transaction not found"
			resp := responses.CallbackResponse{
				StatusCode:    responseCode,
				StatusMessage: responseMessage,
				Result:        "FAILED",
			}
			c.Data["json"] = resp
			c.Ctx.Output.SetStatus(200)
		}
	} else {
		c.Data["json"] = map[string]string{"error": "Failed to retrieve transaction"}
		log.Error("callback transaction lookup failed", "transaction_ref", transactionId, "error", err.Error())
		responseCode = false
		responseMessage = "Failed to retrieve transaction"
		resp := responses.CallbackResponse{
			StatusCode:    responseCode,
			StatusMessage: responseMessage,
			Result:        "FAILED",
		}
		c.Data["json"] = resp
		c.Ctx.Output.SetStatus(200)
	}

	c.ServeJSON()
}
