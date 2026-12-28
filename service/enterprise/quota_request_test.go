package enterprise_test

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	entservice "github.com/QuantumNous/new-api/service/enterprise"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQuotaRequestSubmitRequiresExplicitDepartmentBudgetContext(t *testing.T) {
	svc, _ := newQuotaAllocationTestService(t)

	_, err := entservice.NewQuotaRequestService(model.DB).Submit(entservice.SubmitQuotaRequestInput{
		TenantId:        0,
		DepartmentId:    1,
		BudgetMode:      entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId: 2001,
		RequestedQuota:  100,
	})
	require.ErrorIs(t, err, entservice.ErrQuotaRequestInvalidInput)

	_, err = entservice.NewQuotaRequestService(model.DB).Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		RequesterUserId:    2001,
		RequestedQuota:     100,
	})
	require.ErrorIs(t, err, entservice.ErrQuotaRequestBudgetModeRequired)

	_ = svc
}

func TestQuotaRequestSubmitChecksAvailableBudgetWithoutReserving(t *testing.T) {
	for _, tc := range []struct {
		name           string
		budgetType     string
		remaining      int64
		cycleQuota     int64
		allocatedTotal int64
		requestedQuota int64
		wantReason     error
	}{
		{name: "balance exceeds remaining", budgetType: entmodel.DepartmentBudgetTypeBalance, remaining: 100, requestedQuota: 101, wantReason: entservice.ErrQuotaAllocationBalanceRemainingInsufficient},
		{name: "balance exact remaining", budgetType: entmodel.DepartmentBudgetTypeBalance, remaining: 100, requestedQuota: 100},
		{name: "subscription exceeds headroom", budgetType: entmodel.DepartmentBudgetTypeSubscription, remaining: 1000, cycleQuota: 1000, allocatedTotal: 600, requestedQuota: 401, wantReason: entservice.ErrQuotaAllocationSubscriptionCycleAllocatedExceeded},
		{name: "subscription exact headroom", budgetType: entmodel.DepartmentBudgetTypeSubscription, remaining: 1000, cycleQuota: 1000, allocatedTotal: 600, requestedQuota: 400},
		{name: "subscription overcommitted", budgetType: entmodel.DepartmentBudgetTypeSubscription, remaining: 1000, cycleQuota: 1000, allocatedTotal: 1001, requestedQuota: 1, wantReason: entservice.ErrQuotaAllocationSubscriptionCycleAllocatedExceeded},
		{name: "subscription addition would overflow", budgetType: entmodel.DepartmentBudgetTypeSubscription, remaining: math.MaxInt64, cycleQuota: math.MaxInt64, allocatedTotal: math.MaxInt64 - 5, requestedQuota: 6, wantReason: entservice.ErrQuotaAllocationSubscriptionCycleAllocatedExceeded},
		{name: "subscription negative allocation", budgetType: entmodel.DepartmentBudgetTypeSubscription, remaining: math.MaxInt64, cycleQuota: math.MaxInt64, allocatedTotal: -1, requestedQuota: 1, wantReason: entservice.ErrQuotaAllocationSubscriptionCycleAllocatedExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, db := newQuotaAllocationTestService(t)
			require.NoError(t, db.Model(&entmodel.DepartmentBudget{}).Where("id = ?", 1).Updates(map[string]any{
				"type":            tc.budgetType,
				"remaining":       tc.remaining,
				"cycle_quota":     tc.cycleQuota,
				"allocated_total": tc.allocatedTotal,
			}).Error)

			item, err := entservice.NewQuotaRequestService(db).Submit(entservice.SubmitQuotaRequestInput{
				TenantId:           0,
				DepartmentId:       1,
				DepartmentBudgetId: 1,
				BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
				RequesterUserId:    2001,
				RequestedQuota:     tc.requestedQuota,
			})
			if tc.wantReason != nil {
				require.ErrorIs(t, err, entservice.ErrQuotaAllocationBudgetInsufficient)
				assert.ErrorIs(t, err, tc.wantReason)
				assert.Equal(t, tc.wantReason, entservice.QuotaAllocationBudgetReason(err))
				assert.Zero(t, item.Id)
				var requestCount, deliveryCount int64
				require.NoError(t, db.Model(&entmodel.QuotaRequest{}).Count(&requestCount).Error)
				require.NoError(t, db.Model(&entmodel.GovernanceNotificationDelivery{}).Count(&deliveryCount).Error)
				assert.Zero(t, requestCount)
				assert.Zero(t, deliveryCount)
			} else {
				require.NoError(t, err)
				assert.NotZero(t, item.Id)
				assert.Equal(t, entmodel.QuotaRequestStatusSubmitted, item.Status)
				assert.Equal(t, tc.requestedQuota, item.RequestedQuota)
			}

			var budget entmodel.DepartmentBudget
			require.NoError(t, db.First(&budget, 1).Error)
			assert.Equal(t, tc.remaining, budget.Remaining)
			assert.Equal(t, tc.cycleQuota, budget.CycleQuota)
			assert.Equal(t, tc.allocatedTotal, budget.AllocatedTotal)
		})
	}
}

func TestQuotaRequestReplayAndApprovalAfterBudgetDepleted(t *testing.T) {
	for _, budgetType := range []string{entmodel.DepartmentBudgetTypeBalance, entmodel.DepartmentBudgetTypeSubscription} {
		t.Run(budgetType, func(t *testing.T) {
			_, db := newQuotaAllocationTestService(t)
			require.NoError(t, db.Model(&entmodel.DepartmentBudget{}).Where("id = ?", 1).Updates(map[string]any{
				"type": budgetType, "cycle_quota": int64(1000),
			}).Error)
			reqSvc := entservice.NewQuotaRequestService(db)
			input := entservice.SubmitQuotaRequestInput{
				TenantId:           0,
				DepartmentId:       1,
				DepartmentBudgetId: 1,
				BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
				RequesterUserId:    2001,
				RequestedQuota:     100,
				IdempotencyKey:     "capacity-change-replay",
			}
			first, err := reqSvc.Submit(input)
			require.NoError(t, err)
			require.NoError(t, db.Model(&entmodel.DepartmentBudget{}).Where("id = ?", 1).Updates(map[string]any{
				"remaining": int64(0), "allocated_total": int64(1000),
			}).Error)
			replay, err := reqSvc.Submit(input)
			require.NoError(t, err)
			assert.Equal(t, first.Id, replay.Id)

			_, err = reqSvc.Approve(entservice.DecideQuotaRequestInput{
				TenantId: 0, RequestId: first.Id, ActorId: 1001, ApprovalReason: "approved",
			})
			require.ErrorIs(t, err, entservice.ErrQuotaAllocationBudgetInsufficient)
			var record entmodel.QuotaRequest
			require.NoError(t, db.First(&record, first.Id).Error)
			assert.Equal(t, entmodel.QuotaRequestStatusSubmitted, record.Status)
			assert.Zero(t, record.AllocationId)
			assert.Zero(t, record.ApprovedQuota)

			var requestCount, allocationCount, walletCount, deliveryCount int64
			require.NoError(t, db.Model(&entmodel.QuotaRequest{}).Count(&requestCount).Error)
			require.NoError(t, db.Model(&entmodel.QuotaAllocation{}).Count(&allocationCount).Error)
			require.NoError(t, db.Model(&model.UserSubscription{}).Count(&walletCount).Error)
			require.NoError(t, db.Model(&entmodel.GovernanceNotificationDelivery{}).Count(&deliveryCount).Error)
			assert.Equal(t, int64(1), requestCount)
			assert.Zero(t, allocationCount)
			assert.Zero(t, walletCount)
			assert.Equal(t, int64(1), deliveryCount)
		})
	}
}

