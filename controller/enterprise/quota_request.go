package enterprise

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	dtoenterprise "github.com/QuantumNous/new-api/dto/enterprise"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	entservice "github.com/QuantumNous/new-api/service/enterprise"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var newHoseQuotaAPI = func() (entservice.HoseAPI, error) { return entservice.NewHoseClientFromEnv() }

func SubmitQuotaRequest(c *gin.Context) {
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok {
		writeHoseQuotaError(c, entservice.QuotaRequestHoseError("HOSE_DINGTALK_LOGIN_REQUIRED"))
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 64*1024))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	var fields map[string]common.RawMessage
	if common.Unmarshal(data, &fields) != nil || fields == nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	for key := range fields {
		switch key {
		case "tenant_id", "department_id", "department_budget_id", "budget_mode", "requested_quota", "requested_amount_usd", "request_reason", "idempotency_key", "hose":
		default:
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
			return
		}
	}
	if raw, ok := fields["hose"]; ok {
		var hoseFields map[string]common.RawMessage
		if common.Unmarshal(raw, &hoseFields) != nil {
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
			return
		}
		for key := range hoseFields {
			if key != "mode" && key != "flow_id" {
				common.ApiErrorI18n(c, i18n.MsgInvalidParams)
				return
			}
		}
	}
	var req dtoenterprise.SubmitQuotaRequestRequest
	if err := common.Unmarshal(data, &req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}

	if req.Hose == nil {
		writeHoseQuotaError(c, entservice.QuotaRequestHoseError("QUOTA_REQUEST_HOSE_MODE_REQUIRED"))
		return
	}
	api, _ := newHoseQuotaAPI()
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	result, err := entservice.NewHoseQuotaRequestService(model.DB, api).Submit(ctx, entservice.HoseQuotaRequestInput{Identity: identity, TenantID: tenantId, DepartmentID: req.DepartmentId, DepartmentBudgetID: req.DepartmentBudgetId, BudgetMode: req.BudgetMode, RequestedAmountUSD: req.RequestedAmountUSD, RequestedQuota: req.RequestedQuota, RequestReason: req.RequestReason, IdempotencyKey: req.IdempotencyKey, Mode: req.Hose.Mode, FlowID: req.Hose.FlowID})
	if err != nil {
		writeHoseQuotaError(c, err)
		return
	}
	common.ApiSuccess(c, dtoenterprise.QuotaRequestResponse{
		Item:     mapQuotaRequestItemDTO(result.Item),
		HoseLink: mapQuotaRequestHoseSummary(&result.Link),
	})
}

func ListQuotaRequests(c *gin.Context) {
	var query dtoenterprise.QuotaRequestListQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := requestTenantId(c, query.TenantId)
	if !ok {
		return
	}
	page := valueOrZero(query.Page)
	if page <= 0 {
		page = 1
	}
	if page > 1_000_000 {
		page = 1_000_000
	}
	pageSize := valueOrZero(query.PageSize)
	if pageSize <= 0 {
		pageSize = valueOrZero(query.Limit)
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 100
	}
	pageResult, err := entservice.NewQuotaRequestService(model.DB).ListPage(entservice.QuotaRequestListQuery{
		TenantId:         tenantId,
		DepartmentId:     valueOrZero(query.DepartmentId),
		RequesterUserId:  valueOrZero(query.RequesterUserId),
		RequesterKeyword: query.RequesterKeyword,
		ActorId:          c.GetInt("id"),
		IncludePending:   query.IncludePending == nil || *query.IncludePending,
		Limit:            pageSize,
		View:             query.View,
		Status:           query.Status,
		Page:             page,
		PageSize:         pageSize,
	})
	if err != nil {
		writeQuotaRequestError(c, err)
		return
	}
	result := make([]dtoenterprise.QuotaRequestItem, 0, len(pageResult.Items))
	for _, item := range pageResult.Items {
		result = append(result, *mapQuotaRequestItemDTO(item))
	}
	common.ApiSuccess(c, dtoenterprise.QuotaRequestListResponse{Items: result, Total: pageResult.Total, Page: page, PageSize: pageSize, Scope: query.View})
}

func GetQuotaRequest(c *gin.Context) {
	requestId, ok := parsePathInt(c, "id")
	if !ok {
		return
	}
	tenantId, ok := parseMembershipTenantIdQuery(c)
	if !ok {
		return
	}
	item, err := entservice.NewQuotaRequestService(model.DB).GetByID(tenantId, requestId, c.GetInt("id"))
	if err != nil {
		writeQuotaRequestError(c, err)
		return
	}
	common.ApiSuccess(c, dtoenterprise.QuotaRequestResponse{
		Item: mapQuotaRequestItemDTO(item),
	})
}

