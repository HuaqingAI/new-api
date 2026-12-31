package enterprise

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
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
	require.NoError(t, db.AutoMigrate(&model.SubscriptionCostResource{}, &model.SubscriptionCostPeriod{}, &model.ChannelCostPolicy{}, &model.Task{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}))
	seedUsageCostFunding(t, db)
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

func seedUsageCostFunding(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Create(&[]model.UserSubscription{
		{Id: 101, UserId: 101, SourceType: model.SubscriptionSourceTypeEnterprise, SourceAllocationId: 101},
		{Id: 102, UserId: 102, SourceType: model.SubscriptionSourceTypeEnterprise, SourceAllocationId: 102},
		{Id: 201, UserId: 101, SourceType: model.SubscriptionSourceTypeEnterprise, SourceAllocationId: 201},
	}).Error)
	require.NoError(t, db.Create(&[]entmodel.QuotaAllocation{
		{Id: 101, DepartmentBudgetId: 11, DepartmentId: 11, TargetUserId: 101, WalletId: 101, BudgetTypeSnapshot: entmodel.DepartmentBudgetTypeBalance, BudgetScopeSnapshot: entmodel.DepartmentBudgetScopeDepartment},
		{Id: 102, DepartmentBudgetId: 12, DepartmentId: 12, TargetUserId: 102, WalletId: 102, BudgetTypeSnapshot: entmodel.DepartmentBudgetTypeSubscription, BudgetScopeSnapshot: entmodel.DepartmentBudgetScopeDepartment},
		{Id: 201, DepartmentBudgetId: 12, DepartmentId: 12, TargetUserId: 101, WalletId: 201, BudgetTypeSnapshot: entmodel.DepartmentBudgetTypeSubscription, BudgetScopeSnapshot: entmodel.DepartmentBudgetScopeDepartment},
	}).Error)
}

func publishUsageRankingTestFacts(t *testing.T, db *gorm.DB, from, to int64) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&model.Task{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}, &model.SubscriptionCostResource{}, &model.SubscriptionCostPeriod{}, &model.ChannelCostPolicy{}))
	s := NewUsageAggregationService(db)
	for hour := from; hour < to; hour += 3600 {
		_, err := s.AggregateWindow(UsageAggregationWindow{WindowStart: hour, WindowEnd: hour + 3600})
		require.NoError(t, err)
	}
	dataset, err := s.EnsureCostFactDataset(context.Background())
	require.NoError(t, err)
	for hour := from; hour < to; hour += 3600 {
		window := entmodel.CostFactWindow{DatasetID: dataset.ID, HourStart: hour, HourEnd: hour + 3600, State: "pending"}
		require.NoError(t, db.Create(&window).Error)
		window, claimed, err := s.claimCostFactWindow(context.Background(), window, "", "usage-ranking-fixture")
		require.NoError(t, err)
		require.True(t, claimed)
		build, err := s.buildCostFactWindow(context.Background(), window)
		require.NoError(t, err)
		require.NoError(t, s.publishCostFactWindow(context.Background(), window, build))
	}
}

func TestUsageCostQueryFailuresReportSpecificReasons(t *testing.T) {
	for _, count := range []int{0, 1_000_000} {
		assert.NoError(t, validateUsageCostLogVolume(count))
	}
	rowLimit := validateUsageCostLogVolume(1_000_001)
	require.ErrorIs(t, rowLimit, ErrUsageCostLogRowLimit)
	var queryError *UsageCostQueryError
	require.ErrorAs(t, rowLimit, &queryError)
	assert.Equal(t, "COST_LOG_ROW_LIMIT", queryError.Code)
	assert.Equal(t, 1_000_000, queryError.Message.Params["limit"])
	assert.ErrorContains(t, rowLimit, "1000000 consumption records")

	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	for _, cause := range []error{context.DeadlineExceeded, context.Canceled, fmt.Errorf("query failed: %w", context.DeadlineExceeded), errors.New("driver interrupted its query")} {
		failure := usageCostQueryFailure(expired, cause)
		require.ErrorIs(t, failure, ErrUsageCostQueryTimeout)
		require.ErrorAs(t, failure, &queryError)
		assert.Equal(t, "COST_QUERY_TIMEOUT", queryError.Code)
		assert.Equal(t, 2, queryError.Message.Params["minutes"])
		assert.NotErrorIs(t, failure, ErrUsageCostLogRowLimit)
	}
	assert.NoError(t, usageCostQueryFailure(expired, nil), "expiry after success must not create an error")
	wrappedLimit := fmt.Errorf("scan rejected: %w", rowLimit)
	assert.Same(t, wrappedLimit, usageCostQueryFailure(expired, wrappedLimit), "a known volume limit must retain its cause even if the deadline also expires")
	for _, cause := range []error{model.ErrCostConflict, model.ErrCostInvalid, ErrUsageCostContextExpired, ErrInvalidUsageDepartmentHierarchy} {
		assert.Same(t, cause, usageCostQueryFailure(expired, cause), "a known business failure must not become a timeout")
	}
	canceled, stop := context.WithCancel(context.Background())
	stop()
	assert.ErrorIs(t, usageCostQueryFailure(canceled, context.DeadlineExceeded), context.DeadlineExceeded)
	assert.NotErrorIs(t, usageCostQueryFailure(canceled, context.DeadlineExceeded), ErrUsageCostQueryTimeout)
	databaseError := errors.New("query failed independently of the deadline")
	assert.Same(t, databaseError, usageCostQueryFailure(context.Background(), databaseError))
}