func TestQuotaRequestApproveAllowsOptionalReason(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason string
		want   string
	}{
		{name: "omitted"},
		{name: "whitespace", reason: " \t\n "},
		{name: "trimmed note", reason: "  approved for project  ", want: "approved for project"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, db := newQuotaAllocationTestService(t)
			reqSvc := entservice.NewQuotaRequestService(db)
			item, err := reqSvc.Submit(entservice.SubmitQuotaRequestInput{
				TenantId: 0, DepartmentId: 1, DepartmentBudgetId: 1,
				BudgetMode: entservice.QuotaRequestBudgetModeDepartment, RequesterUserId: 2001, RequestedQuota: 100,
			})
			require.NoError(t, err)
			result, err := reqSvc.Approve(entservice.DecideQuotaRequestInput{
				TenantId: 0, RequestId: item.Id, ActorId: 1001, ApprovalReason: tc.reason,
			})
			require.NoError(t, err)
			require.NotNil(t, result.Allocation)
			assert.Equal(t, entmodel.QuotaRequestStatusFulfilled, result.Request.Status)
			assert.Equal(t, tc.want, result.Request.ApprovalReason)
			assert.Equal(t, tc.want, result.Allocation.Reason)
		})
	}
}

func TestQuotaRequestApproveFallsBackToAdminWhenNoOwner(t *testing.T) {
	_, db := newQuotaAllocationTestService(t)
	reqSvc := entservice.NewQuotaRequestService(db)

	item, err := reqSvc.Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId:    2001,
		RequestedQuota:     200,
		RequestReason:      "need more quota",
	})
	require.NoError(t, err)
	require.Equal(t, 0, item.OwnerCountSnapshot)
	require.Equal(t, "admin", item.Fallback)
	require.NotZero(t, item.SubmittedAt)

	_, err = reqSvc.Approve(entservice.DecideQuotaRequestInput{
		TenantId:       0,
		RequestId:      item.Id,
		ActorId:        2001,
		ApprovedQuota:  quotaRequestInt64Ptr(100),
		ApprovalReason: "self-approve should fail",
	})
	require.ErrorIs(t, err, entservice.ErrQuotaRequestApprovalNotAllowed)

	result, err := reqSvc.Approve(entservice.DecideQuotaRequestInput{
		TenantId:       0,
		RequestId:      item.Id,
		ActorId:        1001,
		ApprovedQuota:  quotaRequestInt64Ptr(150),
		ApprovalReason: "approved by admin fallback",
	})
	require.NoError(t, err)
	require.Equal(t, "fulfilled", result.Request.Status)
	require.Equal(t, int64(150), result.Request.ApprovedQuota)
	require.NotNil(t, result.Allocation)
	require.NotZero(t, result.Request.AllocationId)
	require.Equal(t, result.Request.AllocationId, result.Allocation.Id)
	require.NotZero(t, result.Request.ApprovedAt)
	require.NotZero(t, result.Request.ProcessedAt)
}

func TestQuotaRequestApproveKeepsFulfilledWhenNotificationChannelMissing(t *testing.T) {
	_, db := newQuotaAllocationTestService(t)
	reqSvc := entservice.NewQuotaRequestService(db)

	item, err := reqSvc.Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId:    2001,
		RequestedQuota:     200,
		RequestReason:      "need more quota",
	})
	require.NoError(t, err)

	result, err := reqSvc.Approve(entservice.DecideQuotaRequestInput{
		TenantId:       0,
		RequestId:      item.Id,
		ActorId:        1001,
		ApprovedQuota:  quotaRequestInt64Ptr(150),
		ApprovalReason: "approved by admin fallback",
	})
	require.NoError(t, err)
	require.Equal(t, entmodel.QuotaRequestStatusFulfilled, result.Request.Status)
	require.NotNil(t, result.Allocation)
	require.Equal(t, result.Request.AllocationId, result.Allocation.Id)

	dispatchSvc := entservice.NewGovernanceNotificationDispatchServiceForTest(
		db,
		func() time.Time { return time.Unix(time.Now().Unix()+10, 0) },
		nil,
	)
	_, err = dispatchSvc.DispatchDueDeliveries(context.Background(), 10)
	require.NoError(t, err)

	var storedRequest entmodel.QuotaRequest
	require.NoError(t, db.Where("id = ?", item.Id).First(&storedRequest).Error)
	require.Equal(t, entmodel.QuotaRequestStatusFulfilled, storedRequest.Status)
	require.Equal(t, result.Request.AllocationId, storedRequest.AllocationId)

	var allocation entmodel.QuotaAllocation
	require.NoError(t, db.Where("id = ?", result.Request.AllocationId).First(&allocation).Error)
	require.Equal(t, entmodel.QuotaAllocationStatusActive, allocation.Status)

	var delivery entmodel.GovernanceNotificationDelivery
	require.NoError(t, db.Where(
		"source_type = ? AND source_id = ? AND action_type = ?",
		entservice.GovernanceSourceQuotaRequest,
		item.Id,
		entservice.GovernanceActionQuotaRequestApproved,
	).First(&delivery).Error)
	require.Equal(t, entmodel.GovernanceNotificationStatusUnconfigured, delivery.Status)
	require.Equal(t, int64(0), delivery.NextRetryAt)
	trace, err := delivery.ParsedTracePayload()
	require.NoError(t, err)
	require.NotNil(t, trace)
	require.Equal(t, entmodel.QuotaRequestStatusFulfilled, trace.Status)
}

