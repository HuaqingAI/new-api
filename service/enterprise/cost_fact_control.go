package enterprise

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"gorm.io/gorm"
)

var (
	ErrCostFactControlInvalid  = errors.New("invalid cost fact request")
	ErrCostFactControlConflict = errors.New("cost fact request key conflicts with an existing request")
)

type CostFactDatasetView struct {
	entmodel.CostFactDataset
	ID               string `json:"id"`
	CoverageRevision string `json:"coverage_revision"`
	MetadataRevision string `json:"metadata_revision"`
}

type CostFactSummary struct {
	Dataset      *CostFactDatasetView `json:"dataset"`
	WindowCounts map[string]int64     `json:"window_counts"`
	TotalHours   int64                `json:"total_hours"`
	ReadyHours   int64                `json:"ready_hours"`
	SkippedHours int64                `json:"skipped_hours"`
	// Hour build errors are terminal skipped windows in the current worker;
	// failed_hours is zero unless an explicit failed window state is persisted.
	FailedHours      int64 `json:"failed_hours"`
	LiveReadyThrough int64 `json:"live_ready_through"`
	UpdatedAt        int64 `json:"updated_at"`
}

type CostFactListQuery struct {
	DatasetID int64
	From      int64
	To        int64
	State     string
	Cursor    int64
	Limit     int
}

type CostFactPlanView struct {
	entmodel.CostFactPlan
	ID        string `json:"id"`
	DatasetID string `json:"dataset_id"`
}

type CostFactWindowView struct {
	entmodel.CostFactWindow
	ID                 string `json:"id"`
	DatasetID          string `json:"dataset_id"`
	DirtySeq           string `json:"dirty_seq"`
	ProcessedSeq       string `json:"processed_seq"`
	ClaimEpoch         string `json:"claim_epoch"`
	MembershipRevision string `json:"membership_revision"`
}

type CostFactPlanPage struct {
	Items      []CostFactPlanView `json:"items"`
	NextCursor *string            `json:"next_cursor"`
}

type CostFactWindowPage struct {
	Items      []CostFactWindowView `json:"items"`
	NextCursor *string              `json:"next_cursor"`
}

type CostFactControlRequest struct {
	Operation  string `json:"operation"`
	From       int64  `json:"from"`
	To         int64  `json:"to"`
	RequestKey string `json:"request_key"`
	DatasetID  string `json:"dataset_id"`
}

type CostFactRequestResult struct {
	RequestID  string  `json:"request_id"`
	PlanID     *string `json:"plan_id,omitempty"`
	Operation  string  `json:"operation"`
	State      string  `json:"state"`
	AcceptedAt int64   `json:"accepted_at"`
}

func (s *UsageAggregationService) loadCostFactDataset(ctx context.Context, id int64) (*entmodel.CostFactDataset, error) {
	query := s.db.WithContext(ctx)
	if id > 0 {
		query = query.Where("id = ?", id)
	} else {
		query = query.Where("source_store_id = ? AND fact_version = ?", entmodel.CostFactSourceStoreID(), entmodel.CostFactVersion)
	}
	var dataset entmodel.CostFactDataset
	if err := query.First(&dataset).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &dataset, nil
}