func TestUsageHourlyCostFactsDatabaseMatrix(t *testing.T) {
	for _, engine := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			var dialector gorm.Dialector
			switch engine {
			case "sqlite":
				dialector = sqlite.Open(filepath.Join(t.TempDir(), "hourly-cost.db"))
			case "mysql":
				dsn := os.Getenv("TEST_USAGE_COST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_USAGE_COST_MYSQL_DSN not configured")
				}
				dialector = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_USAGE_COST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_USAGE_COST_POSTGRES_DSN not configured")
				}
				dialector = postgres.Open(dsn)
			}
			db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			require.NoError(t, err)
			connection, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, connection.Close()) })
			versionQuery := "SELECT version()"
			if engine == "sqlite" {
				versionQuery = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("database=%s version=%s", engine, version)
			mainType, logType := common.MainDatabaseType(), common.LogDatabaseType()
			oldDB, oldLogDB, oldConsume, oldUnit := model.DB, model.LOG_DB, common.LogConsumeEnabled, common.QuotaPerUnit
			oldOptions := common.OptionMap
			common.OptionMap = map[string]string{}
			common.SetDatabaseTypes(common.DatabaseType(engine), common.DatabaseType(engine))
			model.DB, model.LOG_DB, common.LogConsumeEnabled, common.QuotaPerUnit = db, db, true, 500_000
			t.Cleanup(func() {
				model.DB, model.LOG_DB, common.LogConsumeEnabled, common.QuotaPerUnit = oldDB, oldLogDB, oldConsume, oldUnit
				common.OptionMap = oldOptions
				common.SetDatabaseTypes(mainType, logType)
			})
			require.NoError(t, db.AutoMigrate(&model.User{}, &model.Option{}, &model.Log{}, &model.Task{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}, &model.SubscriptionCostResource{}, &model.SubscriptionCostPeriod{}, &model.ChannelCostPolicy{}))
			require.NoError(t, entmodel.AutoMigrate(db))
			tx := db.Begin()
			require.NoError(t, tx.Error)
			model.DB, model.LOG_DB = tx, tx
			t.Cleanup(func() { require.NoError(t, tx.Rollback().Error) })
			from, err := model.ParseCostDate("2026-11-01")
			require.NoError(t, err)
			to := from + 86400
			seedUsageTestDepartment(t, tx, 1, "Company")
			seedUsageTestDepartment(t, tx, 11, "Engineering")
			seedUsageTestDepartment(t, tx, 12, "Operations")
			require.NoError(t, tx.Model(&entmodel.Department{}).Where("id IN ?", []int{11, 12}).Update("parent_id", 1).Error)
			require.NoError(t, tx.Create(&[]entmodel.UserDepartment{
				{UserId: 101, DepartmentId: 11, Status: constant.EnterpriseMembershipStatusActive},
				{UserId: 101, DepartmentId: 12, Status: constant.EnterpriseMembershipStatusActive},
				{UserId: 102, DepartmentId: 12, Status: constant.EnterpriseMembershipStatusActive},
			}).Error)
			require.NoError(t, tx.Create(&model.SubscriptionCostResource{ID: 1, Name: "Shared", IdentityFingerprint: "hourly-shared", Status: "active"}).Error)
			require.NoError(t, tx.Create(&model.SubscriptionCostPeriod{ID: 1, ResourceID: 1, PeriodStart: from, PeriodEnd: to, AmountUSDMicros: 10_000_000, RecordStatus: "active", PaymentStatus: "confirmed"}).Error)
			seedUsageCostFunding(t, tx)
			resourceID := int64(1)
			require.NoError(t, tx.Create(&[]model.ChannelCostPolicy{
				{ChannelID: 10, CostMode: model.CostModeSubscription, SubscriptionResourceID: &resourceID, EffectiveFrom: from, RecordStatus: "active"},
				{ChannelID: 20, CostMode: model.CostModeSubscription, SubscriptionResourceID: &resourceID, EffectiveFrom: from, RecordStatus: "active"},
			}).Error)
			require.NoError(t, tx.Create(&[]model.Log{
				{UserId: 101, ChannelId: 10, CreatedAt: from + 60, Type: model.LogTypeConsume, Quota: 500_000, PromptTokens: 100, Other: `{"billing_source":"subscription","subscription_id":101}`},
				{UserId: 102, ChannelId: 20, CreatedAt: from + 120, Type: model.LogTypeConsume, Quota: 1_500_000, PromptTokens: 200, Other: `{"billing_source":"subscription","subscription_id":102}`},
				{UserId: 101, ChannelId: 30, CreatedAt: from + 180, Type: model.LogTypeConsume, Quota: 500_000, PromptTokens: 300, Other: `{"billing_source":"subscription","subscription_id":101}`},
				{UserId: 102, ChannelId: 10, CreatedAt: from + 1800, Type: model.LogTypeConsume, Quota: 700_000, Other: `{"billing_source":"subscription","subscription_id":102,"is_task":true,"task_id":"late-final"}`},
			}).Error)
			task := model.Task{TaskID: "late-final", UserId: 102, ChannelId: 10, Status: model.TaskStatusSubmitted, Quota: 700_000}
			require.NoError(t, tx.Create(&task).Error)
			s := NewUsageAggregationService(tx)
			for hour := from; hour < to+86400; hour += 3600 {
				_, err := s.AggregateWindow(UsageAggregationWindow{WindowStart: hour, WindowEnd: hour + 3600})
				require.NoError(t, err)
			}
			query := UsageDepartmentRankingQuery{From: from, To: to}
			pending, err := s.GetDepartmentRankingWithCostFacts(query, 999, true, "")
			require.NoError(t, err)
			require.Len(t, pending.Items, 1)
			assert.Equal(t, int64(4), pending.Items[0].RequestCount)
			assert.Nil(t, pending.Items[0].Cost.KnownCostUSD)
			assert.Nil(t, pending.Items[0].Cost.CostUSD)
			_, err = model.DeleteOldLogBatch(context.Background(), to, 100)
			require.ErrorIs(t, err, model.ErrCostFactSourceNotReady, "startup cleanup must not race ahead of asynchronous bootstrap")
			dataset, err := s.EnsureCostFactDataset(context.Background())
			require.NoError(t, err)
			for hour := from; hour < to; hour += 3600 {
				window := entmodel.CostFactWindow{DatasetID: dataset.ID, HourStart: hour, HourEnd: hour + 3600, State: "pending"}
				require.NoError(t, tx.Create(&window).Error)
				window, claimed, err := s.claimCostFactWindow(context.Background(), window, "", "financial-test")
				require.NoError(t, err)
				require.True(t, claimed)
				build, err := s.buildCostFactWindow(context.Background(), window)
				require.NoError(t, err)
				require.NoError(t, s.publishCostFactWindow(context.Background(), window, build))
			}
			legacy, err := s.GetDepartmentRankingWithCost(query, 999, true, "")
			require.NoError(t, err)
			facts, err := s.GetDepartmentRankingWithCostFacts(query, 999, true, "")
			require.NoError(t, err)
			require.Equal(t, "succeeded", facts.CostCalculation.State)
			assert.Equal(t, legacy.Items, facts.Items)
			assert.Equal(t, "11.000000", *facts.Items[0].Cost.CostUSD)
			require.NoError(t, entmodel.InvalidateCostFactRange(tx, from, from+3600, "source_change", 101))
			var invalidation entmodel.CostFactSourceEvent
			require.NoError(t, tx.Where("dataset_id = ? AND kind = ?", dataset.ID, "source_change").First(&invalidation).Error)
			assert.Zero(t, invalidation.Cursor)
			_, err = s.LoadCostFactManifest(from, to)
			require.ErrorIs(t, err, ErrCostFactsNotReady)
			require.NoError(t, s.applyCostFactEvents(context.Background(), dataset))
			require.NoError(t, tx.First(&invalidation, invalidation.ID).Error)
			assert.Equal(t, "applied", invalidation.State)
			assert.Equal(t, from+3600, invalidation.Cursor)
			var dirtyWindow entmodel.CostFactWindow
			require.NoError(t, tx.Where("dataset_id = ? AND hour_start = ?", dataset.ID, from).First(&dirtyWindow).Error)
			assert.Equal(t, "dirty", dirtyWindow.State)
			assert.Equal(t, int64(1), dirtyWindow.DirtySeq)
			require.NoError(t, s.applyCostFactEvents(context.Background(), dataset))
			require.NoError(t, tx.First(&dirtyWindow, dirtyWindow.ID).Error)
			assert.Equal(t, int64(1), dirtyWindow.DirtySeq, "an applied event must not invalidate its hour twice")
			dirtyWindow, claimed, err := s.claimCostFactWindow(context.Background(), dirtyWindow, "", "financial-rebuild-test")
			require.NoError(t, err)
			require.True(t, claimed)
			build, err := s.buildCostFactWindow(context.Background(), dirtyWindow)
			require.NoError(t, err)
			require.NoError(t, s.publishCostFactWindow(context.Background(), dirtyWindow, build))
			facts, err = s.GetDepartmentRankingWithCostFacts(query, 999, true, "")
			require.NoError(t, err)
			require.Equal(t, "succeeded", facts.CostCalculation.State)
			assert.Equal(t, legacy.Items, facts.Items, "rebuilding an invalidated hour restores the same costs")
			assertUsageCostViewsMatchRanking(t, s, query, facts)
			for _, scope := range []struct {
				name       string
				department *int
				want       map[int]string
			}{
				{name: "tenant", want: map[int]string{101: "3.500000", 102: "7.500000"}},
				{name: "company subtree", department: intPtr(1), want: map[int]string{101: "3.500000", 102: "7.500000"}},
				{name: "engineering", department: intPtr(11), want: map[int]string{101: "3.500000"}},
			} {
				t.Run("export costs "+scope.name, func(t *testing.T) {
					exported, err := NewUsageExportService(tx).ExportDepartmentUsageCSV(DepartmentUsageExportQuery{
						DepartmentId: scope.department, From: from, To: to, IncludeDescendants: true,
						IncludeCost: true, CostReadMode: UsageCostReadModeHourlyFacts, CostContextID: facts.CostContext.ID, UserID: 999, IsRoot: true,
					})
					require.NoError(t, err)
					assert.True(t, exported.IncludeCost)
					require.Len(t, exported.Rows, len(scope.want))
					for _, row := range exported.Rows {
						require.NotNil(t, row.Cost)
						require.NotNil(t, row.Cost.CostUSD)
						assert.Equal(t, scope.want[row.UserId], *row.Cost.CostUSD)
					}
				})
			}
			parent := 1
			query.ParentId = &parent
			before, err := s.GetDepartmentRankingWithCostFacts(query, 999, true, "")
			require.NoError(t, err)
			require.NoError(t, tx.Model(&task).Updates(map[string]any{"status": model.TaskStatusSuccess, "finish_time": to + 120, "quota": 1_000_000}).Error)
			legacy, err = s.GetDepartmentRankingWithCost(query, 999, true, "")
			require.NoError(t, err)
			facts, err = s.GetDepartmentRankingWithCostFacts(query, 999, true, "")
			require.NoError(t, err)
			assert.Equal(t, legacy.Items, facts.Items, "late completion uses the original month's task reference")
			assert.NotEqual(t, before.Items, facts.Items, "new task final quota changes allocation without rebuilding facts")
			var generations []string
			require.NoError(t, tx.Model(&entmodel.CostFactWindow{}).Order("hour_start").Pluck("active_generation", &generations).Error)
			require.NoError(t, tx.Model(&model.SubscriptionCostPeriod{}).Where("id = ?", 1).Update("amount_usd_micros", 20_000_000).Error)
			require.NoError(t, tx.Create(&model.Option{Key: "ChannelCostRevision", Value: "1"}).Error)
			_, err = s.GetDepartmentRankingWithCostFacts(query, 999, true, facts.CostContext.ID)
			require.ErrorIs(t, err, ErrUsageCostContextStale)
			query.ParentId = nil
			// The entire source is inaccessible during a new facts calculation.
			// This guards against silently falling back to a monthly log scan.
			const callback = "test:forbid-facts-log-read"
			factReads := 0
			guard := func(query *gorm.DB) {
				if query.Statement.Table == "logs" {
					query.AddError(errors.New("facts query must not read logs"))
				}
				if query.Statement.Table == "enterprise_cost_hour_facts" || query.Statement.Table == "enterprise_cost_hour_task_refs" {
					_, bounded := query.Statement.Context.Deadline()
					require.True(t, bounded, "fact reads must honor the cost calculation deadline")
					factReads++
				}
			}
			require.NoError(t, tx.Callback().Query().Before("gorm:query").Register(callback, guard))
			require.NoError(t, tx.Callback().Row().Before("gorm:row").Register(callback, guard))
			t.Cleanup(func() {
				require.NoError(t, tx.Callback().Query().Remove(callback))
				require.NoError(t, tx.Callback().Row().Remove(callback))
			})
			facts, err = s.GetDepartmentRankingWithCostFacts(query, 999, true, "")
			require.NoError(t, err)
			require.Equal(t, "succeeded", facts.CostCalculation.State)
			assert.Equal(t, "21.000000", *facts.Items[0].Cost.CostUSD)
			assert.Positive(t, factReads)
			companyID := 1
			detail, err := s.GetDepartmentDetail(UsageDetailQuery{DeptId: &companyID, From: from, To: to, IncludeDescendants: true})
			require.NoError(t, err)
			require.NotNil(t, detail.UserRankingCoverage)
			assert.Equal(t, "ready", detail.UserRankingCoverage.State)
			require.Len(t, detail.UserRanking, 2)
			assert.Equal(t, 102, detail.UserRanking[0].UserId)
			assert.Equal(t, int64(2_200_000), detail.UserRanking[0].Quota)
			assert.Equal(t, int64(2), detail.UserRanking[0].RequestCount)
			assert.Equal(t, 101, detail.UserRanking[1].UserId)
			assert.Equal(t, int64(1_000_000), detail.UserRanking[1].Quota)
			for _, departmentID := range []*int{nil, &companyID} {
				exported, err := NewUsageExportService(tx).ExportDepartmentUsageCSV(DepartmentUsageExportQuery{
					DepartmentId: departmentID, From: from, To: to, IncludeDescendants: true,
					Sort: UsageUserRankSortByQuota,
				})
				require.NoError(t, err)
				require.Len(t, exported.Rows, 2)
				assert.Equal(t, detail.UserRanking[0].UserId, exported.Rows[0].UserId)
				assert.Equal(t, detail.UserRanking[0].Quota, exported.Rows[0].Quota)
				assert.Equal(t, detail.UserRanking[1].RequestCount, exported.Rows[1].RequestCount)
			}
			var current []string
			require.NoError(t, tx.Model(&entmodel.CostFactWindow{}).Order("hour_start").Pluck("active_generation", &current).Error)
			assert.Equal(t, generations, current, "changing channel costs does not rebuild hourly consumption facts")
		})
	}
}

