package enterprise

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newUsageAggregationTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)

	oldDB := model.DB
	oldLogDB := model.LOG_DB
	oldUsingSQLite := common.UsingSQLite
	oldUsingMySQL := common.UsingMySQL
	oldUsingPostgreSQL := common.UsingPostgreSQL
	oldOptionMap := common.OptionMap

	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	common.OptionMap = map[string]string{}
	model.DB = db
	model.LOG_DB = db

	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Option{}))
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	require.NoError(t, entmodel.AutoMigrate(db))

	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.UsingSQLite = oldUsingSQLite
		common.UsingMySQL = oldUsingMySQL
		common.UsingPostgreSQL = oldUsingPostgreSQL
		common.OptionMap = oldOptionMap
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})

	return db
}

func newUsageCostTestDB(t *testing.T) (*gorm.DB, int64) {
	t.Helper()
	db := newUsageAggregationTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.SubscriptionCostResource{}, &model.SubscriptionCostPeriod{}, &model.ChannelCostPolicy{}))
	oldLogConsume := common.LogConsumeEnabled
	common.LogConsumeEnabled = true
	t.Cleanup(func() { common.LogConsumeEnabled = oldLogConsume })
	seedUsageTestDepartment(t, db, 1, "Company")
	seedUsageTestDepartment(t, db, 11, "Engineering")
	seedUsageTestDepartment(t, db, 12, "Operations")
	require.NoError(t, db.Model(&entmodel.Department{}).Where("id IN ?", []int{11, 12}).Update("parent_id", 1).Error)
	require.NoError(t, db.Create(&[]entmodel.UserDepartment{
		{UserId: 101, DepartmentId: 11, Status: constant.EnterpriseMembershipStatusActive},
		{UserId: 102, DepartmentId: 12, Status: constant.EnterpriseMembershipStatusActive},
	}).Error)
	from, err := model.ParseCostDate("2026-11-01")
	require.NoError(t, err)
	return db, from
}

func TestUsageCostsShareOneResourceAcrossChannelsAndFreezeTreeExpansion(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	to := from + 86400
	resource := int64(1)
	require.NoError(t, db.Create(&[]model.SubscriptionCostResource{
		{ID: 1, Name: "Shared", IdentityFingerprint: "shared", Status: "active"},
		{ID: 2, Name: "Unused", IdentityFingerprint: "unused", Status: "archived"},
	}).Error)
	require.NoError(t, db.Create(&[]model.SubscriptionCostPeriod{
		{ResourceID: 1, PeriodStart: from, PeriodEnd: to, AmountUSDMicros: 6_000_000, PaymentStatus: "confirmed", RecordStatus: "active"},
		{ResourceID: 2, PeriodStart: from, PeriodEnd: to, AmountUSDMicros: 2_000_000, PaymentStatus: "confirmed", RecordStatus: "active"},
	}).Error)
	require.NoError(t, db.Create(&[]model.ChannelCostPolicy{
		{ChannelID: 10, CostMode: model.CostModeSubscription, SubscriptionResourceID: &resource, EffectiveFrom: from, RecordStatus: "active"},
		{ChannelID: 20, CostMode: model.CostModeSubscription, SubscriptionResourceID: &resource, EffectiveFrom: from, RecordStatus: "active"},
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 100, Quota: 100},
		{UserId: 101, ChannelId: 20, Type: model.LogTypeConsume, CreatedAt: from + 200, Quota: 200},
		{UserId: 102, ChannelId: 20, Type: model.LogTypeConsume, CreatedAt: from + 300, Quota: 300},
		{UserId: 101, ChannelId: 30, Type: model.LogTypeConsume, CreatedAt: from + 400, Quota: 500_000},
	}).Error)
	service := NewUsageAggregationService(db)
	_, err := service.AggregateWindow(UsageAggregationWindow{WindowStart: from, WindowEnd: to})
	require.NoError(t, err)
	query := UsageDepartmentRankingQuery{From: from, To: to}
	root, err := service.GetDepartmentRankingWithCost(query, 999, true, "")
	require.NoError(t, err)
	require.Len(t, root.Items, 1)
	require.NotNil(t, root.Items[0].Cost.CostUSD)
	assert.Equal(t, "7.000000", *root.Items[0].Cost.CostUSD)
	assert.Equal(t, "1.000000", *root.Items[0].Cost.MeteredCostUSD)
	assert.Equal(t, "6.000000", *root.Items[0].Cost.SubscriptionCostUSD)
	assert.Equal(t, "2.000000", *root.CostContext.IdleCostUSD)
	assert.Equal(t, "8.000000", *root.CostContext.AccruedSubscriptionCostUSD)
	assert.Equal(t, "unverified", root.CostContext.CoverageStatus)
	parent := 1
	query.ParentId = &parent
	branch, err := service.GetDepartmentRankingWithCost(query, 999, false, root.CostContext.ID)
	require.NoError(t, err)
	require.Len(t, branch.Items, 2)
	assert.Equal(t, "4.000000", *branch.Items[0].Cost.CostUSD)
	assert.Equal(t, "3.000000", *branch.Items[1].Cost.CostUSD)
	assert.Nil(t, branch.CostContext.IdleCostUSD, "ordinary administrators must not receive global resource totals")

	// A late log changes a new report but cannot change an already-expanded
	// branch's frozen denominator or turn its old root amount inconsistent.
	require.NoError(t, db.Create(&model.Log{UserId: 102, ChannelId: 20, Type: model.LogTypeConsume, CreatedAt: from + 500, Quota: 600}).Error)
	frozen, err := service.GetDepartmentRankingWithCost(query, 999, true, root.CostContext.ID)
	require.NoError(t, err)
	assert.Equal(t, "4.000000", *frozen.Items[0].Cost.CostUSD)
	_, err = service.GetDepartmentRankingWithCost(query, 1000, true, root.CostContext.ID)
	assert.ErrorIs(t, err, ErrUsageCostContextExpired)
	query.ParentId = nil
	refreshed, err := service.GetDepartmentRankingWithCost(query, 999, true, "")
	require.NoError(t, err)
	assert.Nil(t, refreshed.Items[0].Cost.CostUSD)
	assert.Contains(t, refreshed.Items[0].Cost.CostReasonCodes, "SOURCE_LOGS_INCOMPLETE")
	assert.Equal(t, "0.000000", refreshed.Items[0].Cost.KnownCostUSD, "mismatching source and department usage cannot produce a verified allocation")
	require.NoError(t, db.Model(&entmodel.UsageCostQueryContext{}).Where("id = ?", root.CostContext.ID).Update("expires_at", 1).Error)
	_, err = service.GetDepartmentRankingWithCost(query, 999, true, root.CostContext.ID)
	assert.ErrorIs(t, err, ErrUsageCostContextExpired)
}

