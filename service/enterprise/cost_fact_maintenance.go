package enterprise

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// collectLegacyCostFactWindows removes obsolete v1 windows from the shared
// table. Other datasets and all source/usage records remain independent.
func (s *UsageAggregationService) collectLegacyCostFactWindows(ctx context.Context, current entmodel.CostFactDataset, batchSize int) (int64, error) {
	if current.ID <= 0 || current.SourceStoreID == "" || current.FactVersion != entmodel.CostFactVersion || batchSize <= 0 {
		return 0, nil
	}
	var deleted int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var active entmodel.CostFactDataset
		err := model.LockForUpdate(tx).Where("id = ?", current.ID).First(&active).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if active.SourceStoreID != current.SourceStoreID || active.FactVersion != entmodel.CostFactVersion {
			return nil
		}
		var legacy entmodel.CostFactDataset
		err = model.LockForUpdate(tx).Where("source_store_id = ? AND fact_version = ?", active.SourceStoreID, "hourly-facts-v1").First(&legacy).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// Some database collations compare version/source strings without case.
		if legacy.SourceStoreID != active.SourceStoreID || legacy.FactVersion != "hourly-facts-v1" || legacy.ID == active.ID {
			return nil
		}
		var claims int64
		if err := tx.Model(&entmodel.CostFactWindow{}).Where("dataset_id = ? AND state = ? AND claim_until > ?", legacy.ID, "building", time.Now().Unix()).Count(&claims).Error; err != nil {
			return err
		}
		if claims > 0 {
			return nil
		}
		var ids []int64
		if err := tx.Model(&entmodel.CostFactWindow{}).Where("dataset_id = ?", legacy.ID).Order("hour_start, id").Limit(min(batchSize, 500)).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		result := tx.Where("dataset_id = ? AND id IN ?", legacy.ID, ids).Delete(&entmodel.CostFactWindow{})
		deleted = result.RowsAffected
		return result.Error
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

// auditCostFactWindows rotates through the complete retained history as well as
// the recent 48 hours. Archived sources are deliberately never rescanned.
func (s *UsageAggregationService) auditCostFactWindows(ctx context.Context, dataset entmodel.CostFactDataset) (int64, error) {
	now := time.Now().Unix()
	var audited int64
	for _, recent := range []bool{true, false} {
		query := s.db.WithContext(ctx).Where("dataset_id = ? AND state = ? AND source_status <> ? AND last_audited_at < ?", dataset.ID, "ready", "source_archived", now-300)
		if recent {
			query = query.Where("hour_start >= ?", now-48*3600)
		} else {
			query = query.Where("hour_start < ?", now-48*3600)
		}
		var window entmodel.CostFactWindow
		err := query.Order("last_audited_at, hour_start").First(&window).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return audited, err
		}
		window.BuildingGeneration = uuid.NewString()
		auditCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		build, buildErr := s.buildCostFactWindow(auditCtx, window)
		cancel()
		if ctx.Err() != nil {
			return audited, ctx.Err()
		}
		if buildErr != nil {
			if err := s.costFactStoresHealthy(ctx); err != nil {
				return audited, err
			}
			if !errors.Is(buildErr, ErrCostFactSourceMismatch) && !errors.Is(buildErr, ErrCostFactDataInvalid) && !errors.Is(buildErr, ErrCostFactMetadataChanged) && !errors.Is(buildErr, ErrUsageCostQueryLimit) && !errors.Is(buildErr, context.DeadlineExceeded) {
				return audited, buildErr
			}
			code := costFactSkipCode(buildErr)
			if err := s.db.WithContext(ctx).Model(&entmodel.CostFactWindow{}).Where("id = ? AND active_generation = ? AND state = ? AND source_status <> ?", window.ID, window.ActiveGeneration, "ready", "source_archived").Updates(map[string]any{"state": "skipped", "skip_reason_code": code, "last_error_summary": code, "last_audited_at": now}).Error; err != nil {
				return audited, err
			}
		} else if build.signature != window.SourceSignature || build.digest != window.FactDigest {
			if err := s.db.WithContext(ctx).Model(&entmodel.CostFactWindow{}).Where("id = ? AND active_generation = ? AND state = ? AND source_status <> ?", window.ID, window.ActiveGeneration, "ready", "source_archived").Updates(map[string]any{"state": "dirty", "dirty_seq": gorm.Expr("dirty_seq + 1"), "last_audited_at": now}).Error; err != nil {
				return audited, err
			}
		} else if err := s.db.WithContext(ctx).Model(&entmodel.CostFactWindow{}).Where("id = ? AND active_generation = ?", window.ID, window.ActiveGeneration).Update("last_audited_at", now).Error; err != nil {
			return audited, err
		}
		if err := s.db.WithContext(ctx).Model(&entmodel.CostFactDataset{}).Where("id = ?", dataset.ID).Update("coverage_revision", gorm.Expr("coverage_revision + 1")).Error; err != nil {
			return audited, err
		}
		audited++
	}
	return audited, nil
}

// collectCostFactGenerations retains ten minutes after publication (the cost
// query has a two-minute deadline). Generation IDs are never reused. Frozen
// report contexts contain final rows and do not need their source generations.
func (s *UsageAggregationService) collectCostFactGenerations(ctx context.Context, datasetID int64) error {
	cutoff := time.Now().Unix() - 600
	var windows []entmodel.CostFactWindow
	if err := s.db.WithContext(ctx).Where("dataset_id = ? AND published_at < ? AND (claim_until = 0 OR claim_until < ?)", datasetID, cutoff, cutoff).Order("updated_at").Limit(24).Find(&windows).Error; err != nil {
		return err
	}
	for _, window := range windows {
		if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var dataset entmodel.CostFactDataset
			if err := model.LockForUpdate(tx).First(&dataset, datasetID).Error; err != nil {
				return err
			}
			var locked entmodel.CostFactWindow
			if err := model.LockForUpdate(tx).First(&locked, window.ID).Error; err != nil {
				return err
			}
			if locked.PublishedAt >= cutoff || locked.ClaimUntil >= cutoff && locked.ClaimUntil != 0 {
				return nil
			}
			for _, record := range []any{&entmodel.CostHourFact{}, &entmodel.CostHourTaskRef{}} {
				if err := tx.Where("dataset_id = ? AND hour_start = ? AND generation <> ? AND generation <> ? AND created_at < ?", datasetID, locked.HourStart, locked.ActiveGeneration, locked.BuildingGeneration, cutoff).Delete(record).Error; err != nil {
					return err
				}
			}
			// Rotate the bounded collector instead of inspecting the same oldest
			// windows forever; late writes by a lost worker will be collected on
			// a later rotation and can never become active.
			return tx.Model(&entmodel.CostFactWindow{}).Where("id = ?", locked.ID).Update("updated_at", time.Now().Unix()).Error
		}); err != nil {
			return err
		}
	}
	return nil
}