func (s *UsageAggregationService) GetCostFactSummary(ctx context.Context, datasetID int64) (CostFactSummary, error) {
	result := CostFactSummary{WindowCounts: make(map[string]int64), UpdatedAt: time.Now().Unix()}
	dataset, err := s.loadCostFactDataset(ctx, datasetID)
	if err != nil || dataset == nil {
		return result, err
	}
	result.Dataset = &CostFactDatasetView{CostFactDataset: *dataset, ID: strconv.FormatInt(dataset.ID, 10), CoverageRevision: strconv.FormatInt(dataset.CoverageRevision, 10), MetadataRevision: strconv.FormatInt(dataset.MetadataRevision, 10)}
	var counts []struct {
		State string
		Count int64
	}
	if err := s.db.WithContext(ctx).Model(&entmodel.CostFactWindow{}).Select("state, COUNT(*) AS count").Where("dataset_id = ?", dataset.ID).Group("state").Scan(&counts).Error; err != nil {
		return result, err
	}
	for _, count := range counts {
		result.WindowCounts[count.State] = count.Count
	}
	// The denominator includes planned hours before their bounded window rows
	// have been materialized. Merge overlapping plans rather than counting the
	// same hour once per bootstrap, extension or repair request.
	type plannedRange struct {
		From int64 `gorm:"column:range_from"`
		To   int64 `gorm:"column:range_to"`
	}
	var ranges []plannedRange
	if err := s.db.WithContext(ctx).Model(&entmodel.CostFactPlan{}).Select("range_from", "range_to").Where("dataset_id = ?", dataset.ID).Scan(&ranges).Error; err != nil {
		return result, err
	}
	ranges = append(ranges, plannedRange{dataset.BootstrapFrom, dataset.BootstrapTo}, plannedRange{dataset.LiveStart, dataset.LivePlannedThrough})
	slices.SortFunc(ranges, func(a, b plannedRange) int {
		if a.From < b.From {
			return -1
		}
		if a.From > b.From {
			return 1
		}
		return 0
	})
	merged := ranges[:0]
	for _, interval := range ranges {
		if interval.To <= interval.From {
			continue
		}
		if len(merged) > 0 && interval.From <= merged[len(merged)-1].To {
			merged[len(merged)-1].To = max(merged[len(merged)-1].To, interval.To)
			continue
		}
		merged = append(merged, interval)
	}
	outside := s.db.WithContext(ctx).Model(&entmodel.CostFactWindow{}).Where("dataset_id = ?", dataset.ID)
	for _, interval := range merged {
		result.TotalHours += (interval.To - interval.From) / 3600
		outside = outside.Where("NOT (hour_start >= ? AND hour_end <= ?)", interval.From, interval.To)
	}
	var outsideHours int64
	if err := outside.Count(&outsideHours).Error; err != nil {
		return result, err
	}
	result.TotalHours += outsideHours
	windowTable := entmodel.CostFactWindow{}.TableName()
	pendingInvalidation := s.db.WithContext(ctx).Model(&entmodel.CostFactSourceEvent{}).Select("1").Where("dataset_id = ? AND state IN ? AND effect = ? AND range_from < "+windowTable+".hour_end AND range_to > "+windowTable+".hour_start", dataset.ID, []string{"intent", "applying"}, "invalidate")
	if err := s.db.WithContext(ctx).Model(&entmodel.CostFactWindow{}).Where("dataset_id = ? AND state = ? AND active_generation <> ? AND dirty_seq = processed_seq", dataset.ID, "ready", "").Where("NOT EXISTS (?)", pendingInvalidation).Count(&result.ReadyHours).Error; err != nil {
		return result, err
	}
	result.WindowCounts["dirty"] += result.WindowCounts["ready"] - result.ReadyHours
	result.WindowCounts["ready"] = result.ReadyHours
	result.SkippedHours, result.FailedHours = result.WindowCounts["skipped"], result.WindowCounts["failed"]
	result.LiveReadyThrough = dataset.LiveStart
	rows, err := s.db.WithContext(ctx).Model(&entmodel.CostFactWindow{}).Select("hour_start, hour_end, state, active_generation, dirty_seq, processed_seq").Where("dataset_id = ? AND hour_start >= ?", dataset.ID, dataset.LiveStart).Where("NOT EXISTS (?)", pendingInvalidation).Order("hour_start").Rows()
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var window entmodel.CostFactWindow
		if err := s.db.ScanRows(rows, &window); err != nil {
			return result, err
		}
		if window.HourStart != result.LiveReadyThrough || window.State != "ready" || window.ActiveGeneration == "" || window.DirtySeq != window.ProcessedSeq {
			break
		}
		result.LiveReadyThrough = window.HourEnd
	}
	return result, rows.Err()
}

