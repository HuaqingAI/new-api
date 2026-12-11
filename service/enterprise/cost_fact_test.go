package enterprise

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestCostFactSourceIdentitySurvivesCredentialRotation(t *testing.T) {
	t.Setenv("COST_FACT_SOURCE_STORE_ID", "")
	t.Setenv("SQL_DSN", "")
	for _, tc := range []struct {
		name, original, rotated, otherDatabase string
	}{
		{"mysql", "first:password@tcp(db.example:3306)/logs?parseTime=true", "second:changed@tcp(db.example:3306)/logs?parseTime=false", "second:changed@tcp(db.example:3306)/other"},
		{"postgres", "postgres://first:password@db.example:5432/logs?sslmode=disable", "postgresql://second:changed@db.example:5432/logs?sslmode=require", "postgres://second:changed@db.example:5432/other"},
		{"clickhouse", "clickhouse://first:password@db.example:9000/logs", "clickhouse://second:changed@db.example:9000/logs?password=changed", "clickhouse://second:changed@db.example:9000/other"},
		{"clickhouse database query overrides path", "clickhouse://first:password@db.example:9000/ignored?database=logs", "clickhouse://second:changed@db.example:9000/other-ignored?username=second&password=changed&database=logs", "clickhouse://second:changed@db.example:9000/ignored?database=other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LOG_SQL_DSN", tc.original)
			original := entmodel.CostFactSourceStoreID()
			t.Setenv("LOG_SQL_DSN", tc.rotated)
			assert.Equal(t, original, entmodel.CostFactSourceStoreID())
			t.Setenv("LOG_SQL_DSN", tc.otherDatabase)
			assert.NotEqual(t, original, entmodel.CostFactSourceStoreID())
		})
	}
	t.Run("sqlite uses actual absolute database path", func(t *testing.T) {
		t.Setenv("LOG_SQL_DSN", "local")
		t.Setenv("SQLITE_PATH", "unused-environment-path.db")
		previous := common.SQLitePath
		t.Cleanup(func() { common.SQLitePath = previous })
		common.SQLitePath = "cost-fact-source.db?cache=shared"
		original := entmodel.CostFactSourceStoreID()
		absolute, err := filepath.Abs("cost-fact-source.db")
		require.NoError(t, err)
		common.SQLitePath = absolute + "?journal_mode=WAL"
		assert.Equal(t, original, entmodel.CostFactSourceStoreID())
		common.SQLitePath = "file:" + filepath.ToSlash(absolute) + "?cache=shared"
		assert.Equal(t, original, entmodel.CostFactSourceStoreID())
		common.SQLitePath = absolute + ".other"
		assert.NotEqual(t, original, entmodel.CostFactSourceStoreID())
	})
	t.Run("explicit source identity takes precedence", func(t *testing.T) {
		t.Setenv("COST_FACT_SOURCE_STORE_ID", "stable-source")
		t.Setenv("LOG_SQL_DSN", "first:password@tcp(first:3306)/first")
		original := entmodel.CostFactSourceStoreID()
		t.Setenv("LOG_SQL_DSN", "second:changed@tcp(second:3306)/second")
		assert.Equal(t, original, entmodel.CostFactSourceStoreID())
	})
}

func TestCostFactsRejectRetainedTaskPayloadsBeforePublishingPartialWindow(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	// Two distinct large legacy IDs fit well below the source-row-count limit.
	// Their retained payloads and serialization workspace must still be bounded.
	identifier := strings.Repeat("t", 9<<20)
	require.NoError(t, db.Create(&[]model.Log{
		{Type: model.LogTypeConsume, UserId: 101, CreatedAt: from + 1, Other: `{"task_id":"` + identifier + `a"}`},
		{Type: model.LogTypeConsume, UserId: 101, CreatedAt: from + 2, Other: `{"task_id":"` + identifier + `b"}`},
	}).Error)
	require.NoError(t, db.Create(&entmodel.UsageScopeSnapshot{TenantId: 0, ScopeType: entmodel.UsageScopeTypeTenant, WindowStart: from, WindowEnd: from + 3600, RequestCount: 2}).Error)
	s := NewUsageAggregationService(db)
	build, err := s.buildCostFactWindow(context.Background(), entmodel.CostFactWindow{DatasetID: 1, HourStart: from, HourEnd: from + 3600, BuildingGeneration: "memory-budget"})
	require.ErrorIs(t, err, ErrUsageCostQueryLimit)
	assert.Empty(t, build.facts)
	assert.Empty(t, build.refs)
}