func TestQuotaRequestApproveByDepartmentOwnerCreatesAllocationOnce(t *testing.T) {
	_, db := newQuotaAllocationTestService(t)
	require.NoError(t, db.Create(&model.User{
		Id:       3001,
		Username: "dept-owner",
		Password: "pwd",
		Group:    "default",
		AffCode:  "dept-owner-aff",
	}).Error)
	require.NoError(t, db.Create(&entmodel.DepartmentRole{
		TenantId:     0,
		UserId:       3001,
		DepartmentId: 1,
		Role:         constant.EnterpriseDepartmentRoleDeptAdmin,
		Source:       constant.EnterpriseDepartmentRoleSourceManualGrant,
		Effect:       constant.EnterpriseDepartmentRoleEffectAllow,
		Status:       constant.EnterpriseDepartmentRoleStatusActive,
	}).Error)

	reqSvc := entservice.NewQuotaRequestService(db)
	item, err := reqSvc.Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId:    2001,
		RequestedQuota:     240,
		RequestReason:      "need project quota",
	})
	require.NoError(t, err)

	first, err := reqSvc.Approve(entservice.DecideQuotaRequestInput{
		TenantId:       0,
		RequestId:      item.Id,
		ActorId:        3001,
		ApprovedQuota:  quotaRequestInt64Ptr(180),
		ApprovalReason: "approve smaller amount",
	})
	require.NoError(t, err)
	require.NotNil(t, first.Allocation)
	require.Equal(t, int64(180), first.Request.ApprovedQuota)

	second, err := reqSvc.Approve(entservice.DecideQuotaRequestInput{
		TenantId:       0,
		RequestId:      item.Id,
		ActorId:        3001,
		ApprovedQuota:  quotaRequestInt64Ptr(180),
		ApprovalReason: "retry approval",
	})
	require.NoError(t, err)
	require.NotNil(t, second.Allocation)
	require.Equal(t, first.Request.AllocationId, second.Request.AllocationId)

	var allocations []entmodel.QuotaAllocation
	require.NoError(t, db.Find(&allocations).Error)
	require.Len(t, allocations, 1)
}

func TestQuotaRequestRejectRequiresReason(t *testing.T) {
	_, db := newQuotaAllocationTestService(t)
	reqSvc := entservice.NewQuotaRequestService(db)

	item, err := reqSvc.Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId:    2001,
		RequestedQuota:     100,
		RequestReason:      "need quota",
	})
	require.NoError(t, err)

	for _, reason := range []string{"", " \t\n "} {
		_, err = reqSvc.Reject(entservice.DecideQuotaRequestInput{
			TenantId:       0,
			RequestId:      item.Id,
			ActorId:        1001,
			RejectedReason: reason,
		})
		require.ErrorIs(t, err, entservice.ErrQuotaRequestRejectedReasonRequired)
	}

	result, err := reqSvc.Reject(entservice.DecideQuotaRequestInput{
		TenantId:       0,
		RequestId:      item.Id,
		ActorId:        1001,
		RejectedReason: "  budget unavailable  ",
	})
	require.NoError(t, err)
	require.Equal(t, "rejected", result.Request.Status)
	assert.Equal(t, "budget unavailable", result.Request.ApprovalReason)
	require.Nil(t, result.Allocation)
	require.NotZero(t, result.Request.RejectedAt)
	require.NotZero(t, result.Request.ProcessedAt)
}

func quotaRequestInt64Ptr(value int64) *int64 {
	return &value
}

func TestQuotaRequestSubmitRejectsRequesterOutsideDepartment(t *testing.T) {
	_, db := newQuotaAllocationTestService(t)
	require.NoError(t, db.Delete(&entmodel.UserDepartment{}, "user_id = ?", 2001).Error)

	_, err := entservice.NewQuotaRequestService(db).Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId:    2001,
		RequestedQuota:     100,
	})
	require.ErrorIs(t, err, entservice.ErrQuotaRequestDepartmentMembershipRequired)
}

func TestQuotaRequestSubmitRejectsInactiveBudget(t *testing.T) {
	_, db := newQuotaAllocationTestService(t)
	require.NoError(t, db.Model(&entmodel.DepartmentBudget{}).Where("id = ?", 1).Update("status", entmodel.DepartmentBudgetStatusPaused).Error)

	_, err := entservice.NewQuotaRequestService(db).Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId:    2001,
		RequestedQuota:     100,
	})
	require.ErrorIs(t, err, entservice.ErrQuotaAllocationBudgetInactive)
}

func TestQuotaRequestIdempotencyScopedByTenantRequesterAndKey(t *testing.T) {
	_, db := newQuotaAllocationTestService(t)
	seedQuotaAllocationMember(t, db, 2002, 1)
	reqSvc := entservice.NewQuotaRequestService(db)

	first, err := reqSvc.Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId:    2001,
		RequestedQuota:     100,
		IdempotencyKey:     "same-key",
	})
	require.NoError(t, err)
	replay, err := reqSvc.Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId:    2001,
		RequestedQuota:     120,
		IdempotencyKey:     "same-key",
	})
	require.NoError(t, err)
	require.Equal(t, first.Id, replay.Id)

	secondUser, err := reqSvc.Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId:    2002,
		RequestedQuota:     120,
		IdempotencyKey:     "same-key",
	})
	require.NoError(t, err)
	require.NotEqual(t, first.Id, secondUser.Id)
}

func TestQuotaRequestCapabilityReturnsMixedActiveBudgetPools(t *testing.T) {
	_, db := newQuotaAllocationTestService(t)
	startedAt := int64(1700000000)
	require.NoError(t, db.Create(&entmodel.DepartmentBudget{
		Id:             2,
		TenantId:       0,
		DepartmentId:   1,
		Type:           entmodel.DepartmentBudgetTypeSubscription,
		Status:         entmodel.DepartmentBudgetStatusActive,
		Remaining:      300,
		AllocatedTotal: 0,
		CycleQuota:     300,
		CycleType:      "monthly",
		CycleStartedAt: startedAt,
	}).Error)
	require.NoError(t, db.Create(&entmodel.DepartmentBudget{
		Id:           3,
		TenantId:     0,
		DepartmentId: 1,
		Type:         entmodel.DepartmentBudgetTypeBalance,
		Status:       entmodel.DepartmentBudgetStatusPaused,
		TotalQuota:   100,
		Remaining:    100,
	}).Error)

	capability, err := entservice.NewQuotaRequestService(db).GetCapability(0, 1, 2001)
	require.NoError(t, err)
	require.True(t, capability.CanSubmit)
	require.Len(t, capability.Budgets, 2)

	byID := map[int]string{}
	for _, budget := range capability.Budgets {
		byID[budget.Id] = budget.Type
	}
	require.Equal(t, entmodel.DepartmentBudgetTypeBalance, byID[1])
	require.Equal(t, entmodel.DepartmentBudgetTypeSubscription, byID[2])
	require.NotContains(t, byID, 3)

	require.NoError(t, db.Model(&entmodel.DepartmentBudget{}).Where("id = ?", 3).Update("status", entmodel.DepartmentBudgetStatusActive).Error)
	resumedCapability, err := entservice.NewQuotaRequestService(db).GetCapability(0, 1, 2001)
	require.NoError(t, err)
	resumedByID := map[int]string{}
	for _, budget := range resumedCapability.Budgets {
		resumedByID[budget.Id] = budget.Status
	}
	require.Equal(t, entmodel.DepartmentBudgetStatusActive, resumedByID[3])
}

