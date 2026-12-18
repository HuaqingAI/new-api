package enterprise

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func assertUsageCostViewsMatchRanking(t *testing.T, service *UsageAggregationService, query UsageDepartmentRankingQuery, ranking UsageDepartmentRankingResult) {
	t.Helper()
	company := 1
	detail, err := service.GetDepartmentDetail(UsageDetailQuery{
		DeptId: &company, From: query.From, To: query.To, IncludeDescendants: true,
		IncludeCost: true, CostReadMode: UsageCostReadModeHourlyFacts, CostContextID: ranking.CostContext.ID, UserID: 999, IsRoot: true,
	})
	require.NoError(t, err)
	require.NotNil(t, detail.CostContext)
	assert.Equal(t, ranking.CostContext.ID, detail.CostContext.ID)
	assert.Equal(t, ranking.CostCoverage, detail.CostCoverage)
	assert.Equal(t, ranking.CostCalculation, detail.CostCalculation)
	users := make(map[int]UsageDepartmentUserRankItem)
	for _, item := range detail.UserRanking {
		users[item.UserId] = item
	}
	require.Len(t, users, 2)
	assert.Equal(t, "3.500000", *users[101].Cost.CostUSD)
	assert.Equal(t, "7.500000", *users[102].Cost.CostUSD)
	children := make(map[int]UsageDepartmentSummaryItem)
	for _, item := range detail.ChildDepartments {
		children[*item.DeptId] = item
	}
	require.Len(t, children, 2)
	assert.Equal(t, "3.500000", *children[11].Cost.CostUSD)
	assert.Equal(t, "7.500000", *children[12].Cost.CostUSD)
	peers, err := service.GetDepartmentPeers(UsageDepartmentPeersQuery{
		DepartmentId: 11, From: query.From, To: query.To, IncludeDescendants: true,
		IncludeCost: true, CostReadMode: UsageCostReadModeHourlyFacts, CostContextID: ranking.CostContext.ID, UserID: 999, IsRoot: true,
	})
	require.NoError(t, err)
	assert.Equal(t, ranking.CostContext.ID, peers.CostContext.ID)
	require.Len(t, peers.Items, 2)
	for _, item := range peers.Items {
		assert.Equal(t, children[*item.DeptId].Cost, item.Cost)
	}
	direct, err := service.GetDepartmentDetail(UsageDetailQuery{
		DeptId: &company, From: query.From, To: query.To,
		IncludeCost: true, CostReadMode: UsageCostReadModeHourlyFacts, CostContextID: ranking.CostContext.ID, UserID: 999, IsRoot: true,
	})
	require.NoError(t, err)
	assert.Empty(t, direct.UserRanking, "funding costs of child departments must not become direct parent costs")
	for _, item := range direct.ChildDepartments {
		assert.Equal(t, children[*item.DeptId].Cost, item.Cost)
	}
	_, err = service.GetDepartmentDetail(UsageDetailQuery{
		DeptId: &company, From: query.From, To: query.To, IncludeDescendants: true,
		IncludeCost: true, CostReadMode: UsageCostReadModeHourlyFacts, CostContextID: ranking.CostContext.ID, UserID: 1000,
	})
	assert.ErrorIs(t, err, ErrUsageCostContextExpired, "cost snapshots belong to the requesting user")
}