func TestUsageCostsUseDailyHistoricalBindingsAndMemberships(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	middle, to := from+86400, from+2*86400
	first, second := int64(1), int64(2)
	require.NoError(t, db.Create(&[]model.SubscriptionCostResource{
		{ID: 1, Name: "First", IdentityFingerprint: "first", Status: "active"},
		{ID: 2, Name: "Second", IdentityFingerprint: "second", Status: "active"},
	}).Error)
	require.NoError(t, db.Create(&[]model.SubscriptionCostPeriod{
		{ResourceID: 1, PeriodStart: from, PeriodEnd: to, AmountUSDMicros: 20_000_000, PaymentStatus: "confirmed", RecordStatus: "active"},
		{ResourceID: 2, PeriodStart: from, PeriodEnd: to, AmountUSDMicros: 10_000_000, PaymentStatus: "confirmed", RecordStatus: "active"},
	}).Error)
	require.NoError(t, db.Create(&[]model.ChannelCostPolicy{
		{ChannelID: 10, CostMode: model.CostModeSubscription, SubscriptionResourceID: &first, EffectiveFrom: from, EffectiveTo: &middle, RecordStatus: "active"},
		{ChannelID: 10, CostMode: model.CostModeSubscription, SubscriptionResourceID: &second, EffectiveFrom: middle, RecordStatus: "active"},
		{ChannelID: 20, CostMode: model.CostModeSubscription, SubscriptionResourceID: &first, EffectiveFrom: from, RecordStatus: "active"},
	}).Error)
	require.NoError(t, db.Model(&entmodel.UserDepartment{}).Where("user_id = ?", 101).Update("left_at", middle).Error)
	require.NoError(t, db.Create(&entmodel.UserDepartment{UserId: 101, DepartmentId: 12, JoinedAt: middle, Status: constant.EnterpriseMembershipStatusActive}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 100, Quota: 100},
		{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: middle + 100, Quota: 100},
		{UserId: 102, ChannelId: 20, Type: model.LogTypeConsume, CreatedAt: middle + 200, Quota: 900},
	}).Error)
	service := NewUsageAggregationService(db)
	for _, day := range []int64{from, middle} {
		_, err := service.AggregateWindow(UsageAggregationWindow{WindowStart: day, WindowEnd: day + 86400})
		require.NoError(t, err)
	}
	parent := 1
	report, err := service.GetDepartmentRankingWithCost(UsageDepartmentRankingQuery{From: from, To: to, ParentId: &parent}, 999, true, "")
	require.NoError(t, err)
	byID := make(map[int]string)
	for _, item := range report.Items {
		require.NotNil(t, item.Cost.CostUSD)
		byID[item.DeptId] = *item.Cost.CostUSD
	}
	assert.Equal(t, "10.000000", byID[11])
	assert.Equal(t, "15.000000", byID[12])
	assert.Equal(t, "5.000000", *report.CostContext.IdleCostUSD)
	assert.Equal(t, "30.000000", *report.CostContext.AccruedSubscriptionCostUSD)
}

func TestUsageCostsMarkWholeSharedPoolUnknownForUnsupportedTasks(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	to := from + 86400
	resource := int64(1)
	require.NoError(t, db.Create(&model.SubscriptionCostResource{ID: 1, Name: "Shared", IdentityFingerprint: "shared", Status: "active"}).Error)
	require.NoError(t, db.Create(&model.SubscriptionCostPeriod{ResourceID: 1, PeriodStart: from, PeriodEnd: to, AmountUSDMicros: 6_000_000, PaymentStatus: "confirmed", RecordStatus: "active"}).Error)
	require.NoError(t, db.Create(&[]model.ChannelCostPolicy{
		{ChannelID: 10, CostMode: model.CostModeSubscription, SubscriptionResourceID: &resource, EffectiveFrom: from, RecordStatus: "active"},
		{ChannelID: 20, CostMode: model.CostModeSubscription, SubscriptionResourceID: &resource, EffectiveFrom: from, RecordStatus: "active"},
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 100, Quota: 100, Other: `{"is_task":true}`},
		{UserId: 102, ChannelId: 20, Type: model.LogTypeConsume, CreatedAt: from + 200, Quota: 200},
		{UserId: 101, ChannelId: 10, Type: model.LogTypeRefund, CreatedAt: from + 300, Quota: 100, Other: `{"is_task":true}`},
	}).Error)
	service := NewUsageAggregationService(db)
	_, err := service.AggregateWindow(UsageAggregationWindow{WindowStart: from, WindowEnd: to})
	require.NoError(t, err)
	parent := 1
	report, err := service.GetDepartmentRankingWithCost(UsageDepartmentRankingQuery{From: from, To: to, ParentId: &parent}, 999, true, "")
	require.NoError(t, err)
	require.Len(t, report.Items, 2)
	for _, item := range report.Items {
		assert.Nil(t, item.Cost.CostUSD)
		assert.Equal(t, "partial", item.Cost.CostStatus)
		assert.Contains(t, item.Cost.CostReasonCodes, "RESOURCE_DENOMINATOR_INCOMPLETE")
	}
}

func TestUsageCostsPreservePartialDayRoundingAndSourceBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name               string
		amount, alice, bob int64
		hours              int64
		secondDepartment   bool
		changedMembership  bool
		missingPeriod      bool
		disabledLogging    bool
		want               [3]string // company, Engineering, Operations; empty means unknown
		idle               string
	}{
		{name: "half day accrues half the fee", amount: 10_000_000, alice: 20, bob: 80, hours: 12, want: [3]string{"5.000000", "1.000000", "4.000000"}, idle: "0.000000"},
		{name: "multiple departments split rather than duplicate cost", amount: 10_000_000, alice: 20, bob: 80, hours: 24, secondDepartment: true, want: [3]string{"10.000000", "1.000000", "9.000000"}, idle: "0.000000"},
		{name: "zero weight stays idle despite active users", amount: 10_000_000, hours: 24, want: [3]string{"0.000000", "0.000000", "0.000000"}, idle: "10.000000"},
		{name: "micro dollar remainder goes to stable user", amount: 1, alice: 1, bob: 1, hours: 24, want: [3]string{"0.000001", "0.000001", "0.000000"}, idle: "0.000000"},
		{name: "missing period cannot fall back to metered", alice: 20, bob: 80, hours: 24, missingPeriod: true},
		{name: "historical membership changes invalidate mismatching department columns", amount: 10_000_000, alice: 20, bob: 80, hours: 24, changedMembership: true, want: [3]string{"10.000000", "", ""}},
		{name: "disabled consumption logging is incomplete", amount: 10_000_000, alice: 20, bob: 80, hours: 24, disabledLogging: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, from := newUsageCostTestDB(t)
			to, cutoff := from+86400, from+tc.hours*3600
			resource := int64(1)
			require.NoError(t, db.Create(&model.SubscriptionCostResource{ID: 1, Name: "Shared", IdentityFingerprint: "shared", Status: "active"}).Error)
			if !tc.missingPeriod {
				require.NoError(t, db.Create(&model.SubscriptionCostPeriod{ResourceID: 1, PeriodStart: from, PeriodEnd: to, AmountUSDMicros: tc.amount, PaymentStatus: "confirmed", RecordStatus: "active"}).Error)
			}
			require.NoError(t, db.Create(&model.ChannelCostPolicy{ChannelID: 10, CostMode: model.CostModeSubscription, SubscriptionResourceID: &resource, EffectiveFrom: from, RecordStatus: "active"}).Error)
			if tc.secondDepartment {
				require.NoError(t, db.Create(&entmodel.UserDepartment{UserId: 101, DepartmentId: 12, Status: constant.EnterpriseMembershipStatusActive}).Error)
			}
			require.NoError(t, db.Create(&[]model.Log{
				{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 100, Quota: int(tc.alice)},
				{UserId: 102, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 200, Quota: int(tc.bob)},
			}).Error)
			service := NewUsageAggregationService(db)
			_, err := service.AggregateWindow(UsageAggregationWindow{WindowStart: from, WindowEnd: cutoff})
			require.NoError(t, err)
			if tc.changedMembership {
				require.NoError(t, db.Model(&entmodel.UserDepartment{}).Where("user_id = ?", 101).Update("department_id", 12).Error)
			}
			if tc.disabledLogging {
				common.LogConsumeEnabled = false
			}
			query := UsageDepartmentRankingQuery{From: from, To: to}
			root, err := service.GetDepartmentRankingWithCost(query, 999, true, "")
			require.NoError(t, err)
			parent := 1
			query.ParentId = &parent
			branch, err := service.GetDepartmentRankingWithCost(query, 999, true, root.CostContext.ID)
			require.NoError(t, err)
			amounts := map[int]*string{1: root.Items[0].Cost.CostUSD}
			for _, item := range branch.Items {
				amounts[item.DeptId] = item.Cost.CostUSD
			}
			for index, departmentID := range []int{1, 11, 12} {
				if tc.want[index] == "" {
					assert.Nil(t, amounts[departmentID], "department %d", departmentID)
				} else {
					require.NotNil(t, amounts[departmentID], "department %d", departmentID)
					assert.Equal(t, tc.want[index], *amounts[departmentID], "department %d", departmentID)
				}
			}
			if tc.idle == "" {
				assert.Nil(t, root.CostContext.IdleCostUSD)
			} else {
				require.NotNil(t, root.CostContext.IdleCostUSD)
				assert.Equal(t, tc.idle, *root.CostContext.IdleCostUSD)
			}
			assert.Equal(t, tc.hours < 24, root.CostContext.IncludesPartialDay)
		})
	}
}

