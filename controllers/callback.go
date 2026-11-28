package controllers

import (
	"airtime_payment_service/internal/logging"
	"airtime_payment_service/models"
	"airtime_payment_service/structs/requests"
	"airtime_payment_service/structs/responses"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/beego/beego/v2/core/logs"
	beego "github.com/beego/beego/v2/server/web"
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
// @Param	body		body 	requests.CallbackRequest	true		"body for Callback content"
// @Success 201 {object} responses.CallbackResponse
// @Failure 403 body is empty
// @router /process [post]
func (c *CallbackController) Post() {
	ctx := c.Ctx.Request.Context()
	log := logging.L(ctx)

	// NOTE: callback payloads are never logged (PII / provider data).
	var v requests.CallbackRequest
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
		transactionId = *v.Data.ClientReference
	}
	// Record the provider reference as a business field. The callback payload is
	// treated as untrusted and is never logged.
	logging.SetBusiness(ctx, "callback", transactionId)
	log.Info("callback received",
		slog.String("client_reference", transactionId),
		slog.String("response_code", v.ResponseCode),
	)
	logs.Info("About to get transaction by ID: ", transactionId)
	if resp, err := models.GetBil_transactionsByTransactionRefNum(c.Ctx.Request.Context(), transactionId); err == nil {
		logs.Info("Request ID: ", resp.Request.RequestId)
		if resp != nil {
			// Update the transaction status
			statusCode := "SUCCESS"
			if v.ResponseCode == "0000" {
				statusCode = "SUCCESS"
			} else {
				// Handle error in callback
				statusCode = "FAILED"

			}

			status, err := models.GetStatus_codesByCode(c.Ctx.Request.Context(), statusCode)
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
				logs.Error("Failed to marshal callback request: %v", err)
				// c.Data["json"] = "Invalid request format"
				// c.ServeJSON()
				// return
			}

			if err := models.UpdateBil_transactionsById(c.Ctx.Request.Context(), resp); err != nil {
				logs.Info("Failed to update transaction status: %v", err)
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
				// c.Data["json"] = map[string]string{"message": "Transaction updated successfully"}

				// Update request with callback data

				var fields []string
				var sortby []string
				var order []string
				var query = make(map[string]string)
				var limit int64 = 10
				var offset int64

				billerCode := models.Billers{}

				query["BilTransactionId__TransactionId"] = strconv.FormatInt(resp.TransactionId, 10)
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

				if insTransactions, err := models.GetAllBil_ins_transactions(query, fields, sortby, order, offset, limit); err == nil {
					for _, insTransaction := range insTransactions {
						insTrans := insTransaction.(models.Bil_ins_transactions)
						if insTrans.BilTransactionId != nil && insTrans.BilTransactionId.TransactionId == resp.TransactionId {
							logs.Info("Found associated bill ins transaction: ", insTrans.BilInsTransactionId)
							billInsTransaction := insTrans
							billInsTransaction.DateModified = time.Now()
							billInsTransaction.Response = string(resText)

							billerCode = *billInsTransaction.Biller
							if err := models.UpdateBil_ins_transactionsById(&billInsTransaction); err != nil {
								logs.Error("Failed to update bill ins transaction: %v", err)
							} else {
								logs.Info("Bill ins transaction updated successfully")
							}
						}
					}
				} else {
					logs.Error("Failed to retrieve bill ins transactions: %v", err)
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

				if _, err := models.AddBil_ins_transactions(c.Ctx.Request.Context(), &insTransaction); err != nil {
					logs.Error("Failed to add bill ins transaction: %v", err)
				} else {
					logs.Info("Bill ins transaction added successfully")
				}

				logs.Info("Callback response text: %s", string(resText))
				logs.Info("Updating request", resp.Request.RequestId, " with callback response")
				if request, err := models.GetRequestById(c.Ctx.Request.Context(), resp.Request.RequestId); err == nil {
					logs.Info("Found request: ", request.RequestId)
					request.CallbackResponse = string(resText)

					request.DateModified = time.Now()
					if err := models.UpdateRequestById(c.Ctx.Request.Context(), request); err != nil {
						logs.Error("Failed to update request: %v", err)
						// c.Data["json"] = "Failed to update request"
						// c.ServeJSON()
						// return
					} else {
						logs.Info("Request updated successfully with callback response")
					}
				} else {
					logs.Error("Failed to retrieve request by ID: %v", err)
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
			logs.Info("Transaction not found for ID: %s", transactionId)
			responseCode = false
			responseMessage = "Transaction not found"
			resp := responses.CallbackResponse{
				StatusCode:    responseCode,
				StatusMessage: responseMessage,
				Result:        "FAILED",
			}
			c.Data["json"] = resp
			// c.Data["json"] = map[string]string{"error": "Transaction not found"}
			c.Ctx.Output.SetStatus(200)
		}
	} else {
		c.Data["json"] = map[string]string{"error": "Failed to retrieve transaction"}
		logs.Info("Failed to retrieve transaction: %s", err.Error())
		responseCode = false
		responseMessage = "Failed to retrieve transaction"
		resp := responses.CallbackResponse{
			StatusCode:    responseCode,
			StatusMessage: responseMessage,
			Result:        "FAILED",
		}
		c.Data["json"] = resp
		// c.Data["json"] = map[string]string{"error": "Transaction not found"}
		c.Ctx.Output.SetStatus(200)
	}

	c.ServeJSON()
}
