package enterprise

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"os"
	"path/filepath"
	"strconv"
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
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func setupUsageReportServiceTest(t *testing.T, now time.Time, sender usageReportEmailSender) (*UsageReportService, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Log{}, &model.Option{}))
	require.NoError(t, entmodel.Migrate(db))
	oldLogDB := model.LOG_DB
	oldOptions := common.OptionMap
	model.LOG_DB = db
	common.OptionMap = map[string]string{}
	t.Cleanup(func() {
		model.LOG_DB = oldLogDB
		common.OptionMap = oldOptions
	})
	return NewUsageReportServiceForTest(db, func() time.Time { return now }, sender), db
}

func TestUsageReportServiceSaveConfigValidatesInput(t *testing.T) {
	service, _ := setupUsageReportServiceTest(t, time.Unix(1717117200, 0), nil)

	_, err := service.SaveConfig(UsageReportConfigInput{
		TenantId:  0,
		Receivers: []string{"bad-email"},
		Frequency: entmodel.UsageReportFrequencyDaily,
		RangeType: entmodel.UsageReportRangeLast7Days,
		Enabled:   boolPtr(true),
	})
	require.ErrorIs(t, err, ErrUsageReportInvalidEmail)

	_, err = service.SaveConfig(UsageReportConfigInput{
		TenantId:  0,
		Receivers: []string{"ops@example.com"},
		Frequency: "hourly",
		RangeType: entmodel.UsageReportRangeLast7Days,
		Enabled:   boolPtr(true),
	})
	require.ErrorIs(t, err, ErrUsageReportInvalidInput)
}

func TestUsageReportServiceSaveConfigAndGetConfig(t *testing.T) {
	now := time.Unix(1717117200, 0)
	service, _ := setupUsageReportServiceTest(t, now, nil)

	saved, err := service.SaveConfig(UsageReportConfigInput{
		TenantId:  0,
		Receivers: []string{"ops@example.com", "cto@example.com"},
		Frequency: entmodel.UsageReportFrequencyWeekly,
		RangeType: entmodel.UsageReportRangeLast30Days,
		Enabled:   boolPtr(true),
	})
	require.NoError(t, err)
	require.Equal(t, []string{"ops@example.com", "cto@example.com"}, saved.Receivers)
	require.Equal(t, entmodel.UsageReportFrequencyWeekly, saved.Frequency)
	require.Equal(t, entmodel.UsageReportRangeLast30Days, saved.RangeType)
	require.True(t, saved.NextRunAt > now.Unix())

	got, err := service.GetConfig(0, nil)
	require.NoError(t, err)
	require.Equal(t, saved.Receivers, got.Receivers)
	require.Equal(t, saved.Frequency, got.Frequency)
}

func TestUsageReportServiceSaveConfigKeepsIndependentDepartmentScopes(t *testing.T) {
	now := time.Unix(1717117200, 0)
	service, _ := setupUsageReportServiceTest(t, now, nil)

	departmentId := 9
	tenantSaved, err := service.SaveConfig(UsageReportConfigInput{
		TenantId:  0,
		Receivers: []string{"tenant@example.com"},
		Frequency: entmodel.UsageReportFrequencyDaily,
		RangeType: entmodel.UsageReportRangeLast7Days,
		Enabled:   boolPtr(true),
	})
	require.NoError(t, err)
	departmentSaved, err := service.SaveConfig(UsageReportConfigInput{
		TenantId:           0,
		DepartmentId:       &departmentId,
		IncludeDescendants: true,
		Receivers:          []string{"dept@example.com"},
		Frequency:          entmodel.UsageReportFrequencyMonthly,
		RangeType:          entmodel.UsageReportRangeLast30Days,
		Enabled:            boolPtr(true),
	})
	require.NoError(t, err)

	tenantGot, err := service.GetConfig(0, nil)
	require.NoError(t, err)
	departmentGot, err := service.GetConfig(0, &departmentId)
	require.NoError(t, err)
	require.Equal(t, tenantSaved.Id, tenantGot.Id)
	require.Equal(t, departmentSaved.Id, departmentGot.Id)
	require.Nil(t, tenantGot.DepartmentId)
	require.NotNil(t, departmentGot.DepartmentId)
	require.Equal(t, departmentId, *departmentGot.DepartmentId)
	require.Equal(t, []string{"tenant@example.com"}, tenantGot.Receivers)
	require.Equal(t, []string{"dept@example.com"}, departmentGot.Receivers)
	require.True(t, departmentGot.IncludeDescendants)
}