func seedUsageTestUser(t *testing.T, db *gorm.DB, userId int, username string) {
	t.Helper()
	require.NoError(t, db.Create(&model.User{
		Id:       userId,
		Username: username,
		Password: "pwd",
		Group:    "default",
		AffCode:  username + "-aff",
	}).Error)
}

func seedUsageTestDepartment(t *testing.T, db *gorm.DB, id int, name string) {
	t.Helper()
	require.NoError(t, db.Create(&entmodel.Department{
		Id:          id,
		TenantId:    0,
		Name:        name,
		Status:      constant.DepartmentStatusEnabled,
		SourceType:  constant.DepartmentSourceTypeManual,
		SyncStatus:  constant.DepartmentSyncStatusOK,
		NameHistory: "[]",
	}).Error)
}

func TestUsageAggregationExpandsLogsAcrossMultipleDepartmentsAndUnassignedBucket(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	seedUsageTestUser(t, db, 101, "alice")
	seedUsageTestUser(t, db, 102, "bob")
	seedUsageTestDepartment(t, db, 1, "Engineering")
	seedUsageTestDepartment(t, db, 2, "Security")

	require.NoError(t, db.Create(&[]entmodel.UserDepartment{
		{
			TenantId:       0,
			UserId:         101,
			DepartmentId:   1,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusActive,
			JoinedAt:       0,
			LeftAt:         0,
		},
		{
			TenantId:       0,
			UserId:         101,
			DepartmentId:   2,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusActive,
			JoinedAt:       0,
			LeftAt:         0,
		},
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{
			Id:               1,
			UserId:           101,
			Username:         "alice",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o",
			Quota:            90,
			PromptTokens:     30,
			CompletionTokens: 10,
			CreatedAt:        1700000100,
		},
		{
			Id:               2,
			UserId:           102,
			Username:         "bob",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o-mini",
			Quota:            60,
			PromptTokens:     20,
			CompletionTokens: 5,
			CreatedAt:        1700000200,
		},
	}).Error)

	service := NewUsageAggregationService(db)
	processed, err := service.AggregateWindow(UsageAggregationWindow{
		TenantId:    0,
		WindowStart: 1700000000,
		WindowEnd:   1700003600,
	})
	require.NoError(t, err)
	require.Equal(t, 2, processed)

	rows, err := service.GetDepartmentSummary(UsageSummaryQuery{
		TenantId: 0,
		From:     1700000000,
		To:       1700003600,
		Sort:     DefaultUsageSummarySort(),
	})
	require.NoError(t, err)
	require.Len(t, rows.Items, 3)

	rowByName := map[string]UsageDepartmentSummaryItem{}
	for _, item := range rows.Items {
		rowByName[item.DeptName] = item
	}

	require.Equal(t, int64(1), rowByName["Engineering"].RequestCount)
	require.Equal(t, int64(30), rowByName["Engineering"].PromptTokens)
	require.Equal(t, int64(10), rowByName["Engineering"].CompletionTokens)
	require.Equal(t, int64(90), rowByName["Engineering"].Quota)
	require.Equal(t, int64(1), rowByName["Engineering"].UserCount)
	require.Len(t, rowByName["Engineering"].ModelDistribution, 1)

	require.Equal(t, int64(1), rowByName["Security"].RequestCount)
	require.Equal(t, int64(1), rowByName["Security"].UserCount)

	require.Nil(t, rowByName["未归属"].DeptId)
	require.Equal(t, int64(1), rowByName["未归属"].RequestCount)
	require.Equal(t, int64(1), rowByName["未归属"].UserCount)
	require.NotNil(t, rowByName["未归属"].ModelDistribution)
}

func TestUsageAggregationRespectsMembershipEffectiveWindow(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	seedUsageTestUser(t, db, 101, "alice")
	seedUsageTestDepartment(t, db, 1, "Engineering")
	seedUsageTestDepartment(t, db, 2, "Security")

	require.NoError(t, db.Create(&[]entmodel.UserDepartment{
		{
			TenantId:       0,
			UserId:         101,
			DepartmentId:   1,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusInactive,
			JoinedAt:       1700000000,
			LeftAt:         1700000500,
		},
		{
			TenantId:       0,
			UserId:         101,
			DepartmentId:   2,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusActive,
			JoinedAt:       1700000501,
			LeftAt:         0,
		},
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{
			Id:               1,
			UserId:           101,
			Username:         "alice",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o",
			Quota:            50,
			PromptTokens:     10,
			CompletionTokens: 5,
			CreatedAt:        1700000400,
		},
		{
			Id:               2,
			UserId:           101,
			Username:         "alice",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o-mini",
			Quota:            70,
			PromptTokens:     15,
			CompletionTokens: 6,
			CreatedAt:        1700000600,
		},
	}).Error)

	service := NewUsageAggregationService(db)
	_, err := service.AggregateWindow(UsageAggregationWindow{
		TenantId:    0,
		WindowStart: 1700000000,
		WindowEnd:   1700003600,
	})
	require.NoError(t, err)

	rows, err := service.GetDepartmentSummary(UsageSummaryQuery{
		TenantId: 0,
		From:     1700000000,
		To:       1700003600,
		Sort:     DefaultUsageSummarySort(),
	})
	require.NoError(t, err)
	require.Len(t, rows.Items, 2)

	rowByName := map[string]UsageDepartmentSummaryItem{}
	for _, item := range rows.Items {
		rowByName[item.DeptName] = item
	}
	require.Equal(t, int64(1), rowByName["Engineering"].RequestCount)
	require.Equal(t, int64(50), rowByName["Engineering"].Quota)
	require.Equal(t, int64(1), rowByName["Security"].RequestCount)
	require.Equal(t, int64(70), rowByName["Security"].Quota)
}

