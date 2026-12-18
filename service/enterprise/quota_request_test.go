package enterprise_test

import (
	"context"
	"math"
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