func TestUsageHourlyUserRankingPreservesHistoricalScopesWithoutReadingLogs(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	for _, user := range []struct {
		id   int
		name string
	}{{101, "alice"}, {102, "bob"}, {202, "tenant-user"}, {999, "unassigned"}} {
		seedUsageTestUser(t, db, user.id, user.name)
	}
	require.NoError(t, db.Model(&entmodel.UserDepartment{}).Where("user_id = ?", 101).Update("left_at", from+1800).Error)
	seedUsageTestDepartment(t, db, 21, "Other tenant")
	seedUsageTestDepartment(t, db, 31, "No effective members")
	require.NoError(t, db.Model(&entmodel.Department{}).Where("id = ?", 21).Update("tenant_id", 981).Error)
	require.NoError(t, db.Create(&[]entmodel.UserDepartment{
		{UserId: 101, DepartmentId: 1, Status: constant.EnterpriseMembershipStatusActive},
		{UserId: 101, DepartmentId: 12, JoinedAt: from + 1800, Status: constant.EnterpriseMembershipStatusActive},
		{TenantId: 981, UserId: 202, DepartmentId: 21, Status: constant.EnterpriseMembershipStatusActive},
		{UserId: 101, DepartmentId: 31, Status: constant.EnterpriseMembershipStatusPending},
		{UserId: 102, DepartmentId: 31, JoinedAt: from + 7200, Status: constant.EnterpriseMembershipStatusActive},
		{UserId: 202, DepartmentId: 31, LeftAt: from - 1, Status: constant.EnterpriseMembershipStatusInactive},
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 101, Type: model.LogTypeConsume, CreatedAt: from + 1, Quota: 100, PromptTokens: 10, CompletionTokens: 1},
		{UserId: 101, Type: model.LogTypeConsume, CreatedAt: from + 1800, Quota: -7, PromptTokens: 20, CompletionTokens: 2},
		{UserId: 101, Type: model.LogTypeConsume, CreatedAt: from + 1801, Quota: 300, PromptTokens: 30, CompletionTokens: 3},
		{UserId: 102, Type: model.LogTypeConsume, CreatedAt: from + 100, Quota: 70, PromptTokens: 4, CompletionTokens: 5},
		{UserId: 202, Type: model.LogTypeConsume, CreatedAt: from + 200, Quota: 50, PromptTokens: 6, CompletionTokens: 7},
		{UserId: 999, Type: model.LogTypeConsume, CreatedAt: from + 300, Quota: 11, PromptTokens: 8, CompletionTokens: 9},
		{UserId: 101, Type: model.LogTypeConsume, CreatedAt: from + 3601, Quota: 40, PromptTokens: 40, CompletionTokens: 4},
		{UserId: 101, Type: model.LogTypeConsume, CreatedAt: from + 7201, Quota: 999, PromptTokens: 99},
	}).Error)
	s := NewUsageAggregationService(db)
	for _, tenantID := range []int{0, 981} {
		for hour := from; hour < from+7200; hour += 3600 {
			_, err := s.AggregateWindow(UsageAggregationWindow{TenantId: tenantID, WindowStart: hour, WindowEnd: hour + 3600})
			require.NoError(t, err)
		}
	}
	dataset, err := s.EnsureCostFactDataset(context.Background())
	require.NoError(t, err)
	for hour := from; hour < from+7200; hour += 3600 {
		window := entmodel.CostFactWindow{DatasetID: dataset.ID, HourStart: hour, HourEnd: hour + 3600, State: "pending"}
		require.NoError(t, db.Create(&window).Error)
		window, claimed, err := s.claimCostFactWindow(context.Background(), window, "", "user-ranking-test")
		require.NoError(t, err)
		require.True(t, claimed)
		build, err := s.buildCostFactWindow(context.Background(), window)
		require.NoError(t, err)
		require.NoError(t, s.publishCostFactWindow(context.Background(), window, build))
	}
	var original entmodel.CostHourFact
	require.NoError(t, db.Where("user_id = ? AND hour_start = ?", 101, from).Order("segment_from").First(&original).Error)
	stale := original
	stale.ID, stale.Generation, stale.RawQuota = 0, "obsolete-generation", "999999"
	require.NoError(t, db.Create(&stale).Error)
	const callback = "test:forbid-user-ranking-log-read"
	guard := func(query *gorm.DB) {
		if query.Statement.Table == "logs" {
			query.AddError(errors.New("hourly user rankings must not read consumption logs"))
		}
	}
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callback, guard))
	require.NoError(t, db.Callback().Row().Before("gorm:row").Register(callback, guard))
	t.Cleanup(func() {
		require.NoError(t, db.Callback().Query().Remove(callback))
		require.NoError(t, db.Callback().Row().Remove(callback))
	})
	t.Run("snapshot sections do not depend on user facts", func(t *testing.T) {
		const callback = "test:forbid-snapshot-section-fact-read"
		guard := func(query *gorm.DB) {
			if strings.HasPrefix(query.Statement.Table, "enterprise_cost_") {
				query.AddError(errors.New("snapshot sections must not read cost facts"))
			}
		}
		require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callback, guard))
		require.NoError(t, db.Callback().Row().Before("gorm:row").Register(callback, guard))
		t.Cleanup(func() {
			require.NoError(t, db.Callback().Query().Remove(callback))
			require.NoError(t, db.Callback().Row().Remove(callback))
		})
		query := UsageDetailQuery{DeptId: intPtr(1), From: from, To: from + 86400, IncludeDescendants: true}
		context, err := s.GetDepartmentUsageContext(query)
		require.NoError(t, err)
		assert.Equal(t, int64(5), context.RequestCount)
		trend, err := s.GetDepartmentUsageTrend(query)
		require.NoError(t, err)
		require.Len(t, trend.Trend, 2)
		assert.Equal(t, int64(5), trend.Trend[0].RequestCount+trend.Trend[1].RequestCount)
		models, err := s.GetDepartmentUsageModels(query)
		require.NoError(t, err)
		require.Len(t, models.ModelDistribution, 1)
		assert.Equal(t, int64(5), models.ModelDistribution[0].RequestCount)
		children, err := s.GetDepartmentUsageChildren(query)
		require.NoError(t, err)
		assert.Len(t, children.ChildDepartments, 2)
	})
	t.Run("historical snapshot users do not exclude current fact members", func(t *testing.T) {
		var snapshots []entmodel.UsageScopeSnapshot
		require.NoError(t, db.Where("department_id = ?", 1).Find(&snapshots).Error)
		require.NotEmpty(t, snapshots)
		require.NoError(t, db.Model(&entmodel.UsageScopeSnapshot{}).Where("department_id = ?", 1).Update("user_ids", "[101]").Error)
		t.Cleanup(func() {
			for _, snapshot := range snapshots {
				require.NoError(t, db.Model(&entmodel.UsageScopeSnapshot{}).Where("id = ?", snapshot.Id).Update("user_ids", snapshot.UserIds).Error)
			}
		})
		users, err := s.GetDepartmentUsageUsers(UsageDetailQuery{DeptId: intPtr(1), From: from, To: from + 86400, IncludeDescendants: true})
		require.NoError(t, err)
		require.NotNil(t, users.UserRankingCoverage)
		assert.Equal(t, "ready", users.UserRankingCoverage.State)
		require.Len(t, users.UserRanking, 2)
		assert.Equal(t, 102, users.UserRanking[1].UserId)
		assert.Equal(t, int64(70), users.UserRanking[1].Quota)
	})
	t.Run("no effective members does not read fact rows", func(t *testing.T) {
		const callback = "test:forbid-empty-department-fact-read"
		guard := func(query *gorm.DB) {
			if query.Statement.Table == "enterprise_cost_hour_facts" {
				query.AddError(errors.New("a department without effective members must not load fact rows"))
			}
		}
		require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callback, guard))
		require.NoError(t, db.Callback().Row().Before("gorm:row").Register(callback, guard))
		t.Cleanup(func() {
			require.NoError(t, db.Callback().Query().Remove(callback))
			require.NoError(t, db.Callback().Row().Remove(callback))
		})
		query := UsageDetailQuery{DeptId: intPtr(31), From: from, To: from + 86400}
		users, err := s.GetDepartmentUsageUsers(query)
		require.NoError(t, err)
		require.NotNil(t, users.UserRankingCoverage)
		assert.Equal(t, "ready", users.UserRankingCoverage.State)
		assert.Empty(t, users.UserRanking)
		var window entmodel.CostFactWindow
		require.NoError(t, db.Where("dataset_id = ? AND hour_start = ?", dataset.ID, from).First(&window).Error)
		require.NoError(t, db.Model(&window).Update("state", "dirty").Error)
		t.Cleanup(func() { require.NoError(t, db.Model(&window).Update("state", "ready").Error) })
		users, err = s.GetDepartmentUsageUsers(query)
		require.NoError(t, err)
		require.NotNil(t, users.UserRankingCoverage)
		assert.NotEqual(t, "ready", users.UserRankingCoverage.State, "empty membership must still honor fact coverage")
	})
	t.Run("partial first and trailing hours are excluded", func(t *testing.T) {
		users, err := s.GetDepartmentUsageUsers(UsageDetailQuery{DeptId: intPtr(1), From: from + 1, To: from + 86400, IncludeDescendants: true})
		require.NoError(t, err)
		require.NotNil(t, users.UserRankingCoverage)
		assert.Equal(t, "ready", users.UserRankingCoverage.State)
		require.Len(t, users.UserRanking, 1)
		assert.Equal(t, 101, users.UserRanking[0].UserId)
		assert.Equal(t, int64(1), users.UserRanking[0].RequestCount)
		assert.Equal(t, int64(40), users.UserRanking[0].Quota)
	})
	for _, tc := range []struct {
		name       string
		tenant     int
		department *int
		subtree    bool
		want       map[int][4]int64 // requests, quota, input tokens, output tokens
	}{
		{name: "direct department preserves inclusive leave second", department: intPtr(11), want: map[int][4]int64{101: {2, 93, 30, 3}}},
		{name: "other direct department includes overlap once", department: intPtr(12), want: map[int][4]int64{101: {3, 333, 90, 9}, 102: {1, 70, 4, 5}}},
		{name: "subtree deduplicates parent and sibling memberships", department: intPtr(1), subtree: true, want: map[int][4]int64{101: {4, 433, 100, 10}, 102: {1, 70, 4, 5}}},
		{name: "tenant zero includes all source rows", want: map[int][4]int64{101: {4, 433, 100, 10}, 102: {1, 70, 4, 5}, 202: {1, 50, 6, 7}, 999: {1, 11, 8, 9}}},
		{name: "nonzero tenant includes only effective members", tenant: 981, want: map[int][4]int64{202: {1, 50, 6, 7}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := UsageDetailQuery{TenantId: tc.tenant, DeptId: tc.department, From: from, To: from + 86400, IncludeDescendants: tc.subtree}
			if tc.department != nil {
				detail, err := s.GetDepartmentDetail(query)
				require.NoError(t, err)
				require.NotNil(t, detail.UserRankingCoverage)
				assert.Equal(t, "ready", detail.UserRankingCoverage.State)
				assert.Equal(t, from+7200, detail.UserRankingCoverage.TargetThrough)
				require.Len(t, detail.UserRanking, len(tc.want))
				for _, row := range detail.UserRanking {
					assert.Equal(t, tc.want[row.UserId], [4]int64{row.RequestCount, row.Quota, row.PromptTokens, row.CompletionTokens})
					assert.Equal(t, row.PromptTokens+row.CompletionTokens, row.TokenCount)
				}
			}
			exported, err := NewUsageExportService(db).ExportDepartmentUsageCSV(DepartmentUsageExportQuery{
				TenantId: tc.tenant, DepartmentId: tc.department, From: from, To: from + 86400,
				IncludeDescendants: tc.subtree, Sort: UsageUserRankSortByQuota,
			})
			require.NoError(t, err)
			require.Len(t, exported.Rows, len(tc.want))
			for _, row := range exported.Rows {
				assert.Equal(t, tc.want[row.UserId], [4]int64{row.RequestCount, row.Quota, row.PromptTokens, row.CompletionTokens})
			}
		})
	}
	var secondHour entmodel.CostFactWindow
	require.NoError(t, db.Where("dataset_id = ? AND hour_start = ?", dataset.ID, from+3600).First(&secondHour).Error)
	for _, tc := range []struct {
		name   string
		change map[string]any
	}{
		{name: "missing hour", change: map[string]any{"hour_start": from + 10800, "hour_end": from + 14400}},
		{name: "dirty hour", change: map[string]any{"state": "dirty"}},
		{name: "unprocessed invalidation", change: map[string]any{"dirty_seq": secondHour.ProcessedSeq + 1}},
		{name: "unpublished generation", change: map[string]any{"active_generation": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, db.Model(&entmodel.CostFactWindow{}).Where("id = ?", secondHour.ID).Updates(tc.change).Error)
			t.Cleanup(func() {
				require.NoError(t, db.Model(&entmodel.CostFactWindow{}).Where("id = ?", secondHour.ID).Updates(map[string]any{
					"hour_start": secondHour.HourStart, "hour_end": secondHour.HourEnd, "state": secondHour.State,
					"dirty_seq": secondHour.DirtySeq, "active_generation": secondHour.ActiveGeneration,
				}).Error)
			})
			detail, err := s.GetDepartmentDetail(UsageDetailQuery{DeptId: intPtr(1), From: from, To: from + 86400, IncludeDescendants: true})
			require.NoError(t, err)
			assert.Equal(t, int64(5), detail.RequestCount, "unavailable user facts must not hide the department snapshots")
			assert.Empty(t, detail.UserRanking)
			require.NotNil(t, detail.UserRankingCoverage)
			assert.NotEqual(t, "ready", detail.UserRankingCoverage.State)
			for _, departmentID := range []*int{nil, intPtr(1)} {
				_, err := NewUsageExportService(db).ExportDepartmentUsageCSV(DepartmentUsageExportQuery{
					DepartmentId: departmentID, From: from, To: from + 86400, IncludeDescendants: true,
				})
				require.ErrorIs(t, err, ErrHourlyUsageNotReady)
			}
		})
	}
	for _, tc := range []struct {
		name   string
		change map[string]any
	}{
		{name: "quota outside int64", change: map[string]any{"raw_quota": "9223372036854775808"}},
		{name: "sum of quotas outside int64", change: map[string]any{"raw_quota": "9223372036854775807"}},
		{name: "negative request count", change: map[string]any{"raw_request_count": "-1"}},
		{name: "sum of input and output tokens outside int64", change: map[string]any{"raw_prompt_tokens": "9223372036854775807", "raw_completion_tokens": "1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, db.Model(&entmodel.CostHourFact{}).Where("id = ?", original.ID).Updates(tc.change).Error)
			t.Cleanup(func() {
				require.NoError(t, db.Model(&entmodel.CostHourFact{}).Where("id = ?", original.ID).Updates(map[string]any{
					"raw_quota": original.RawQuota, "raw_request_count": original.RawRequestCount,
					"raw_prompt_tokens": original.RawPromptTokens, "raw_completion_tokens": original.RawCompletionTokens,
				}).Error)
			})
			_, err := s.GetDepartmentDetail(UsageDetailQuery{DeptId: intPtr(1), From: from, To: from + 86400, IncludeDescendants: true})
			require.Error(t, err, "invalid aggregate quantities must not wrap into a valid user ranking")
		})
	}
}