func TestCostFactsPreserveSourceMultiplicityAndMembershipSecondBoundaries(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	ctx := context.Background()
	require.NoError(t, db.Where("user_id = ?", 101).Delete(&entmodel.UserDepartment{}).Error)
	require.NoError(t, db.Create(&[]entmodel.UserDepartment{
		{UserId: 101, DepartmentId: 11, Status: constant.EnterpriseMembershipStatusActive, LeftAt: from + 1800},
		{UserId: 101, DepartmentId: 12, Status: constant.EnterpriseMembershipStatusActive, JoinedAt: from + 1800},
		{UserId: 101, DepartmentId: 12, Status: constant.EnterpriseMembershipStatusInactive, JoinedAt: from + 1800, ExternalSource: "other"},
	}).Error)
	logs := []model.Log{
		{UserId: 101, ChannelId: 7, Type: model.LogTypeConsume, CreatedAt: from + 1, Quota: math.MaxInt32},
		{UserId: 101, ChannelId: 7, Type: model.LogTypeConsume, CreatedAt: from + 1, Quota: math.MaxInt32},
		{UserId: 101, ChannelId: 7, Type: model.LogTypeConsume, CreatedAt: from + 1800, Quota: -1},
		{UserId: 101, ChannelId: 7, Type: model.LogTypeConsume, CreatedAt: from + 1801},
		{UserId: 101, ChannelId: 7, Type: model.LogTypeConsume, CreatedAt: from + 1900, Quota: 40, Other: `{"is_task":true,"task_id":"task"}`},
		{UserId: 101, ChannelId: 7, Type: model.LogTypeConsume, CreatedAt: from + 2000, Quota: 20, Other: `{"task_id":"task","actual_quota":null}`},
	}
	require.NoError(t, db.Create(&logs).Error)
	s := NewUsageAggregationService(db)
	_, err := s.AggregateWindow(UsageAggregationWindow{WindowStart: from, WindowEnd: from + 3600})
	require.NoError(t, err)
	dataset, err := s.EnsureCostFactDataset(ctx)
	require.NoError(t, err)
	require.NoError(t, db.Create(&entmodel.CostFactPlan{DatasetID: dataset.ID, Kind: "extension", State: "pending", From: from, To: from + 3600, TotalHours: 1, MaterializedFrom: from}).Error)
	window := entmodel.CostFactWindow{DatasetID: dataset.ID, HourStart: from, HourEnd: from + 3600, State: "pending"}
	require.NoError(t, db.Create(&window).Error)
	window, claimed, err := s.claimCostFactWindow(ctx, window, "", "runner")
	require.NoError(t, err)
	require.True(t, claimed)
	build, err := s.buildCostFactWindow(ctx, window)
	require.NoError(t, err)
	require.Len(t, build.facts, 3)
	assert.Equal(t, "6", build.requests.String())
	assert.Equal(t, "4294967353", build.quota.String())
	byStart := make(map[int64]entmodel.CostHourFact)
	for _, fact := range build.facts {
		byStart[fact.SegmentFrom] = fact
	}
	assert.Equal(t, "[11]", byStart[from].DirectDepartmentIDs)
	assert.Equal(t, "4294967294", byStart[from].NormalPositiveQuota)
	assert.Equal(t, "[11,12]", byStart[from+1800].DirectDepartmentIDs)
	assert.Equal(t, int64(1), byStart[from+1800].NormalNegativeCount)
	assert.Equal(t, "[12]", byStart[from+1801].DirectDepartmentIDs)
	assert.Equal(t, int64(1), byStart[from+1801].NormalCount)
	assert.Equal(t, int64(2), byStart[from+1801].TaskClassifiedCount)
	require.Len(t, build.refs, 1)
	assert.Equal(t, from+1900, build.refs[0].FirstCreatedAt)
	assert.Equal(t, int64(1), build.refs[0].InitialLogCount, "actual_quota:null exists and is not an initial reference")
	require.NoError(t, s.publishCostFactWindow(ctx, window, build))
	manifest, err := s.LoadCostFactManifest(from, from+3600)
	require.NoError(t, err)
	var count int
	require.NoError(t, s.LoadCostFactRows(manifest, func(fact entmodel.CostHourFact) error { count++; return nil }))
	assert.Equal(t, 3, count)
	refs, err := s.LoadCostFactTaskRefs(manifest)
	require.NoError(t, err)
	assert.Len(t, refs, 1)
}

func TestCostFactsRejectLostClaimAndFencePendingInvalidation(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	ctx := context.Background()
	s := NewUsageAggregationService(db)
	dataset, err := s.EnsureCostFactDataset(ctx)
	require.NoError(t, err)
	require.NoError(t, db.Create(&entmodel.CostFactPlan{DatasetID: dataset.ID, Kind: "extension", State: "pending", From: from, To: from + 3600, TotalHours: 1, MaterializedFrom: from}).Error)
	window := entmodel.CostFactWindow{DatasetID: dataset.ID, HourStart: from, HourEnd: from + 3600, State: "pending"}
	require.NoError(t, db.Create(&window).Error)
	old, claimed, err := s.claimCostFactWindow(ctx, window, "", "old")
	require.NoError(t, err)
	require.True(t, claimed)
	build, err := s.buildCostFactWindow(ctx, old)
	require.NoError(t, err)
	require.NoError(t, db.Model(&window).Update("claim_until", time.Now().Unix()-1).Error)
	require.NoError(t, db.First(&window, window.ID).Error)
	current, claimed, err := s.claimCostFactWindow(ctx, window, "", "new")
	require.NoError(t, err)
	require.True(t, claimed)
	assert.ErrorIs(t, s.publishCostFactWindow(ctx, old, build), model.ErrSystemTaskLockLost)
	assert.ErrorIs(t, s.skipCostFactWindow(ctx, old, ErrCostFactDataInvalid), model.ErrSystemTaskLockLost, "a replaced claimant cannot skip the new owner's hour")
	build, err = s.buildCostFactWindow(ctx, current)
	require.NoError(t, err)
	require.NoError(t, s.publishCostFactWindow(ctx, current, build))
	manifest, err := s.LoadCostFactManifest(from, from+3600)
	require.NoError(t, err)
	require.NoError(t, entmodel.InvalidateCostFactRange(db, from, from+3600, "membership_change", 101))
	assert.ErrorIs(t, s.VerifyCostFactManifest(manifest), ErrCostFactsNotReady, "intent fences reads before its hours are expanded")
}

func TestCostFactsRefusePublicationWhenSystemTaskLeaseHasExpired(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	ctx := context.Background()
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}))
	s := NewUsageAggregationService(db)
	dataset, err := s.EnsureCostFactDataset(ctx)
	require.NoError(t, err)
	window := entmodel.CostFactWindow{DatasetID: dataset.ID, HourStart: from, HourEnd: from + 3600, State: "pending"}
	require.NoError(t, db.Create(&window).Error)
	require.NoError(t, db.Create(&model.SystemTask{TaskID: "facts-lease", Type: "facts-test", Status: model.SystemTaskStatusRunning, LockedBy: "runner"}).Error)
	require.NoError(t, db.Create(&model.SystemTaskLock{Type: "facts-test", TaskID: "facts-lease", LockedBy: "runner", LockedUntil: time.Now().Unix() - 1}).Error)
	window, claimed, err := s.claimCostFactWindow(ctx, window, "facts-lease", "runner")
	require.NoError(t, err)
	require.True(t, claimed)
	build, err := s.buildCostFactWindow(ctx, window)
	require.NoError(t, err)
	assert.ErrorIs(t, s.publishCostFactWindow(ctx, window, build), model.ErrSystemTaskLockLost, "window lease alone does not authorize publication")
	assert.ErrorIs(t, s.skipCostFactWindow(ctx, window, ErrCostFactDataInvalid), model.ErrSystemTaskLockLost, "an expired system lease cannot permanently skip an hour")
	require.NoError(t, db.First(&window, window.ID).Error)
	assert.Empty(t, window.ActiveGeneration)
	assert.Equal(t, "building", window.State)
}