func TestUsageReportServiceSaveConfigPreservesPendingDueTimeForEnabledJobs(t *testing.T) {
	now := time.Unix(1717117200, 0)
	service, db := setupUsageReportServiceTest(t, now, nil)

	job := entmodel.UsageReportJob{
		TenantId:  0,
		Frequency: entmodel.UsageReportFrequencyDaily,
		RangeType: entmodel.UsageReportRangeLast7Days,
		Enabled:   true,
		Status:    entmodel.UsageReportStatusPending,
		NextRunAt: now.Unix() + 300,
	}
	require.NoError(t, job.SetReceivers([]string{"ops@example.com"}))
	require.NoError(t, job.SetLastSnapshot(nil))
	require.NoError(t, db.Create(&job).Error)

	saved, err := service.SaveConfig(UsageReportConfigInput{
		TenantId:  0,
		Receivers: []string{"ops@example.com", "cto@example.com"},
		Frequency: entmodel.UsageReportFrequencyDaily,
		RangeType: entmodel.UsageReportRangeLast30Days,
		Enabled:   boolPtr(true),
	})
	require.NoError(t, err)
	require.Equal(t, now.Unix()+300, saved.NextRunAt)
	require.Equal(t, []string{"ops@example.com", "cto@example.com"}, saved.Receivers)
	require.Equal(t, entmodel.UsageReportRangeLast30Days, saved.RangeType)
}

func boolPtr(value bool) *bool {
	return &value
}

func TestComputeUsageReportNextRunAtUsesFixedNineAMSchedule(t *testing.T) {
	mondayBeforeNine := time.Date(2026, 6, 1, 8, 30, 0, 0, time.Local)
	mondayAfterNine := time.Date(2026, 6, 1, 9, 30, 0, 0, time.Local)
	wednesday := time.Date(2026, 6, 3, 10, 0, 0, 0, time.Local)
	firstBeforeNine := time.Date(2026, 6, 1, 8, 30, 0, 0, time.Local)
	firstAfterNine := time.Date(2026, 6, 1, 9, 30, 0, 0, time.Local)

	require.Equal(t, time.Date(2026, 6, 1, 9, 0, 0, 0, time.Local).Unix(), computeUsageReportNextRunAt(entmodel.UsageReportFrequencyDaily, mondayBeforeNine.Unix()))
	require.Equal(t, time.Date(2026, 6, 2, 9, 0, 0, 0, time.Local).Unix(), computeUsageReportNextRunAt(entmodel.UsageReportFrequencyDaily, mondayAfterNine.Unix()))
	require.Equal(t, time.Date(2026, 6, 1, 9, 0, 0, 0, time.Local).Unix(), computeUsageReportNextRunAt(entmodel.UsageReportFrequencyWeekly, mondayBeforeNine.Unix()))
	require.Equal(t, time.Date(2026, 6, 8, 9, 0, 0, 0, time.Local).Unix(), computeUsageReportNextRunAt(entmodel.UsageReportFrequencyWeekly, mondayAfterNine.Unix()))
	require.Equal(t, time.Date(2026, 6, 8, 9, 0, 0, 0, time.Local).Unix(), computeUsageReportNextRunAt(entmodel.UsageReportFrequencyWeekly, wednesday.Unix()))
	require.Equal(t, time.Date(2026, 6, 1, 9, 0, 0, 0, time.Local).Unix(), computeUsageReportNextRunAt(entmodel.UsageReportFrequencyMonthly, firstBeforeNine.Unix()))
	require.Equal(t, time.Date(2026, 7, 1, 9, 0, 0, 0, time.Local).Unix(), computeUsageReportNextRunAt(entmodel.UsageReportFrequencyMonthly, firstAfterNine.Unix()))
}