func TestUsageCostViewsIncludeFundedUsersWithoutDepartmentMembership(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	to := from + 86400
	oldQuotaUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 10_000_000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaUnit })
	require.NoError(t, db.Create(&model.User{Id: 103, Username: "funded-user", DisplayName: "Funded User"}).Error)
	require.NoError(t, db.Create(&entmodel.UserDepartment{UserId: 103, DepartmentId: 12, Status: constant.EnterpriseMembershipStatusActive}).Error)
	require.NoError(t, db.Create(&model.UserSubscription{Id: 303, UserId: 103, SourceType: model.SubscriptionSourceTypeEnterprise, SourceAllocationId: 303}).Error)
	require.NoError(t, db.Create(&entmodel.QuotaAllocation{Id: 303, DepartmentBudgetId: 11, DepartmentId: 11, TargetUserId: 103, WalletId: 303, BudgetTypeSnapshot: entmodel.DepartmentBudgetTypeBalance, BudgetScopeSnapshot: entmodel.DepartmentBudgetScopeDepartment}).Error)
	require.NoError(t, db.Create(&model.Log{UserId: 103, ChannelId: 10, CreatedAt: from + 60, Type: model.LogTypeConsume, Quota: 1, Other: `{"billing_source":"subscription","subscription_id":303}`}).Error)
	service := NewUsageAggregationService(db)
	for hour := from; hour < to; hour += 3600 {
		_, err := service.AggregateWindow(UsageAggregationWindow{WindowStart: hour, WindowEnd: hour + 3600})
		require.NoError(t, err)
	}
	buildUsageCostTestFacts(t, service, from, to)
	ranking, err := service.GetDepartmentRankingWithCostFacts(UsageDepartmentRankingQuery{From: from, To: to, ParentId: intPtr(1)}, 999, true, "")
	require.NoError(t, err)
	require.Equal(t, "succeeded", ranking.CostCalculation.State)
	detail, err := service.GetDepartmentDetail(UsageDetailQuery{
		DeptId: intPtr(11), From: from, To: to, IncludeDescendants: true,
		IncludeCost: true, CostReadMode: UsageCostReadModeHourlyFacts, CostContextID: ranking.CostContext.ID, UserID: 999, IsRoot: true,
	})
	require.NoError(t, err)
	require.Len(t, detail.UserRanking, 1)
	user := detail.UserRanking[0]
	assert.Equal(t, 103, user.UserId)
	assert.Equal(t, "funded-user", user.Username)
	assert.Equal(t, "Funded User", user.DisplayName)
	assert.Zero(t, user.RequestCount)
	assert.Zero(t, user.Quota)
	require.NotNil(t, user.Cost.BudgetConsumedQuota)
	assert.Equal(t, "1", *user.Cost.BudgetConsumedQuota)
	require.NotNil(t, user.Cost.CostUSD)
	assert.Equal(t, "0.000000", *user.Cost.CostUSD, "a rounded zero cost must retain the funded user and consumed quota")
	for _, item := range ranking.Items {
		if item.DeptId == 11 {
			assert.Equal(t, item.Cost, user.Cost)
		}
	}
	_, err = service.GetDepartmentDetail(UsageDetailQuery{
		DeptId: intPtr(11), From: from, To: to, IncludeCost: true,
		CostContextID: ranking.CostContext.ID, UserID: 999, IsRoot: true,
	})
	assert.ErrorIs(t, err, ErrUsageCostContextExpired, "the read mode is part of a frozen cost calculation")
}

func TestUsageCostViewsRetainUnavailableCostsBeforeFactsAreReady(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	to := from + 86400
	require.NoError(t, db.Create(&model.Log{UserId: 101, CreatedAt: from + 10, Type: model.LogTypeConsume, Quota: 500_000, Other: `{"billing_source":"subscription","subscription_id":101}`}).Error)
	service := NewUsageAggregationService(db)
	for hour := from; hour < to; hour += 3600 {
		_, err := service.AggregateWindow(UsageAggregationWindow{WindowStart: hour, WindowEnd: hour + 3600})
		require.NoError(t, err)
	}
	detail, err := service.GetDepartmentDetail(UsageDetailQuery{
		DeptId: intPtr(1), From: from, To: to, IncludeDescendants: true,
		IncludeCost: true, CostReadMode: UsageCostReadModeHourlyFacts, UserID: 999,
	})
	require.NoError(t, err)
	assert.Empty(t, detail.UserRanking, "missing hourly facts must not produce a ranking with invented zero usage")
	require.NotNil(t, detail.UserRankingCoverage)
	assert.NotEqual(t, "ready", detail.UserRankingCoverage.State)
	assert.Equal(t, "not_started", detail.CostCalculation.State)
	for _, item := range detail.ChildDepartments {
		assert.Equal(t, "unavailable", item.Cost.CostStatus)
		assert.Nil(t, item.Cost.KnownCostUSD)
		assert.Nil(t, item.Cost.BudgetConsumedQuota)
	}
}