func TestCostFactsMembershipBulkChangesFenceOnlyAffectedHistory(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	s := NewUsageAggregationService(db)
	require.NoError(t, db.Create(&model.Log{Type: model.LogTypeConsume, CreatedAt: from + 1, Quota: 1}).Error)
	dataset, err := s.EnsureCostFactDataset(context.Background())
	require.NoError(t, err)
	require.NoError(t, db.Model(&entmodel.UserDepartment{}).Where("user_id = ?", 101).Update("left_at", from+1800).Error)
	var events []entmodel.CostFactSourceEvent
	require.NoError(t, db.Where("dataset_id = ? AND kind = ?", dataset.ID, "membership_change").Find(&events).Error)
	require.NotEmpty(t, events)
	for _, event := range events {
		assert.GreaterOrEqual(t, event.RangeFrom, dataset.BootstrapFrom, "unbounded old memberships must not enqueue all hours since 1970")
		assert.Equal(t, "intent", event.State)
	}
	before := len(events)
	require.NoError(t, db.Create(&entmodel.UserDepartment{UserId: 103, DepartmentId: 11, Status: constant.EnterpriseMembershipStatusActive, JoinedAt: time.Now().Unix()}).Error)
	var after int64
	require.NoError(t, db.Model(&entmodel.CostFactSourceEvent{}).Where("dataset_id = ? AND kind = ?", dataset.ID, "membership_change").Count(&after).Error)
	assert.Equal(t, int64(before), after, "joining now does not alter closed historical hours")
}

func TestCostFactsArchiveSurvivesSourceCleanupAndCollectsOnlyObsoleteGenerations(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	ctx := context.Background()
	require.NoError(t, db.Create(&model.Log{Type: model.LogTypeConsume, UserId: 101, ChannelId: 7, CreatedAt: from + 10, Quota: 100}).Error)
	s := NewUsageAggregationService(db)
	_, err := s.AggregateWindow(UsageAggregationWindow{WindowStart: from, WindowEnd: from + 3600})
	require.NoError(t, err)
	dataset, err := s.EnsureCostFactDataset(ctx)
	require.NoError(t, err)
	_, err = model.DeleteOldLogBatch(ctx, from+3600, 100)
	assert.ErrorIs(t, err, model.ErrCostFactSourceNotReady)
	window := entmodel.CostFactWindow{DatasetID: dataset.ID, HourStart: from, HourEnd: from + 3600, State: "pending"}
	require.NoError(t, db.Create(&window).Error)
	window, claimed, err := s.claimCostFactWindow(ctx, window, "", "runner")
	require.NoError(t, err)
	require.True(t, claimed)
	build, err := s.buildCostFactWindow(ctx, window)
	require.NoError(t, err)
	require.NoError(t, s.publishCostFactWindow(ctx, window, build))
	deleted, err := model.DeleteOldLogBatch(ctx, from+3600, 100)
	require.NoError(t, err)
	assert.Equal(t, int64(1), deleted)
	require.NoError(t, db.First(&window, window.ID).Error)
	assert.Equal(t, "source_archived", window.SourceStatus)
	require.NoError(t, db.Model(&window).Updates(map[string]any{"published_at": time.Now().Unix() - 1000, "last_audited_at": 0}).Error)
	obsolete := build.facts[0]
	obsolete.ID, obsolete.Generation, obsolete.CreatedAt = 0, "obsolete", time.Now().Unix()-1000
	require.NoError(t, db.Create(&obsolete).Error)
	require.NoError(t, s.collectCostFactGenerations(ctx, dataset.ID))
	manifest, err := s.LoadCostFactManifest(from, from+3600)
	require.NoError(t, err)
	var facts int
	require.NoError(t, s.LoadCostFactRows(manifest, func(fact entmodel.CostHourFact) error { facts++; return nil }))
	assert.Equal(t, 1, facts)
	var obsoleteCount int64
	require.NoError(t, db.Model(&entmodel.CostHourFact{}).Where("generation = ?", "obsolete").Count(&obsoleteCount).Error)
	assert.Zero(t, obsoleteCount)
	audited, err := s.auditCostFactWindows(ctx, dataset)
	require.NoError(t, err)
	assert.Zero(t, audited, "archived facts do not become source-missing when raw retention expires")
}