func TestUsageReportWindowUsesCompletedPreviousDays(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	now := time.Date(2026, 9, 23, 9, 0, 0, 0, location)
	start, end, err := usageReportWindow(entmodel.UsageReportRangeToday, now.Unix())
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 9, 22, 0, 0, 0, 0, location).Unix(), start)
	require.Equal(t, time.Date(2026, 9, 23, 0, 0, 0, 0, location).Unix(), end)

	start, end, err = usageReportWindow(entmodel.UsageReportRangeLast7Days, now.Unix())
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 9, 16, 0, 0, 0, 0, location).Unix(), start)
	require.Equal(t, time.Date(2026, 9, 23, 0, 0, 0, 0, location).Unix(), end)

	start, end, err = usageReportWindow(entmodel.UsageReportRangeLast30Days, now.Unix())
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 8, 24, 0, 0, 0, 0, location).Unix(), start)
	require.Equal(t, time.Date(2026, 9, 23, 0, 0, 0, 0, location).Unix(), end)
}

func TestUsageReportEmailCopyUsesScopeNameAndReadableRange(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	windowStart := time.Date(2026, 9, 16, 0, 0, 0, 0, location).Unix()
	windowEnd := time.Date(2026, 9, 23, 0, 0, 0, 0, location).Unix()

	subject := buildUsageReportSubject("信息系统中心", entmodel.UsageReportRangeLast7Days, windowStart, windowEnd)
	require.Equal(t, "部门用量报告 信息系统中心 最近7天 (2026-09-16 ~ 2026-09-22)", subject)
	require.NotContains(t, subject, "last7d")

	departmentId := 14
	job := entmodel.UsageReportJob{
		DepartmentId:       &departmentId,
		IncludeDescendants: true,
		RangeType:          entmodel.UsageReportRangeLast7Days,
	}
	content := buildUsageReportEmailHTML(&job, windowStart, windowEnd, "部门用量-信息系统中心-20260916-20260922.csv", "信息系统中心")
	require.Contains(t, content, "范围：信息系统中心及其子组织")
	require.Contains(t, content, "报告范围：最近7天")
	require.NotContains(t, content, "组织 ID")
	require.NotContains(t, content, "last7d")
}

func TestBuildUsageReportSnapshotDetectsGrowth(t *testing.T) {
	deptID := 9
	current := []UsageDepartmentSummaryItem{
		{
			DeptId:       &deptID,
			DeptName:     "Engineering",
			RequestCount: 15,
			Quota:        500,
			UserCount:    3,
		},
	}
	previous := []UsageDepartmentSummaryItem{
		{
			DeptId:       &deptID,
			DeptName:     "Engineering",
			RequestCount: 5,
			Quota:        100,
			UserCount:    2,
		},
	}
	snapshot := buildUsageReportSnapshot(current, previous, 100, 200, 0, 100)
	require.NotNil(t, snapshot)
	require.Len(t, snapshot.TopDepartments, 1)
	require.Len(t, snapshot.GrowthDepartments, 1)
	require.InDelta(t, 2.0, snapshot.GrowthDepartments[0].RequestGrowthRate, 0.001)
	require.InDelta(t, 4.0, snapshot.GrowthDepartments[0].QuotaGrowthRate, 0.001)
}

func TestBuildUsageReportSnapshotSkipsGrowthWithoutPreviousWindowData(t *testing.T) {
	deptID := 9
	current := []UsageDepartmentSummaryItem{
		{
			DeptId:       &deptID,
			DeptName:     "Engineering",
			RequestCount: 15,
			Quota:        500,
			UserCount:    3,
		},
	}

	snapshot := buildUsageReportSnapshot(current, nil, 100, 200, 0, 100)
	require.NotNil(t, snapshot)
	require.Len(t, snapshot.TopDepartments, 1)
	require.Empty(t, snapshot.GrowthDepartments)
}