func TestUsageRealtimeCostQueryDatabaseMatrix(t *testing.T) {
	for _, engine := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			var dialector gorm.Dialector
			switch engine {
			case "sqlite":
				dialector = sqlite.Open(filepath.Join(t.TempDir(), "realtime-cost.db"))
			case "mysql":
				dsn := os.Getenv("TEST_USAGE_COST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_USAGE_COST_MYSQL_DSN not configured")
				}
				dialector = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_USAGE_COST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_USAGE_COST_POSTGRES_DSN not configured")
				}
				dialector = postgres.Open(dsn)
			}
			db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
			mainType, logType := common.MainDatabaseType(), common.LogDatabaseType()
			oldDB, oldLogDB, oldConsume, oldUnit := model.DB, model.LOG_DB, common.LogConsumeEnabled, common.QuotaPerUnit
			oldOptionMap := common.OptionMap
			common.SetDatabaseTypes(common.DatabaseType(engine), common.DatabaseType(engine))
			common.LogConsumeEnabled, common.QuotaPerUnit = true, 500_000
			model.DB, model.LOG_DB = db, db
			t.Cleanup(func() {
				model.DB, model.LOG_DB = oldDB, oldLogDB
				common.SetDatabaseTypes(mainType, logType)
				common.LogConsumeEnabled, common.QuotaPerUnit = oldConsume, oldUnit
				common.OptionMap = oldOptionMap
			})
			require.NoError(t, db.AutoMigrate(&model.Option{}, &model.Log{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}, &entmodel.QuotaAllocation{}, &model.SubscriptionCostResource{}, &model.SubscriptionCostPeriod{}, &model.ChannelCostPolicy{}, &model.Task{}, &entmodel.Department{}, &entmodel.UserDepartment{}, &entmodel.UsageSnapshot{}, &entmodel.UsageScopeSnapshot{}, &entmodel.UsageCostQueryContext{}))
			versionQuery := "SELECT version()"
			if engine == "sqlite" {
				versionQuery = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("database=%s version=%s", engine, version)
			from, err := model.ParseCostDate("2026-11-01")
			require.NoError(t, err)
			t.Run("cost query deadline budget", func(t *testing.T) {
				tx := db.Begin()
				require.NoError(t, tx.Error)
				model.DB, model.LOG_DB = tx, tx
				t.Cleanup(func() {
					require.NoError(t, tx.Rollback().Error)
					model.DB, model.LOG_DB = db, db
				})
				seedUsageTestDepartment(t, tx, 1, "Company")
				require.NoError(t, tx.Create(&model.Option{Key: UsageAggregationWatermarkOptionKey(0), Value: fmt.Sprint(from + 86400)}).Error)
				var observed time.Time
				const callback = "test:cost-query-deadline"
				require.NoError(t, tx.Callback().Query().Before("gorm:query").Register(callback, func(query *gorm.DB) {
					if query.Statement.Table == "channel_cost_policies" {
						observed, _ = query.Statement.Context.Deadline()
					}
				}))
				t.Cleanup(func() { require.NoError(t, tx.Callback().Query().Remove(callback)) })
				query := UsageDepartmentRankingQuery{From: from, To: from + 86400}
				started := time.Now()
				_, err = NewUsageAggregationService(tx).GetDepartmentRankingWithCost(query, 999, true, "")
				require.NoError(t, err)
				require.False(t, observed.IsZero(), "the database calculation must have a deadline")
				assert.WithinDuration(t, started.Add(2*time.Minute), observed, 3*time.Second, "cost queries receive the requested two-minute budget")
				caller, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				callerDeadline, _ := caller.Deadline()
				observed = time.Time{}
				_, err = NewUsageAggregationService(tx.WithContext(caller)).GetDepartmentRankingWithCost(query, 999, true, "")
				require.NoError(t, err)
				assert.Equal(t, callerDeadline, observed, "the calculation must respect a shorter request deadline")
				expired, expire := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
				defer expire()
				_, err = NewUsageAggregationService(tx.WithContext(expired)).GetDepartmentRankingWithCost(query, 999, true, "")
				require.ErrorIs(t, err, ErrUsageCostQueryTimeout)
				assert.NotErrorIs(t, err, ErrUsageCostLogRowLimit)
			})

			for _, tc := range []struct {
				name                         string
				firstAmount, secondAmount    int64
				lateQuota                    int
				engineering, operations      string
				company, unassigned, accrued string
			}{
				{"exact allocation", 12_000_000, 8_000_000, 1, "5.000000", "12.000000", "17.000000", "4.000000", "22.000000"},
				{"user remainder", 1, 8_000_000, 1, "1.000001", "8.000000", "9.000001", "0.000000", "10.000001"},
				{"destination remainder", 1, 1, 0, "1.000001", "0.000001", "1.000002", "0.000000", "2.000002"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					common.OptionMap = map[string]string{}
					tx := db.Begin()
					require.NoError(t, tx.Error)
					model.DB, model.LOG_DB = tx, tx
					t.Cleanup(func() {
						require.NoError(t, tx.Rollback().Error)
						model.DB, model.LOG_DB = db, db
					})
					for _, department := range []struct {
						id   int
						name string
					}{{1, "Company"}, {11, "Engineering"}, {12, "Operations"}, {13, "Unused"}} {
						seedUsageTestDepartment(t, tx, department.id, department.name)
					}
					require.NoError(t, tx.Model(&entmodel.Department{}).Where("id IN ?", []int{11, 12, 13}).Update("parent_id", 1).Error)
					middle, to := from+12*3600, from+86400
					seedUsageCostFunding(t, tx)
					require.NoError(t, tx.Create(&[]entmodel.UserDepartment{
						{UserId: 101, DepartmentId: 11, LeftAt: middle, Status: constant.EnterpriseMembershipStatusActive},
						{UserId: 101, DepartmentId: 11, ExternalSource: "alternate", LeftAt: middle, Status: constant.EnterpriseMembershipStatusActive},
						{UserId: 101, DepartmentId: 12, JoinedAt: middle, Status: constant.EnterpriseMembershipStatusActive},
						{UserId: 101, DepartmentId: 13, Status: constant.EnterpriseMembershipStatusPending},
						{TenantId: 9, UserId: 101, DepartmentId: 13, Status: constant.EnterpriseMembershipStatusActive},
						{UserId: 102, DepartmentId: 12, Status: constant.EnterpriseMembershipStatusActive},
					}).Error)
					require.NoError(t, tx.Create(&[]model.SubscriptionCostResource{
						{ID: 1, Name: "First", IdentityFingerprint: "realtime-first", Status: "active"},
						{ID: 2, Name: "Second", IdentityFingerprint: "realtime-second", Status: "active"},
						{ID: 3, Name: "Idle", IdentityFingerprint: "realtime-idle", Status: "archived"},
						{ID: 4, Name: "Zero planned", IdentityFingerprint: "realtime-zero", Status: "active"},
					}).Error)
					require.NoError(t, tx.Create(&[]model.SubscriptionCostPeriod{
						{ResourceID: 1, PeriodStart: from, PeriodEnd: to, AmountUSDMicros: tc.firstAmount, PaymentStatus: "confirmed", RecordStatus: "active"},
						{ResourceID: 2, PeriodStart: from, PeriodEnd: to, AmountUSDMicros: tc.secondAmount, PaymentStatus: "confirmed", RecordStatus: "active"},
						{ResourceID: 3, PeriodStart: from, PeriodEnd: to, AmountUSDMicros: 2_000_000, PaymentStatus: "confirmed", RecordStatus: "active"},
						{ResourceID: 4, PeriodStart: from, PeriodEnd: to, PaymentStatus: "planned", RecordStatus: "active"},
					}).Error)
					first, second, zero := int64(1), int64(2), int64(4)
					require.NoError(t, tx.Create(&[]model.ChannelCostPolicy{
						{ChannelID: 10, CostMode: model.CostModeSubscription, SubscriptionResourceID: &first, EffectiveFrom: from, EffectiveTo: &middle, RecordStatus: "active"},
						{ChannelID: 10, CostMode: model.CostModeSubscription, SubscriptionResourceID: &second, EffectiveFrom: middle, RecordStatus: "active"},
						{ChannelID: 20, CostMode: model.CostModeSubscription, SubscriptionResourceID: &first, EffectiveFrom: from, RecordStatus: "active"},
						{ChannelID: 40, CostMode: model.CostModeSubscription, SubscriptionResourceID: &zero, EffectiveFrom: from, RecordStatus: "active"},
						{ChannelID: 10, CostMode: model.CostModeSubscription, SubscriptionResourceID: &zero, EffectiveFrom: from, RecordStatus: "superseded"},
					}).Error)
					// ID order deliberately revisits both sides of the midday boundary.
					logs := []model.Log{
						{UserId: 101, ChannelId: 10, CreatedAt: middle + 1, Quota: tc.lateQuota, Other: `{"billing_source":"subscription","subscription_id":101}`},
						{UserId: 103, ChannelId: 20, CreatedAt: from + 100, Quota: 1},
						{UserId: 101, ChannelId: 10, CreatedAt: from + 200, Quota: 1, Other: `{"billing_source":"subscription","subscription_id":101}`},
						{UserId: 101, ChannelId: 10, CreatedAt: middle, Quota: 1, Other: `{"billing_source":"subscription","subscription_id":101}`},
						{UserId: 102, ChannelId: 20, CreatedAt: middle + 2, Quota: 1, Other: `{"billing_source":"subscription","subscription_id":102}`},
						{UserId: 101, ChannelId: 30, CreatedAt: from + 300, Quota: 500_000, Other: `{"billing_source":"subscription","subscription_id":101}`},
						{UserId: 102, ChannelId: 40, CreatedAt: from + 400, Quota: 1, Other: `{"billing_source":"subscription","subscription_id":102}`},
					}
					for i := range logs {
						logs[i].Type, logs[i].PromptTokens, logs[i].CompletionTokens = model.LogTypeConsume, 10, 1
						if logs[i].UserId == 101 && logs[i].CreatedAt >= middle {
							logs[i].Other = `{"billing_source":"subscription","subscription_id":201}`
						}
					}
					require.NoError(t, tx.Create(&logs).Error)
					service := NewUsageAggregationService(tx)
					service.logDB = tx.Order("id DESC")
					_, err := service.AggregateWindow(UsageAggregationWindow{WindowStart: from, WindowEnd: to})
					require.NoError(t, err)
					root, err := service.GetDepartmentRankingWithCost(UsageDepartmentRankingQuery{From: from, To: to}, 999, true, "")
					require.NoError(t, err)
					require.Len(t, root.Items, 1)
					require.NotNil(t, root.Items[0].Cost.CostUSD, "%+v", root.Items[0].Cost)
					assert.Equal(t, tc.company, *root.Items[0].Cost.CostUSD)
					require.NotNil(t, root.CostContext.IdleCostUSD)
					assert.Equal(t, "2.000000", *root.CostContext.IdleCostUSD)
					assert.Equal(t, tc.unassigned, *root.CostContext.UnassignedCostUSD)
					assert.Equal(t, tc.accrued, *root.CostContext.AccruedSubscriptionCostUSD)
					parent := 1
					branch, err := service.GetDepartmentRankingWithCost(UsageDepartmentRankingQuery{From: from, To: to, ParentId: &parent}, 999, true, root.CostContext.ID)
					require.NoError(t, err)
					byID := make(map[int]UsageDepartmentRankingItem)
					for _, item := range branch.Items {
						byID[item.DeptId] = item
					}
					require.Len(t, byID, 3)
					for id, want := range map[int]string{11: tc.engineering, 12: tc.operations, 13: "0.000000"} {
						require.NotNil(t, byID[id].Cost.CostUSD)
						assert.Equal(t, want, *byID[id].Cost.CostUSD)
					}
					assert.Contains(t, byID[12].Cost.CostReasonCodes, "PLANNED_SUBSCRIPTION_PERIOD", "a zero-dollar allocation must still propagate its planned status")
					assert.NotContains(t, byID[11].Cost.CostReasonCodes, "PLANNED_SUBSCRIPTION_PERIOD")
					assert.Equal(t, int64(3), byID[11].RequestCount, "duplicate membership sources do not duplicate subtree usage")
					assert.Equal(t, int64(4), byID[12].RequestCount, "the leaving department is still effective at its left_at second")
					root.CostContext.ID, root.CostContext.ExpiresAt = "", 0
					branch.CostContext.ID, branch.CostContext.ExpiresAt = "", 0
					encoded, err := common.Marshal([]UsageDepartmentRankingResult{root, branch})
					require.NoError(t, err)
					t.Logf("REALTIME_EQUIVALENCE=%s", encoded)

					if tc.name != "exact allocation" {
						return
					}
					// Unconfirmed tasks skip cost; invalid ordinary usage still invalidates its pool.
					require.NoError(t, tx.Model(&model.Log{}).Where("id = ?", logs[1].Id).UpdateColumn("other", `{"task_id":null}`).Error)
					task, err := service.GetDepartmentRankingWithCost(UsageDepartmentRankingQuery{From: from, To: to}, 999, true, "")
					require.NoError(t, err)
					require.NotNil(t, task.Items[0].Cost.CostUSD)
					assert.Equal(t, "21.000000", *task.Items[0].Cost.CostUSD)
					assert.Equal(t, "21.000000", *task.Items[0].Cost.KnownCostUSD)
					assert.NotContains(t, task.Items[0].Cost.CostReasonCodes, "UNSUPPORTED_TASK_COST")
					assert.NotContains(t, task.Items[0].Cost.CostReasonCodes, "SOURCE_LOGS_INCOMPLETE")
					require.NoError(t, tx.Model(&model.Log{}).Where("id = ?", logs[1].Id).Updates(map[string]any{"other": "{}", "quota": -1}).Error)
					invalid, err := service.GetDepartmentRankingWithCost(UsageDepartmentRankingQuery{From: from, To: to}, 999, true, "")
					require.NoError(t, err)
					assert.Nil(t, invalid.Items[0].Cost.CostUSD)
					assert.Contains(t, invalid.Items[0].Cost.CostReasonCodes, "INVALID_USAGE")
					assert.Contains(t, invalid.Items[0].Cost.CostReasonCodes, "SOURCE_LOGS_INCOMPLETE")
					assert.Equal(t, "1.000000", *invalid.Items[0].Cost.KnownCostUSD)
					require.NoError(t, tx.Model(&model.Log{}).Where("id = ?", logs[1].Id).UpdateColumn("quota", 1).Error)
					end := middle + 30
					require.NoError(t, tx.Create(&model.ChannelCostPolicy{ChannelID: 10, CostMode: model.CostModeMetered, EffectiveFrom: middle - 30, EffectiveTo: &end, RecordStatus: "active"}).Error)
					overlap, err := service.GetDepartmentRankingWithCost(UsageDepartmentRankingQuery{From: from, To: to}, 999, true, "")
					require.NoError(t, err)
					assert.Nil(t, overlap.Items[0].Cost.CostUSD)
					assert.Contains(t, overlap.Items[0].Cost.CostReasonCodes, "INVALID_COST_BINDING")
					assert.Equal(t, "1.000000", *overlap.Items[0].Cost.KnownCostUSD)
				})
			}

			t.Run("completed task final quota and shared subscription", func(t *testing.T) {
				common.OptionMap = map[string]string{}
				tx := db.Begin()
				require.NoError(t, tx.Error)
				model.DB, model.LOG_DB = tx, tx
				t.Cleanup(func() { require.NoError(t, tx.Rollback().Error); model.DB, model.LOG_DB = db, db })
				seedUsageTestDepartment(t, tx, 11, "Task owner")
				seedUsageTestDepartment(t, tx, 12, "Normal owner")
				require.NoError(t, tx.Create(&[]entmodel.UserDepartment{{UserId: 101, DepartmentId: 11, Status: constant.EnterpriseMembershipStatusActive}, {UserId: 102, DepartmentId: 12, Status: constant.EnterpriseMembershipStatusActive}}).Error)
				to := from + 86400
				seedUsageCostFunding(t, tx)
				require.NoError(t, tx.Create(&model.SubscriptionCostResource{ID: 1, Name: "Shared", IdentityFingerprint: "completed-shared", Status: "active"}).Error)
				require.NoError(t, tx.Create(&model.SubscriptionCostPeriod{ResourceID: 1, PeriodStart: from, PeriodEnd: to, AmountUSDMicros: 10_000_000, PaymentStatus: "confirmed", RecordStatus: "active"}).Error)
				resourceID := int64(1)
				require.NoError(t, tx.Create(&[]model.ChannelCostPolicy{{ChannelID: 10, CostMode: model.CostModeSubscription, SubscriptionResourceID: &resourceID, EffectiveFrom: from, RecordStatus: "active"}, {ChannelID: 20, CostMode: model.CostModeSubscription, SubscriptionResourceID: &resourceID, EffectiveFrom: from, RecordStatus: "active"}}).Error)
				require.NoError(t, tx.Create(&[]model.Task{
					{TaskID: "shared-completed", UserId: 101, ChannelId: 10, Status: model.TaskStatusSuccess, Quota: 80, SubmitTime: from + 100, FinishTime: from + 1000},
					{TaskID: "pending", UserId: 101, ChannelId: 10, Status: model.TaskStatusInProgress, Quota: 1000, SubmitTime: from + 200},
					{TaskID: "unknown", UserId: 101, ChannelId: 10, Status: model.TaskStatusUnknown, Quota: 9, SubmitTime: from + 220},
					{TaskID: "metered-completed", UserId: 101, ChannelId: 30, Status: model.TaskStatusSuccess, Quota: 80, SubmitTime: from + 300, FinishTime: from + 1100},
				}).Error)
				require.NoError(t, tx.Create(&[]model.Log{
					{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 100, Quota: 100, Other: `{"billing_source":"subscription","subscription_id":101,"is_task":true,"task_id":"shared-completed"}`},
					{UserId: 101, ChannelId: 10, Type: model.LogTypeRefund, CreatedAt: from + 1000, Quota: 20, Other: `{"billing_source":"subscription","subscription_id":101,"is_task":true,"task_id":"shared-completed","actual_quota":80}`},
					{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 200, Quota: 1000, Other: `{"billing_source":"subscription","subscription_id":101,"is_task":true,"task_id":"pending"}`},
					{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 210, Quota: 7, Other: `{"billing_source":"subscription","subscription_id":101,"is_task":true,"task_id":"missing"}`},
					{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 220, Quota: 9, Other: `{"billing_source":"subscription","subscription_id":101,"is_task":true,"task_id":"unknown"}`},
					{UserId: 101, ChannelId: 30, Type: model.LogTypeConsume, CreatedAt: from + 300, Other: `{"billing_source":"subscription","subscription_id":101,"is_task":true,"task_id":"metered-completed"}`},
					{UserId: 101, ChannelId: 30, Type: model.LogTypeConsume, CreatedAt: from + 1100, Quota: 80, Other: `{"billing_source":"subscription","subscription_id":101,"is_task":true,"task_id":"metered-completed","pre_consumed_quota":0,"actual_quota":80}`},
					{UserId: 102, ChannelId: 20, Type: model.LogTypeConsume, CreatedAt: from + 400, Quota: 120, Other: `{"billing_source":"subscription","subscription_id":102}`},
				}).Error)
				service := NewUsageAggregationService(tx)
				service.logDB = tx.Order("id DESC")
				_, err := service.AggregateWindow(UsageAggregationWindow{WindowStart: from, WindowEnd: to})
				require.NoError(t, err)
				report, err := service.GetDepartmentRankingWithCost(UsageDepartmentRankingQuery{From: from, To: to}, 999, true, "")
				require.NoError(t, err)
				require.Len(t, report.Items, 2)
				byID := make(map[int]UsageDepartmentRankingItem)
				for _, item := range report.Items {
					byID[item.DeptId] = item
				}
				require.NotNil(t, byID[11].Cost.CostUSD, "%+v", byID[11].Cost)
				assert.Equal(t, "4.000160", *byID[11].Cost.CostUSD)
				assert.Equal(t, "6.000000", *byID[12].Cost.CostUSD)
				assert.Equal(t, int64(1196), byID[11].Quota, "usage keeps all reservation and positive adjustment entries")
				assert.Equal(t, int64(6), byID[11].RequestCount)
				assert.NotContains(t, byID[11].Cost.CostReasonCodes, "SOURCE_LOGS_INCOMPLETE")
				assert.NotContains(t, byID[11].Cost.CostReasonCodes, "UNSUPPORTED_TASK_COST")
				assert.Equal(t, "0.000000", *report.CostContext.IdleCostUSD)
				assert.Equal(t, "10.000000", *report.CostContext.AccruedSubscriptionCostUSD)
			})

			t.Run("scope and direct ranking sources", func(t *testing.T) {
				tx := db.Begin()
				require.NoError(t, tx.Error)
				model.DB, model.LOG_DB = tx, tx
				t.Cleanup(func() { require.NoError(t, tx.Rollback().Error); model.DB, model.LOG_DB = db, db })
				for _, department := range []struct {
					id   int
					name string
				}{{1, "Company"}, {11, "Scope"}, {12, "Direct"}, {13, "Empty"}, {121, "Direct child"}} {
					seedUsageTestDepartment(t, tx, department.id, department.name)
				}
				require.NoError(t, tx.Model(&entmodel.Department{}).Where("id IN ?", []int{11, 12, 13}).Update("parent_id", 1).Error)
				require.NoError(t, tx.Model(&entmodel.Department{}).Where("id = ?", 121).Update("parent_id", 12).Error)
				for i, users := range [][]int{{101, 102}, {101, 103}} {
					snapshot := entmodel.UsageScopeSnapshot{TenantId: 0, ScopeType: entmodel.UsageScopeTypeDepartment, DepartmentId: intPointer(11), WindowStart: from + int64(i)*3600, WindowEnd: from + int64(i+1)*3600, RequestCount: int64(i + 2), Quota: int64(i+2) * 10, PromptTokens: 5, CompletionTokens: 2}
					require.NoError(t, snapshot.SetUserIds(users))
					require.NoError(t, tx.Create(&snapshot).Error)
				}
				for _, input := range []struct {
					dept  int
					hour  int64
					quota int64
					users []int
				}{{11, 0, 999, []int{999}}, {12, 0, 10, []int{201}}, {121, 1, 20, []int{201, 202}}} {
					snapshot := entmodel.UsageSnapshot{TenantId: 0, DeptId: intPointer(input.dept), DeptName: fmt.Sprint(input.dept), WindowStart: from + input.hour*3600, WindowEnd: from + (input.hour+1)*3600, RequestCount: int64(len(input.users)), Quota: input.quota, PromptTokens: 3, CompletionTokens: 1}
					require.NoError(t, snapshot.SetUserIds(input.users))
					require.NoError(t, tx.Create(&snapshot).Error)
				}
				service := NewUsageAggregationService(tx)
				parent := 1
				query := UsageDepartmentRankingQuery{From: from, To: from + 7200, ParentId: &parent}
				report, err := service.GetDepartmentRanking(query)
				require.NoError(t, err)
				require.Len(t, report.Items, 3)
				assert.Equal(t, []int{11, 12, 13}, []int{report.Items[0].DeptId, report.Items[1].DeptId, report.Items[2].DeptId})
				assert.Equal(t, int64(50), report.Items[0].Quota, "existing scope data excludes the direct fallback")
				assert.Equal(t, int64(5), report.Items[0].RequestCount)
				assert.Equal(t, int64(3), report.Items[0].UserCount)
				assert.Equal(t, int64(30), report.Items[1].Quota)
				assert.Equal(t, int64(3), report.Items[1].RequestCount)
				assert.Equal(t, int64(2), report.Items[1].UserCount)
				assert.Zero(t, report.Items[2].Quota)
				assert.Equal(t, from+7200, report.DataThrough)
				encoded, err := common.Marshal(report)
				require.NoError(t, err)
				t.Logf("REALTIME_EQUIVALENCE=%s", encoded)
				require.NoError(t, tx.Model(&entmodel.UsageScopeSnapshot{}).Where("department_id = ?", 11).UpdateColumn("user_ids", "invalid-json").Error)
				_, err = service.GetDepartmentRanking(query)
				require.Error(t, err, "user IDs remain required for distinct-user ranking")
			})
		})
	}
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
		{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 100, Quota: 100, Other: `{"billing_source":"subscription","subscription_id":101}`},
		{UserId: 101, ChannelId: 20, Type: model.LogTypeConsume, CreatedAt: from + 200, Quota: 200, Other: `{"billing_source":"subscription","subscription_id":101}`},
		{UserId: 102, ChannelId: 20, Type: model.LogTypeConsume, CreatedAt: from + 300, Quota: 300, Other: `{"billing_source":"subscription","subscription_id":102}`},
		{UserId: 101, ChannelId: 30, Type: model.LogTypeConsume, CreatedAt: from + 400, Quota: 500_000, Other: `{"billing_source":"subscription","subscription_id":101}`},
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
	require.NoError(t, db.Create(&model.Log{UserId: 102, ChannelId: 20, Type: model.LogTypeConsume, CreatedAt: from + 500, Quota: 600, Other: `{"billing_source":"subscription","subscription_id":102}`}).Error)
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
	assert.Equal(t, "0.000000", *refreshed.Items[0].Cost.KnownCostUSD, "mismatching source and department usage cannot produce a verified allocation")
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
		{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 100, Quota: 100, Other: `{"billing_source":"subscription","subscription_id":101}`},
		{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: middle + 100, Quota: 100, Other: `{"billing_source":"subscription","subscription_id":201}`},
		{UserId: 102, ChannelId: 20, Type: model.LogTypeConsume, CreatedAt: middle + 200, Quota: 900, Other: `{"billing_source":"subscription","subscription_id":102}`},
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

