package enterprise

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	dtoenterprise "github.com/QuantumNous/new-api/dto/enterprise"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	entservice "github.com/QuantumNous/new-api/service/enterprise"
	"github.com/gin-gonic/gin"
)

func CreateQuotaAllocation(c *gin.Context) {
	var req dtoenterprise.CreateQuotaAllocationRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	item, err := entservice.NewQuotaAllocationService(model.DB).Create(entservice.CreateQuotaAllocationInput{
		TenantId:           tenantId,
		DepartmentBudgetId: req.DepartmentBudgetId,
		DepartmentId:       req.DepartmentId,
		TargetUserId:       req.TargetUserId,
		ActorId:            c.GetInt("id"),
		CommittedQuota:     int64Value(req.CommittedQuota),
		Reason:             req.Reason,
	})
	if err != nil {
		writeQuotaAllocationError(c, err)
		return
	}
	common.ApiSuccess(c, dtoenterprise.QuotaAllocationResponse{
		Item: mapQuotaAllocationItemDTO(item),
	})
}

func ListQuotaAllocations(c *gin.Context) {
	budgetId, err := strconv.Atoi(c.Query("department_budget_id"))
	if err != nil || budgetId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := parseMembershipTenantIdQuery(c)
	if !ok {
		return
	}
	departmentId, err := entservice.NewQuotaAllocationService(model.DB).GetBudgetDepartment(tenantId, budgetId)
	if err != nil {
		writeQuotaAllocationError(c, err)
		return
	}
	if rawDepartmentID := c.Query("department_id"); rawDepartmentID != "" {
		requestDepartmentId, convErr := strconv.Atoi(rawDepartmentID)
		if convErr != nil || requestDepartmentId <= 0 || requestDepartmentId != departmentId {
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
			return
		}
	}
	items, err := entservice.NewQuotaAllocationService(model.DB).ListByBudget(tenantId, budgetId)
	if err != nil {
		writeQuotaAllocationError(c, err)
		return
	}
	result := make([]dtoenterprise.QuotaAllocationItem, 0, len(items))
	for _, item := range items {
		result = append(result, *mapQuotaAllocationItemDTO(item))
	}
	common.ApiSuccess(c, dtoenterprise.QuotaAllocationListResponse{
		Items: result,
	})
}

func RevokeQuotaAllocation(c *gin.Context) {
	allocationId, err := strconv.Atoi(c.Param("id"))
	if err != nil || allocationId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	var req dtoenterprise.RevokeQuotaAllocationRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	item, err := entservice.NewQuotaAllocationService(model.DB).Revoke(entservice.RevokeQuotaAllocationInput{
		TenantId:      tenantId,
		DepartmentId:  req.DepartmentId,
		AllocationId:  allocationId,
		ActorId:       c.GetInt("id"),
		RevokeReason:  req.Reason,
		TriggeredBy:   entservice.QuotaAllocationProcessTriggerManual,
		TriggeredTime: common.GetTimestamp(),
	})
	if err != nil {
		writeQuotaAllocationError(c, err)
		return
	}
	common.ApiSuccess(c, dtoenterprise.QuotaAllocationResponse{
		Item: mapQuotaAllocationItemDTO(item),
	})
}

func SupersedeQuotaAllocation(c *gin.Context) {
	allocationId, err := strconv.Atoi(c.Param("id"))
	if err != nil || allocationId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	var req dtoenterprise.SupersedeQuotaAllocationRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	item, err := entservice.NewQuotaAllocationService(model.DB).Supersede(entservice.SupersedeQuotaAllocationInput{
		TenantId:          tenantId,
		DepartmentId:      req.DepartmentId,
		AllocationId:      allocationId,
		ActorId:           c.GetInt("id"),
		NewCommittedQuota: int64Value(req.NewCommittedQuota),
		Reason:            req.Reason,
	})
	if err != nil {
		writeQuotaAllocationError(c, err)
		return
	}
	common.ApiSuccess(c, dtoenterprise.QuotaAllocationResponse{Item: mapQuotaAllocationItemDTO(item)})
}

func CancelQuotaAllocation(c *gin.Context) {
	allocationId, err := strconv.Atoi(c.Param("id"))
	if err != nil || allocationId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	var req dtoenterprise.CancelQuotaAllocationRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	item, err := entservice.NewQuotaAllocationService(model.DB).Cancel(entservice.CancelQuotaAllocationInput{
		TenantId:      tenantId,
		DepartmentId:  req.DepartmentId,
		AllocationId:  allocationId,
		ActorId:       c.GetInt("id"),
		Reason:        req.Reason,
		ProcessedTime: common.GetTimestamp(),
	})
	if err != nil {
		writeQuotaAllocationError(c, err)
		return
	}
	common.ApiSuccess(c, dtoenterprise.QuotaAllocationResponse{Item: mapQuotaAllocationItemDTO(item)})
}

func ReclaimQuotaAllocation(c *gin.Context) {
	allocationId, err := strconv.Atoi(c.Param("id"))
	if err != nil || allocationId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	var req dtoenterprise.ReclaimQuotaAllocationRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	item, err := entservice.NewQuotaAllocationService(model.DB).Reclaim(entservice.ReclaimQuotaAllocationInput{
		TenantId:      tenantId,
		DepartmentId:  req.DepartmentId,
		AllocationId:  allocationId,
		ActorId:       c.GetInt("id"),
		Reason:        req.Reason,
		ProcessedTime: common.GetTimestamp(),
	})
	if err != nil {
		writeQuotaAllocationError(c, err)
		return
	}
	common.ApiSuccess(c, dtoenterprise.QuotaAllocationResponse{Item: mapQuotaAllocationItemDTO(item)})
}