func GetQuotaRequestCapability(c *gin.Context) {
	departmentId, ok := parsePathInt(c, "department_id")
	if !ok {
		return
	}
	tenantId, ok := parseMembershipTenantIdQuery(c)
	if !ok {
		return
	}
	result, err := entservice.NewQuotaRequestService(model.DB).GetCapability(tenantId, departmentId, c.GetInt("id"))
	if err != nil {
		writeQuotaRequestError(c, err)
		return
	}
	budgets := make([]dtoenterprise.QuotaRequestCapabilityBudgetItem, 0, len(result.Budgets))
	for _, item := range result.Budgets {
		budgets = append(budgets, dtoenterprise.QuotaRequestCapabilityBudgetItem{
			Id:             item.Id,
			TenantId:       item.TenantId,
			DepartmentId:   item.DepartmentId,
			DepartmentName: item.DepartmentName,
			ScopeType:      item.ScopeType,
			Name:           item.Name,
			IsPublic:       item.IsPublic,
			Type:           item.Type,
			Status:         item.Status,
			TotalQuota:     item.TotalQuota,
			Remaining:      item.Remaining,
			AllocatedTotal: item.AllocatedTotal,
			CycleQuota:     item.CycleQuota,
			CycleType:      item.CycleType,
			CycleStartedAt: item.CycleStartedAt,
			CustomSeconds:  item.CustomSeconds,
			ExpiresAt:      item.ExpiresAt,
			ParentStatus:   item.ParentStatus,
			UsageRatio:     item.UsageRatio,
			ThresholdState: string(item.ThresholdState),
			CreatedAt:      item.CreatedAt,
			UpdatedAt:      item.UpdatedAt,
		})
	}
	common.ApiSuccess(c, dtoenterprise.QuotaRequestCapabilityResponse{
		CanSubmit: result.CanSubmit,
		CanGovern: result.CanGovern,
		Budgets:   budgets,
	})
}

func DecideQuotaRequest(c *gin.Context) {
	requestId, ok := parsePathInt(c, "id")
	if !ok {
		return
	}
	var req dtoenterprise.DecideQuotaRequestRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}

	var result entservice.QuotaRequestDecisionResult
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var err error
		service := entservice.NewQuotaRequestService(tx)
		switch req.Action {
		case entservice.QuotaRequestActionApprove:
			result, err = service.Approve(entservice.DecideQuotaRequestInput{
				TenantId:       tenantId,
				RequestId:      requestId,
				ActorId:        c.GetInt("id"),
				Action:         req.Action,
				ApprovedQuota:  req.ApprovedQuota,
				ApprovalReason: req.ApprovalReason,
			})
		case entservice.QuotaRequestActionReject:
			result, err = service.Reject(entservice.DecideQuotaRequestInput{
				TenantId:       tenantId,
				RequestId:      requestId,
				ActorId:        c.GetInt("id"),
				Action:         req.Action,
				RejectedReason: req.RejectedReason,
			})
		default:
			return entservice.ErrQuotaRequestInvalidInput
		}
		if err != nil {
			return err
		}
		actionType := entservice.AdminActionQuotaRequestApprove
		diffSummary := "Approved employee quota request"
		payload := map[string]any{
			"request_id":        result.Request.Id,
			"department_id":     result.Request.DepartmentId,
			"approved_quota":    result.Request.ApprovedQuota,
			"status":            result.Request.Status,
			"allocation_id":     result.Request.AllocationId,
			"requester_user_id": result.Request.RequesterUserId,
		}
		if req.Action == entservice.QuotaRequestActionReject {
			actionType = entservice.AdminActionQuotaRequestReject
			diffSummary = "Rejected employee quota request"
			payload["rejected_reason"] = result.Request.ApprovalReason
		} else {
			payload["approval_reason"] = result.Request.ApprovalReason
		}
		return writeAdminAction(tx, c, entservice.AdminActionInput{
			TenantId:    result.Request.TenantId,
			ActorId:     c.GetInt("id"),
			ActionType:  actionType,
			ObjectType:  entservice.AdminObjectQuotaRequest,
			ObjectId:    strconv.Itoa(result.Request.Id),
			DiffSummary: diffSummary,
			Payload:     payload,
		})
	})
	if err != nil {
		writeQuotaRequestError(c, err)
		return
	}
	response := dtoenterprise.QuotaRequestResponse{
		Item: mapQuotaRequestItemDTO(result.Request),
	}
	if result.Allocation != nil {
		response.Allocation = mapQuotaAllocationItemDTO(*result.Allocation)
	}
	common.ApiSuccess(c, response)
}