func TestUsageAggregationIsIdempotentAndSortsModelDistribution(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	seedUsageTestUser(t, db, 101, "alice")
	seedUsageTestDepartment(t, db, 1, "Engineering")
	require.NoError(t, db.Create(&entmodel.UserDepartment{
		TenantId:       0,
		UserId:         101,
		DepartmentId:   1,
		ExternalSource: constant.EnterpriseExternalSourceManual,
		Status:         constant.EnterpriseMembershipStatusActive,
		JoinedAt:       0,
		LeftAt:         0,
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{
			Id:               1,
			UserId:           101,
			Username:         "alice",
			Type:             model.LogTypeConsume,
			ModelName:        "z-model",
			Quota:            30,
			PromptTokens:     5,
			CompletionTokens: 2,
			CreatedAt:        1700000100,
		},
		{
			Id:               2,
			UserId:           101,
			Username:         "alice",
			Type:             model.LogTypeConsume,
			ModelName:        "a-model",
			Quota:            20,
			PromptTokens:     4,
			CompletionTokens: 1,
			CreatedAt:        1700000200,
		},
	}).Error)

	service := NewUsageAggregationService(db)
	firstProcessed, err := service.AggregateWindow(UsageAggregationWindow{
		TenantId:    0,
		WindowStart: 1700000000,
		WindowEnd:   1700003600,
	})
	require.NoError(t, err)
	require.Equal(t, 2, firstProcessed)

	secondProcessed, err := service.AggregateWindow(UsageAggregationWindow{
		TenantId:    0,
		WindowStart: 1700000000,
		WindowEnd:   1700003600,
	})
	require.NoError(t, err)
	require.Equal(t, 0, secondProcessed)

	rows, err := service.GetDepartmentSummary(UsageSummaryQuery{
		TenantId: 0,
		From:     1700000000,
		To:       1700003600,
		Sort:     DefaultUsageSummarySort(),
	})
	require.NoError(t, err)
	require.Len(t, rows.Items, 1)
	require.Equal(t, int64(2), rows.Items[0].RequestCount)
	require.Equal(t, []string{"a-model", "z-model"}, []string{
		rows.Items[0].ModelDistribution[0].ModelName,
		rows.Items[0].ModelDistribution[1].ModelName,
	})

	var watermark model.Option
	require.NoError(t, db.Where("key = ?", UsageAggregationWatermarkOptionKey(0)).First(&watermark).Error)
	require.Equal(t, "1700003600", watermark.Value)
}

func TestUsageExportBuildsCSVFromUserRankingForTenantAndDepartmentScope(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	oldQuotaDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 100
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldQuotaDisplayType
	})

	parentID := 100
	deptID := 101
	seedUsageTestUser(t, db, 101, "alice")
	seedUsageTestUser(t, db, 102, "bob")
	seedUsageTestDepartment(t, db, parentID, "Platform")
	require.NoError(t, db.Create(&entmodel.Department{
		Id:          deptID,
		TenantId:    0,
		Name:        "Engineering",
		ParentId:    &parentID,
		Status:      constant.DepartmentStatusEnabled,
		SourceType:  constant.DepartmentSourceTypeManual,
		SyncStatus:  constant.DepartmentSyncStatusOK,
		NameHistory: "[]",
	}).Error)
	require.NoError(t, db.Create(&[]entmodel.UserDepartment{
		{
			TenantId:       0,
			UserId:         101,
			DepartmentId:   deptID,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusActive,
		},
		{
			TenantId:       0,
			UserId:         102,
			DepartmentId:   deptID,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusActive,
		},
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{
			UserId:           101,
			Username:         "alice-log",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o",
			Quota:            100,
			PromptTokens:     30,
			CompletionTokens: 10,
			CreatedAt:        1714521700,
		},
		{
			UserId:           101,
			Username:         "alice-log",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o",
			Quota:            50,
			PromptTokens:     20,
			CompletionTokens: 10,
			CreatedAt:        1714521800,
		},
		{
			UserId:           102,
			Username:         "bob-log",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o",
			Quota:            70,
			PromptTokens:     15,
			CompletionTokens: 5,
			CreatedAt:        1714521900,
		},
	}).Error)

	snapshotA := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           &deptID,
		DeptName:         "Engineering",
		WindowStart:      1714521600,
		WindowEnd:        1714608000,
		RequestCount:     5,
		PromptTokens:     60,
		CompletionTokens: 30,
		Quota:            150,
	}
	require.NoError(t, snapshotA.SetModelDistribution(nil))
	require.NoError(t, snapshotA.SetUserIds([]int{101, 102}))
	snapshotB := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           nil,
		DeptName:         "",
		WindowStart:      1714521600,
		WindowEnd:        1714608000,
		RequestCount:     3,
		PromptTokens:     30,
		CompletionTokens: 10,
		Quota:            50,
	}
	require.NoError(t, snapshotB.SetModelDistribution(nil))
	require.NoError(t, snapshotB.SetUserIds([]int{999}))
	require.NoError(t, db.Create(&snapshotA).Error)
	require.NoError(t, db.Create(&snapshotB).Error)
	rootScope := entmodel.UsageScopeSnapshot{
		TenantId:         0,
		ScopeKey:         usageScopeDepartmentKey(parentID),
		ScopeType:        entmodel.UsageScopeTypeDepartment,
		DepartmentId:     &parentID,
		DepartmentName:   "Platform",
		WindowStart:      1714521600,
		WindowEnd:        1714608000,
		RequestCount:     5,
		PromptTokens:     60,
		CompletionTokens: 30,
		Quota:            150,
	}
	require.NoError(t, rootScope.SetModelDistribution(nil))
	require.NoError(t, rootScope.SetUserIds([]int{101, 102}))
	require.NoError(t, db.Create(&rootScope).Error)

	service := NewUsageExportService(db)
	result, err := service.ExportDepartmentUsageCSV(DepartmentUsageExportQuery{
		TenantId: 0,
		From:     1714521600,
		To:       1714608000,
		Sort:     UsageUserRankSortByRequests,
	})
	require.NoError(t, err)
	require.Equal(t, "部门用量-全公司-20240501-20240502.csv", result.FileName)
	require.Len(t, result.Rows, 2)
	require.Equal(t, "tenant", result.Rows[0].MetricBasis)
	require.Nil(t, result.Rows[0].DeptId)
	require.Equal(t, "全公司", result.Rows[0].DeptName)
	require.Equal(t, 101, result.Rows[0].UserId)
	require.Equal(t, "alice", result.Rows[0].Username)
	require.Equal(t, int64(2), result.Rows[0].RequestCount)
	require.Equal(t, int64(150), result.Rows[0].Quota)

	var buffer bytes.Buffer
	require.NoError(t, service.WriteDepartmentUsageCSV(&buffer, result))
	csvText := buffer.String()
	require.True(t, strings.HasPrefix(csvText, "\ufeff"))
	csvText = strings.TrimPrefix(csvText, "\ufeff")
	require.Contains(t, csvText, "部门 ID,部门名称,周期开始,周期结束,用户 ID,用户名,显示名称,请求数,输入 Tokens,输出 Tokens,总 Tokens,额度")
	startDate := formatUnixDate(1714521600)
	endDate := formatUnixDate(1714608000 - 1)
	require.Contains(t, csvText, fmt.Sprintf(",全公司,%s,%s,101,alice,,2,50,20,70,$1.5", startDate, endDate))
	require.NotContains(t, csvText, "null")
	require.NotContains(t, csvText, "<nil>")

	lines := strings.Split(strings.TrimSpace(csvText), "\n")
	require.GreaterOrEqual(t, len(lines), 2)
	require.Equal(t, "部门 ID,部门名称,周期开始,周期结束,用户 ID,用户名,显示名称,请求数,输入 Tokens,输出 Tokens,总 Tokens,额度", lines[0])
	require.Equal(t, fmt.Sprintf(",全公司,%s,%s,101,alice,,2,50,20,70,$1.5", startDate, endDate), lines[1])

	departmentResult, err := service.ExportDepartmentUsageCSV(DepartmentUsageExportQuery{
		TenantId:           0,
		DepartmentId:       &parentID,
		From:               1714521600,
		To:                 1714608000,
		Sort:               UsageUserRankSortByQuota,
		IncludeDescendants: true,
	})
	require.NoError(t, err)
	require.Equal(t, "部门用量-Platform-20240501-20240502.csv", departmentResult.FileName)
	require.Len(t, departmentResult.Rows, 2)
	require.Equal(t, "subtree", departmentResult.Rows[0].MetricBasis)
	require.Equal(t, parentID, *departmentResult.Rows[0].DeptId)
	require.Equal(t, "Platform", departmentResult.Rows[0].DeptName)
	require.Equal(t, 101, departmentResult.Rows[0].UserId)

	buffer.Reset()
	require.NoError(t, service.WriteDepartmentUsageCSV(&buffer, departmentResult))
	departmentCSVText := buffer.String()
	require.True(t, strings.HasPrefix(departmentCSVText, "\ufeff"))
	departmentCSVText = strings.TrimPrefix(departmentCSVText, "\ufeff")
	require.NotContains(t, departmentCSVText, "# 注意")
	require.Contains(t, departmentCSVText, fmt.Sprintf("100,Platform,%s,%s,101,alice,,2,50,20,70,$1.5", startDate, endDate))
}