func mapQuotaAllocationItemDTO(item entservice.QuotaAllocationItem) *dtoenterprise.QuotaAllocationItem {
	return &dtoenterprise.QuotaAllocationItem{
		Id:                     item.Id,
		TenantId:               item.TenantId,
		DepartmentBudgetId:     item.DepartmentBudgetId,
		DepartmentId:           item.DepartmentId,
		TargetUserId:           item.TargetUserId,
		TargetUsername:         item.TargetUsername,
		TargetDisplayName:      item.TargetDisplayName,
		WalletId:               item.WalletId,
		ActorId:                item.ActorId,
		CommittedQuota:         item.CommittedQuota,
		BudgetTypeSnapshot:     item.BudgetTypeSnapshot,
		BudgetScopeSnapshot:    item.BudgetScopeSnapshot,
		BudgetNameSnapshot:     item.BudgetNameSnapshot,
		CycleTypeSnapshot:      item.CycleTypeSnapshot,
		CycleStartedAtSnapshot: item.CycleStartedAtSnapshot,
		CustomSecondsSnapshot:  item.CustomSecondsSnapshot,
		ExpiresAtSnapshot:      item.ExpiresAtSnapshot,
		Reason:                 item.Reason,
		Status:                 item.Status,
		SupersededById:         item.SupersededById,
		SupersedesAllocationId: item.SupersedesAllocationId,
		RevokeReason:           item.RevokeReason,
		ReclaimedQuota:         item.ReclaimedQuota,
		ProcessedSource:        item.ProcessedSource,
		ProcessedAt:            item.ProcessedAt,
		CreatedAt:              item.CreatedAt,
		UpdatedAt:              item.UpdatedAt,
	}
}

func writeQuotaAllocationError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, entservice.ErrQuotaAllocationInvalidInput):
		common.ApiErrorMsg(c, i18n.MsgInvalidParams)
	case errors.Is(err, entservice.ErrUserNotFound):
		common.ApiErrorMsg(c, i18n.MsgUserNotExists)
	case errors.Is(err, entservice.ErrQuotaAllocationBudgetNotFound):
		common.ApiErrorMsg(c, i18n.MsgEnterpriseDepartmentNotFound)
	case errors.Is(err, entservice.ErrQuotaAllocationBudgetInactive):
		common.ApiErrorMsg(c, i18n.MsgEnterpriseQuotaAllocationBudgetInactive)
	case errors.Is(err, entservice.ErrQuotaAllocationQuotaInvalid):
		common.ApiErrorMsg(c, i18n.MsgEnterpriseQuotaAllocationQuotaInvalid)
	case errors.Is(err, entservice.ErrPublicBudgetManualAllocationDenied):
		common.ApiErrorMsg(c, i18n.MsgInvalidParams)
	case errors.Is(err, entservice.ErrQuotaAllocationBudgetInsufficient):
		writeQuotaAllocationBudgetError(c, quotaAllocationBudgetReasonKey(err))
	case errors.Is(err, entservice.ErrQuotaAllocationUserOutOfDepartment):
		common.ApiErrorMsg(c, i18n.MsgEnterpriseQuotaAllocationUserOutOfDepartment)
	case errors.Is(err, entservice.ErrQuotaAllocationAlreadyProcessed):
		common.ApiErrorMsg(c, i18n.MsgEnterpriseQuotaAllocationAlreadyProcessed)
	case errors.Is(err, entservice.ErrQuotaAllocationWalletProtected), errors.Is(err, entservice.ErrQuotaAllocationProtected):
		common.ApiErrorMsg(c, i18n.MsgEnterpriseQuotaAllocationProtected)
	case errors.Is(err, entservice.ErrQuotaAllocationNotFound):
		common.ApiErrorMsg(c, i18n.MsgEnterpriseQuotaAllocationNotFound)
	default:
		common.ApiErrorMsg(c, i18n.MsgDatabaseError)
	}
}

func writeQuotaAllocationBudgetError(c *gin.Context, reasonKey string) {
	data := gin.H{}
	if reasonKey != "" {
		data["reason"] = reasonKey
	}
	message := "Department budget is insufficient"
	switch reasonKey {
	case i18n.MsgEnterpriseBalanceRemainingInsufficient:
		message = "Quota exceeds the remaining balance of the budget pool"
	case i18n.MsgEnterpriseSubscriptionCycleAllocatedExceeded:
		message = "Quota exceeds the available allocation for this subscription cycle"
	}
	common.ApiErrorStatus(c, http.StatusOK, common.NewMessage(message), gin.H{"data": data})
}

func quotaAllocationBudgetReasonKey(err error) string {
	switch {
	case errors.Is(err, entservice.ErrQuotaAllocationBalanceRemainingInsufficient):
		return i18n.MsgEnterpriseBalanceRemainingInsufficient
	case errors.Is(err, entservice.ErrQuotaAllocationSubscriptionCycleAllocatedExceeded):
		return i18n.MsgEnterpriseSubscriptionCycleAllocatedExceeded
	default:
		return ""
	}
}