func TestRunDueReportsMarksSuccessAndFailureWithoutBlocking(t *testing.T) {
	now := time.Date(2026, 5, 29, 10, 0, 0, 0, time.Local)
	sent := 0
	service, db := setupUsageReportServiceTest(t, now, func(subject string, receiver string, content string, attachments []common.EmailAttachment) error {
		sent++
		require.Contains(t, receiver, "ops@example.com")
		require.Contains(t, content, "CSV 数据见附件")
		require.Len(t, attachments, 1)
		require.Contains(t, string(attachments[0].Content), "输入 Tokens")
		require.Contains(t, string(attachments[0].Content), "alice")
		return nil
	})

	job := entmodel.UsageReportJob{
		TenantId:  0,
		Frequency: entmodel.UsageReportFrequencyDaily,
		RangeType: entmodel.UsageReportRangeLast7Days,
		Enabled:   true,
		Status:    entmodel.UsageReportStatusPending,
		NextRunAt: now.Unix() - 1,
	}
	require.NoError(t, job.SetReceivers([]string{"ops@example.com"}))
	require.NoError(t, job.SetLastSnapshot(nil))
	require.NoError(t, db.Create(&job).Error)

	deptID := 1
	windowStart, windowEnd, err := usageReportWindow(entmodel.UsageReportRangeLast7Days, now.Unix())
	require.NoError(t, err)
	snapshot := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           &deptID,
		DeptName:         "Engineering",
		WindowStart:      windowStart,
		WindowEnd:        windowEnd,
		RequestCount:     12,
		PromptTokens:     120,
		CompletionTokens: 60,
		Quota:            300,
	}
	require.NoError(t, snapshot.SetModelDistribution(nil))
	require.NoError(t, snapshot.SetUserIds([]int{101, 102}))
	require.NoError(t, db.Create(&snapshot).Error)
	createUsageReportLogFixture(t, db, windowStart, 101, "alice", 300)
	publishUsageRankingTestFacts(t, db, windowStart, windowEnd)

	result, err := service.RunDueReports(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, result.Processed)
	require.Equal(t, 0, result.Failed)
	require.Equal(t, 1, sent)

	var saved entmodel.UsageReportJob
	require.NoError(t, db.First(&saved, job.Id).Error)
	require.Equal(t, entmodel.UsageReportStatusSuccess, saved.Status)
	require.NotZero(t, saved.LastSuccessAt)

	failingService, failingDB := setupUsageReportServiceTest(t, now, func(subject string, receiver string, content string, attachments []common.EmailAttachment) error {
		return errors.New("smtp down")
	})
	failingJob := entmodel.UsageReportJob{
		TenantId:  0,
		Frequency: entmodel.UsageReportFrequencyDaily,
		RangeType: entmodel.UsageReportRangeLast7Days,
		Enabled:   true,
		Status:    entmodel.UsageReportStatusPending,
		NextRunAt: now.Unix() - 1,
	}
	require.NoError(t, failingJob.SetReceivers([]string{"ops@example.com"}))
	require.NoError(t, failingJob.SetLastSnapshot(nil))
	require.NoError(t, failingDB.Create(&failingJob).Error)
	require.NoError(t, failingDB.Create(&snapshot).Error)
	createUsageReportLogFixture(t, failingDB, windowStart, 101, "alice", 300)
	publishUsageRankingTestFacts(t, failingDB, windowStart, windowEnd)

	failingResult, err := failingService.RunDueReports(context.Background())
	require.NoError(t, err)
	require.Equal(t, 0, failingResult.Processed)
	require.Equal(t, 1, failingResult.Failed)
	require.NoError(t, failingDB.First(&saved, failingJob.Id).Error)
	require.Equal(t, entmodel.UsageReportStatusFailed, saved.Status)
	require.Contains(t, saved.ErrorReason, "smtp down")
}

