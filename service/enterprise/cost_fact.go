package enterprise

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/QuantumNous/new-api/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrCostFactsNotReady = errors.New("cost facts are not ready")
var ErrCostFactSourceMismatch = errors.New("cost fact source totals do not match usage")
var ErrCostFactMetadataChanged = errors.New("cost fact membership metadata changed")
var ErrCostFactDataInvalid = errors.New("cost fact source data is invalid")

const usageCostMaxFactRows = 1_000_000

func CostFactSourceStoreID() string { return entmodel.CostFactSourceStoreID() }

func (s *UsageAggregationService) currentCostFactDataset() (entmodel.CostFactDataset, error) {
	var dataset entmodel.CostFactDataset
	err := s.db.Where("source_store_id = ? AND fact_version = ?", CostFactSourceStoreID(), entmodel.CostFactVersion).First(&dataset).Error
	return dataset, err
}

// EnsureCostFactDataset is used by the background runner and explicit root
// controls. Read-only reporting never initializes or scans the source.
func (s *UsageAggregationService) EnsureCostFactDataset(ctx context.Context) (entmodel.CostFactDataset, error) {
	dataset, err := s.currentCostFactDataset()
	if err == nil || !errors.Is(err, gorm.ErrRecordNotFound) {
		return dataset, err
	}
	now := time.Now().Unix()
	end := now - now%3600
	start := end
	var oldest sql.NullInt64
	if err := s.logDB.WithContext(ctx).Model(&model.Log{}).Select("MIN(created_at)").Where("type = ? AND created_at < ?", model.LogTypeConsume, end).Scan(&oldest).Error; err != nil {
		return dataset, err
	}
	if oldest.Valid {
		start = min(start, oldest.Int64-oldest.Int64%3600)
	}
	oldest = sql.NullInt64{}
	if err := s.db.WithContext(ctx).Model(&entmodel.UsageScopeSnapshot{}).Select("MIN(window_start)").Where("tenant_id = ? AND scope_type = ?", 0, entmodel.UsageScopeTypeTenant).Scan(&oldest).Error; err != nil {
		return dataset, err
	}
	if oldest.Valid {
		start = min(start, oldest.Int64-oldest.Int64%3600)
	}
	if start < 0 || end-start > 30*366*86400 {
		return dataset, ErrInvalidUsageSummaryQuery
	}
	dataset = entmodel.CostFactDataset{SourceStoreID: CostFactSourceStoreID(), FactVersion: entmodel.CostFactVersion, State: "active", BootstrapFrom: start, BootstrapTo: end, LiveStart: end, LivePlannedThrough: end}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		created := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&dataset)
		if created.Error != nil {
			return created.Error
		}
		if created.RowsAffected == 0 {
			return tx.Where("source_store_id = ? AND fact_version = ?", dataset.SourceStoreID, dataset.FactVersion).First(&dataset).Error
		}
		state := "pending"
		if start == end {
			state = "completed"
		}
		return tx.Create(&entmodel.CostFactPlan{DatasetID: dataset.ID, Kind: "bootstrap", State: state, Trigger: "startup", From: start, To: end, TotalHours: (end - start) / 3600, MaterializedFrom: end}).Error
	})
	return dataset, err
}

func (s *UsageAggregationService) costFactTarget(query UsageDepartmentRankingQuery) (int64, error) {
	target := time.Now().Unix()
	target -= target % 3600
	for _, tenantID := range []int{0, query.TenantId} {
		var option model.Option
		err := s.db.Where(map[string]any{"key": UsageAggregationWatermarkOptionKey(tenantID)}).First(&option).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		value, ok := new(big.Int).SetString(option.Value, 10)
		if !ok || !value.IsInt64() || value.Sign() < 0 {
			return 0, ErrInvalidUsageSummaryQuery
		}
		target = min(target, value.Int64())
	}
	return min(target, query.To), nil
}