func TestQuotaRequestPublicBudgetPoolCanBeRequestedAndAllocated(t *testing.T) {
	_, db := newQuotaAllocationTestService(t)
	require.NoError(t, db.Create(&entmodel.DepartmentBudget{
		Id:           4,
		TenantId:     0,
		DepartmentId: 0,
		ScopeType:    entmodel.DepartmentBudgetScopePublic,
		Name:         "Company wide",
		Type:         entmodel.DepartmentBudgetTypeBalance,
		Status:       entmodel.DepartmentBudgetStatusActive,
		TotalQuota:   500,
		Remaining:    500,
	}).Error)
	reqSvc := entservice.NewQuotaRequestService(db)

	capability, err := reqSvc.GetCapability(0, 1, 2001)
	require.NoError(t, err)
	require.Len(t, capability.Budgets, 2)
	require.Equal(t, 1, capability.Budgets[0].Id)
	require.Equal(t, 4, capability.Budgets[1].Id)
	require.True(t, capability.Budgets[1].IsPublic)
	require.Equal(t, "Company wide", capability.Budgets[1].Name)

	item, err := reqSvc.Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 4,
		BudgetMode:         entservice.QuotaRequestBudgetModePublic,
		RequesterUserId:    2001,
		RequestedQuota:     120,
	})
	require.NoError(t, err)
	require.Equal(t, entservice.QuotaRequestBudgetModePublic, item.BudgetMode)
	require.Equal(t, entmodel.DepartmentBudgetScopePublic, item.BudgetScopeType)
	require.Equal(t, "Company wide", item.BudgetName)

	result, err := reqSvc.Approve(entservice.DecideQuotaRequestInput{
		TenantId:       0,
		RequestId:      item.Id,
		ActorId:        1001,
		ApprovedQuota:  quotaRequestInt64Ptr(120),
		ApprovalReason: "approved from public pool",
	})
	require.NoError(t, err)
	require.NotNil(t, result.Allocation)
	require.Equal(t, entmodel.DepartmentBudgetScopePublic, result.Allocation.BudgetScopeSnapshot)
	require.Equal(t, "Company wide", result.Allocation.BudgetNameSnapshot)

	_, err = entservice.NewQuotaAllocationService(db).Supersede(entservice.SupersedeQuotaAllocationInput{
		TenantId:          0,
		DepartmentId:      1,
		AllocationId:      result.Allocation.Id,
		ActorId:           1001,
		NewCommittedQuota: 100,
	})
	require.ErrorIs(t, err, entservice.ErrPublicBudgetManualAllocationDenied)

	var publicBudget entmodel.DepartmentBudget
	require.NoError(t, db.Where("id = ?", 4).First(&publicBudget).Error)
	require.Equal(t, int64(380), publicBudget.Remaining)
}

func TestQuotaRequestListIncludesCurrentBudgetIdentityForLegacyRequests(t *testing.T) {
	_, db := newQuotaAllocationTestService(t)
	require.NoError(t, db.Model(&entmodel.DepartmentBudget{}).Where("id = ?", 1).Updates(map[string]any{
		"name": "Engineering production",
		"type": entmodel.DepartmentBudgetTypeBalance,
	}).Error)
	require.NoError(t, db.Create(&entmodel.QuotaRequest{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId:    2001,
		RequestedQuota:     120,
		Status:             entmodel.QuotaRequestStatusSubmitted,
	}).Error)

	items, err := entservice.NewQuotaRequestService(db).List(entservice.QuotaRequestListQuery{
		TenantId: 0,
		ActorId:  1001,
	})

	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "Engineering production", items[0].BudgetName)
	require.Equal(t, entmodel.DepartmentBudgetTypeBalance, items[0].BudgetType)
	require.Equal(t, 1, items[0].BudgetDepartmentId)
	require.Equal(t, "Engineering", items[0].BudgetDepartmentName)
}

func TestQuotaRequestPublicBudgetRequiresMatchingModeAndMembership(t *testing.T) {
	_, db := newQuotaAllocationTestService(t)
	require.NoError(t, db.Create(&entmodel.DepartmentBudget{
		Id:           4,
		TenantId:     0,
		DepartmentId: 0,
		ScopeType:    entmodel.DepartmentBudgetScopePublic,
		Name:         "Company wide",
		Type:         entmodel.DepartmentBudgetTypeBalance,
		Status:       entmodel.DepartmentBudgetStatusActive,
		TotalQuota:   500,
		Remaining:    500,
	}).Error)
	reqSvc := entservice.NewQuotaRequestService(db)

	_, err := reqSvc.Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 4,
		BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId:    2001,
		RequestedQuota:     100,
	})
	require.ErrorIs(t, err, entservice.ErrQuotaRequestBudgetScopeMismatch)

	require.NoError(t, db.Delete(&entmodel.UserDepartment{}, "tenant_id = ? AND user_id = ? AND department_id = ?", 0, 2001, 1).Error)
	capability, err := reqSvc.GetCapability(0, 1, 2001)
	require.NoError(t, err)
	require.False(t, capability.CanSubmit)
	require.Empty(t, capability.Budgets)

	_, err = reqSvc.Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 4,
		BudgetMode:         entservice.QuotaRequestBudgetModePublic,
		RequesterUserId:    2001,
		RequestedQuota:     100,
	})
	require.ErrorIs(t, err, entservice.ErrQuotaRequestDepartmentMembershipRequired)
}