func TestUsageReportServiceSendNowUsesSavedConfigWithoutAdvancingSchedule(t *testing.T) {
	now := time.Date(2026, 9, 23, 10, 0, 0, 0, time.Local)
	nextRunAt := now.Add(12 * time.Hour).Unix()
	sent := 0
	service, db := setupUsageReportServiceTest(t, now, func(subject string, receiver string, content string, attachments []common.EmailAttachment) error {
		sent++
		require.Contains(t, subject, "部门用量报告")
		require.Equal(t, "ops@example.com", receiver)
		require.Contains(t, content, "CSV 数据见附件")
		require.Len(t, attachments, 1)
		require.Contains(t, string(attachments[0].Content), "manual_user")
		require.Contains(t, string(attachments[0].Content), "输入 Tokens")
		return nil
	})

	job := entmodel.UsageReportJob{
		TenantId:  0,
		Frequency: entmodel.UsageReportFrequencyWeekly,
		RangeType: entmodel.UsageReportRangeToday,
		Enabled:   false,
		Status:    entmodel.UsageReportStatusPending,
		NextRunAt: nextRunAt,
	}
	require.NoError(t, job.SetReceivers([]string{"ops@example.com"}))
	require.NoError(t, job.SetLastSnapshot(nil))
	require.NoError(t, db.Create(&job).Error)
	require.NoError(t, db.Model(&job).Update("enabled", false).Error)

	windowStart, windowEnd, err := usageReportWindow(entmodel.UsageReportRangeToday, now.Unix())
	require.NoError(t, err)
	createUsageReportLogFixture(t, db, windowStart, 101, "manual_user", 420)
	publishUsageRankingTestFacts(t, db, windowStart, windowEnd)

	result, err := service.SendNow(context.Background(), 0, nil)
	require.NoError(t, err)
	require.Equal(t, job.Id, result.Id)
	require.Equal(t, entmodel.UsageReportStatusSuccess, result.Status)
	require.Equal(t, windowStart, result.LastWindowStart)
	require.Equal(t, windowEnd, result.LastWindowEnd)
	require.Equal(t, nextRunAt, result.NextRunAt)
	require.Equal(t, 1, sent)

	var saved entmodel.UsageReportJob
	require.NoError(t, db.First(&saved, job.Id).Error)
	require.Equal(t, entmodel.UsageReportStatusSuccess, saved.Status)
	require.Equal(t, nextRunAt, saved.NextRunAt)
	require.False(t, saved.Enabled)
	require.Equal(t, int64(1), saved.RunCount)
	require.Zero(t, saved.FailureCount)
}

func TestUsageReportServiceSendNowRequiresSavedConfig(t *testing.T) {
	service, _ := setupUsageReportServiceTest(t, time.Date(2026, 9, 23, 10, 0, 0, 0, time.Local), nil)

	_, err := service.SendNow(context.Background(), 0, nil)
	require.ErrorIs(t, err, ErrUsageReportNotConfigured)
}

