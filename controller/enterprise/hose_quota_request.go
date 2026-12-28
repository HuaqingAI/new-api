package enterprise

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	dtoenterprise "github.com/QuantumNous/new-api/dto/enterprise"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	entservice "github.com/QuantumNous/new-api/service/enterprise"
	"github.com/gin-gonic/gin"
)

func GetHoseQuotaContext(c *gin.Context) {
	tenantID, ok := parseMembershipTenantIdQuery(c)
	if !ok {
		return
	}
	departmentID, _ := strconv.Atoi(c.Query("department_id"))
	budgetID, _ := strconv.Atoi(c.Query("department_budget_id"))
	identity, verified := middleware.GetSessionAuthIdentity(c)
	result := entservice.HoseQuotaContext{Enabled: true, IdentityStatus: "unverified", WalletScope: "user_wallet_total", ReasonMaxLength: entservice.QuotaRequestReasonMaxLength}
	var err error
	if !verified {
		err = entservice.QuotaRequestHoseError("HOSE_DINGTALK_LOGIN_REQUIRED")
	} else {
		api, apiErr := newHoseQuotaAPI()
		if apiErr != nil {
			err = apiErr
		} else {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
			defer cancel()
			result, err = entservice.NewHoseQuotaRequestService(model.DB, api).Context(ctx, identity, tenantID, departmentID, budgetID)
		}
	}
	if err != nil {
		failure := classifyHoseQuotaError(err)
		result.CanSubmit = false
		result.BlockingCode = failure.Code
		result.Message = failure.Error()
		logHoseQuotaAuthorizationFailure(c, failure)
	}
	common.ApiSuccess(c, result)
}

func ListHoseQuotaFlows(c *gin.Context) {
	tenantID, ok := parseMembershipTenantIdQuery(c)
	if !ok {
		return
	}
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok {
		writeHoseQuotaError(c, entservice.QuotaRequestHoseError("HOSE_DINGTALK_LOGIN_REQUIRED"))
		return
	}
	count := 0
	if c.Query("page_size") != "" {
		var err error
		count, err = strconv.Atoi(c.Query("page_size"))
		if err != nil {
			writeHoseQuotaError(c, entservice.ErrQuotaRequestInvalidInput)
			return
		}
	}
	api, err := newHoseQuotaAPI()
	if err != nil {
		writeHoseQuotaError(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	result, err := entservice.NewHoseQuotaRequestService(model.DB, api).ListFlows(ctx, identity, tenantID, c.Query("cursor"), count, c.Query("state"))
	if err != nil {
		writeHoseQuotaError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func GetHoseQuotaFlow(c *gin.Context) {
	tenantID, ok := parseMembershipTenantIdQuery(c)
	if !ok {
		return
	}
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok {
		writeHoseQuotaError(c, entservice.QuotaRequestHoseError("HOSE_DINGTALK_LOGIN_REQUIRED"))
		return
	}
	api, err := newHoseQuotaAPI()
	if err != nil {
		writeHoseQuotaError(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	defer cancel()
	result, err := entservice.NewHoseQuotaRequestService(model.DB, api).GetFlow(ctx, identity, tenantID, c.Param("flow_id"))
	if err != nil {
		writeHoseQuotaError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"item": result})
}

func mapQuotaRequestHoseSummary(item *entservice.QuotaRequestHoseSummary) *dtoenterprise.QuotaRequestHoseSummary {
	if item == nil {
		return nil
	}
	return &dtoenterprise.QuotaRequestHoseSummary{FlowID: item.FlowID, Code: item.Code, State: item.State, Mode: item.Mode, RequestedAmountUSD: item.RequestedAmountUSD, VerifiedAt: item.VerifiedAt}
}

func classifyHoseQuotaError(err error) *entservice.QuotaRequestHoseFailure {
	var failure *entservice.QuotaRequestHoseFailure
	if errors.As(err, &failure) {
		return failure
	}
	code := "HOSE_UNAVAILABLE"
	switch {
	case errors.Is(err, entservice.ErrHoseNotConfigured):
		code = "HOSE_NOT_CONFIGURED"
	case errors.Is(err, entservice.ErrHoseInvalidIdentity), errors.Is(err, entservice.ErrHoseScopeMismatch):
		code = "HOSE_IDENTITY_MISMATCH"
	case errors.Is(err, entservice.ErrHoseTemplateInvalid):
		code = "HOSE_TEMPLATE_INCOMPATIBLE"
	case errors.Is(err, entservice.ErrHoseRejected):
		code = "HOSE_SUBMISSION_REJECTED"
	case errors.Is(err, entservice.ErrHoseUncertain):
		code = "HOSE_SUBMISSION_UNCONFIRMED"
	case errors.Is(err, entservice.ErrHoseNotFound):
		code = "HOSE_FLOW_NOT_ELIGIBLE"
	}
	result := entservice.QuotaRequestHoseError(code)
	result.RequireManualCheck = code == "HOSE_SUBMISSION_UNCONFIRMED"
	var upstream *entservice.HoseError
	if errors.As(err, &upstream) {
		result.FlowID = upstream.FlowID
		result.RequireManualCheck = result.RequireManualCheck || upstream.Uncertain || upstream.FlowID != ""
	}
	return result
}

func writeHoseQuotaError(c *gin.Context, err error) {
	var failure *entservice.QuotaRequestHoseFailure
	var upstream *entservice.HoseError
	if !errors.As(err, &failure) && !errors.As(err, &upstream) && !errors.Is(err, entservice.ErrHoseNotConfigured) && !errors.Is(err, entservice.ErrHoseInvalidIdentity) && !errors.Is(err, entservice.ErrHoseScopeMismatch) && !errors.Is(err, entservice.ErrHoseUnavailable) && !errors.Is(err, entservice.ErrHoseTemplateInvalid) && !errors.Is(err, entservice.ErrHoseRejected) && !errors.Is(err, entservice.ErrHoseUncertain) && !errors.Is(err, entservice.ErrHoseInvalidResponse) && !errors.Is(err, entservice.ErrHoseNotFound) {
		writeQuotaRequestError(c, err)
		return
	}
	failure = classifyHoseQuotaError(err)
	logHoseQuotaAuthorizationFailure(c, failure)
	common.ApiErrorStatus(c, http.StatusOK, common.NewMessage(failure.Error()), gin.H{"code": failure.Code, "hose_flow_id": failure.FlowID, "hose_code": failure.HoseCode, "require_manual_check": failure.RequireManualCheck})
}

func logHoseQuotaAuthorizationFailure(c *gin.Context, failure *entservice.QuotaRequestHoseFailure) {
	if failure.Code == "HOSE_DINGTALK_LOGIN_REQUIRED" || failure.Code == "HOSE_IDENTITY_MISMATCH" || failure.Code == "HOSE_IDENTITY_UNAVAILABLE" {
		logger.LogWarn(c.Request.Context(), common.LogText("Hose quota authorization rejected: user_id=%d code=%s", c.GetInt("id"), failure.Code))
	}
}