func TestCostFactsSkipBadHourContinueAndRequireExplicitRetry(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	ctx := context.Background()
	s := NewUsageAggregationService(db)
	end := from + 2*3600
	require.NoError(t, db.Create(&model.Option{Key: UsageAggregationWatermarkOptionKey(0), Value: fmt.Sprint(end)}).Error)
	dataset := entmodel.CostFactDataset{SourceStoreID: entmodel.CostFactSourceStoreID(), FactVersion: entmodel.CostFactVersion, State: "active", BootstrapFrom: from, BootstrapTo: end, LiveStart: time.Now().Unix() / 3600 * 3600, LivePlannedThrough: time.Now().Unix() / 3600 * 3600}
	require.NoError(t, db.Create(&dataset).Error)
	require.NoError(t, db.Create(&entmodel.CostFactPlan{DatasetID: dataset.ID, Kind: "bootstrap", State: "pending", From: from, To: end, TotalHours: 2, MaterializedFrom: end}).Error)
	// This missing hour has usage evidence but no remaining source logs.
	require.NoError(t, db.Create(&entmodel.UsageScopeSnapshot{TenantId: 0, ScopeType: entmodel.UsageScopeTypeTenant, WindowStart: from, WindowEnd: from + 3600, RequestCount: 1, Quota: 99}).Error)
	result, err := s.runCostFactsTask(ctx, nil, "test")
	require.NoError(t, err)
	assert.Equal(t, int64(1), result.Ready)
	assert.Equal(t, int64(1), result.Skipped)
	var skipped entmodel.CostFactWindow
	require.NoError(t, db.Where("dataset_id = ? AND hour_start = ?", dataset.ID, from).First(&skipped).Error)
	assert.Equal(t, "skipped", skipped.State)
	result, err = s.runCostFactsTask(ctx, nil, "test")
	require.NoError(t, err)
	assert.Zero(t, result.Processed, "ordinary scheduling never retries skipped hours")
	require.NoError(t, entmodel.InvalidateCostFactRange(db, from, from+3600, "source_change", 0))
	result, err = s.runCostFactsTask(ctx, nil, "test")
	require.NoError(t, err)
	assert.Zero(t, result.Processed, "a generic dirty notification does not undo an explicit skipped conclusion")
	require.NoError(t, db.Where("id = ?", skipped.ID).First(&skipped).Error)
	assert.Equal(t, int64(1), skipped.AttemptCount)
	assert.Equal(t, "skipped", skipped.State)
	assert.NotEmpty(t, skipped.SkipReasonCode)
}

func TestCostFactsOfflineSourceLeavesUnattemptedWindowsPending(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	s := NewUsageAggregationService(db)
	dataset := entmodel.CostFactDataset{SourceStoreID: entmodel.CostFactSourceStoreID(), FactVersion: entmodel.CostFactVersion, State: "active", BootstrapFrom: from, BootstrapTo: from + 7200, LiveStart: from + 7200}
	require.NoError(t, db.Create(&dataset).Error)
	require.NoError(t, createCostFactWindows(db, dataset.ID, from, from+7200))
	closedSource, err := gorm.Open(sqlite.Open(t.TempDir()+"/source.db"), &gorm.Config{})
	require.NoError(t, err)
	connection, err := closedSource.DB()
	require.NoError(t, err)
	require.NoError(t, connection.Close())
	s.logDB = closedSource
	_, err = s.runCostFactsTask(context.Background(), nil, "runner")
	require.Error(t, err)
	var pending int64
	require.NoError(t, db.Model(&entmodel.CostFactWindow{}).Where("dataset_id = ? AND state = ?", dataset.ID, "pending").Count(&pending).Error)
	assert.Equal(t, int64(2), pending)
}

func TestCostFactsAuditFindsChangedChannelWithEqualUsageTotals(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	ctx := context.Background()
	log := model.Log{Type: model.LogTypeConsume, UserId: 101, ChannelId: 7, CreatedAt: from + 10, Quota: 100}
	require.NoError(t, db.Create(&log).Error)
	s := NewUsageAggregationService(db)
	_, err := s.AggregateWindow(UsageAggregationWindow{WindowStart: from, WindowEnd: from + 3600})
	require.NoError(t, err)
	dataset, err := s.EnsureCostFactDataset(ctx)
	require.NoError(t, err)
	window := entmodel.CostFactWindow{DatasetID: dataset.ID, HourStart: from, HourEnd: from + 3600, State: "pending"}
	require.NoError(t, db.Create(&window).Error)
	window, claimed, err := s.claimCostFactWindow(ctx, window, "", "runner")
	require.NoError(t, err)
	require.True(t, claimed)
	build, err := s.buildCostFactWindow(ctx, window)
	require.NoError(t, err)
	require.NoError(t, s.publishCostFactWindow(ctx, window, build))
	require.NoError(t, db.Model(&window).Update("last_audited_at", 0).Error)
	require.NoError(t, db.Model(&model.Log{}).Where("id = ?", log.Id).Update("channel_id", 99).Error)
	audited, err := s.auditCostFactWindows(ctx, dataset)
	require.NoError(t, err)
	assert.Equal(t, int64(1), audited)
	require.NoError(t, db.First(&window, window.ID).Error)
	assert.Equal(t, "dirty", window.State)
	assert.Greater(t, window.DirtySeq, window.ProcessedSeq)
}

func TestCostFactsPausedHistoryStopsPollingWhileLiveKeepsRunning(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	to := from + 86400
	require.NoError(t, db.Create(&model.Option{Key: UsageAggregationWatermarkOptionKey(0), Value: fmt.Sprint(to + 86400)}).Error)
	dataset := entmodel.CostFactDataset{SourceStoreID: entmodel.CostFactSourceStoreID(), FactVersion: entmodel.CostFactVersion, State: "active", BootstrapFrom: from, BootstrapTo: to, LiveStart: to, LivePlannedThrough: to, PauseHistory: true}
	require.NoError(t, db.Create(&dataset).Error)
	require.NoError(t, db.Create(&entmodel.CostFactPlan{DatasetID: dataset.ID, Kind: "bootstrap", State: "pending", From: from, To: to, TotalHours: 24, MaterializedFrom: to}).Error)
	s := NewUsageAggregationService(db)
	history, err := s.GetUsageCostCoverage(UsageDepartmentRankingQuery{From: from, To: to})
	require.NoError(t, err)
	assert.Equal(t, "paused", history.SchedulerState)
	assert.Nil(t, history.RetryAfterSeconds)
	assert.Equal(t, int64(24), history.PendingHours)
	live, err := s.GetUsageCostCoverage(UsageDepartmentRankingQuery{From: to, To: to + 86400})
	require.NoError(t, err)
	assert.Equal(t, "running", live.SchedulerState)
	require.NotNil(t, live.RetryAfterSeconds)
	assert.Equal(t, 8, *live.RetryAfterSeconds)
}