func TestUsageExportSortsDepartmentNamesWithStableTieBreakers(t *testing.T) {
	items := []UsageDepartmentSummaryItem{
		{
			DeptId:       intPtr(5),
			DeptName:     "Alpha",
			RequestCount: 10,
			Quota:        100,
			UserCount:    2,
		},
		{
			DeptId:       intPtr(3),
			DeptName:     "Alpha",
			RequestCount: 10,
			Quota:        100,
			UserCount:    2,
		},
		{
			DeptId:       nil,
			DeptName:     "",
			RequestCount: 10,
			Quota:        100,
			UserCount:    2,
		},
	}

	sorted := SortUsageDepartmentSummaryItems(items, UsageSummarySort{
		Field: UsageSummarySortByName,
		Order: UsageSortOrderAsc,
	})

	require.Len(t, sorted, 3)
	require.NotNil(t, sorted[0].DeptId)
	require.Equal(t, 3, *sorted[0].DeptId)
	require.NotNil(t, sorted[1].DeptId)
	require.Equal(t, 5, *sorted[1].DeptId)
	require.Nil(t, sorted[2].DeptId)
}

func TestUsageSummaryReturnsEmptyArrayForModelDistribution(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	require.NoError(t, db.Create(&entmodel.UsageSnapshot{
		TenantId:          0,
		DeptId:            nil,
		DeptName:          "",
		WindowStart:       1700000000,
		WindowEnd:         1700003600,
		RequestCount:      0,
		PromptTokens:      0,
		CompletionTokens:  0,
		Quota:             0,
		UserCount:         0,
		ModelDistribution: "",
	}).Error)

	rows, err := NewUsageAggregationService(db).GetDepartmentSummary(UsageSummaryQuery{
		TenantId: 0,
		From:     1700000000,
		To:       1700003600,
		Sort:     DefaultUsageSummarySort(),
	})
	require.NoError(t, err)
	require.Len(t, rows.Items, 1)
	require.Nil(t, rows.Items[0].DeptId)
	require.Equal(t, "未归属", rows.Items[0].DeptName)
	require.NotNil(t, rows.Items[0].ModelDistribution)
	require.Empty(t, rows.Items[0].ModelDistribution)
}

func TestUsageAggregationRecomputesWindowAndRemovesStaleBuckets(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	seedUsageTestUser(t, db, 101, "alice")
	seedUsageTestDepartment(t, db, 1, "Engineering")
	seedUsageTestDepartment(t, db, 2, "Security")

	require.NoError(t, db.Create(&entmodel.UserDepartment{
		TenantId:       0,
		UserId:         101,
		DepartmentId:   1,
		ExternalSource: constant.EnterpriseExternalSourceManual,
		Status:         constant.EnterpriseMembershipStatusActive,
		JoinedAt:       0,
		LeftAt:         0,
	}).Error)
	require.NoError(t, db.Create(&model.Log{
		Id:               1,
		UserId:           101,
		Username:         "alice",
		Type:             model.LogTypeConsume,
		ModelName:        "gpt-4o",
		Quota:            90,
		PromptTokens:     30,
		CompletionTokens: 10,
		CreatedAt:        1700000100,
	}).Error)

	service := NewUsageAggregationService(db)
	_, err := service.AggregateWindow(UsageAggregationWindow{
		TenantId:    0,
		WindowStart: 1700000000,
		WindowEnd:   1700003600,
	})
	require.NoError(t, err)

	require.NoError(t, db.Model(&entmodel.UserDepartment{}).
		Where("tenant_id = ? AND user_id = ? AND department_id = ?", 0, 101, 1).
		Updates(map[string]any{
			"status":  constant.EnterpriseMembershipStatusInactive,
			"left_at": int64(1700000001),
		}).Error)
	require.NoError(t, db.Create(&entmodel.UserDepartment{
		TenantId:       0,
		UserId:         101,
		DepartmentId:   2,
		ExternalSource: constant.EnterpriseExternalSourceManual,
		Status:         constant.EnterpriseMembershipStatusActive,
		JoinedAt:       1700000002,
		LeftAt:         0,
	}).Error)
	common.OptionMap[UsageAggregationWatermarkOptionKey(0)] = "1700000000"

	processed, err := service.AggregateWindow(UsageAggregationWindow{
		TenantId:    0,
		WindowStart: 1700000000,
		WindowEnd:   1700003600,
	})
	require.NoError(t, err)
	require.Equal(t, 1, processed)

	rows, err := service.GetDepartmentSummary(UsageSummaryQuery{
		TenantId: 0,
		From:     1700000000,
		To:       1700003600,
		Sort:     DefaultUsageSummarySort(),
	})
	require.NoError(t, err)
	require.Len(t, rows.Items, 1)
	require.Equal(t, "Security", rows.Items[0].DeptName)
	require.Equal(t, int64(1), rows.Items[0].RequestCount)
}

func TestUsageSummaryCountsDistinctUsersAcrossWindows(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	deptId := 1
	snapshotA := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           &deptId,
		DeptName:         "Engineering",
		WindowStart:      1700000000,
		WindowEnd:        1700003600,
		RequestCount:     1,
		PromptTokens:     10,
		CompletionTokens: 5,
		Quota:            20,
	}
	require.NoError(t, snapshotA.SetModelDistribution([]entmodel.UsageSnapshotModelStat{{ModelName: "gpt-4o", RequestCount: 1, PromptTokens: 10, CompletionTokens: 5, Quota: 20}}))
	require.NoError(t, snapshotA.SetUserIds([]int{101}))

	snapshotB := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           &deptId,
		DeptName:         "Engineering",
		WindowStart:      1700003600,
		WindowEnd:        1700007200,
		RequestCount:     2,
		PromptTokens:     20,
		CompletionTokens: 10,
		Quota:            40,
	}
	require.NoError(t, snapshotB.SetModelDistribution([]entmodel.UsageSnapshotModelStat{{ModelName: "gpt-4o", RequestCount: 2, PromptTokens: 20, CompletionTokens: 10, Quota: 40}}))
	require.NoError(t, snapshotB.SetUserIds([]int{101, 102}))

	require.NoError(t, db.Create(&snapshotA).Error)
	require.NoError(t, db.Create(&snapshotB).Error)

	rows, err := NewUsageAggregationService(db).GetDepartmentSummary(UsageSummaryQuery{
		TenantId: 0,
		From:     1700000000,
		To:       1700007200,
		Sort:     DefaultUsageSummarySort(),
	})
	require.NoError(t, err)
	require.Len(t, rows.Items, 1)
	require.Equal(t, int64(2), rows.Items[0].UserCount)
	require.Equal(t, int64(3), rows.Items[0].RequestCount)
}