func TestQuotaRequestApprovalViewRestrictsDepartmentOwnerScope(t *testing.T) {
	_, db := newQuotaAllocationTestService(t)
	seedQuotaAllocationMember(t, db, 2002, 1)
	require.NoError(t, db.Create(&model.User{
		Id:       3001,
		Username: "dept-owner",
		Password: "pwd",
		Group:    "default",
		AffCode:  "dept-owner-aff",
	}).Error)
	require.NoError(t, db.Create(&entmodel.DepartmentRole{
		TenantId:     0,
		UserId:       3001,
		DepartmentId: 1,
		Role:         constant.EnterpriseDepartmentRoleDeptAdmin,
		Source:       constant.EnterpriseDepartmentRoleSourceManualGrant,
		Effect:       constant.EnterpriseDepartmentRoleEffectAllow,
		Status:       constant.EnterpriseDepartmentRoleStatusActive,
	}).Error)

	reqSvc := entservice.NewQuotaRequestService(db)
	item, err := reqSvc.Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId:    2002,
		RequestedQuota:     100,
	})
	require.NoError(t, err)

	second, err := reqSvc.Submit(entservice.SubmitQuotaRequestInput{
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         entservice.QuotaRequestBudgetModeDepartment,
		RequesterUserId:    2002,
		RequestedQuota:     120,
	})
	require.NoError(t, err)

	items, err := reqSvc.List(entservice.QuotaRequestListQuery{
		TenantId: 0,
		ActorId:  3001,
		View:     "approval",
		Status:   entmodel.QuotaRequestStatusSubmitted,
	})
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, second.Id, items[0].Id)

	page, err := reqSvc.ListPage(entservice.QuotaRequestListQuery{
		TenantId: 0,
		ActorId:  3001,
		View:     "approval",
		Status:   entmodel.QuotaRequestStatusFulfilled,
		Page:     1,
		PageSize: 1,
	})
	require.NoError(t, err)
	require.Equal(t, int64(2), page.Total)
	require.Len(t, page.Items, 1)
	require.Equal(t, second.Id, page.Items[0].Id)
	require.Equal(t, entmodel.QuotaRequestStatusSubmitted, page.Items[0].Status)

	page, err = reqSvc.ListPage(entservice.QuotaRequestListQuery{
		TenantId: 0,
		ActorId:  3001,
		View:     "approval",
		Page:     2,
		PageSize: 1,
	})
	require.NoError(t, err)
	require.Equal(t, int64(2), page.Total)
	require.Len(t, page.Items, 1)
	require.Equal(t, item.Id, page.Items[0].Id)

	items, err = reqSvc.List(entservice.QuotaRequestListQuery{
		TenantId:     0,
		DepartmentId: 999,
		ActorId:      3001,
		View:         "approval",
		Status:       entmodel.QuotaRequestStatusSubmitted,
	})
	require.NoError(t, err)
	require.Empty(t, items)
}

func init() {
	common.RedisEnabled = false
}

type hoseContractFixture struct {
	mu                sync.Mutex
	t                 *testing.T
	staff             entservice.HoseStaff
	authCorp          string
	sessionCorp       string
	sessionStaff      string
	meStaff           string
	remainingMin      string
	visibility        string
	state             string
	stagePending      bool
	foreignOwner      bool
	invalidMoney      bool
	calculationDrift  bool
	calculationReject bool
	submissionReject  bool
	writeFailure      bool
	redirect          bool
	form              map[string]any
	calcCount         int
	writeCount        int
	requestCount      int
	authCount         int
	authExpiry        time.Time
	authAppKey        string
	authAppSecret     string
	authToken         string
	rejectAppToken    bool
	rejectSession     bool
}

func newHoseContractFixture(t *testing.T) (*entservice.HoseClient, *hoseContractFixture) {
	t.Helper()
	staff := entservice.HoseStaff{ID: entservice.HoseCorporationID + ":fixture-employee", UserID: "fixture-employee", DingTalkCorpID: "dingfixture", Name: "Fixture employee", DefaultDepartment: entservice.HoseCorporationID + ":fixture-department", Active: true}
	staff.Departments = []string{staff.DefaultDepartment}
	fixture := &hoseContractFixture{t: t, staff: staff, authCorp: entservice.HoseCorporationID, sessionCorp: entservice.HoseCorporationID, sessionStaff: staff.ID, meStaff: staff.ID, state: "approving", remainingMin: "0", visibility: "full"}
	client, err := entservice.NewHoseClient("fixture-key", "fixture-secret", entservice.WithHoseTransport(fixture))
	require.NoError(t, err)
	return client, fixture
}

func (f *hoseContractFixture) response(status int, value any) (*http.Response, error) {
	data, err := common.Marshal(value)
	require.NoError(f.t, err)
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(data)))}, nil
}

func hoseContractMoney(amount string) map[string]any {
	return map[string]any{"foreign": amount, "foreignNumCode": "840", "foreignStrCode": "USD", "foreignScale": 2, "rate": "7", "sysRate": "7", "standard": "7.00", "standardNumCode": "156", "standardStrCode": "CNY", "standardScale": 2}
}

func (f *hoseContractFixture) flow() map[string]any {
	form := f.form
	if form == nil {
		form = map[string]any{"code": "S-FIXTURE", "title": "HTH额度申请", "submitterId": f.staff.ID, "specificationId": entservice.HoseSpecificationOriginalID + ":fixture-version", "u_备注": "Required fixture purpose", "noTaxAmount": hoseContractMoney("1.00"), "requisitionMoney": hoseContractMoney("1.00"), "u_合同金额": hoseContractMoney("1.00"), "outerCode": "fixture-outer-code", "submitDate": int64(1780000000000)}
	}
	data, err := common.Marshal(form)
	require.NoError(f.t, err)
	var copied map[string]any
	require.NoError(f.t, common.Unmarshal(data, &copied))
	copied["code"] = "S-FIXTURE"
	if f.invalidMoney {
		copied["noTaxAmount"] = map[string]any{"foreign": "1.00", "foreignNumCode": "840", "foreignStrCode": "USD", "foreignScale": 2, "rate": "7", "sysRate": "-1", "standard": "7.00", "standardNumCode": "156", "standardStrCode": "CNY", "standardScale": 2}
	}
	owner := f.staff.ID
	if f.foreignOwner {
		owner = entservice.HoseCorporationID + ":another-employee"
	}
	return map[string]any{"id": "fixture-flow", "corporationId": entservice.HoseCorporationID, "ownerId": owner, "active": true, "state": f.state, "formType": "requisition", "form": copied}
}