func (s *UsageAggregationService) ListCostFactPlans(ctx context.Context, query CostFactListQuery) (CostFactPlanPage, error) {
	result := CostFactPlanPage{Items: []CostFactPlanView{}}
	dataset, err := s.loadCostFactDataset(ctx, query.DatasetID)
	if err != nil || dataset == nil {
		return result, err
	}
	limit := query.Limit
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, 100)
	db := s.db.WithContext(ctx).Where("dataset_id = ?", dataset.ID)
	if query.Cursor > 0 {
		db = db.Where("id < ?", query.Cursor)
	}
	var plans []entmodel.CostFactPlan
	if err := db.Order("id DESC").Limit(limit + 1).Find(&plans).Error; err != nil {
		return result, err
	}
	if len(plans) > limit {
		cursor := strconv.FormatInt(plans[limit-1].ID, 10)
		result.NextCursor = &cursor
		plans = plans[:limit]
	}
	for _, plan := range plans {
		result.Items = append(result.Items, CostFactPlanView{CostFactPlan: plan, ID: strconv.FormatInt(plan.ID, 10), DatasetID: strconv.FormatInt(plan.DatasetID, 10)})
	}
	return result, nil
}

func (s *UsageAggregationService) ListCostFactWindows(ctx context.Context, query CostFactListQuery) (CostFactWindowPage, error) {
	result := CostFactWindowPage{Items: []CostFactWindowView{}}
	if query.From < 0 || query.To < 0 || query.From%3600 != 0 || query.To%3600 != 0 || query.To > 0 && query.To <= query.From || query.State != "" && !slices.Contains([]string{"pending", "building", "ready", "dirty", "retry_wait", "skipped", "failed"}, query.State) {
		return result, ErrCostFactControlInvalid
	}
	dataset, err := s.loadCostFactDataset(ctx, query.DatasetID)
	if err != nil || dataset == nil {
		return result, err
	}
	limit := query.Limit
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 500)
	db := s.db.WithContext(ctx).Where("dataset_id = ?", dataset.ID)
	if query.From > 0 {
		db = db.Where("hour_start >= ?", query.From)
	}
	if query.To > 0 {
		db = db.Where("hour_start < ?", query.To)
	}
	if query.Cursor > 0 {
		db = db.Where("hour_start > ?", query.Cursor)
	}
	if query.State != "" {
		db = db.Where("state = ?", query.State)
	}
	var windows []entmodel.CostFactWindow
	if err := db.Order("hour_start").Limit(limit + 1).Find(&windows).Error; err != nil {
		return result, err
	}
	if len(windows) > limit {
		cursor := strconv.FormatInt(windows[limit-1].HourStart, 10)
		result.NextCursor = &cursor
		windows = windows[:limit]
	}
	for _, window := range windows {
		result.Items = append(result.Items, CostFactWindowView{CostFactWindow: window, ID: strconv.FormatInt(window.ID, 10), DatasetID: strconv.FormatInt(window.DatasetID, 10), DirtySeq: strconv.FormatInt(window.DirtySeq, 10), ProcessedSeq: strconv.FormatInt(window.ProcessedSeq, 10), ClaimEpoch: strconv.FormatInt(window.ClaimEpoch, 10), MembershipRevision: strconv.FormatInt(window.MembershipRevision, 10)})
	}
	return result, nil
}