func TestUsageReportHourlyCostsDatabaseMatrix(t *testing.T) {
	for _, engine := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			var dialector gorm.Dialector
			switch engine {
			case "sqlite":
				dialector = sqlite.Open(filepath.Join(t.TempDir(), "report-costs.db"))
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
			mainType, logType := common.MainDatabaseType(), common.LogDatabaseType()
			oldDB, oldLogDB, oldUnit, oldOptions := model.DB, model.LOG_DB, common.QuotaPerUnit, common.OptionMap
			oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
			common.SetDatabaseTypes(common.DatabaseType(engine), common.DatabaseType(engine))
			common.QuotaPerUnit, common.OptionMap = 500_000, map[string]string{}
			operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
			t.Cleanup(func() {
				model.DB, model.LOG_DB, common.QuotaPerUnit, common.OptionMap = oldDB, oldLogDB, oldUnit, oldOptions
				operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
				common.SetDatabaseTypes(mainType, logType)
			})
			require.NoError(t, db.AutoMigrate(&model.User{}, &model.Option{}, &model.Log{}, &model.Task{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}, &model.SubscriptionCostResource{}, &model.SubscriptionCostPeriod{}, &model.ChannelCostPolicy{}))
			require.NoError(t, entmodel.AutoMigrate(db))
			tx := db.Begin()
			require.NoError(t, tx.Error)
			t.Cleanup(func() { require.NoError(t, tx.Rollback().Error) })
			model.DB, model.LOG_DB = tx, tx
			from, err := model.ParseCostDate("2026-11-01")
			require.NoError(t, err)
			to := from + 86400
			now := time.Unix(to+10*3600, 0)
			oldLocal := time.Local
			time.Local = time.UTC
			t.Cleanup(func() { time.Local = oldLocal })
			seedUsageTestDepartment(t, tx, 1, "Company")
			seedUsageTestDepartment(t, tx, 11, "Engineering")
			seedUsageTestDepartment(t, tx, 12, "Operations")
			require.NoError(t, tx.Model(&entmodel.Department{}).Where("id IN ?", []int{11, 12}).Update("parent_id", 1).Error)
			require.NoError(t, tx.Create(&[]model.User{{Id: 101, Username: "alice", AffCode: "alice"}, {Id: 102, Username: "bob", AffCode: "bob"}, {Id: 103, Username: "unknown", AffCode: "unknown"}}).Error)
			require.NoError(t, tx.Create(&[]entmodel.UserDepartment{{UserId: 101, DepartmentId: 11, Status: constant.EnterpriseMembershipStatusActive}, {UserId: 102, DepartmentId: 12, Status: constant.EnterpriseMembershipStatusActive}, {UserId: 103, DepartmentId: 11, Status: constant.EnterpriseMembershipStatusActive}}).Error)
			seedUsageCostFunding(t, tx)
			require.NoError(t, tx.Create(&model.UserSubscription{Id: 303, UserId: 103, SourceType: model.SubscriptionSourceTypeEnterprise, SourceAllocationId: 303}).Error)
			require.NoError(t, tx.Create(&entmodel.QuotaAllocation{Id: 303, DepartmentBudgetId: 11, DepartmentId: 11, TargetUserId: 103, WalletId: 303, BudgetTypeSnapshot: entmodel.DepartmentBudgetTypeBalance, BudgetScopeSnapshot: entmodel.DepartmentBudgetScopeDepartment}).Error)
			require.NoError(t, tx.Create(&[]model.SubscriptionCostResource{{ID: 1, Name: "Shared", IdentityFingerprint: "report-shared", Status: "active"}, {ID: 2, Name: "Unpriced", IdentityFingerprint: "report-unpriced", Status: "active"}}).Error)
			require.NoError(t, tx.Create(&model.SubscriptionCostPeriod{ResourceID: 1, PeriodStart: from, PeriodEnd: to, AmountUSDMicros: 10_000_000, RecordStatus: "active", PaymentStatus: "confirmed"}).Error)
			resource, unpriced := int64(1), int64(2)
			require.NoError(t, tx.Create(&[]model.ChannelCostPolicy{{ChannelID: 10, CostMode: model.CostModeSubscription, SubscriptionResourceID: &resource, EffectiveFrom: from, RecordStatus: "active"}, {ChannelID: 20, CostMode: model.CostModeSubscription, SubscriptionResourceID: &resource, EffectiveFrom: from, RecordStatus: "active"}, {ChannelID: 40, CostMode: model.CostModeSubscription, SubscriptionResourceID: &unpriced, EffectiveFrom: from, RecordStatus: "active"}}).Error)
			require.NoError(t, tx.Create(&[]model.Log{
				{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 60, Quota: 500_000, Other: `{"billing_source":"subscription","subscription_id":101}`},
				{UserId: 101, ChannelId: 30, Type: model.LogTypeConsume, CreatedAt: from + 120, Quota: 500_000, Other: `{"billing_source":"subscription","subscription_id":101}`},
				{UserId: 102, ChannelId: 20, Type: model.LogTypeConsume, CreatedAt: from + 180, Quota: 1_500_000, Other: `{"billing_source":"subscription","subscription_id":102}`},
				{UserId: 103, ChannelId: 40, Type: model.LogTypeConsume, CreatedAt: from + 240, Quota: 500_000, Other: `{"billing_source":"subscription","subscription_id":303}`},
			}).Error)
			publishUsageRankingTestFacts(t, tx, from, to)
			const callback = "test:report-never-reads-consumption-logs"
			guard := func(query *gorm.DB) {
				if query.Statement.Table == "logs" {
					query.AddError(errors.New("report must only read hourly facts"))
				}
			}
			require.NoError(t, tx.Callback().Query().Before("gorm:query").Register(callback, guard))
			require.NoError(t, tx.Callback().Row().Before("gorm:row").Register(callback, guard))
			t.Cleanup(func() {
				require.NoError(t, tx.Callback().Query().Remove(callback))
				require.NoError(t, tx.Callback().Row().Remove(callback))
			})
			sent := 0
			var wantCosts map[string]string
			var wantBudgetQuotas map[string]string
			service := NewUsageReportServiceForTest(tx, func() time.Time { return now }, func(subject string, _ string, content string, attachments []common.EmailAttachment) error {
				sent++
				assert.Contains(t, subject, "2026-11-01 ~ 2026-11-01")
				assert.Contains(t, content, "2026-11-01 ~ 2026-11-01")
				require.Len(t, attachments, 1)
				records, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(attachments[0].Content, []byte{0xef, 0xbb, 0xbf}))).ReadAll()
				require.NoError(t, err)
				require.NotEmpty(t, records)
				assert.Equal(t, "预算消耗额度", records[0][len(records[0])-2])
				assert.Equal(t, "成本", records[0][len(records[0])-1])
				costs := make(map[string]string)
				budgetQuotas := make(map[string]string)
				for _, row := range records[1:] {
					assert.Equal(t, "2026-11-01", row[2])
					assert.Equal(t, "2026-11-01", row[3])
					costs[row[4]] = row[len(row)-1]
					budgetQuotas[row[4]] = row[len(row)-2]
				}
				assert.Equal(t, wantCosts, costs, "reuse exact metered/subscription allocation and leave unknown costs blank")
				assert.Equal(t, wantBudgetQuotas, budgetQuotas, "scheduled and immediate report attachments retain budget consumption even when resource costs are unknown")
				return nil
			})
			for _, scope := range []struct {
				department   *int
				costs        map[string]string
				budgetQuotas map[string]string
			}{{costs: map[string]string{"101": "$3.500000", "102": "$7.500000", "103": ""}, budgetQuotas: map[string]string{"101": "$2", "102": "$3", "103": "$1"}}, {department: intPtr(11), costs: map[string]string{"101": "$3.500000", "103": ""}, budgetQuotas: map[string]string{"101": "$2", "103": "$1"}}} {
				wantCosts = scope.costs
				wantBudgetQuotas = scope.budgetQuotas
				job, err := service.SaveConfig(UsageReportConfigInput{DepartmentId: scope.department, IncludeDescendants: true, Receivers: []string{"test@example.invalid"}, Frequency: entmodel.UsageReportFrequencyDaily, RangeType: entmodel.UsageReportRangeToday, Enabled: boolPtr(true)})
				require.NoError(t, err)
				require.NoError(t, tx.Model(&entmodel.UsageReportJob{}).Where("id = ?", job.Id).Update("next_run_at", now.Unix()-1).Error)
				result, err := service.RunDueReports(context.Background())
				require.NoError(t, err)
				assert.Equal(t, UsageReportDispatchResult{Processed: 1}, result)
				var saved entmodel.UsageReportJob
				require.NoError(t, tx.First(&saved, job.Id).Error)
				manual, err := service.SendNow(context.Background(), 0, scope.department)
				require.NoError(t, err)
				assert.Equal(t, saved.NextRunAt, manual.NextRunAt)
			}
			assert.Equal(t, 4, sent)
			canceled, cancel := context.WithCancel(context.Background())
			cancel()
			_, err = service.SendNow(canceled, 0, nil)
			assert.ErrorIs(t, err, context.Canceled)
			assert.Equal(t, 4, sent, "canceled generation must not send mail")
			require.NoError(t, tx.Model(&model.Option{}).Where(map[string]any{"key": UsageAggregationWatermarkOptionKey(0)}).Update("value", strconv.FormatInt(from+3600, 10)).Error)
			_, err = service.SendNow(context.Background(), 0, nil)
			assert.ErrorIs(t, err, ErrHourlyUsageNotReady, "a complete-day report cannot silently export an incomplete watermark")
			require.NoError(t, tx.Model(&model.Option{}).Where(map[string]any{"key": UsageAggregationWatermarkOptionKey(0)}).Update("value", strconv.FormatInt(to, 10)).Error)
			require.NoError(t, tx.Model(&entmodel.CostFactWindow{}).Where("hour_start = ?", from).Update("state", "dirty").Error)
			_, err = service.SendNow(context.Background(), 0, nil)
			assert.ErrorIs(t, err, ErrHourlyUsageNotReady)
			require.NoError(t, tx.Model(&entmodel.UsageReportJob{}).Where("scope_key = ?", "tenant").Update("next_run_at", now.Unix()-1).Error)
			result, err := service.RunDueReports(context.Background())
			require.NoError(t, err)
			assert.Equal(t, UsageReportDispatchResult{Failed: 1}, result)
			assert.Equal(t, 4, sent, "incomplete facts must not send mail or fall back to logs")
		})
	}
}