func (f *hoseContractFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requestCount++
	assert.Equal(f.t, "dd2.hosecloud.com", req.URL.Host)
	if f.redirect {
		response, err := f.response(http.StatusFound, map[string]any{})
		response.Header.Set("Location", "https://untrusted.invalid/?accessToken=fixture-token")
		return response, err
	}
	switch req.URL.Path {
	case "/api/openapi/v1/auth/getAccessToken":
		f.authCount++
		var credentials struct {
			AppKey    string `json:"appKey"`
			AppSecret string `json:"appSecurity"`
		}
		require.NoError(f.t, common.DecodeJson(req.Body, &credentials))
		f.authAppKey, f.authAppSecret = credentials.AppKey, credentials.AppSecret
		expiresAt := f.authExpiry
		if expiresAt.IsZero() {
			expiresAt = time.Now().Add(time.Hour)
		}
		token := f.authToken
		if token == "" {
			token = "fixture-app-token"
		}
		return f.response(http.StatusOK, map[string]any{"value": map[string]any{"accessToken": token, "corporationId": f.authCorp, "expireTime": expiresAt.UnixMilli()}})
	case "/api/openapi/v1/staffs/getStaffIds":
		if f.rejectAppToken {
			return &http.Response{StatusCode: http.StatusUnauthorized, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		var body struct {
			Type string   `json:"type"`
			IDs  []string `json:"conditionIds"`
		}
		require.NoError(f.t, common.DecodeJson(req.Body, &body))
		assert.Equal(f.t, "USERID", body.Type)
		assert.Equal(f.t, []string{f.staff.UserID}, body.IDs)
		return f.response(http.StatusOK, map[string]any{"items": []any{map[string]any{"id": f.staff.ID, "userId": f.staff.UserID, "name": f.staff.Name, "defaultDepartment": f.staff.DefaultDepartment, "departments": f.staff.Departments, "active": true, "authState": true}}})
	case "/api/openapi/v1.1/provisional/getProvisionalAuth":
		return f.response(http.StatusOK, map[string]any{"value": map[string]any{"message": entservice.HoseBaseURL + "/applet/thirdparty.html?ekbCorpId=" + entservice.HoseCorporationID + "&accessToken=fixture-employee-token"}})
	case "/api/dingtalk/v2/session":
		assert.Equal(f.t, f.staff.DingTalkCorpID, req.URL.Query().Get("dtCorpId"))
		return f.response(http.StatusOK, map[string]any{"value": map[string]any{"corporationId": f.sessionCorp, "staffSetting": map[string]any{"id": f.sessionStaff}}})
	case "/api/v1/organization/staffs/me":
		assert.Empty(f.t, req.Header.Get("staffid"), "online identity must not be selected by an unverified header")
		if f.rejectSession {
			return f.response(http.StatusUnauthorized, map[string]any{})
		}
		return f.response(http.StatusOK, map[string]any{"value": map[string]any{"id": f.meStaff, "corporationId": entservice.HoseCorporationID, "active": true}})
	case "/api/openapi/v1/specifications/latestByType":
		item := map[string]any{"id": entservice.HoseSpecificationOriginalID, "active": true}
		if f.visibility != "missing" {
			item["visibility"] = map[string]any{"fullVisible": f.visibility != "restricted"}
		}
		return f.response(http.StatusOK, map[string]any{"items": []any{item}})
	case "/api/openapi/v2/specifications/byIds/[" + entservice.HoseSpecificationOriginalID + "]":
		fields := []any{
			map[string]any{"title": map[string]any{"type": "text", "optional": false, "maxLength": 14}},
			map[string]any{"submitterId": map[string]any{"type": "select", "valueFrom": "organization.Staff", "optional": false}},
			map[string]any{"expenseDepartment": map[string]any{"type": "select", "valueFrom": "organization.Department", "optional": false}},
			map[string]any{"u_备注": map[string]any{"type": "textarea", "optional": false, "maxLength": 300}},
			map[string]any{"noTaxAmount": map[string]any{"type": "money", "optional": false, "min": "0.01", "max": "10000000000.00"}},
			map[string]any{"requisitionMoney": map[string]any{"type": "money", "optional": false, "min": "0", "max": "10000000000.00"}},
			map[string]any{"u_合同金额": map[string]any{"type": "money", "optional": false, "min": f.remainingMin, "max": "10000000000.00"}},
		}
		item := map[string]any{"id": entservice.HoseSpecificationOriginalID + ":fixture-version", "corporationId": entservice.HoseCorporationID, "name": entservice.HoseSpecificationName, "state": "PUBLISHED", "flowType": "requisition", "form": fields}
		if f.visibility == "detail-restricted" {
			item["visibility"] = map[string]any{"fullVisible": false}
		}
		return f.response(http.StatusOK, map[string]any{"items": []any{item}})
	case "/api/v2/currency/config":
		return f.response(http.StatusOK, map[string]any{"value": map[string]any{"allowOfficialRate": true, "useCustomRateWhenNotSupport": false}})
	case "/api/v2/currency/active/$156":
		return f.response(http.StatusOK, map[string]any{"items": []any{map[string]any{"strCode": "USD", "numCode": "840", "originalId": "156", "corporationId": entservice.HoseCorporationID, "rate": "7", "active": true}}})
	case "/api/openapi/v1.1/docs/getApplyList":
		query := req.URL.Query()
		assert.Equal(f.t, f.staff.ID, query.Get("uid"))
		assert.Equal(f.t, entservice.HoseSpecificationOriginalID, query.Get("specificationId"))
		assert.Equal(f.t, "requisition", query.Get("type"))
		assert.Equal(f.t, "true", query.Get("active"))
		assert.Empty(f.t, query.Get("state"), "omitting state must retain all valid statuses")
		assert.Equal(f.t, "createTime", query.Get("orderBy"))
		return f.response(http.StatusOK, map[string]any{"count": 1, "items": []any{f.flow()}})
	case "/api/openapi/flow/unify/calculation":
		var body struct {
			Form          map[string]any `json:"form"`
			OnlyCalculate bool           `json:"onlyCalculate"`
			NeedSubmit    bool           `json:"needSubmit"`
			NeedSaveDraft bool           `json:"needSaveDraft"`
		}
		require.NoError(f.t, common.DecodeJson(req.Body, &body))
		f.form = body.Form
		if body.OnlyCalculate {
			f.calcCount++
			assert.False(f.t, body.NeedSubmit)
			if f.calculationReject {
				return f.response(http.StatusOK, map[string]any{"code": "400", "msg": "fixture secret response must not be exposed"})
			}
			flow := f.flow()
			if f.calculationDrift {
				flow["form"].(map[string]any)["noTaxAmount"] = hoseContractMoney("2.00")
			}
			return f.response(http.StatusOK, map[string]any{"code": "200", "flow": flow})
		}
		f.writeCount++
		assert.True(f.t, body.NeedSubmit)
		assert.True(f.t, body.NeedSaveDraft)
		if f.submissionReject {
			f.state = "draft"
			return f.response(http.StatusOK, map[string]any{"code": "400", "msg": "fixture secret response must not be exposed", "flow": f.flow()})
		}
		if f.writeFailure {
			return nil, errors.New("fixture-secret https://dd2.hosecloud.com/?accessToken=fixture-app-token")
		}
		return f.response(http.StatusOK, map[string]any{"code": "200", "flow": f.flow()})
	case "/api/openapi/v1.1/flowDetails", "/api/openapi/v1.1/flowDetails/outerCode":
		if f.writeFailure {
			return f.response(http.StatusServiceUnavailable, map[string]any{})
		}
		return f.response(http.StatusOK, map[string]any{"value": f.flow()})
	case "/api/openapi/v2/flow/data/flowStage/$fixture-flow":
		state := "PROCESSED"
		if f.stagePending {
			state = "PENDING"
		}
		return f.response(http.StatusOK, map[string]any{"value": map[string]any{"flowState": f.state, "budgetState": "PROCESSED", "costControlState": state, "dataLinkLedgerState": "PROCESSED"}})
	default:
		f.t.Fatalf("unexpected fixture request %s %s", req.Method, req.URL.Path)
		return nil, errors.New("unexpected fixture request")
	}
}

func TestHoseClientEmployeeAndEnterpriseIdentity(t *testing.T) {
	for _, tc := range []struct{ name, mismatch string }{{"verified", ""}, {"wrong application enterprise", "auth"}, {"wrong DingTalk enterprise", "session-corp"}, {"wrong mapped employee", "session-staff"}, {"wrong session employee", "me"}} {
		t.Run(tc.name, func(t *testing.T) {
			client, fixture := newHoseContractFixture(t)
			switch tc.mismatch {
			case "auth":
				fixture.authCorp = "another-corporation"
			case "session-corp":
				fixture.sessionCorp = "another-corporation"
			case "session-staff":
				fixture.sessionStaff = entservice.HoseCorporationID + ":another-employee"
			case "me":
				fixture.meStaff = entservice.HoseCorporationID + ":another-employee"
			}
			staff, err := client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
			if tc.mismatch == "" {
				require.NoError(t, err)
				assert.Equal(t, fixture.staff, staff)
			} else {
				require.ErrorIs(t, err, entservice.ErrHoseInvalidIdentity)
				assert.NotContains(t, err.Error(), "fixture-secret")
				assert.NotContains(t, err.Error(), "fixture-app-token")
			}
		})
	}
}

func TestHoseClientOwnListAndFinalReadiness(t *testing.T) {
	client, fixture := newHoseContractFixture(t)
	page, err := client.ListFlows(context.Background(), fixture.staff, entservice.HoseListInput{Count: 20})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, "1.00", page.Items[0].RequestedAmountUSD)
	assert.Equal(t, int64(1780000000000), page.Items[0].SubmittedAt)
	fixture.foreignOwner = true
	_, err = client.ListFlows(context.Background(), fixture.staff, entservice.HoseListInput{Count: 20})
	require.ErrorIs(t, err, entservice.ErrHoseScopeMismatch)
	fixture.foreignOwner = false
	fixture.stagePending = true
	flow, err := client.GetFlow(context.Background(), fixture.staff, "fixture-flow")
	require.NoError(t, err)
	assert.False(t, flow.Ready, "approving is insufficient while fee controls are pending")
	assert.False(t, flow.Selectable)
	fixture.stagePending = false
	flow, err = client.GetFlow(context.Background(), fixture.staff, "fixture-flow")
	require.NoError(t, err)
	assert.True(t, flow.Ready)
	fixture.invalidMoney = true
	flow, err = client.GetFlow(context.Background(), fixture.staff, "fixture-flow")
	require.NoError(t, err)
	assert.False(t, flow.Ready, "invalid currency conversion must not become a selectable USD amount")
	assert.Empty(t, flow.RequestedAmountUSD)
}

func TestHoseClientCreateValidationAndNoReplay(t *testing.T) {
	for _, tc := range []struct {
		name                                string
		visibility                          string
		zero, drift, disconnect             bool
		calculationReject, submissionReject bool
		writes                              int
		want                                error
	}{
		{name: "verified single create", writes: 1},
		{name: "restricted template is rejected", visibility: "restricted", want: entservice.ErrHoseTemplateInvalid},
		{name: "missing visibility evidence is rejected", visibility: "missing", want: entservice.ErrHoseTemplateInvalid},
		{name: "restricted template details are rejected", visibility: "detail-restricted", want: entservice.ErrHoseTemplateInvalid},
		{name: "zero is never clamped", zero: true, want: entservice.ErrHoseTemplateInvalid},
		{name: "calculation drift stops create", drift: true, want: entservice.ErrHoseRejected},
		{name: "HTTP 200 calculation failure is rejected", calculationReject: true, want: entservice.ErrHoseRejected},
		{name: "HTTP 200 submission failure remains a draft", submissionReject: true, writes: 1, want: entservice.ErrHoseRejected},
		{name: "lost write response is uncertain", disconnect: true, writes: 1, want: entservice.ErrHoseUncertain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, fixture := newHoseContractFixture(t)
			fixture.calculationDrift, fixture.writeFailure = tc.drift, tc.disconnect
			fixture.calculationReject, fixture.submissionReject = tc.calculationReject, tc.submissionReject
			if tc.visibility != "" {
				fixture.visibility = tc.visibility
			}
			input := entservice.HoseCreateInput{OuterCode: "fixture-outer-code", Title: "HTH额度申请", RequestReason: "Required fixture purpose", RequestedAmountUSD: "1.00", UsedAmountUSD: "1.00", RemainingAmountUSD: "1.00"}
			if tc.zero {
				fixture.remainingMin, input.RemainingAmountUSD = "0.01", "0.00"
			}
			flow, err := client.CreateAndSubmit(context.Background(), fixture.staff, input)
			if tc.want == nil {
				require.NoError(t, err)
				assert.True(t, flow.Ready)
				assert.Equal(t, "fixture-flow", flow.ID)
			} else {
				require.ErrorIs(t, err, tc.want)
				assert.NotContains(t, err.Error(), "fixture-secret")
				assert.NotContains(t, err.Error(), "fixture-app-token")
			}
			assert.Equal(t, tc.writes, fixture.writeCount)
			if tc.zero || tc.visibility != "" {
				assert.Zero(t, fixture.calcCount)
			}
		})
	}
}