func TestUsageSummarySupportsScopedDescendantAggregation(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	rootID := 1
	childID := 2
	require.NoError(t, db.Create(&[]entmodel.Department{
		{
			Id:          rootID,
			TenantId:    0,
			Name:        "Engineering",
			Status:      constant.DepartmentStatusEnabled,
			SourceType:  constant.DepartmentSourceTypeManual,
			SyncStatus:  constant.DepartmentSyncStatusOK,
			NameHistory: "[]",
		},
		{
			Id:          childID,
			TenantId:    0,
			Name:        "Platform",
			ParentId:    &rootID,
			Status:      constant.DepartmentStatusEnabled,
			SourceType:  constant.DepartmentSourceTypeManual,
			SyncStatus:  constant.DepartmentSyncStatusOK,
			NameHistory: "[]",
		},
	}).Error)

	rootSnapshot := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           &rootID,
		DeptName:         "Engineering",
		WindowStart:      1700000000,
		WindowEnd:        1700003600,
		RequestCount:     1,
		PromptTokens:     10,
		CompletionTokens: 5,
		Quota:            20,
	}
	require.NoError(t, rootSnapshot.SetModelDistribution(nil))
	require.NoError(t, rootSnapshot.SetUserIds([]int{101}))
	childSnapshot := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           &childID,
		DeptName:         "Platform",
		WindowStart:      1700000000,
		WindowEnd:        1700003600,
		RequestCount:     2,
		PromptTokens:     20,
		CompletionTokens: 10,
		Quota:            40,
	}
	require.NoError(t, childSnapshot.SetModelDistribution(nil))
	require.NoError(t, childSnapshot.SetUserIds([]int{101, 102}))
	unassignedSnapshot := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           nil,
		DeptName:         "",
		WindowStart:      1700000000,
		WindowEnd:        1700003600,
		RequestCount:     7,
		PromptTokens:     70,
		CompletionTokens: 30,
		Quota:            90,
	}
	require.NoError(t, unassignedSnapshot.SetModelDistribution(nil))
	require.NoError(t, unassignedSnapshot.SetUserIds([]int{999}))
	require.NoError(t, db.Create(&rootSnapshot).Error)
	require.NoError(t, db.Create(&childSnapshot).Error)
	require.NoError(t, db.Create(&unassignedSnapshot).Error)

	result, err := NewUsageAggregationService(db).GetDepartmentSummary(UsageSummaryQuery{
		TenantId:           0,
		DeptId:             &rootID,
		From:               1700000000,
		To:                 1700003600,
		Sort:               DefaultUsageSummarySort(),
		IncludeDescendants: true,
	})
	require.NoError(t, err)
	require.Len(t, result.Items, 2)
	require.Equal(t, "Engineering", result.Scope.DepartmentName)
	require.Equal(t, []int{1, 2}, result.Scope.DepartmentIds)
	require.Equal(t, int64(3), result.Scope.RequestCount)
	require.Equal(t, int64(2), result.Scope.UserCount)
}

func TestUsageDetailBuildsRankingTrendAndAllowsMultiDepartmentDuplication(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	seedUsageTestUser(t, db, 101, "alice")
	seedUsageTestUser(t, db, 102, "bob")
	seedUsageTestDepartment(t, db, 1, "Engineering")
	seedUsageTestDepartment(t, db, 2, "Operations")

	require.NoError(t, db.Create(&[]entmodel.UserDepartment{
		{
			TenantId:       0,
			UserId:         101,
			DepartmentId:   1,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusActive,
			JoinedAt:       0,
			LeftAt:         0,
		},
		{
			TenantId:       0,
			UserId:         101,
			DepartmentId:   2,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusActive,
			JoinedAt:       0,
			LeftAt:         0,
		},
		{
			TenantId:       0,
			UserId:         102,
			DepartmentId:   1,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusActive,
			JoinedAt:       0,
			LeftAt:         0,
		},
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{
			Id:               1,
			UserId:           101,
			Username:         "alice",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o",
			Quota:            100,
			PromptTokens:     40,
			CompletionTokens: 20,
			CreatedAt:        1700000100,
		},
		{
			Id:               2,
			UserId:           101,
			Username:         "alice",
			Type:             model.LogTypeConsume,
			ModelName:        "claude-sonnet-4",
			Quota:            200,
			PromptTokens:     80,
			CompletionTokens: 40,
			CreatedAt:        1700003900,
		},
		{
			Id:               3,
			UserId:           102,
			Username:         "bob",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o",
			Quota:            50,
			PromptTokens:     20,
			CompletionTokens: 10,
			CreatedAt:        1700000200,
		},
	}).Error)

	service := NewUsageAggregationService(db)
	_, err := service.AggregateWindow(UsageAggregationWindow{
		TenantId:    0,
		WindowStart: 1700000000,
		WindowEnd:   1700003600,
	})
	require.NoError(t, err)
	_, err = service.AggregateWindow(UsageAggregationWindow{
		TenantId:    0,
		WindowStart: 1700003600,
		WindowEnd:   1700007200,
	})
	require.NoError(t, err)

	deptId := 1
	detail, err := service.GetDepartmentDetail(UsageDetailQuery{
		TenantId: 0,
		DeptId:   &deptId,
		From:     1700000000,
		To:       1700007200,
	})
	require.NoError(t, err)
	require.Equal(t, "Engineering", detail.DeptName)
	require.Equal(t, int64(3), detail.RequestCount)
	require.Equal(t, int64(140), detail.PromptTokens)
	require.Equal(t, int64(70), detail.CompletionTokens)
	require.Equal(t, int64(210), detail.TokenCount)
	require.Equal(t, int64(350), detail.Quota)
	require.Equal(t, int64(2), detail.UserCount)
	require.Len(t, detail.UserRanking, 2)
	require.Equal(t, "alice", detail.UserRanking[0].Username)
	require.Equal(t, int64(300), detail.UserRanking[0].Quota)
	require.Equal(t, int64(2), detail.UserRanking[0].RequestCount)
	require.Equal(t, "bob", detail.UserRanking[1].Username)
	require.Equal(t, int64(50), detail.UserRanking[1].Quota)
	require.Equal(t, int64(30), detail.UserRanking[1].TokenCount)
	require.Len(t, detail.ModelDistribution, 2)
	require.Equal(t, "claude-sonnet-4", detail.ModelDistribution[0].ModelName)
	require.Equal(t, int64(200), detail.ModelDistribution[0].Quota)
	require.Equal(t, "gpt-4o", detail.ModelDistribution[1].ModelName)
	require.Len(t, detail.Trend, 2)
	require.Equal(t, int64(1700000000), detail.Trend[0].WindowStart)
	require.Equal(t, int64(2), detail.Trend[0].RequestCount)
	require.Equal(t, int64(1700003600), detail.Trend[1].WindowStart)
	require.Equal(t, int64(1), detail.Trend[1].RequestCount)
	require.Equal(t, "/usage-logs/common", detail.RecentLogsLink.Path)
	require.Equal(t, "common", detail.RecentLogsLink.Section)
	require.Equal(t, "Engineering", detail.RecentLogsLink.DepartmentName)
	require.Equal(t, int64(1700000000), detail.RecentLogsLink.StartTimestamp)
	require.Equal(t, int64(1700007199), detail.RecentLogsLink.EndTimestamp)
	require.Equal(t, []string{"alice", "bob"}, detail.RecentLogsLink.Usernames)

	otherDeptId := 2
	otherDetail, err := service.GetDepartmentDetail(UsageDetailQuery{
		TenantId: 0,
		DeptId:   &otherDeptId,
		From:     1700000000,
		To:       1700007200,
	})
	require.NoError(t, err)
	require.Equal(t, "Operations", otherDetail.DeptName)
	require.Equal(t, int64(2), otherDetail.RequestCount)
	require.Equal(t, int64(1), otherDetail.UserCount)
	require.Len(t, otherDetail.UserRanking, 1)
	require.Equal(t, "alice", otherDetail.UserRanking[0].Username)
}