func TestRunDueReportsContinuesAcrossJobsAndJoinsMultipleReceivers(t *testing.T) {
	now := time.Date(2026, 5, 29, 10, 0, 0, 0, time.Local)
	received := make([]string, 0, 2)
	service, db := setupUsageReportServiceTest(t, now, func(subject string, receiver string, content string, attachments []common.EmailAttachment) error {
		received = append(received, receiver)
		if receiver == "fail@example.com" {
			return errors.New("smtp down")
		}
		require.Equal(t, "ops@example.com;cto@example.com", receiver)
		require.Contains(t, subject, "部门用量报告")
		require.Contains(t, content, "CSV 数据见附件")
		require.Len(t, attachments, 1)
		return nil
	})

	successJob := entmodel.UsageReportJob{
		TenantId:  0,
		Frequency: entmodel.UsageReportFrequencyDaily,
		RangeType: entmodel.UsageReportRangeLast7Days,
		Enabled:   true,
		Status:    entmodel.UsageReportStatusPending,
		NextRunAt: now.Unix() - 1,
	}
	require.NoError(t, successJob.SetReceivers([]string{"ops@example.com", "cto@example.com"}))
	require.NoError(t, successJob.SetLastSnapshot(nil))
	require.NoError(t, db.Create(&successJob).Error)

	failureJob := entmodel.UsageReportJob{
		TenantId:  1,
		Frequency: entmodel.UsageReportFrequencyDaily,
		RangeType: entmodel.UsageReportRangeLast7Days,
		Enabled:   true,
		Status:    entmodel.UsageReportStatusPending,
		NextRunAt: now.Unix() - 1,
	}
	require.NoError(t, failureJob.SetReceivers([]string{"fail@example.com"}))
	require.NoError(t, failureJob.SetLastSnapshot(nil))
	require.NoError(t, db.Create(&failureJob).Error)

	windowStart, windowEnd, err := usageReportWindow(entmodel.UsageReportRangeLast7Days, now.Unix())
	require.NoError(t, err)
	for _, tenantID := range []int{0, 1} {
		deptID := tenantID + 1
		snapshot := entmodel.UsageSnapshot{
			TenantId:         tenantID,
			DeptId:           &deptID,
			DeptName:         "Engineering",
			WindowStart:      windowStart,
			WindowEnd:        windowEnd,
			RequestCount:     12,
			PromptTokens:     120,
			CompletionTokens: 60,
			Quota:            300,
		}
		require.NoError(t, snapshot.SetModelDistribution(nil))
		require.NoError(t, snapshot.SetUserIds([]int{101, 102}))
		require.NoError(t, db.Create(&snapshot).Error)
		createUsageReportLogFixture(t, db, windowStart, 101+tenantID, "user"+string(rune('a'+tenantID)), 300)
	}

	publishUsageRankingTestFacts(t, db, windowStart, windowEnd)
	require.NoError(t, NewUsageAggregationService(db).setWatermarkTx(db, 1, windowEnd))
	result, err := service.RunDueReports(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, result.Processed)
	require.Equal(t, 1, result.Failed)
	require.Equal(t, []string{"ops@example.com;cto@example.com", "fail@example.com"}, received)

	var savedSuccess entmodel.UsageReportJob
	require.NoError(t, db.First(&savedSuccess, successJob.Id).Error)
	require.Equal(t, entmodel.UsageReportStatusSuccess, savedSuccess.Status)
	require.Zero(t, savedSuccess.FailureCount)

	var savedFailure entmodel.UsageReportJob
	require.NoError(t, db.First(&savedFailure, failureJob.Id).Error)
	require.Equal(t, entmodel.UsageReportStatusFailed, savedFailure.Status)
	require.Equal(t, int64(1), savedFailure.FailureCount)
	require.Contains(t, savedFailure.ErrorReason, "smtp down")
}

func createUsageReportLogFixture(t *testing.T, db *gorm.DB, createdAt int64, userId int, username string, quota int) {
	t.Helper()
	require.NoError(t, db.Create(&model.User{
		Id:          userId,
		Username:    username,
		DisplayName: username,
		Password:    "password",
		AffCode:     username,
	}).Error)
	require.NoError(t, db.Create(&model.Log{
		UserId:           userId,
		Username:         username,
		Type:             model.LogTypeConsume,
		ModelName:        "gpt-4o",
		Quota:            quota,
		PromptTokens:     120,
		CompletionTokens: 60,
		CreatedAt:        createdAt + 60,
	}).Error)
}
