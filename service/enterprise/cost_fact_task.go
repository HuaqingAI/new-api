package enterprise

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type CostFactsRunResult struct {
	DatasetID int64 `json:"dataset_id,string"`
	Processed int64 `json:"processed"`
	Ready     int64 `json:"ready"`
	Skipped   int64 `json:"skipped"`
	Audited   int64 `json:"audited"`
	Waiting   bool  `json:"waiting"`
	Paused    bool  `json:"paused"`
}

// RunCostFactsTask runs independently of enterprise maintenance. Persistent
// windows, not transient system-task state, are the recovery checkpoint.
func RunCostFactsTask(ctx context.Context, task *model.SystemTask, runnerID string) (CostFactsRunResult, error) {
	s := NewUsageAggregationService(model.DB.WithContext(ctx))
	return s.runCostFactsTask(ctx, task, runnerID)
}

func (s *UsageAggregationService) materializeCostFactWindows(ctx context.Context, dataset *entmodel.CostFactDataset) error {
	now := time.Now().Unix()
	end := now - now%3600
	if dataset.LivePlannedThrough == 0 {
		dataset.LivePlannedThrough = dataset.LiveStart
	}
	from := dataset.LivePlannedThrough
	to := min(end, from+512*3600)
	if from < to {
		if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var control entmodel.CostFactDataset
			if err := model.LockForUpdate(tx).First(&control, dataset.ID).Error; err != nil {
				return err
			}
			if err := createCostFactWindows(tx, dataset.ID, from, to); err != nil {
				return err
			}
			return tx.Model(dataset).Where("live_planned_through = ?", dataset.LivePlannedThrough).Update("live_planned_through", to).Error
		}); err != nil {
			return err
		}
		dataset.LivePlannedThrough = to
	}
	var plans []entmodel.CostFactPlan
	if err := s.db.WithContext(ctx).Where("dataset_id = ? AND state IN ?", dataset.ID, []string{"pending", "running"}).Order("priority DESC, range_to DESC, id").Find(&plans).Error; err != nil {
		return err
	}
	if dataset.PauseHistory {
		return nil
	}
	for _, plan := range plans {
		if plan.PauseRequested || plan.From >= plan.To {
			continue
		}
		to := plan.MaterializedFrom
		if to == 0 {
			to = plan.To
		}
		if to <= plan.From {
			continue
		}
		from := max(plan.From, to-512*3600)
		if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var control entmodel.CostFactDataset
			if err := model.LockForUpdate(tx).First(&control, dataset.ID).Error; err != nil {
				return err
			}
			if err := createCostFactWindows(tx, dataset.ID, from, to); err != nil {
				return err
			}
			return tx.Model(&entmodel.CostFactPlan{}).Where("id = ?", plan.ID).Updates(map[string]any{"materialized_from": from, "state": "running"}).Error
		}); err != nil {
			return err
		}
		break
	}
	return nil
}