func TestUsageDetailReturnsEmptyArraysForAdjacentWindow(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	deptId := 1
	seedUsageTestDepartment(t, db, deptId, "Engineering")

	detail, err := NewUsageAggregationService(db).GetDepartmentDetail(UsageDetailQuery{
		TenantId: 0,
		DeptId:   &deptId,
		From:     1700000000,
		To:       1700003600,
	})
	require.NoError(t, err)
	require.Equal(t, int64(1700000000), detail.WindowStart)
	require.Equal(t, int64(1700003600), detail.WindowEnd)
	require.NotNil(t, detail.UserRanking)
	require.Empty(t, detail.UserRanking)
	require.NotNil(t, detail.ModelDistribution)
	require.Empty(t, detail.ModelDistribution)
	require.NotNil(t, detail.Trend)
	require.Empty(t, detail.Trend)
	require.Equal(t, "/usage-logs/common", detail.RecentLogsLink.Path)
	require.Equal(t, "common", detail.RecentLogsLink.Section)
	require.Equal(t, deptId, *detail.RecentLogsLink.DepartmentId)
	require.Equal(t, int64(1700003599), detail.RecentLogsLink.EndTimestamp)
	require.NotNil(t, detail.RecentLogsLink.Usernames)
	require.Empty(t, detail.RecentLogsLink.Usernames)
}

func TestUsageDetailRejectsInvalidQuery(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	deptId := 1

	_, err := NewUsageAggregationService(db).GetDepartmentDetail(UsageDetailQuery{
		TenantId: 0,
		DeptId:   nil,
		From:     1700000000,
		To:       1700003600,
	})
	require.ErrorIs(t, err, ErrInvalidUsageDetailQuery)

	_, err = NewUsageAggregationService(db).GetDepartmentDetail(UsageDetailQuery{
		TenantId: 0,
		DeptId:   &deptId,
		From:     1700003600,
		To:       1700000000,
	})
	require.ErrorIs(t, err, ErrInvalidUsageDetailQuery)

	_, err = NewUsageAggregationService(db).GetDepartmentDetail(UsageDetailQuery{
		TenantId: 0,
		DeptId:   &deptId,
		From:     1700000000,
		To:       1700003600,
	})
	require.ErrorIs(t, err, ErrDepartmentNotFound)
}

func TestUsageAggregationDoesNotIncludeForeignTenantLogs(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	seedUsageTestUser(t, db, 101, "default-user")
	seedUsageTestUser(t, db, 202, "tenant-user")

	defaultDepartmentID := 1
	tenantDepartmentID := 2
	require.NoError(t, db.Create(&[]entmodel.Department{
		{
			Id:          defaultDepartmentID,
			TenantId:    0,
			Name:        "Default Engineering",
			Status:      constant.DepartmentStatusEnabled,
			SourceType:  constant.DepartmentSourceTypeManual,
			SyncStatus:  constant.DepartmentSyncStatusOK,
			NameHistory: "[]",
		},
		{
			Id:          tenantDepartmentID,
			TenantId:    981,
			Name:        "Tenant Engineering",
			Status:      constant.DepartmentStatusEnabled,
			SourceType:  constant.DepartmentSourceTypeManual,
			SyncStatus:  constant.DepartmentSyncStatusOK,
			NameHistory: "[]",
		},
	}).Error)
	require.NoError(t, db.Create(&[]entmodel.UserDepartment{
		{
			TenantId:       0,
			UserId:         101,
			DepartmentId:   defaultDepartmentID,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusActive,
		},
		{
			TenantId:       981,
			UserId:         202,
			DepartmentId:   tenantDepartmentID,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusActive,
		},
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{
			Id:               901,
			UserId:           101,
			Username:         "default-user",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o",
			Quota:            100,
			PromptTokens:     40,
			CompletionTokens: 20,
			CreatedAt:        1700000100,
		},
		{
			Id:               902,
			UserId:           202,
			Username:         "tenant-user",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o",
			Quota:            70,
			PromptTokens:     30,
			CompletionTokens: 10,
			CreatedAt:        1700000200,
		},
	}).Error)

	service := NewUsageAggregationService(db)
	processed, err := service.AggregateWindow(UsageAggregationWindow{
		TenantId:    981,
		WindowStart: 1700000000,
		WindowEnd:   1700003600,
	})
	require.NoError(t, err)
	require.Equal(t, 1, processed)

	overview, err := service.GetUsageDashboardOverview(UsageDashboardOverviewQuery{
		TenantId: 981,
		From:     1700000000,
		To:       1700003600,
		Sort:     DefaultUsageSummarySort(),
	})
	require.NoError(t, err)
	require.Equal(t, int64(1), overview.Metrics.RequestCount)
	require.Equal(t, int64(70), overview.Metrics.Quota)
	require.Equal(t, int64(1), overview.Metrics.UserCount)
	require.Equal(t, int64(0), overview.Metrics.UnassignedRequestCount)
	require.Len(t, overview.Items, 1)
	require.Equal(t, int64(1), overview.Items[0].RequestCount)
}

func TestRunUsageAggregationTaskOnceStartsFromEarliestMissingWindow(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	seedUsageTestUser(t, db, 101, "alice")
	seedUsageTestDepartment(t, db, 1, "Engineering")
	require.NoError(t, db.Create(&entmodel.UserDepartment{
		TenantId:       0,
		UserId:         101,
		DepartmentId:   1,
		ExternalSource: constant.EnterpriseExternalSourceManual,
		Status:         constant.EnterpriseMembershipStatusActive,
	}).Error)

	now := time.Now().Unix()
	latestWindowEnd := now - (now % usageAggregationWindowSeconds)
	require.GreaterOrEqual(t, latestWindowEnd, usageAggregationWindowSeconds*2)
	oldWindowStart := latestWindowEnd - 2*usageAggregationWindowSeconds

	require.NoError(t, db.Create(&model.Log{
		Id:               1,
		UserId:           101,
		Username:         "alice",
		Type:             model.LogTypeConsume,
		ModelName:        "gpt-4o",
		Quota:            42,
		PromptTokens:     12,
		CompletionTokens: 4,
		CreatedAt:        oldWindowStart + 60,
	}).Error)

	processed, err := RunUsageAggregationTaskOnce(context.Background())
	require.NoError(t, err)
	require.GreaterOrEqual(t, processed, 1)

	var snapshots []entmodel.UsageSnapshot
	require.NoError(t, db.Order("window_start ASC").Find(&snapshots).Error)
	require.NotEmpty(t, snapshots)
	require.Equal(t, oldWindowStart, snapshots[0].WindowStart)
}