func TestHoseClientDoesNotFollowRedirectOrUseDefaultCredentials(t *testing.T) {
	_, err := entservice.NewHoseClient("", "")
	require.ErrorIs(t, err, entservice.ErrHoseNotConfigured)
	client, fixture := newHoseContractFixture(t)
	fixture.redirect = true
	_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	require.Error(t, err)
	assert.Equal(t, 1, fixture.requestCount)
	assert.NotContains(t, err.Error(), "accessToken")
	assert.NotContains(t, err.Error(), "untrusted.invalid")
}

func TestHoseEnvironmentClientReusesTokenAndInvalidatesChangedCredentials(t *testing.T) {
	t.Setenv("HOSE_APP_KEY", " fixture-environment-key ")
	t.Setenv("HOSE_APP_SECRET", " fixture-environment-secret ")
	_, fixture := newHoseContractFixture(t)
	for range 2 {
		client, err := entservice.NewHoseClientFromEnv()
		require.NoError(t, err)
		entservice.WithHoseTransport(fixture)(client)
		_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
		require.NoError(t, err)
	}
	assert.Equal(t, 1, fixture.authCount, "separate dashboard requests should reuse the application token")
	assert.Equal(t, "fixture-environment-key", fixture.authAppKey)
	assert.Equal(t, "fixture-environment-secret", fixture.authAppSecret)

	t.Setenv("HOSE_APP_KEY", "fixture-environment-key")
	t.Setenv("HOSE_APP_SECRET", "fixture-environment-secret")
	client, err := entservice.NewHoseClientFromEnv()
	require.NoError(t, err)
	entservice.WithHoseTransport(fixture)(client)
	_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	require.NoError(t, err)
	assert.Equal(t, 1, fixture.authCount, "whitespace normalization must not trigger another token exchange")

	for _, rotation := range []struct{ key, secret string }{
		{"fixture-rotated-key", "fixture-environment-secret"},
		{"fixture-rotated-key", "fixture-rotated-secret"},
	} {
		previous := fixture.authCount
		t.Setenv("HOSE_APP_KEY", rotation.key)
		t.Setenv("HOSE_APP_SECRET", rotation.secret)
		client, err = entservice.NewHoseClientFromEnv()
		require.NoError(t, err)
		entservice.WithHoseTransport(fixture)(client)
		_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
		require.NoError(t, err)
		assert.Equal(t, previous+1, fixture.authCount, "a changed credential must not reuse the old application's token")
		assert.Equal(t, rotation.key, fixture.authAppKey)
		assert.Equal(t, rotation.secret, fixture.authAppSecret)
	}

	t.Setenv("HOSE_APP_SECRET", "  ")
	client, err = entservice.NewHoseClientFromEnv()
	require.ErrorIs(t, err, entservice.ErrHoseNotConfigured)
	assert.Nil(t, client)
	previous := fixture.authCount
	t.Setenv("HOSE_APP_SECRET", "fixture-rotated-secret")
	client, err = entservice.NewHoseClientFromEnv()
	require.NoError(t, err)
	entservice.WithHoseTransport(fixture)(client)
	_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	require.NoError(t, err)
	assert.Equal(t, previous+1, fixture.authCount, "restoring credentials after disabling must start with an empty token cache")
	t.Setenv("HOSE_APP_KEY", "")
	client, err = entservice.NewHoseClientFromEnv()
	require.ErrorIs(t, err, entservice.ErrHoseNotConfigured)
	assert.Nil(t, client)
}