func createCostFactWindows(tx *gorm.DB, datasetID, from, to int64) error {
	windows := make([]entmodel.CostFactWindow, 0, (to-from)/3600)
	for hour := from; hour < to; hour += 3600 {
		windows = append(windows, entmodel.CostFactWindow{DatasetID: datasetID, HourStart: hour, HourEnd: hour + 3600, State: "pending", SourceStatus: "waiting_usage"})
	}
	if len(windows) == 0 {
		return nil
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(windows, 20).Error
}

func (s *UsageAggregationService) applyCostFactEvents(ctx context.Context, dataset entmodel.CostFactDataset) error {
	var events []entmodel.CostFactSourceEvent
	if err := s.db.WithContext(ctx).Where("dataset_id = ? AND state IN ?", dataset.ID, []string{"intent", "applying"}).Order("id").Limit(10).Find(&events).Error; err != nil {
		return err
	}
	for _, event := range events {
		if event.Effect == "archive_ready" {
			if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				var control entmodel.CostFactDataset
				if err := model.LockForUpdate(tx).First(&control, dataset.ID).Error; err != nil {
					return err
				}
				if err := tx.Model(&entmodel.CostFactWindow{}).Where("dataset_id = ? AND hour_start >= ? AND hour_end <= ? AND state = ?", dataset.ID, event.RangeFrom, event.RangeTo, "ready").Update("source_status", "source_archived").Error; err != nil {
					return err
				}
				return tx.Model(&entmodel.CostFactSourceEvent{}).Where("id = ?", event.ID).Update("state", "applied").Error
			}); err != nil {
				return err
			}
			continue
		}
		if event.Effect != "invalidate" {
			continue
		}
		from := max(event.RangeFrom-event.RangeFrom%3600, event.Cursor)
		to := min(event.RangeTo, from+512*3600)
		if to%3600 != 0 {
			to += 3600 - to%3600
		}
		if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var control entmodel.CostFactDataset
			if err := model.LockForUpdate(tx).First(&control, dataset.ID).Error; err != nil {
				return err
			}
			if err := createCostFactWindows(tx, dataset.ID, from, to); err != nil {
				return err
			}
			query := tx.Model(&entmodel.CostFactWindow{}).Where("dataset_id = ? AND hour_start >= ? AND hour_start < ?", dataset.ID, from, to)
			if event.Kind == "retry_skipped" {
				query = query.Where("state = ?", "skipped")
			} else if event.Kind != "manual_rebuild" && event.Kind != "source_import" {
				query = query.Where("state <> ?", "skipped")
			}
			if err := query.Updates(map[string]any{"state": "dirty", "dirty_seq": gorm.Expr("dirty_seq + 1"), "skip_reason_code": "", "claim_until": 0, "updated_at": time.Now().Unix()}).Error; err != nil {
				return err
			}
			state := "applying"
			if to >= event.RangeTo {
				state = "applied"
			}
			if err := tx.Model(&entmodel.CostFactSourceEvent{}).Where("id = ? AND cursor = ?", event.ID, event.Cursor).Updates(map[string]any{"state": state, "cursor": to}).Error; err != nil {
				return err
			}
			return tx.Model(&entmodel.CostFactDataset{}).Where("id = ?", dataset.ID).Update("coverage_revision", gorm.Expr("coverage_revision + 1")).Error
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *UsageAggregationService) runCostFactsTask(ctx context.Context, task *model.SystemTask, runnerID string) (CostFactsRunResult, error) {
	result := CostFactsRunResult{}
	if err := s.costFactStoresHealthy(ctx); err != nil {
		return result, err
	}
	dataset, err := s.EnsureCostFactDataset(ctx)
	if err != nil {
		return result, err
	}
	result.DatasetID = dataset.ID
	if _, err := s.collectLegacyCostFactWindows(ctx, dataset, 500); err != nil {
		return result, err
	}
	if dataset.Paused {
		result.Paused = true
		return result, nil
	}
	if err := s.applyCostFactEvents(ctx, dataset); err != nil {
		return result, err
	}
	if err := s.materializeCostFactWindows(ctx, &dataset); err != nil {
		return result, err
	}
	target, err := s.costFactTarget(UsageDepartmentRankingQuery{TenantId: 0, From: 1, To: time.Now().Unix()})
	if err != nil {
		return result, err
	}
	if target <= 0 {
		result.Waiting = true
		return result, nil
	}
	started := time.Now()
	seen := make(map[int64]bool)
	for step := range 24 {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if time.Since(started) > 180*time.Second {
			break
		}
		if err := s.db.WithContext(ctx).First(&dataset, dataset.ID).Error; err != nil {
			return result, err
		}
		if dataset.Paused {
			break
		}
		var candidate entmodel.CostFactWindow
		found := false
		preferred := [...]string{"repair", "live", "history", "history"}
		for _, lane := range []string{preferred[step%4], "repair", "live", "history"} {
			candidate, found, err = s.selectCostFactCandidate(ctx, dataset, target, lane, seen)
			if err != nil {
				return result, err
			}
			if found {
				break
			}
		}
		if !found {
			break
		}
		seen[candidate.ID] = true
		candidate.MembershipRevision = dataset.MetadataRevision
		taskID := ""
		if task != nil {
			taskID = task.TaskID
		}
		window, claimed, err := s.claimCostFactWindow(ctx, candidate, taskID, runnerID)
		if err != nil {
			return result, err
		}
		if !claimed {
			continue
		}
		windowCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
		build, buildErr := s.buildCostFactWindow(windowCtx, window)
		if buildErr == nil {
			buildErr = s.publishCostFactWindow(windowCtx, window, build)
		}
		cancel()
		if buildErr != nil {
			if ctx.Err() != nil || errors.Is(buildErr, model.ErrSystemTaskLockLost) {
				return result, buildErr
			}
			// A healthy ping distinguishes a bad hour from a system-wide outage.
			// Missing tables or permissions also stop the run rather than turning
			// every subsequent hour into a permanent skipped result.
			healthCtx, healthCancel := context.WithTimeout(ctx, 5*time.Second)
			healthErr := s.costFactStoresHealthy(healthCtx)
			healthCancel()
			if healthErr != nil {
				return result, healthErr
			}
			if !errors.Is(buildErr, ErrCostFactSourceMismatch) && !errors.Is(buildErr, ErrCostFactMetadataChanged) && !errors.Is(buildErr, ErrCostFactDataInvalid) && !errors.Is(buildErr, context.DeadlineExceeded) && !errors.Is(buildErr, ErrUsageCostQueryLimit) && !errors.Is(buildErr, ErrUsageCostMembershipLimit) && !errors.Is(buildErr, ErrUsageCostDepartmentLimit) {
				return result, buildErr
			}
			if err := s.skipCostFactWindow(ctx, window, buildErr); err != nil {
				return result, err
			}
			result.Skipped++
		} else {
			result.Ready++
		}
		result.Processed++
		if task != nil {
			progress := map[string]any{"processed": result.Processed, "total": 24, "progress": result.Processed * 100 / 24, "ready": result.Ready, "skipped": result.Skipped, "hour_start": window.HourStart}
			if err := model.UpdateSystemTaskState(task.TaskID, runnerID, progress); err != nil {
				return result, err
			}
		}
	}
	if err := s.refreshCostFactPlans(ctx, dataset.ID); err != nil {
		return result, err
	}
	if time.Since(started) < 180*time.Second {
		audited, err := s.auditCostFactWindows(ctx, dataset)
		if err != nil {
			return result, err
		}
		result.Audited = audited
	}
	if err := s.collectCostFactGenerations(ctx, dataset.ID); err != nil {
		return result, err
	}
	return result, nil
}