func (s *UsageAggregationService) GetUsageCostCoverage(query UsageDepartmentRankingQuery) (types.UsageCostCoverage, error) {
	from, fromErr := model.ParseCostDate(model.FormatCostDate(query.From))
	to, toErr := model.ParseCostDate(model.FormatCostDate(query.To))
	if fromErr != nil || toErr != nil || from != query.From || to != query.To {
		return types.UsageCostCoverage{}, ErrInvalidUsageSummaryQuery
	}
	return s.getUsageFactCoverage(query)
}

func (s *UsageAggregationService) getUsageFactCoverage(query UsageDepartmentRankingQuery) (types.UsageCostCoverage, error) {
	coverage := types.UsageCostCoverage{State: "not_scheduled", RequestedFrom: query.From, RequestedTo: query.To, FactVersion: entmodel.CostFactVersion, ContinuousReadyThrough: query.From, ReasonCodes: []string{}, UpdatedAt: time.Now().Unix()}
	if query.TenantId < 0 || query.From <= 0 || query.To <= query.From || query.To-query.From > 366*86400 || query.From%3600 != 0 || query.To%3600 != 0 {
		return coverage, ErrInvalidUsageSummaryQuery
	}
	var err error
	coverage.CostRevision, err = model.GetCostRevision(s.db)
	if err != nil {
		return coverage, err
	}
	target, err := s.costFactTarget(query)
	if err != nil {
		return coverage, err
	}
	coverage.TargetThrough = target
	if target <= query.From {
		coverage.State = "waiting_usage"
		coverage.ReasonCodes = []string{"WAITING_FOR_USAGE_AGGREGATION"}
		retry := 8
		coverage.RetryAfterSeconds = &retry
		return coverage, nil
	}
	coverage.RequiredHours = (target - query.From) / 3600
	dataset, err := s.currentCostFactDataset()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		coverage.PendingHours = coverage.RequiredHours
		coverage.State = "building"
		coverage.ReasonCodes = []string{"COST_FACTS_PENDING"}
		retry := 8
		coverage.RetryAfterSeconds = &retry
		return coverage, nil
	}
	if err != nil {
		return coverage, err
	}
	coverage.CoverageRevision = dataset.CoverageRevision
	coverage.SchedulerState = "running"
	if dataset.Paused {
		coverage.SchedulerState = "paused"
	}
	var windows []entmodel.CostFactWindow
	if err := s.db.Where("dataset_id = ? AND hour_start >= ? AND hour_end <= ?", dataset.ID, query.From, target).Order("hour_start").Find(&windows).Error; err != nil {
		return coverage, err
	}
	var events []entmodel.CostFactSourceEvent
	if err := s.db.Where("dataset_id = ? AND state IN ? AND effect = ? AND range_from < ? AND range_to > ?", dataset.ID, []string{"intent", "applying"}, "invalidate", target, query.From).Find(&events).Error; err != nil {
		return coverage, err
	}
	byHour := make(map[int64]entmodel.CostFactWindow, len(windows))
	for _, window := range windows {
		byHour[window.HourStart] = window
	}
	var plans []entmodel.CostFactPlan
	if err := s.db.Where("dataset_id = ? AND range_from < ? AND range_to > ?", dataset.ID, target, query.From).Find(&plans).Error; err != nil {
		return coverage, err
	}
	notScheduled := false
	waitingUsage := false
	manifest := make([]string, 0, len(windows))
	for hour := query.From; hour < target; hour += 3600 {
		window, exists := byHour[hour]
		fenced := false
		for _, event := range events {
			if max(event.RangeFrom, event.Cursor) < hour+3600 && event.RangeTo > hour {
				fenced = true
				break
			}
		}
		switch {
		case fenced:
			coverage.DirtyHours++
		case exists && window.State == "skipped":
			coverage.SkippedHours++
		case exists && (window.State == "dirty" || window.State == "ready" && window.DirtySeq != window.ProcessedSeq):
			coverage.DirtyHours++
		case exists && window.State == "ready" && window.ActiveGeneration != "":
			coverage.ReadyHours++
			manifest = append(manifest, fmt.Sprintf("%d/%s/%d", hour, window.ActiveGeneration, window.ProcessedSeq))
			if coverage.ContinuousReadyThrough == hour {
				coverage.ContinuousReadyThrough = hour + 3600
			}
		case exists && window.State == "building":
			coverage.BuildingHours++
		default:
			coverage.PendingHours++
			waitingUsage = waitingUsage || window.SourceStatus == "waiting_usage"
			planned := hour >= dataset.LiveStart
			for _, plan := range plans {
				planned = planned || hour >= plan.From && hour < plan.To
			}
			notScheduled = notScheduled || !planned
		}
	}
	coverage.HasSkipped = coverage.SkippedHours > 0
	coverage.State = "ready"
	switch {
	case notScheduled:
		coverage.State = "not_scheduled"
	case coverage.DirtyHours > 0:
		coverage.State = "rebuilding"
	case coverage.PendingHours+coverage.BuildingHours > 0:
		coverage.State = "building"
		if waitingUsage {
			coverage.State = "waiting_usage"
		}
	case coverage.HasSkipped:
		coverage.State = "skipped"
	}
	if dataset.PauseHistory && target <= dataset.LiveStart && coverage.PendingHours+coverage.BuildingHours > 0 && coverage.DirtyHours == 0 {
		coverage.SchedulerState = "paused"
	}
	coverage.ReadinessToken = costFactReadinessToken(dataset.ID, target, manifest, coverage.State)
	switch coverage.State {
	case "not_scheduled":
		coverage.ReasonCodes = []string{"COST_FACTS_NOT_SCHEDULED"}
	case "building":
		coverage.ReasonCodes = []string{"COST_FACTS_PENDING"}
	case "waiting_usage":
		coverage.ReasonCodes = []string{"WAITING_FOR_USAGE_AGGREGATION"}
	case "rebuilding":
		coverage.ReasonCodes = []string{"COST_FACTS_REBUILDING"}
	case "skipped":
		coverage.ReasonCodes = []string{"COST_FACTS_SKIPPED"}
	}
	if coverage.State == "building" || coverage.State == "rebuilding" || coverage.State == "waiting_usage" {
		if coverage.SchedulerState != "paused" {
			retry := 8
			coverage.RetryAfterSeconds = &retry
		}
	}
	return coverage, nil
}