func TestCostFactsHistoricalLaneProgressesWhileLiveBacklogRemains(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	ctx := context.Background()
	liveStart := from + 2*3600
	end := liveStart + 40*3600
	require.NoError(t, db.Create(&model.Option{Key: UsageAggregationWatermarkOptionKey(0), Value: fmt.Sprint(end)}).Error)
	closed := time.Now().Unix() / 3600 * 3600
	dataset := entmodel.CostFactDataset{SourceStoreID: entmodel.CostFactSourceStoreID(), FactVersion: entmodel.CostFactVersion, State: "active", BootstrapFrom: from, BootstrapTo: liveStart, LiveStart: liveStart, LivePlannedThrough: closed}
	require.NoError(t, db.Create(&dataset).Error)
	require.NoError(t, db.Create(&entmodel.CostFactPlan{DatasetID: dataset.ID, Kind: "bootstrap", State: "pending", From: from, To: liveStart, TotalHours: 2, MaterializedFrom: liveStart}).Error)
	require.NoError(t, createCostFactWindows(db, dataset.ID, from, end))
	s := NewUsageAggregationService(db)
	result, err := s.runCostFactsTask(ctx, nil, "runner")
	require.NoError(t, err)
	assert.Equal(t, int64(24), result.Ready)
	var historyReady, livePending int64
	require.NoError(t, db.Model(&entmodel.CostFactWindow{}).Where("dataset_id = ? AND hour_start < ? AND state = ?", dataset.ID, liveStart, "ready").Count(&historyReady).Error)
	require.NoError(t, db.Model(&entmodel.CostFactWindow{}).Where("dataset_id = ? AND hour_start >= ? AND state = ?", dataset.ID, liveStart, "pending").Count(&livePending).Error)
	assert.Equal(t, int64(2), historyReady, "historical hours receive their own work slots despite a larger live backlog")
	assert.Equal(t, int64(18), livePending)
}

func buildUsageCostTestFacts(t *testing.T, s *UsageAggregationService, from, to int64) []entmodel.CostHourFact {
	t.Helper()
	ctx := context.Background()
	dataset, err := s.EnsureCostFactDataset(ctx)
	require.NoError(t, err)
	var facts []entmodel.CostHourFact
	for hour := from; hour < to; hour += 3600 {
		window := entmodel.CostFactWindow{DatasetID: dataset.ID, HourStart: hour, HourEnd: hour + 3600, State: "pending"}
		require.NoError(t, s.db.Create(&window).Error)
		window, claimed, err := s.claimCostFactWindow(ctx, window, "", "funding-test")
		require.NoError(t, err)
		require.True(t, claimed)
		build, err := s.buildCostFactWindow(ctx, window)
		require.NoError(t, err)
		facts = append(facts, build.facts...)
		require.NoError(t, s.publishCostFactWindow(ctx, window, build))
	}
	return facts
}

