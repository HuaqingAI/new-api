package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrCostFactSourceNotReady = errors.New("Consumption logs cannot be deleted until their hourly cost facts are ready.")

// preserveCostFactsBeforeLogCleanup protects unmaterialized source data and
// marks ready facts as independent of their soon-to-be-deleted source. The
// main/log databases need not share a transaction: archiving before deletion
// is conservative even if the source deletion subsequently fails.
func preserveCostFactsBeforeLogCleanup(ctx context.Context, target int64) error {
	if DB == nil || !DB.Migrator().HasTable(&entmodel.CostFactDataset{}) {
		return nil
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var datasets []entmodel.CostFactDataset
		if err := lockForUpdate(tx).Where("source_store_id = ? AND fact_version = ?", entmodel.CostFactSourceStoreID(), entmodel.CostFactVersion).Find(&datasets).Error; err != nil {
			return err
		}
		if len(datasets) == 0 {
			// Log cleanup can resume before the asynchronous bootstrap on startup.
			// Keep the source until bootstrap has established its covered range.
			return ErrCostFactSourceNotReady
		}
		for _, dataset := range datasets {
			from := dataset.BootstrapFrom
			var earliest struct{ Start *int64 }
			if err := tx.Model(&entmodel.CostFactPlan{}).Select("MIN(range_from) AS start").Where("dataset_id = ?", dataset.ID).Scan(&earliest).Error; err != nil {
				return err
			}
			if earliest.Start != nil {
				from = min(from, *earliest.Start)
			}
			if target <= from {
				continue
			}
			through := target
			if remainder := through % 3600; remainder != 0 {
				through += 3600 - remainder
			}
			now := time.Now().Unix()
			if through > now-now%3600 {
				return ErrCostFactSourceNotReady
			}
			var fences int64
			if err := tx.Model(&entmodel.CostFactSourceEvent{}).Where("dataset_id = ? AND state IN ? AND effect = ? AND range_from < ? AND range_to > ?", dataset.ID, []string{"intent", "applying"}, "invalidate", through, from).Count(&fences).Error; err != nil {
				return err
			}
			if fences > 0 {
				return ErrCostFactSourceNotReady
			}
			var ready int64
			if err := tx.Model(&entmodel.CostFactWindow{}).Where("dataset_id = ? AND hour_start >= ? AND hour_end <= ? AND state = ? AND active_generation <> ? AND dirty_seq = processed_seq", dataset.ID, from, through, "ready", "").Count(&ready).Error; err != nil {
				return err
			}
			if ready != (through-from)/3600 {
				return ErrCostFactSourceNotReady
			}
			if err := tx.Model(&entmodel.CostFactWindow{}).Where("dataset_id = ? AND hour_start >= ? AND hour_end <= ? AND source_status <> ?", dataset.ID, from, through, "source_archived").Update("source_status", "source_archived").Error; err != nil {
				return err
			}
			key := fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%d/purge/%d/%d", dataset.ID, from, through)))
			event := entmodel.CostFactSourceEvent{DatasetID: dataset.ID, SourceStoreID: dataset.SourceStoreID, Kind: "source_purge", State: "applied", Effect: "archive_ready", RangeFrom: from, RangeTo: through, RequestKey: key, RequestHash: key, Result: `{"archive_prepared":true,"source_delete_confirmed":false}`}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&event).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