func costFactReadinessToken(datasetID, target int64, manifest []string, state string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(datasetID, target, manifest, state))))
}

func (s *UsageAggregationService) LoadCostFactManifest(from, to int64) ([]entmodel.CostFactWindow, error) {
	dataset, err := s.currentCostFactDataset()
	if err != nil {
		return nil, err
	}
	var manifest []entmodel.CostFactWindow
	if err := s.db.Where("dataset_id = ? AND hour_start >= ? AND hour_end <= ?", dataset.ID, from, to).Order("hour_start").Find(&manifest).Error; err != nil {
		return nil, err
	}
	if int64(len(manifest)) != (to-from)/3600 {
		return nil, ErrCostFactsNotReady
	}
	if err := s.VerifyCostFactManifest(manifest); err != nil {
		return nil, err
	}
	return manifest, nil
}

func (s *UsageAggregationService) VerifyCostFactManifest(manifest []entmodel.CostFactWindow) error {
	if len(manifest) == 0 {
		return nil
	}
	var current []entmodel.CostFactWindow
	first, last := manifest[0], manifest[len(manifest)-1]
	if err := s.db.Where("dataset_id = ? AND hour_start >= ? AND hour_end <= ?", first.DatasetID, first.HourStart, last.HourEnd).Order("hour_start").Find(&current).Error; err != nil {
		return err
	}
	if len(current) != len(manifest) {
		return ErrCostFactsNotReady
	}
	for i, window := range current {
		old := manifest[i]
		if window.State != "ready" || window.ActiveGeneration == "" || window.DirtySeq != window.ProcessedSeq || window.HourStart != old.HourStart || window.ActiveGeneration != old.ActiveGeneration || window.FactDigest != old.FactDigest {
			return ErrCostFactsNotReady
		}
	}
	var events []entmodel.CostFactSourceEvent
	if err := s.db.Where("dataset_id = ? AND state IN ? AND effect = ? AND range_from < ? AND range_to > ?", first.DatasetID, []string{"intent", "applying"}, "invalidate", last.HourEnd, first.HourStart).Find(&events).Error; err != nil {
		return err
	}
	for _, event := range events {
		if max(event.RangeFrom, event.Cursor) < last.HourEnd {
			return ErrCostFactsNotReady
		}
	}
	return nil
}