// RequestCostFactOperation durably records control work. Window scans and intent
// expansion belong to the worker, so this operation stays bounded in HTTP.
func (s *UsageAggregationService) RequestCostFactOperation(ctx context.Context, input CostFactControlRequest, actorID int) (CostFactRequestResult, error) {
	var result CostFactRequestResult
	input.RequestKey = strings.TrimSpace(input.RequestKey)
	if input.Operation == "retry_failed" {
		input.Operation = "retry_skipped"
	}
	if !slices.Contains([]string{"pause_history", "resume_history", "retry_skipped", "extend_history", "rebuild"}, input.Operation) || len(input.RequestKey) == 0 || len(input.RequestKey) > 64 {
		return result, ErrCostFactControlInvalid
	}
	for _, character := range input.RequestKey {
		if character < 33 || character > 126 {
			return result, ErrCostFactControlInvalid
		}
	}
	if input.Operation == "pause_history" || input.Operation == "resume_history" {
		if input.From != 0 || input.To != 0 {
			return result, ErrCostFactControlInvalid
		}
	} else if input.From <= 0 || input.From%3600 != 0 || input.To%3600 != 0 || input.To <= input.From || input.To-input.From > 366*86400 || input.To > time.Now().Unix()/3600*3600 {
		return result, ErrCostFactControlInvalid
	}
	datasetID := int64(0)
	if input.DatasetID != "" {
		var err error
		datasetID, err = strconv.ParseInt(input.DatasetID, 10, 64)
		if err != nil || datasetID <= 0 {
			return result, ErrCostFactControlInvalid
		}
	}
	dataset, err := s.loadCostFactDataset(ctx, datasetID)
	if err != nil {
		return result, err
	}
	if dataset == nil {
		if datasetID != 0 {
			return result, ErrCostFactControlInvalid
		}
		created, err := s.EnsureCostFactDataset(ctx)
		if err != nil {
			return result, err
		}
		dataset = &created
	}
	if dataset.SourceStoreID != entmodel.CostFactSourceStoreID() || dataset.FactVersion != entmodel.CostFactVersion {
		return result, ErrCostFactControlInvalid
	}
	input.DatasetID = strconv.FormatInt(dataset.ID, 10)
	canonical, err := common.Marshal(input)
	if err != nil {
		return result, err
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(canonical))
	// MySQL's usual case-insensitive collation must not collapse distinct
	// client request keys. Persist a namespaced digest in every dialect.
	requestKey := fmt.Sprintf("%x", sha256.Sum256([]byte("cost-fact-control:"+input.RequestKey)))
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked entmodel.CostFactDataset
		if err := model.LockForUpdate(tx).Where("id = ?", dataset.ID).First(&locked).Error; err != nil {
			return err
		}
		var existing entmodel.CostFactSourceEvent
		if err := tx.Where("dataset_id = ? AND request_key = ?", dataset.ID, requestKey).First(&existing).Error; err == nil {
			if existing.RequestHash != hash {
				return ErrCostFactControlConflict
			}
			return common.UnmarshalJsonStr(existing.Result, &result)
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		event := entmodel.CostFactSourceEvent{DatasetID: dataset.ID, SourceStoreID: dataset.SourceStoreID, RequestKey: requestKey, RequestHash: hash, Kind: "control", State: "applied", Effect: input.Operation, RangeFrom: input.From, RangeTo: input.To, CreatedBy: actorID}
		if input.Operation == "rebuild" || input.Operation == "retry_skipped" {
			event.Kind, event.State, event.Effect = "manual_rebuild", "intent", "invalidate"
			if input.Operation == "retry_skipped" {
				event.Kind = "retry_skipped"
			}
		}
		if err := tx.Create(&event).Error; err != nil {
			return err
		}
		result = CostFactRequestResult{RequestID: strconv.FormatInt(event.ID, 10), Operation: input.Operation, State: event.State, AcceptedAt: event.CreatedAt}
		switch input.Operation {
		case "pause_history", "resume_history":
			if err := tx.Model(&locked).Updates(map[string]any{"pause_history": input.Operation == "pause_history", "coverage_revision": gorm.Expr("coverage_revision + 1")}).Error; err != nil {
				return err
			}
		case "extend_history":
			plan := entmodel.CostFactPlan{DatasetID: dataset.ID, Kind: "extension", State: "pending", Trigger: "manual", From: input.From, To: input.To, TotalHours: (input.To - input.From) / 3600, MaterializedFrom: input.To, CreatedBy: actorID}
			if err := tx.Create(&plan).Error; err != nil {
				return err
			}
			planID := strconv.FormatInt(plan.ID, 10)
			result.PlanID = &planID
		case "rebuild", "retry_skipped":
			if err := tx.Model(&locked).UpdateColumn("coverage_revision", gorm.Expr("coverage_revision + 1")).Error; err != nil {
				return err
			}
		}
		encoded, err := common.Marshal(result)
		if err != nil {
			return err
		}
		return tx.Model(&event).Update("result", string(encoded)).Error
	})
	if err != nil && !errors.Is(err, ErrCostFactControlConflict) {
		// A concurrent request may win the unique key race. Read after rollback;
		// PostgreSQL cannot continue reading inside the failed transaction.
		var existing entmodel.CostFactSourceEvent
		if readErr := s.db.WithContext(ctx).Where("dataset_id = ? AND request_key = ?", dataset.ID, requestKey).First(&existing).Error; readErr == nil {
			if existing.RequestHash != hash {
				return result, ErrCostFactControlConflict
			}
			err := common.UnmarshalJsonStr(existing.Result, &result)
			return result, err
		}
	}
	return result, err
}