func TestCostFundingOwnersPreserveUnattributedResourceDenominator(t *testing.T) {
	for _, mode := range []string{model.CostModeSubscription, model.CostModeMetered} {
		t.Run(mode, func(t *testing.T) {
			db, from := newUsageCostTestDB(t)
			to := from + 86400
			oldUnit := common.QuotaPerUnit
			common.QuotaPerUnit = 500_000
			t.Cleanup(func() { common.QuotaPerUnit = oldUnit })
			require.NoError(t, db.Create(&entmodel.UserDepartment{UserId: 101, DepartmentId: 12, Status: constant.EnterpriseMembershipStatusActive}).Error)
			require.NoError(t, db.Create(&[]model.UserSubscription{
				{Id: 301, UserId: 101, SourceType: model.SubscriptionSourceTypeEnterprise, SourceAllocationId: 301},
				{Id: 401, UserId: 101, SourceType: model.SubscriptionSourceTypeOrder},
				{Id: 501, UserId: 101, SourceType: model.SubscriptionSourceTypeEnterprise, SourceAllocationId: 999},
			}).Error)
			require.NoError(t, db.Create(&entmodel.QuotaAllocation{Id: 301, DepartmentBudgetId: 30, DepartmentId: 12, TargetUserId: 101, WalletId: 301, BudgetTypeSnapshot: entmodel.DepartmentBudgetTypeBalance, BudgetScopeSnapshot: entmodel.DepartmentBudgetScopePublic}).Error)
			// The legacy enterprise source name must preserve its allocation link.
			require.NoError(t, db.Model(&model.UserSubscription{}).Where("id = ?", 201).Update("source_type", model.SubscriptionSourceTypeEnterpriseV0).Error)
			if mode == model.CostModeSubscription {
				resourceID := int64(1)
				require.NoError(t, db.Create(&model.SubscriptionCostResource{ID: resourceID, Name: "Shared funding", IdentityFingerprint: "funding-denominator", Status: "active"}).Error)
				require.NoError(t, db.Create(&model.SubscriptionCostPeriod{ResourceID: resourceID, PeriodStart: from, PeriodEnd: to, AmountUSDMicros: 10_000_000, PaymentStatus: "confirmed", RecordStatus: "active"}).Error)
				require.NoError(t, db.Create(&model.ChannelCostPolicy{ChannelID: 10, CostMode: mode, SubscriptionResourceID: &resourceID, EffectiveFrom: from, RecordStatus: "active"}).Error)
			}
			logs := []model.Log{
				{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 10, Quota: 10_000_000, Other: `{"billing_source":"subscription","subscription_id":101}`},
				{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 20, Quota: 15_000_000, Other: `{"billing_source":"subscription","subscription_id":201}`},
				{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 30, Quota: 5_000_000, Other: `{"billing_source":"subscription","subscription_id":301}`},
				{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 40, Quota: 5_000_000, Other: `{"billing_source":"wallet"}`},
				{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 50, Quota: 5_000_000, Other: `{"billing_source":"subscription","subscription_id":401}`},
				{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 60, Quota: 5_000_000, Other: `{}`},
				{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 70, Quota: 5_000_000, Other: `{"billing_source":"subscription","subscription_id":501}`},
			}
			require.NoError(t, db.Create(&logs).Error)
			s := NewUsageAggregationService(db)
			for hour := from; hour < to; hour += 3600 {
				_, err := s.AggregateWindow(UsageAggregationWindow{WindowStart: hour, WindowEnd: hour + 3600})
				require.NoError(t, err)
			}
			facts := buildUsageCostTestFacts(t, s, from, to)
			require.Len(t, facts, len(logs), "different funding sources for one user/channel/hour cannot share a fact bucket")
			parent := 1
			query := UsageDepartmentRankingQuery{From: from, To: to, ParentId: &parent}
			usage, err := s.GetDepartmentRanking(query)
			require.NoError(t, err)
			for _, hourly := range []bool{false, true} {
				var report UsageDepartmentRankingResult
				if hourly {
					report, err = s.GetDepartmentRankingWithCostFacts(query, 999, true, "")
				} else {
					report, err = s.GetDepartmentRankingWithCost(query, 999, true, "")
				}
				require.NoError(t, err)
				byID := make(map[int]UsageDepartmentRankingItem)
				for _, item := range report.Items {
					byID[item.DeptId] = item
				}
				want := map[int]string{11: "2.000000", 12: "4.000000"}
				if mode == model.CostModeMetered {
					want = map[int]string{11: "20.000000", 12: "40.000000"}
				}
				for _, original := range usage.Items {
					item := byID[original.DeptId]
					require.NotNil(t, item.Cost.CostUSD, "hourly=%t department=%d", hourly, item.DeptId)
					assert.Equal(t, want[item.DeptId], *item.Cost.CostUSD, "hourly=%t department=%d", hourly, item.DeptId)
					require.NotNil(t, item.Cost.BudgetConsumedQuota)
					assert.Equal(t, map[int]string{11: "10000000", 12: "20000000"}[item.DeptId], *item.Cost.BudgetConsumedQuota)
					assert.Equal(t, original.Quota, item.Quota)
					assert.Equal(t, original.RequestCount, item.RequestCount)
					assert.Equal(t, int64(50_000_000), item.Quota, "membership usage remains independent of funding ownership")
					assert.Equal(t, int64(7), item.RequestCount)
				}
				if mode == model.CostModeSubscription {
					require.NotNil(t, report.CostContext.UnassignedCostUSD)
					assert.Equal(t, "4.000000", *report.CostContext.UnassignedCostUSD, "free, personal and unresolved weights do not increase department shares")
					assert.Equal(t, "10.000000", *report.CostContext.AccruedSubscriptionCostUSD)
					assert.Equal(t, "0.000000", *report.CostContext.IdleCostUSD)
				}
				rootQuery := query
				rootQuery.ParentId = nil
				var root UsageDepartmentRankingResult
				if hourly {
					root, err = s.GetDepartmentRankingWithCostFacts(rootQuery, 999, true, report.CostContext.ID)
				} else {
					root, err = s.GetDepartmentRankingWithCost(rootQuery, 999, true, report.CostContext.ID)
				}
				require.NoError(t, err)
				require.Len(t, root.Items, 1)
				require.NotNil(t, root.Items[0].Cost.BudgetConsumedQuota)
				assert.Equal(t, "30000000", *root.Items[0].Cost.BudgetConsumedQuota, "ancestor budget consumption counts each grant once")
			}
			var historical model.Log
			require.NoError(t, db.First(&historical, logs[5].Id).Error)
			assert.Equal(t, `{}`, historical.Other, "historical source recovery must not rewrite consumption logs")
			if mode == model.CostModeMetered {
				for _, corruption := range []map[string]any{
					{"attribution_status": CostFundingUnknown, "tenant_id": 0, "billing_source": "subscription"},
					{"attribution_status": CostFundingKnown, "tenant_id": 9, "billing_source": "subscription"},
					{"attribution_status": CostFundingKnown, "tenant_id": 0, "billing_source": "wallet"},
				} {
					require.NoError(t, db.Model(&entmodel.CostHourFact{}).Where("subscription_id = ?", 101).Updates(corruption).Error)
					report, err := s.GetDepartmentRankingWithCostFacts(query, 999, true, "")
					require.NoError(t, err)
					for _, item := range report.Items {
						if item.DeptId == 11 {
							require.NotNil(t, item.Cost.CostUSD)
							assert.Equal(t, "0.000000", *item.Cost.CostUSD, "invalid published funding cannot charge a department")
							require.NotNil(t, item.Cost.BudgetConsumedQuota)
							assert.Equal(t, "0", *item.Cost.BudgetConsumedQuota)
							assert.Equal(t, int64(50_000_000), item.Quota)
						}
					}
				}
			}
		})
	}
}