func mapQuotaRequestItemDTO(item entservice.QuotaRequestItem) *dtoenterprise.QuotaRequestItem {
	return &dtoenterprise.QuotaRequestItem{
		Id:                   item.Id,
		TenantId:             item.TenantId,
		DepartmentId:         item.DepartmentId,
		DepartmentName:       item.DepartmentName,
		DepartmentBudgetId:   item.DepartmentBudgetId,
		BudgetScopeType:      item.BudgetScopeType,
		BudgetName:           item.BudgetName,
		BudgetType:           item.BudgetType,
		BudgetDepartmentId:   item.BudgetDepartmentId,
		BudgetDepartmentName: item.BudgetDepartmentName,
		BudgetMode:           item.BudgetMode,
		RequesterUserId:      item.RequesterUserId,
		RequesterUsername:    item.RequesterUsername,
		RequesterDisplayName: item.RequesterDisplayName,
		RequestedQuota:       item.RequestedQuota,
		ApprovedQuota:        item.ApprovedQuota,
		Status:               item.Status,
		ApproverUserId:       item.ApproverUserId,
		ApproverUsername:     item.ApproverUsername,
		ApproverDisplayName:  item.ApproverDisplayName,
		ApprovalReason:       item.ApprovalReason,
		RequestReason:        item.RequestReason,
		AllocationId:         item.AllocationId,
		OwnerCountSnapshot:   item.OwnerCountSnapshot,
		Fallback:             item.Fallback,
		SubmittedAt:          item.SubmittedAt,
		ApprovedAt:           item.ApprovedAt,
		RejectedAt:           item.RejectedAt,
		FulfilledAt:          item.FulfilledAt,
		ProcessedAt:          item.ProcessedAt,
		ExpiresAt:            item.ExpiresAt,
		CreatedAt:            item.CreatedAt,
		UpdatedAt:            item.UpdatedAt,
		HoseLink:             mapQuotaRequestHoseSummary(item.HoseLink),
	}
}

func writeQuotaRequestError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, entservice.ErrQuotaRequestInvalidInput):
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
	case errors.Is(err, entservice.ErrQuotaRequestNotFound):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseQuotaRequestNotFound)
	case errors.Is(err, entservice.ErrQuotaRequestBudgetModeRequired):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseQuotaRequestBudgetModeRequired)
	case errors.Is(err, entservice.ErrQuotaRequestBudgetPoolRequired):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseQuotaRequestBudgetPoolRequired)
	case errors.Is(err, entservice.ErrQuotaRequestBudgetScopeMismatch):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseQuotaRequestBudgetPoolRequired)
	case errors.Is(err, entservice.ErrQuotaRequestDepartmentMembershipRequired):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseQuotaRequestDepartmentMembershipRequired)
	case errors.Is(err, entservice.ErrQuotaRequestApprovalNotAllowed):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseQuotaRequestApprovalNotAllowed)
	case errors.Is(err, entservice.ErrQuotaRequestAlreadyProcessed):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseQuotaRequestAlreadyProcessed)
	case errors.Is(err, entservice.ErrQuotaRequestApprovalReasonRequired):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseQuotaRequestApprovalReasonRequired)
	case errors.Is(err, entservice.ErrQuotaRequestApprovedQuotaInvalid):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseQuotaRequestApprovedQuotaInvalid)
	case errors.Is(err, entservice.ErrQuotaRequestRejectedReasonRequired):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseQuotaRequestRejectedReasonRequired)
	case errors.Is(err, entservice.ErrQuotaAllocationBudgetNotFound):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseDepartmentBudgetNotFound)
	case errors.Is(err, entservice.ErrQuotaAllocationBudgetInactive):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseQuotaAllocationBudgetInactive)
	case errors.Is(err, entservice.ErrQuotaAllocationQuotaInvalid):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseQuotaAllocationQuotaInvalid)
	case errors.Is(err, entservice.ErrQuotaAllocationBudgetInsufficient):
		writeQuotaAllocationBudgetError(c, quotaAllocationBudgetReasonKey(err))
	case errors.Is(err, entservice.ErrDepartmentOwnerDeniedByLocalRule):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseDepartmentOwnerDeniedByLocalRule)
	case errors.Is(err, entservice.ErrDepartmentNotFound):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseDepartmentNotFound)
	case errors.Is(err, entservice.ErrUserNotFound):
		common.ApiErrorI18n(c, i18n.MsgUserNotExists)
	default:
		common.ApiErrorI18n(c, i18n.MsgDatabaseError)
	}
}