func TestUsageCostsSkipUnidentifiedLegacyTasksWithoutHidingKnownCosts(t *testing.T) {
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
		{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 100, Quota: 100, Other: `{"billing_source":"subscription","subscription_id":101,"is_task":true}`},
		{UserId: 102, ChannelId: 20, Type: model.LogTypeConsume, CreatedAt: from + 200, Quota: 200, Other: `{"billing_source":"subscription","subscription_id":102}`},
		{UserId: 101, ChannelId: 10, Type: model.LogTypeRefund, CreatedAt: from + 300, Quota: 100, Other: `{"billing_source":"subscription","subscription_id":101,"is_task":true}`},
	}).Error)
	service := NewUsageAggregationService(db)
	_, err := service.AggregateWindow(UsageAggregationWindow{WindowStart: from, WindowEnd: to})
	require.NoError(t, err)
	parent := 1
	report, err := service.GetDepartmentRankingWithCost(UsageDepartmentRankingQuery{From: from, To: to, ParentId: &parent}, 999, true, "")
	require.NoError(t, err)
	require.Len(t, report.Items, 2)
	byID := make(map[int]UsageDepartmentRankingItem)
	for _, item := range report.Items {
		byID[item.DeptId] = item
		require.NotNil(t, item.Cost.CostUSD)
		assert.Equal(t, "estimated", item.Cost.CostStatus)
		assert.NotContains(t, item.Cost.CostReasonCodes, "UNSUPPORTED_TASK_COST")
		assert.NotContains(t, item.Cost.CostReasonCodes, "RESOURCE_DENOMINATOR_INCOMPLETE")
		assert.NotContains(t, item.Cost.CostReasonCodes, "SOURCE_LOGS_INCOMPLETE")
	}
	assert.Equal(t, "0.000000", *byID[11].Cost.CostUSD)
	assert.Equal(t, "6.000000", *byID[12].Cost.CostUSD)
	assert.Equal(t, int64(100), byID[11].Quota, "a skipped task remains in original usage and source verification")
}