func TestCostFundingTaskPrivateDataBackfillsOriginalMonth(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(fmt.Sprintf("cross_hour_conflict_%t", conflict), func(t *testing.T) {
			db, _ := newUsageCostTestDB(t)
			from, err := model.ParseCostDate("2026-10-31")
			require.NoError(t, err)
			to := from + 86400
			oldUnit := common.QuotaPerUnit
			common.QuotaPerUnit = 500_000
			t.Cleanup(func() { common.QuotaPerUnit = oldUnit })
			require.NoError(t, db.Create(&entmodel.UserDepartment{UserId: 101, DepartmentId: 12, Status: constant.EnterpriseMembershipStatusActive}).Error)
			task := model.Task{TaskID: "funding-cross-month", UserId: 101, ChannelId: 10, Quota: 500_000, Status: model.TaskStatusSubmitted, SubmitTime: from + 60, PrivateData: model.TaskPrivateData{BillingSource: "subscription", SubscriptionId: 201}}
			require.NoError(t, db.Create(&task).Error)
			require.NoError(t, db.Create(&[]model.Log{
				{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 60, Quota: 500_000, Other: `{"is_task":true,"task_id":"funding-cross-month"}`},
				{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: to + 120, Quota: 500_000, Other: `{"is_task":true,"task_id":"funding-cross-month","actual_quota":1000000}`},
			}).Error)
			if conflict {
				require.NoError(t, db.Create(&model.Log{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 3660, Quota: 250_000, Other: `{"is_task":true,"task_id":"funding-cross-month","billing_source":"subscription","subscription_id":101}`}).Error)
			}
			s := NewUsageAggregationService(db)
			for hour := from; hour < to+86400; hour += 3600 {
				_, err := s.AggregateWindow(UsageAggregationWindow{WindowStart: hour, WindowEnd: hour + 3600})
				require.NoError(t, err)
			}
			buildUsageCostTestFacts(t, s, from, to+86400)
			parent := 1
			query := UsageDepartmentRankingQuery{From: from, To: to, ParentId: &parent}
			before, err := s.GetDepartmentRankingWithCostFacts(query, 999, true, "")
			require.NoError(t, err)
			for _, item := range before.Items {
				require.NotNil(t, item.Cost.CostUSD)
				assert.Equal(t, "0.000000", *item.Cost.CostUSD)
				require.NotNil(t, item.Cost.BudgetConsumedQuota)
				assert.Equal(t, "0", *item.Cost.BudgetConsumedQuota, "pending task reservations are not budget consumption")
			}
			require.NoError(t, db.Model(&task).Updates(map[string]any{"status": model.TaskStatusSuccess, "finish_time": to + 120, "quota": 1_000_000}).Error)
			for _, hourly := range []bool{false, true} {
				var report UsageDepartmentRankingResult
				if hourly {
					report, err = s.GetDepartmentRankingWithCostFacts(query, 999, true, "")
				} else {
					report, err = s.GetDepartmentRankingWithCost(query, 999, true, "")
				}
				require.NoError(t, err)
				for _, item := range report.Items {
					require.NotNil(t, item.Cost.CostUSD)
					want := "0.000000"
					if item.DeptId == 12 && !conflict {
						want = "2.000000"
					}
					assert.Equal(t, want, *item.Cost.CostUSD, "hourly=%t department=%d", hourly, item.DeptId)
					require.NotNil(t, item.Cost.BudgetConsumedQuota)
					wantBudgetQuota := "0"
					if item.DeptId == 12 && !conflict {
						wantBudgetQuota = "1000000"
					}
					assert.Equal(t, wantBudgetQuota, *item.Cost.BudgetConsumedQuota, "final task quota is counted once in its funding department")
					wantQuota := int64(500_000)
					if conflict {
						wantQuota += 250_000
					}
					assert.Equal(t, wantQuota, item.Quota, "task final cost does not rewrite submitted usage")
				}
			}
			next, err := s.GetDepartmentRankingWithCostFacts(UsageDepartmentRankingQuery{From: to, To: to + 86400, ParentId: &parent}, 999, true, "")
			require.NoError(t, err)
			for _, item := range next.Items {
				require.NotNil(t, item.Cost.CostUSD)
				assert.Equal(t, "0.000000", *item.Cost.CostUSD, "settlement adjustment cannot duplicate the original task cost")
				require.NotNil(t, item.Cost.BudgetConsumedQuota)
				assert.Equal(t, "0", *item.Cost.BudgetConsumedQuota)
			}
		})
	}
}

func TestBudgetConsumptionPreservesKnownQuotaAndRejectsIncompleteSources(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	to := from + 86400
	require.NoError(t, db.Create(&model.Log{UserId: 101, ChannelId: 10, Type: model.LogTypeConsume, CreatedAt: from + 10, Quota: 123, Other: `{"billing_source":"subscription","subscription_id":101}`}).Error)
	service := NewUsageAggregationService(db)
	for hour := from; hour < to; hour += 3600 {
		_, err := service.AggregateWindow(UsageAggregationWindow{WindowStart: hour, WindowEnd: hour + 3600})
		require.NoError(t, err)
	}
	buildUsageCostTestFacts(t, service, from, to)
	resourceID := int64(1)
	require.NoError(t, db.Create(&model.SubscriptionCostResource{ID: resourceID, Name: "Unpriced resource", IdentityFingerprint: "budget-consumption", Status: "active"}).Error)
	require.NoError(t, db.Create(&model.ChannelCostPolicy{ChannelID: 10, CostMode: model.CostModeSubscription, SubscriptionResourceID: &resourceID, EffectiveFrom: from, RecordStatus: "active"}).Error)
	query := UsageDepartmentRankingQuery{From: from, To: to}
	report, err := service.GetDepartmentRankingWithCostFacts(query, 999, true, "")
	require.NoError(t, err)
	require.Len(t, report.Items, 1)
	cost := report.Items[0].Cost
	assert.Nil(t, cost.CostUSD)
	assert.Contains(t, cost.CostReasonCodes, "SUBSCRIPTION_PERIOD_MISSING")
	require.NotNil(t, cost.BudgetConsumedQuota)
	assert.Equal(t, "123", *cost.BudgetConsumedQuota, "a missing price does not erase known budget consumption")

	var stored entmodel.UsageCostQueryContext
	require.NoError(t, db.Where("id = ?", report.CostContext.ID).First(&stored).Error)
	var old usageCostSnapshot
	require.NoError(t, common.UnmarshalJsonStr(stored.Data, &old))
	old.Context.AlgorithmVersion = "daily-resource-quota-v3"
	old.Items[0].Cost.BudgetConsumedQuota = nil
	data, err := common.Marshal(old)
	require.NoError(t, err)
	require.NoError(t, db.Model(&stored).Update("data", string(data)).Error)
	_, err = service.GetDepartmentRankingWithCostFacts(query, 999, true, report.CostContext.ID)
	assert.ErrorIs(t, err, ErrUsageCostContextExpired, "old snapshots cannot silently omit budget consumption")

	require.NoError(t, db.Model(&entmodel.UsageScopeSnapshot{}).Where("tenant_id = ? AND scope_type = ?", 0, entmodel.UsageScopeTypeTenant).UpdateColumn("request_count", gorm.Expr("request_count + 1")).Error)
	report, err = service.GetDepartmentRankingWithCostFacts(query, 999, true, "")
	require.NoError(t, err)
	require.Len(t, report.Items, 1)
	assert.Nil(t, report.Items[0].Cost.BudgetConsumedQuota, "incomplete consumption data is not a known zero")
	assert.Contains(t, report.Items[0].Cost.CostReasonCodes, "SOURCE_LOGS_INCOMPLETE")
}