func TestUsageAggregationDeduplicatesDepartmentScopesAndBuildsDashboardViews(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	seedUsageTestUser(t, db, 101, "alice")
	seedUsageTestUser(t, db, 102, "bob")
	seedUsageTestDepartment(t, db, 1, "Engineering")
	seedUsageTestDepartment(t, db, 2, "Platform")
	seedUsageTestDepartment(t, db, 3, "Reliability")
	seedUsageTestDepartment(t, db, 4, "Operations")

	parentID := 1
	require.NoError(t, db.Model(&entmodel.Department{}).Where("id IN ?", []int{2, 3}).Update("parent_id", parentID).Error)
	require.NoError(t, db.Create(&[]entmodel.UserDepartment{
		{
			TenantId:       0,
			UserId:         101,
			DepartmentId:   1,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusActive,
		},
		{
			TenantId:       0,
			UserId:         101,
			DepartmentId:   2,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusActive,
		},
		{
			TenantId:       0,
			UserId:         102,
			DepartmentId:   3,
			ExternalSource: constant.EnterpriseExternalSourceManual,
			Status:         constant.EnterpriseMembershipStatusActive,
		},
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{
			Id:               1,
			UserId:           101,
			Username:         "alice",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o",
			Quota:            100,
			PromptTokens:     40,
			CompletionTokens: 20,
			CreatedAt:        1700000100,
		},
		{
			Id:               2,
			UserId:           102,
			Username:         "bob",
			Type:             model.LogTypeConsume,
			ModelName:        "claude-sonnet-4",
			Quota:            80,
			PromptTokens:     30,
			CompletionTokens: 10,
			CreatedAt:        1700000200,
		},
	}).Error)

	service := NewUsageAggregationService(db)
	_, err := service.AggregateWindow(UsageAggregationWindow{
		TenantId:    0,
		WindowStart: 1700000000,
		WindowEnd:   1700003600,
	})
	require.NoError(t, err)

	var scopeSnapshots []entmodel.UsageScopeSnapshot
	require.NoError(t, db.Order("scope_key ASC").Find(&scopeSnapshots).Error)
	require.Len(t, scopeSnapshots, 4)
	scopeByKey := make(map[string]entmodel.UsageScopeSnapshot, len(scopeSnapshots))
	for _, snapshot := range scopeSnapshots {
		scopeByKey[snapshot.ScopeKey] = snapshot
	}
	assert.Equal(t, int64(2), scopeByKey[entmodel.UsageScopeTypeTenant].RequestCount)
	assert.Equal(t, int64(2), scopeByKey[usageScopeDepartmentKey(1)].RequestCount)
	assert.Equal(t, int64(1), scopeByKey[usageScopeDepartmentKey(2)].RequestCount)
	assert.Equal(t, int64(1), scopeByKey[usageScopeDepartmentKey(3)].RequestCount)

	rootID := 1
	directDetail, err := service.GetDepartmentDetail(UsageDetailQuery{
		TenantId: 0,
		DeptId:   &rootID,
		From:     1700000000,
		To:       1700003600,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), directDetail.RequestCount)
	assert.Equal(t, int64(1), directDetail.UserCount)
	assert.Equal(t, "direct", directDetail.Scope.MetricBasis)
	assert.Equal(t, int64(1), directDetail.Scope.ConsumingDepartmentCount)

	subtreeDetail, err := service.GetDepartmentDetail(UsageDetailQuery{
		TenantId:           0,
		DeptId:             &rootID,
		From:               1700000000,
		To:                 1700003600,
		IncludeDescendants: true,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), subtreeDetail.RequestCount)
	assert.Equal(t, int64(2), subtreeDetail.UserCount)
	assert.Equal(t, "subtree", subtreeDetail.Scope.MetricBasis)
	assert.Equal(t, int64(3), subtreeDetail.Scope.DepartmentCount)
	assert.Equal(t, int64(3), subtreeDetail.Scope.ConsumingDepartmentCount)
	require.Len(t, subtreeDetail.UserRanking, 2)
	require.Len(t, subtreeDetail.ChildDepartments, 2)
	assert.Equal(t, []int{2, 3}, []int{*subtreeDetail.ChildDepartments[0].DeptId, *subtreeDetail.ChildDepartments[1].DeptId})

	overview, err := service.GetUsageDashboardOverview(UsageDashboardOverviewQuery{
		TenantId: 0,
		From:     1700000000,
		To:       1700003600,
		Sort:     DefaultUsageSummarySort(),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), overview.Metrics.RequestCount)
	assert.Equal(t, int64(2), overview.Metrics.UserCount)
	assert.Equal(t, int64(4), overview.Metrics.DepartmentCount)
	assert.Equal(t, int64(3), overview.Metrics.ConsumingDepartmentCount)
	require.Len(t, overview.Items, 2)
	require.Len(t, overview.SecondLevelItems, 2)
	assert.Equal(t, []int{2, 3}, []int{*overview.SecondLevelItems[0].DeptId, *overview.SecondLevelItems[1].DeptId})
	require.Len(t, overview.Trend, 1)
	assert.Equal(t, int64(2), overview.Trend[0].RequestCount)

	peers, err := service.GetDepartmentPeers(UsageDepartmentPeersQuery{
		TenantId:           0,
		DepartmentId:       2,
		From:               1700000000,
		To:                 1700003600,
		IncludeDescendants: true,
		Sort:               DefaultUsageSummarySort(),
	})
	require.NoError(t, err)
	require.Len(t, peers.Items, 2)
	assert.Equal(t, "Engineering", peers.ParentDepartmentName)
	assert.Equal(t, []int{2, 3}, []int{*peers.Items[0].DeptId, *peers.Items[1].DeptId})

	exportResult, err := NewUsageExportService(db).ExportDepartmentUsageCSV(DepartmentUsageExportQuery{
		TenantId:           0,
		DepartmentId:       &rootID,
		From:               1700000000,
		To:                 1700003600,
		IncludeDescendants: true,
		Sort:               UsageUserRankSortByQuota,
	})
	require.NoError(t, err)
	require.Len(t, exportResult.Rows, 2)
	assert.Equal(t, "subtree", exportResult.Rows[0].MetricBasis)
	assert.Equal(t, 101, exportResult.Rows[0].UserId)
	assert.Equal(t, int64(100), exportResult.Rows[0].Quota)
	assert.Equal(t, 102, exportResult.Rows[1].UserId)
}

func TestUsageDashboardFallsBackToDirectSnapshotsWhenScopeSnapshotsAreMissing(t *testing.T) {
	db := newUsageAggregationTestDB(t)
	seedUsageTestDepartment(t, db, 1, "Engineering")
	seedUsageTestDepartment(t, db, 2, "Platform")
	parentID := 1
	require.NoError(t, db.Model(&entmodel.Department{}).Where("id = ?", 2).Update("parent_id", parentID).Error)

	rootSnapshot := entmodel.UsageSnapshot{
		TenantId: 0, DeptId: intPointer(1), DeptName: "Engineering",
		WindowStart: 1700000000, WindowEnd: 1700003600,
		RequestCount: 1, Quota: 10,
	}
	require.NoError(t, rootSnapshot.SetModelDistribution([]entmodel.UsageSnapshotModelStat{{ModelName: "gpt-4o", RequestCount: 1, Quota: 10}}))
	require.NoError(t, rootSnapshot.SetUserIds([]int{101}))
	childSnapshot := entmodel.UsageSnapshot{
		TenantId: 0, DeptId: intPointer(2), DeptName: "Platform",
		WindowStart: 1700000000, WindowEnd: 1700003600,
		RequestCount: 1, Quota: 20,
	}
	require.NoError(t, childSnapshot.SetModelDistribution([]entmodel.UsageSnapshotModelStat{{ModelName: "gpt-4o", RequestCount: 1, Quota: 20}}))
	require.NoError(t, childSnapshot.SetUserIds([]int{101}))
	require.NoError(t, db.Create(&[]entmodel.UsageSnapshot{rootSnapshot, childSnapshot}).Error)

	service := NewUsageAggregationService(db)
	overview, err := service.GetUsageDashboardOverview(UsageDashboardOverviewQuery{
		TenantId: 0, From: 1700000000, To: 1700003600, Sort: DefaultUsageSummarySort(),
	})
	require.NoError(t, err)
	require.Len(t, overview.Items, 1)
	assert.Equal(t, int64(2), overview.Items[0].RequestCount)
	assert.Equal(t, int64(1), overview.Items[0].UserCount)
	require.Len(t, overview.SecondLevelItems, 1)
	assert.Equal(t, int64(1), overview.SecondLevelItems[0].RequestCount)
	assert.Equal(t, int64(1), overview.Metrics.UserCount)

	departmentID := 1
	detail, err := service.GetDepartmentDetail(UsageDetailQuery{
		TenantId: 0, DeptId: &departmentID, From: 1700000000, To: 1700003600, IncludeDescendants: true,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), detail.RequestCount)
	assert.Equal(t, int64(1), detail.UserCount)
	assert.Equal(t, int64(2), detail.Scope.DepartmentCount)
}