func (s *UsageAggregationService) LoadCostFactRows(manifest []entmodel.CostFactWindow, visit func(entmodel.CostHourFact) error) error {
	return s.loadCostFactRows(manifest, nil, nil, visit)
}

func (s *UsageAggregationService) loadCostFactRows(manifest []entmodel.CostFactWindow, userIDs []int, columns []string, visit func(entmodel.CostHourFact) error) error {
	count := 0
	for start := 0; start < len(manifest); start += 200 {
		if err := s.db.Statement.Context.Err(); err != nil {
			return err
		}
		batch := manifest[start:min(start+200, len(manifest))]
		generations := make([]string, 0, len(batch))
		for _, window := range batch {
			generations = append(generations, window.ActiveGeneration)
		}
		query := s.db.Model(&entmodel.CostHourFact{}).Where("dataset_id = ? AND generation IN ?", batch[0].DatasetID, generations)
		if len(columns) > 0 {
			query = query.Select(columns)
		}
		if len(userIDs) > 0 {
			query = query.Where("user_id IN ?", userIDs)
		}
		rows, err := query.Rows()
		if err != nil {
			return err
		}
		for rows.Next() {
			if err := s.db.Statement.Context.Err(); err != nil {
				_ = rows.Close()
				return err
			}
			if count >= usageCostMaxFactRows {
				_ = rows.Close()
				return ErrUsageCostQueryLimit
			}
			count++
			var fact entmodel.CostHourFact
			if err := s.db.ScanRows(rows, &fact); err != nil {
				_ = rows.Close()
				return err
			}
			if err := visit(fact); err != nil {
				_ = rows.Close()
				return err
			}
		}
		err = rows.Err()
		closeErr := rows.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func (s *UsageAggregationService) LoadCostFactTaskRefs(manifest []entmodel.CostFactWindow) ([]entmodel.CostHourTaskRef, error) {
	refs := make([]entmodel.CostHourTaskRef, 0)
	for start := 0; start < len(manifest); start += 200 {
		if err := s.db.Statement.Context.Err(); err != nil {
			return nil, err
		}
		batch := manifest[start:min(start+200, len(manifest))]
		generations := make([]string, 0, len(batch))
		for _, window := range batch {
			generations = append(generations, window.ActiveGeneration)
		}
		rows, err := s.db.Model(&entmodel.CostHourTaskRef{}).Where("dataset_id = ? AND generation IN ?", batch[0].DatasetID, generations).Rows()
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			if err := s.db.Statement.Context.Err(); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if len(refs) >= usageCostMaxFactRows {
				_ = rows.Close()
				return nil, ErrUsageCostQueryLimit
			}
			var ref entmodel.CostHourTaskRef
			if err := s.db.ScanRows(rows, &ref); err != nil {
				_ = rows.Close()
				return nil, err
			}
			refs = append(refs, ref)
		}
		err = rows.Err()
		closeErr := rows.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	slices.SortFunc(refs, func(a, b entmodel.CostHourTaskRef) int {
		if a.FirstCreatedAt < b.FirstCreatedAt {
			return -1
		}
		if a.FirstCreatedAt > b.FirstCreatedAt {
			return 1
		}
		return 0
	})
	return refs, nil
}