func TestUsageCostViewsApplySourceMismatchToSelectedDepartmentOnly(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	to := from + 86400
	require.NoError(t, db.Create(&model.Log{UserId: 101, CreatedAt: from + 10, Type: model.LogTypeConsume, Quota: 500_000, Other: `{"billing_source":"subscription","subscription_id":101}`}).Error)
	service := NewUsageAggregationService(db)
	for hour := from; hour < to; hour += 3600 {
		_, err := service.AggregateWindow(UsageAggregationWindow{WindowStart: hour, WindowEnd: hour + 3600})
		require.NoError(t, err)
	}
	buildUsageCostTestFacts(t, service, from, to)
	// Only the parent usage snapshot differs from the underlying facts. The
	// child's source and allocation remain complete.
	require.NoError(t, db.Model(&entmodel.UsageScopeSnapshot{}).
		Where("department_id = ? AND window_start = ?", 1, from).
		Update("request_count", gorm.Expr("request_count + ?", 1)).Error)
	parentRanking, err := service.GetDepartmentRankingWithCostFacts(UsageDepartmentRankingQuery{From: from, To: to}, 999, true, "")
	require.NoError(t, err)
	require.Len(t, parentRanking.Items, 1)
	assert.Nil(t, parentRanking.Items[0].Cost.CostUSD)
	assert.Contains(t, parentRanking.Items[0].Cost.CostReasonCodes, "DEPARTMENT_USAGE_CHANGED")
	childRanking, err := service.GetDepartmentRankingWithCostFacts(UsageDepartmentRankingQuery{From: from, To: to, ParentId: intPtr(1)}, 999, true, parentRanking.CostContext.ID)
	require.NoError(t, err)
	var childCost string
	for _, item := range childRanking.Items {
		if item.DeptId == 11 {
			require.NotNil(t, item.Cost.CostUSD)
			childCost = *item.Cost.CostUSD
		}
	}
	require.NotEmpty(t, childCost)
	for _, departmentID := range []int{1, 11} {
		detail, err := service.GetDepartmentDetail(UsageDetailQuery{
			DeptId: &departmentID, From: from, To: to, IncludeDescendants: true,
			IncludeCost: true, CostReadMode: UsageCostReadModeHourlyFacts, CostContextID: parentRanking.CostContext.ID, UserID: 999, IsRoot: true,
		})
		require.NoError(t, err)
		require.Len(t, detail.UserRanking, 1)
		cost := detail.UserRanking[0].Cost
		if departmentID == 1 {
			assert.Nil(t, cost.CostUSD, "the selected parent's mismatch must remain visible")
			assert.Nil(t, cost.BudgetConsumedQuota)
			assert.Equal(t, "0.000000", *cost.KnownCostUSD)
			assert.Contains(t, cost.CostReasonCodes, "DEPARTMENT_USAGE_CHANGED")
			continue
		}
		require.NotNil(t, cost.CostUSD, "an unrelated ancestor mismatch must not invalidate the child")
		assert.Equal(t, childCost, *cost.CostUSD)
		require.NotNil(t, cost.BudgetConsumedQuota)
		assert.Equal(t, "500000", *cost.BudgetConsumedQuota)
		assert.NotContains(t, cost.CostReasonCodes, "DEPARTMENT_USAGE_CHANGED")
	}
}

func TestUsageCostViewsSumBudgetConsumptionWithoutFinancialRounding(t *testing.T) {
	zero, huge, one := "0", "9223372036854775808", "1"
	zeroCost := "0.000000"
	snapshot := usageCostSnapshot{
		DefaultCost: &types.UsageCostAmounts{BudgetConsumedQuota: &zero, CostUSD: &zeroCost, KnownCostUSD: &zeroCost, CostStatus: "estimated"},
		Items: []UsageDepartmentRankingItem{
			{DeptId: 1},
			{DeptId: 11, ParentId: intPtr(1)},
			{DeptId: 12, ParentId: intPtr(1)},
		},
		UserCosts: []usageCostUserAmount{
			{UserID: 101, DepartmentID: 11, Cost: &types.UsageCostAmounts{BudgetConsumedQuota: &huge, CostUSD: &zeroCost, KnownCostUSD: &zeroCost, CostStatus: "estimated"}},
			{UserID: 101, DepartmentID: 12, Cost: &types.UsageCostAmounts{BudgetConsumedQuota: &one, KnownCostUSD: &zeroCost, CostStatus: "partial"}},
			{UserID: 102, DepartmentID: 11, Cost: &types.UsageCostAmounts{BudgetConsumedQuota: &zero, CostUSD: &zeroCost, KnownCostUSD: &zeroCost, CostStatus: "estimated"}},
		},
	}
	service := &UsageAggregationService{}
	users, err := service.enrichUsageUserRankingCosts(snapshot, UsageDetailQuery{DeptId: intPtr(1), IncludeDescendants: true}, []UsageDepartmentUserRankItem{{UserId: 101}, {UserId: 102}})
	require.NoError(t, err)
	require.Len(t, users, 2)
	require.NotNil(t, users[0].Cost.BudgetConsumedQuota)
	assert.Equal(t, "9223372036854775809", *users[0].Cost.BudgetConsumedQuota)
	assert.Nil(t, users[0].Cost.CostUSD, "financial quality does not erase a known consumption quantity")
	assert.Equal(t, "partial", users[0].Cost.CostStatus)
	require.NotNil(t, users[1].Cost.BudgetConsumedQuota)
	assert.Equal(t, "0", *users[1].Cost.BudgetConsumedQuota)
	items := []UsageDepartmentSummaryItem{{DeptId: intPtr(11)}, {DeptId: intPtr(12)}}
	applyUsageSummaryCosts(snapshot, items, false)
	require.NotNil(t, items[0].Cost.BudgetConsumedQuota)
	require.NotNil(t, items[1].Cost.BudgetConsumedQuota)
	assert.Equal(t, huge, *items[0].Cost.BudgetConsumedQuota)
	assert.Equal(t, one, *items[1].Cost.BudgetConsumedQuota)
}