func (s *UsageAggregationService) selectCostFactCandidate(ctx context.Context, dataset entmodel.CostFactDataset, target int64, lane string, seen map[int64]bool) (entmodel.CostFactWindow, bool, error) {
	if lane == "history" && dataset.PauseHistory {
		return entmodel.CostFactWindow{}, false, nil
	}
	query := s.db.WithContext(ctx).Where("dataset_id = ? AND hour_end <= ? AND (state IN ? OR (state = ? AND claim_until < ?))", dataset.ID, target, []string{"pending", "dirty"}, "building", time.Now().Unix())
	if lane == "repair" {
		query = query.Where("state = ? OR (state = ? AND dirty_seq <> processed_seq)", "dirty", "building").Order("hour_start DESC")
	} else {
		query = query.Where("state <> ? AND (state <> ? OR dirty_seq = processed_seq)", "dirty", "building")
		if lane == "live" {
			query = query.Where("hour_start >= ?", dataset.LiveStart).Order("hour_start ASC")
		} else {
			query = query.Where("hour_start < ?", dataset.LiveStart).Order("hour_start DESC")
		}
	}
	var candidates []entmodel.CostFactWindow
	if err := query.Limit(32).Find(&candidates).Error; err != nil {
		return entmodel.CostFactWindow{}, false, err
	}
	for _, candidate := range candidates {
		if !seen[candidate.ID] {
			return candidate, true, nil
		}
	}
	return entmodel.CostFactWindow{}, false, nil
}

func (s *UsageAggregationService) refreshCostFactPlans(ctx context.Context, datasetID int64) error {
	var plans []entmodel.CostFactPlan
	if err := s.db.WithContext(ctx).Where("dataset_id = ?", datasetID).Find(&plans).Error; err != nil {
		return err
	}
	for _, plan := range plans {
		var counts []struct {
			State string
			Count int64
		}
		if err := s.db.WithContext(ctx).Model(&entmodel.CostFactWindow{}).Select("state, COUNT(*) AS count").Where("dataset_id = ? AND hour_start >= ? AND hour_end <= ?", datasetID, plan.From, plan.To).Group("state").Scan(&counts).Error; err != nil {
			return err
		}
		ready, skipped := int64(0), int64(0)
		for _, count := range counts {
			if count.State == "ready" {
				ready = count.Count
			}
			if count.State == "skipped" {
				skipped = count.Count
			}
		}
		state := "running"
		completed := int64(0)
		if ready+skipped == plan.TotalHours {
			state = "completed"
			if skipped > 0 {
				state = "completed_with_gaps"
			}
			completed = time.Now().Unix()
		}
		if err := s.db.WithContext(ctx).Model(&entmodel.CostFactPlan{}).Where("id = ?", plan.ID).Updates(map[string]any{"state": state, "ready_hours": ready, "skipped_hours": skipped, "processed_hours": ready + skipped, "completed_at": completed}).Error; err != nil {
			return err
		}
	}
	return nil
}