func TestUsageCostsUseCompletedTaskQuotaWithoutCountingAdjustmentsTwice(t *testing.T) {
	for _, tc := range []struct {
		name                                    string
		initial, final, adjustment, refund      int
		status                                  model.TaskStatus
		finishOffset                            int64
		duplicate, missing, ambiguous, crossDay bool
		want                                    string
	}{
		{name: "refund reduces actual 100 to 80", initial: 100, final: 80, refund: 20, status: model.TaskStatusSuccess, finishOffset: 1000, want: "0.000160"},
		{name: "positive adjustment counted once", initial: 100, final: 120, adjustment: 20, status: model.TaskStatusSuccess, finishOffset: 1000, duplicate: true, want: "0.000240"},
		{name: "equal settlement adds no log", initial: 100, final: 100, status: model.TaskStatusSuccess, finishOffset: 1000, want: "0.000200"},
		{name: "pending positive reservation costs zero", initial: 100, final: 100, status: model.TaskStatusInProgress, want: "0.000000"},
		{name: "pending zero reservation costs zero", status: model.TaskStatusSubmitted, want: "0.000000"},
		{name: "failed and fully refunded", initial: 100, refund: 100, status: model.TaskStatusFailure, finishOffset: 1000, want: "0.000000"},
		{name: "zero reservation may finish with positive usage", final: 80, adjustment: 80, status: model.TaskStatusSuccess, finishOffset: 1000, want: "0.000160"},
		{name: "successful zero usage", initial: 100, refund: 100, status: model.TaskStatusSuccess, finishOffset: 1000, want: "0.000000"},
		{name: "completion at exclusive cutoff is not included", initial: 100, final: 80, status: model.TaskStatusSuccess, finishOffset: 86400, want: "0.000000"},
		{name: "completed after cutoff is not included", initial: 100, final: 80, status: model.TaskStatusSuccess, finishOffset: 86401, want: "0.000000"},
		{name: "missing task skips cost", initial: 100, missing: true, want: "0.000000"},
		{name: "ambiguous task skips cost", initial: 100, final: 80, status: model.TaskStatusSuccess, finishOffset: 1000, ambiguous: true, want: "0.000000"},
		{name: "completed without finish time skips cost", initial: 100, final: 80, status: model.TaskStatusSuccess, want: "0.000000"},
		{name: "unknown task status skips cost", initial: 100, final: 80, status: model.TaskStatusUnknown, want: "0.000000"},
		{name: "invalid final quota skips task cost", initial: 100, final: -1, status: model.TaskStatusSuccess, finishOffset: 1000, want: "0.000000"},
		{name: "cross day cost belongs to submission day", initial: 100, final: 120, adjustment: 20, status: model.TaskStatusSuccess, finishOffset: 86400 + 1000, crossDay: true, want: "0.000240"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, from := newUsageCostTestDB(t)
			to := from + 86400
			if tc.crossDay {
				to += 86400
			}
			oldUnit := common.QuotaPerUnit
			common.QuotaPerUnit = 500_000
			t.Cleanup(func() { common.QuotaPerUnit = oldUnit })
			task := model.Task{TaskID: "completed-cost-task", UserId: 101, ChannelId: 10, Quota: tc.final, Status: tc.status, SubmitTime: from + 100}
			if tc.finishOffset > 0 {
				task.FinishTime = from + tc.finishOffset
			}
			if !tc.missing {
				require.NoError(t, db.Create(&task).Error)
				if tc.ambiguous {
					task.ID = 0
					require.NoError(t, db.Create(&task).Error)
				}
			}
			logs := []model.Log{
				{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 100, Quota: tc.initial, Other: `{"billing_source":"subscription","subscription_id":101,"is_task":true,"task_id":"completed-cost-task"}`},
				{UserId: 102, ChannelId: 20, Type: model.LogTypeConsume, CreatedAt: from + 200, Quota: 500_000, Other: `{"billing_source":"subscription","subscription_id":102}`},
			}
			if tc.duplicate {
				logs = append(logs, logs[0])
			}
			if tc.adjustment > 0 {
				logs = append(logs, model.Log{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: task.FinishTime, Quota: tc.adjustment, Other: fmt.Sprintf(`{"billing_source":"subscription","subscription_id":101,"is_task":true,"task_id":"completed-cost-task","pre_consumed_quota":%d,"actual_quota":%d}`, tc.initial, tc.final)})
			}
			if tc.refund > 0 {
				logs = append(logs, model.Log{UserId: 101, ChannelId: 10, Type: model.LogTypeRefund, CreatedAt: task.FinishTime, Quota: tc.refund, Other: fmt.Sprintf(`{"billing_source":"subscription","subscription_id":101,"is_task":true,"task_id":"completed-cost-task","pre_consumed_quota":%d,"actual_quota":%d}`, tc.initial, tc.final)})
			}
			require.NoError(t, db.Create(&logs).Error)
			if tc.crossDay {
				require.NoError(t, db.Model(&entmodel.UserDepartment{}).Where("user_id = ?", 101).Update("left_at", from+86400).Error)
				require.NoError(t, db.Create(&entmodel.UserDepartment{UserId: 101, DepartmentId: 12, JoinedAt: from + 86400, Status: constant.EnterpriseMembershipStatusActive}).Error)
			}
			service := NewUsageAggregationService(db)
			for start := from; start < to; start += 86400 {
				_, err := service.AggregateWindow(UsageAggregationWindow{WindowStart: start, WindowEnd: start + 86400})
				require.NoError(t, err)
			}
			service.logDB = db.Order("id DESC")
			parent := 1
			report, err := service.GetDepartmentRankingWithCost(UsageDepartmentRankingQuery{From: from, To: to, ParentId: &parent}, 999, true, "")
			require.NoError(t, err)
			byID := make(map[int]UsageDepartmentRankingItem)
			for _, item := range report.Items {
				byID[item.DeptId] = item
			}
			require.NotNil(t, byID[11].Cost.CostUSD, "%+v", byID[11].Cost)
			assert.Equal(t, tc.want, *byID[11].Cost.CostUSD)
			assert.Equal(t, "estimated", byID[11].Cost.CostStatus)
			assert.NotContains(t, byID[11].Cost.CostReasonCodes, "UNSUPPORTED_TASK_COST")
			require.NotNil(t, byID[12].Cost.CostUSD)
			assert.Equal(t, "1.000000", *byID[12].Cost.CostUSD)
			assert.NotContains(t, byID[11].Cost.CostReasonCodes, "SOURCE_LOGS_INCOMPLETE")
			assert.NotContains(t, byID[11].Cost.CostReasonCodes, "DEPARTMENT_USAGE_CHANGED")
			if tc.crossDay {
				firstDay, err := service.GetDepartmentRankingWithCost(UsageDepartmentRankingQuery{From: from, To: from + 86400, ParentId: &parent}, 999, true, "")
				require.NoError(t, err)
				for _, item := range firstDay.Items {
					if item.DeptId == 11 {
						require.NotNil(t, item.Cost.CostUSD)
						assert.Equal(t, tc.want, *item.Cost.CostUSD, "a completed task is backfilled into its original submission day")
					}
				}
				secondDay, err := service.GetDepartmentRankingWithCost(UsageDepartmentRankingQuery{From: from + 86400, To: to, ParentId: &parent}, 999, true, "")
				require.NoError(t, err)
				for _, item := range secondDay.Items {
					require.NotNil(t, item.Cost.CostUSD)
					assert.Equal(t, "0.000000", *item.Cost.CostUSD, "an adjustment-only range must not recreate the submission cost")
				}
			}
		})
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
		{name: "multiple departments do not split the funding owner cost", amount: 10_000_000, alice: 20, bob: 80, hours: 24, secondDepartment: true, want: [3]string{"10.000000", "2.000000", "8.000000"}, idle: "0.000000"},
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
				{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 100, Quota: int(tc.alice), Other: `{"billing_source":"subscription","subscription_id":101}`},
				{UserId: 102, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 200, Quota: int(tc.bob), Other: `{"billing_source":"subscription","subscription_id":102}`},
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

	publishUsageRankingTestFacts(t, db, 1714521600, 1714608000)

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

func TestUsageExportWritesExactUSDCostAndLeavesUnknownTotalsBlank(t *testing.T) {
	oldQuotaUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 500_000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})
	total, known, zero := "12.345678", "3.123456", "0.000000"
	budget, hugeBudget, zeroBudget := "500000", "9223372036854775808", "0"
	preciseBudget := "9223372036854772499"
	result := DepartmentUsageExportResult{
		IncludeCost: true,
		Rows: []DepartmentUsageExportRow{
			{UserId: 101, Cost: &types.UsageCostAmounts{BudgetConsumedQuota: &budget, CostUSD: &total, KnownCostUSD: &total, CostStatus: "estimated"}},
			{UserId: 102, Cost: &types.UsageCostAmounts{BudgetConsumedQuota: &hugeBudget, KnownCostUSD: &known, CostStatus: "partial"}},
			{UserId: 103, Cost: &types.UsageCostAmounts{BudgetConsumedQuota: &zeroBudget, CostUSD: &zero, KnownCostUSD: &zero, CostStatus: "estimated"}},
			{UserId: 104, Cost: &types.UsageCostAmounts{CostStatus: "unavailable"}},
			{UserId: 105, Cost: &types.UsageCostAmounts{BudgetConsumedQuota: &preciseBudget, KnownCostUSD: &known, CostStatus: "partial"}},
		},
	}
	var buffer bytes.Buffer
	require.NoError(t, (&UsageExportService{}).WriteDepartmentUsageCSV(&buffer, result))
	records, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(buffer.String(), "\ufeff"))).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 6)
	assert.Equal(t, []string{"预算消耗额度", "成本"}, records[0][12:])
	assert.Equal(t, []string{"$1", "$12.345678"}, records[1][12:])
	assert.Equal(t, []string{"$18446744073709.55", ""}, records[2][12:])
	assert.Equal(t, []string{"$0", "$0.000000"}, records[3][12:])
	assert.Equal(t, []string{"", ""}, records[4][12:])
	assert.Equal(t, []string{"$18446744073709.54", ""}, records[5][12:])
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
		WindowStart: 1699999200,
		WindowEnd:   1700002800,
	})
	require.NoError(t, err)
	_, err = service.AggregateWindow(UsageAggregationWindow{
		TenantId:    0,
		WindowStart: 1700002800,
		WindowEnd:   1700006400,
	})
	require.NoError(t, err)

	publishUsageRankingTestFacts(t, db, 1699999200, 1700006400)

	deptId := 1
	detail, err := service.GetDepartmentDetail(UsageDetailQuery{
		TenantId: 0,
		DeptId:   &deptId,
		From:     1699999200,
		To:       1700006400,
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
	require.Equal(t, int64(1699999200), detail.Trend[0].WindowStart)
	require.Equal(t, int64(2), detail.Trend[0].RequestCount)
	require.Equal(t, int64(1700002800), detail.Trend[1].WindowStart)
	require.Equal(t, int64(1), detail.Trend[1].RequestCount)
	require.Equal(t, "/usage-logs/common", detail.RecentLogsLink.Path)
	require.Equal(t, "common", detail.RecentLogsLink.Section)
	require.Equal(t, "Engineering", detail.RecentLogsLink.DepartmentName)
	require.Equal(t, int64(1699999200), detail.RecentLogsLink.StartTimestamp)
	require.Equal(t, int64(1700006399), detail.RecentLogsLink.EndTimestamp)
	require.Equal(t, []string{"alice", "bob"}, detail.RecentLogsLink.Usernames)

	otherDeptId := 2
	otherDetail, err := service.GetDepartmentDetail(UsageDetailQuery{
		TenantId: 0,
		DeptId:   &otherDeptId,
		From:     1699999200,
		To:       1700006400,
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
		WindowStart: 1699999200,
		WindowEnd:   1700002800,
	})
	require.NoError(t, err)

	publishUsageRankingTestFacts(t, db, 1699999200, 1700002800)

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
		From:     1699999200,
		To:       1700002800,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), directDetail.RequestCount)
	assert.Equal(t, int64(1), directDetail.UserCount)
	assert.Equal(t, "direct", directDetail.Scope.MetricBasis)
	assert.Equal(t, int64(1), directDetail.Scope.ConsumingDepartmentCount)

	subtreeDetail, err := service.GetDepartmentDetail(UsageDetailQuery{
		TenantId:           0,
		DeptId:             &rootID,
		From:               1699999200,
		To:                 1700002800,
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
		From:     1699999200,
		To:       1700002800,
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
		From:               1699999200,
		To:                 1700002800,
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
		From:               1699999200,
		To:                 1700002800,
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