func TestHoseEnvironmentClientConcurrentRequestsExchangeOneToken(t *testing.T) {
	t.Setenv("HOSE_APP_KEY", "fixture-concurrent-key")
	t.Setenv("HOSE_APP_SECRET", "fixture-concurrent-secret")
	_, fixture := newHoseContractFixture(t)
	type construction struct {
		client *entservice.HoseClient
		err    error
	}
	ready := make(chan construction, 4)
	start := make(chan struct{})
	results := make(chan error, 4)
	for range 4 {
		go func() {
			client, err := entservice.NewHoseClientFromEnv()
			ready <- construction{client: client, err: err}
			<-start
			if err == nil {
				_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
			}
			results <- err
		}()
	}
	for range 4 {
		constructed := <-ready
		assert.NoError(t, constructed.err)
		if constructed.client != nil {
			// All request goroutines are waiting at the gate while the test
			// installs its transport; no transport is mutated during a call.
			entservice.WithHoseTransport(fixture)(constructed.client)
		}
	}
	close(start)
	for range 4 {
		assert.NoError(t, <-results)
	}
	assert.Equal(t, 1, fixture.authCount)
	assert.Equal(t, 17, fixture.requestCount, "each request must still verify its employee independently")
}

func TestHoseClientDoesNotCacheAnExpiredApplicationToken(t *testing.T) {
	client, fixture := newHoseContractFixture(t)
	fixture.authExpiry = time.Now().Add(-time.Minute)
	_, err := client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	require.ErrorIs(t, err, entservice.ErrHoseInvalidIdentity)
	assert.Equal(t, 1, fixture.requestCount, "expired authorization must not reach employee APIs")
	fixture.authExpiry = time.Now().Add(time.Hour)
	_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	require.NoError(t, err)
	assert.Equal(t, 2, fixture.authCount)
}

func TestHoseClientRejectedApplicationTokenIsOnlyRefreshedOnTheNextRequest(t *testing.T) {
	client, fixture := newHoseContractFixture(t)
	_, err := client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	require.NoError(t, err)
	fixture.rejectAppToken = true
	_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	require.ErrorIs(t, err, entservice.ErrHoseRejected)
	assert.Equal(t, 1, fixture.authCount, "the rejected request must not be replayed with a new token")
	fixture.rejectAppToken = false
	_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	require.NoError(t, err)
	assert.Equal(t, 2, fixture.authCount, "a subsequent explicit request must replace the rejected application token")
}

func TestHoseClientEmployeeSessionRejectionDoesNotEvictApplicationToken(t *testing.T) {
	client, fixture := newHoseContractFixture(t)
	_, err := client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	require.NoError(t, err)
	fixture.rejectSession = true
	_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	require.ErrorIs(t, err, entservice.ErrHoseRejected)
	fixture.rejectSession = false
	_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	require.NoError(t, err)
	assert.Equal(t, 1, fixture.authCount, "an employee session failure must not evict the independent application token")
}

type hoseDelayedRejectionTransport struct {
	fixture *hoseContractFixture
	armed   atomic.Bool
	started chan struct{}
	release chan struct{}
}

func (transport *hoseDelayedRejectionTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path == "/api/openapi/v1/staffs/getStaffIds" && req.URL.Query().Get("accessToken") == "fixture-old-app-token" && transport.armed.CompareAndSwap(true, false) {
		close(transport.started)
		<-transport.release
		return transport.fixture.response(http.StatusUnauthorized, map[string]any{})
	}
	return transport.fixture.RoundTrip(req)
}

func TestHoseClientDelayedRejectionCannotEvictANewerApplicationToken(t *testing.T) {
	client, fixture := newHoseContractFixture(t)
	fixture.authToken = "fixture-old-app-token"
	_, err := client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	require.NoError(t, err)
	transport := &hoseDelayedRejectionTransport{fixture: fixture, started: make(chan struct{}), release: make(chan struct{})}
	transport.armed.Store(true)
	entservice.WithHoseTransport(transport)(client)
	delayedResult := make(chan error, 1)
	go func() {
		_, err := client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
		delayedResult <- err
	}()
	<-transport.started
	fixture.rejectAppToken = true
	_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	assert.ErrorIs(t, err, entservice.ErrHoseRejected)
	fixture.rejectAppToken = false
	fixture.authToken = "fixture-new-app-token"
	_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	assert.NoError(t, err)
	assert.Equal(t, 2, fixture.authCount)
	close(transport.release)
	assert.ErrorIs(t, <-delayedResult, entservice.ErrHoseRejected)
	_, err = client.ResolveStaff(context.Background(), fixture.staff.UserID, fixture.staff.DingTalkCorpID)
	require.NoError(t, err)
	assert.Equal(t, 2, fixture.authCount, "a delayed rejection of the old token must not trigger another exchange")
}