func TestCostFactsNeverReadLegacyDatasetAsFundingFacts(t *testing.T) {
	db, from := newUsageCostTestDB(t)
	s := NewUsageAggregationService(db)
	require.NoError(t, db.Create(&model.Option{Key: UsageAggregationWatermarkOptionKey(0), Value: fmt.Sprint(from + 86400)}).Error)
	legacy := entmodel.CostFactDataset{SourceStoreID: entmodel.CostFactSourceStoreID(), FactVersion: "hourly-facts-v1", State: "active", BootstrapFrom: from, BootstrapTo: from + 86400, LiveStart: from + 86400}
	require.NoError(t, db.Create(&legacy).Error)
	require.NoError(t, db.Create(&entmodel.CostFactWindow{DatasetID: legacy.ID, HourStart: from, HourEnd: from + 3600, State: "ready", ActiveGeneration: "legacy"}).Error)
	coverage, err := s.GetUsageCostCoverage(UsageDepartmentRankingQuery{From: from, To: from + 86400})
	require.NoError(t, err)
	assert.Equal(t, int64(0), coverage.ReadyHours)
	assert.Equal(t, int64(24), coverage.PendingHours)
	assert.Equal(t, "building", coverage.State)
	_, err = s.LoadCostFactManifest(from, from+3600)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	current, err := s.EnsureCostFactDataset(context.Background())
	require.NoError(t, err)
	assert.NotEqual(t, legacy.ID, current.ID)
	assert.NotEqual(t, legacy.FactVersion, current.FactVersion)
	require.NoError(t, db.Model(&current).Update("paused", true).Error)
	result, err := s.runCostFactsTask(context.Background(), nil, "preserve-legacy-test")
	require.NoError(t, err)
	assert.True(t, result.Paused)
	var legacyWindows int64
	require.NoError(t, db.Model(&entmodel.CostFactWindow{}).Where("dataset_id = ?", legacy.ID).Count(&legacyWindows).Error)
	assert.Equal(t, int64(1), legacyWindows, "v2 background maintenance must not delete legacy windows")
}

func TestCostFundingEvidenceDoesNotGuessThroughConflicts(t *testing.T) {
	for _, tc := range []struct {
		name, other, requestID, status string
		taskSubscriptions              []int
		preconsumeUser                 int
		owner                          int
		crossTenant                    bool
		inactive                       bool
	}{
		{name: "temporary preconsume cannot establish permanent attribution", other: `{}`, requestID: "historical-request", preconsumeUser: 101, status: CostFundingUnknown},
		{name: "log and task disagree", other: `{"billing_source":"subscription","subscription_id":101,"task_id":"evidence-task"}`, taskSubscriptions: []int{201}, status: CostFundingConflict},
		{name: "duplicate task tuple is ambiguous", other: `{"task_id":"evidence-task"}`, taskSubscriptions: []int{201, 201}, status: CostFundingConflict},
		{name: "task provenance recovers source", other: `{"task_id":"evidence-task"}`, taskSubscriptions: []int{201}, status: CostFundingKnown, owner: 12},
		{name: "fractional subscription cannot select a grant", other: `{"billing_source":"subscription","subscription_id":101.5}`, status: CostFundingConflict},
		{name: "string subscription cannot select a grant", other: `{"billing_source":"subscription","subscription_id":"101"}`, status: CostFundingConflict},
		{name: "wallet with subscription conflicts", other: `{"billing_source":"wallet","subscription_id":101}`, status: CostFundingConflict},
		{name: "inactive historical grant department remains valid", other: `{"billing_source":"subscription","subscription_id":101}`, inactive: true, status: CostFundingKnown, owner: 11},
		{name: "allocation cannot name another tenant department", other: `{"billing_source":"subscription","subscription_id":101}`, crossTenant: true, status: CostFundingConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, _ := newUsageCostTestDB(t)
			if tc.inactive {
				require.NoError(t, db.Model(&entmodel.Department{}).Where("id = ?", 11).Update("status", constant.DepartmentStatusDisabled).Error)
			}
			if tc.crossTenant {
				require.NoError(t, db.Model(&entmodel.QuotaAllocation{}).Where("id = ?", 101).Update("tenant_id", 9).Error)
			}
			for _, subscriptionID := range tc.taskSubscriptions {
				require.NoError(t, db.Create(&model.Task{TaskID: "evidence-task", UserId: 101, ChannelId: 10, PrivateData: model.TaskPrivateData{BillingSource: "subscription", SubscriptionId: subscriptionID}}).Error)
			}
			if tc.preconsumeUser > 0 {
				require.NoError(t, db.Create(&model.SubscriptionPreConsumeRecord{RequestId: tc.requestID, UserId: tc.preconsumeUser, UserSubscriptionId: 201, Status: "consumed"}).Error)
			}
			resolved, err := ResolveCostFundingBatch(context.Background(), db, []model.Log{{UserId: 101, ChannelId: 10, Other: tc.other, RequestId: tc.requestID}})
			require.NoError(t, err)
			require.Len(t, resolved, 1)
			assert.Equal(t, tc.status, resolved[0].AttributionStatus)
			assert.Equal(t, tc.owner, resolved[0].CostOwnerDepartmentID)
		})
	}
}
