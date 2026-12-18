package model

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

// The same observable contracts run on real engines when their task-specific
// DSNs are set. Tables have an isolated prefix; no application data is touched.
func TestChannelCostPersistence(t *testing.T) {
	engines := []struct {
		name      string
		dbType    common.DatabaseType
		dialector gorm.Dialector
	}{
		{"sqlite", common.DatabaseTypeSQLite, sqlite.Open(filepath.Join(t.TempDir(), "cost.db"))},
	}
	if dsn := os.Getenv("TEST_MYSQL_DSN"); dsn != "" {
		engines = append(engines, struct {
			name      string
			dbType    common.DatabaseType
			dialector gorm.Dialector
		}{"mysql", common.DatabaseTypeMySQL, mysql.Open(dsn)})
	}
	if dsn := os.Getenv("TEST_POSTGRES_DSN"); dsn != "" {
		engines = append(engines, struct {
			name      string
			dbType    common.DatabaseType
			dialector gorm.Dialector
		}{"postgres", common.DatabaseTypePostgreSQL, postgres.Open(dsn)})
	}
	for _, engine := range engines {
		t.Run(engine.name, func(t *testing.T) {
			mainType, logType := common.MainDatabaseType(), common.LogDatabaseType()
			common.SetDatabaseTypes(engine.dbType, logType)
			t.Cleanup(func() { common.SetDatabaseTypes(mainType, logType) })
			db, err := gorm.Open(engine.dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent), NamingStrategy: schema.NamingStrategy{TablePrefix: "cost_contract_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			if engine.dbType == common.DatabaseTypeSQLite {
				sqlDB.SetMaxOpenConns(1)
			}
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
			models := []any{&Channel{}, &Option{}, &SubscriptionCostResource{}, &SubscriptionCostPeriod{}, &ChannelCostPolicy{}}
			require.NoError(t, db.Migrator().DropTable(&ChannelCostPolicy{}, &SubscriptionCostPeriod{}, &SubscriptionCostResource{}, &Option{}, &Channel{}))
			t.Cleanup(func() {
				require.NoError(t, db.Migrator().DropTable(&ChannelCostPolicy{}, &SubscriptionCostPeriod{}, &SubscriptionCostResource{}, &Option{}, &Channel{}))
			})
			// An existing channel survives adding cost tables and repeat migration.
			require.NoError(t, db.AutoMigrate(&Channel{}, &Option{}))
			channels := []Channel{{Name: "official", Key: "test"}, {Name: "shared", Key: "test"}}
			require.NoError(t, db.Create(&channels).Error)
			require.NoError(t, db.AutoMigrate(models...))
			require.NoError(t, db.AutoMigrate(models...))
			revision, err := GetCostRevision(db)
			require.NoError(t, err)
			assert.Zero(t, revision)
			input := SubscriptionCostResource{Name: "shared subscription", ProviderCode: "openai", IdentityKind: "managed", IdentityKey: "account-1", Status: "active", MonthlyAmountUSDMicros: 200_000_000, RecurrenceKind: "manual"}
			resource, err := CreateCostResource(db, input, 1)
			require.NoError(t, err)
			assert.Equal(t, int64(1), resource.Revision)
			replayResource, err := CreateCostResource(db, input, 1)
			require.NoError(t, err)
			assert.Equal(t, resource.ID, replayResource.ID)
			assert.Equal(t, input.MonthlyAmountUSDMicros, replayResource.MonthlyAmountUSDMicros)
			start, err := ParseCostDate("2027-01-31")
			require.NoError(t, err)
			end, err := ParseCostDate("2027-02-28")
			require.NoError(t, err)
			period := SubscriptionCostPeriod{PeriodStart: start, PeriodEnd: end, AmountUSDMicros: 200_000_000, PaymentStatus: "planned"}
			saved, err := SaveCostPeriod(db, resource.ID, 0, 1, period, "period-1", 1)
			require.NoError(t, err)
			assert.Equal(t, int64(2), saved.ResourceRevision)
			replayed, err := SaveCostPeriod(db, resource.ID, 0, 1, period, "period-1", 1)
			require.NoError(t, err)
			assert.Equal(t, saved, replayed, "same request replays even after the resource revision advanced")
			changed := period
			changed.AmountUSDMicros++
			_, err = SaveCostPeriod(db, resource.ID, 0, 2, changed, "period-1", 1)
			assert.ErrorIs(t, err, ErrCostConflict)
			_, err = SaveCostPeriod(db, resource.ID, 0, 2, period, "overlap", 1)
			assert.ErrorIs(t, err, ErrCostPeriodOverlap)
			var createdPeriod SubscriptionCostPeriod
			require.NoError(t, db.First(&createdPeriod, saved.Period.ID).Error)
			period.PaymentStatus, period.Note = "confirmed", "Payment confirmed"
			period.AmountUSDMicros = 199_123_456
			confirmed, err := SaveCostPeriod(db, resource.ID, saved.Period.ID, 2, period, "", 2)
			require.NoError(t, err)
			assert.Equal(t, saved.Period.ID, confirmed.Period.ID, "editing a period keeps its identity")
			assert.Equal(t, createdPeriod.CreatedAt, confirmed.Period.CreatedAt)
			assert.Equal(t, createdPeriod.CreatedBy, confirmed.Period.CreatedBy, "the editor must not replace the original creator")
			assert.Equal(t, createdPeriod.CreateIdempotencyKey, confirmed.Period.CreateIdempotencyKey)
			assert.Equal(t, createdPeriod.CreateRequestHash, confirmed.Period.CreateRequestHash)
			assert.Equal(t, createdPeriod.CreateResultJSON, confirmed.Period.CreateResultJSON)
			assert.Equal(t, createdPeriod.SupersedesID, confirmed.Period.SupersedesID)
			assert.Equal(t, int64(199_123_456), confirmed.Period.AmountUSDMicros)
			require.NotNil(t, confirmed.PreviousPeriod, "the audit receives the full previous period")
			assert.Equal(t, createdPeriod, *confirmed.PreviousPeriod)
			assert.Equal(t, "planned", confirmed.PreviousPeriod.PaymentStatus)
			assert.Equal(t, int64(200_000_000), confirmed.PreviousPeriod.AmountUSDMicros)
			var periodCount int64
			require.NoError(t, db.Model(&SubscriptionCostPeriod{}).Where("resource_id = ?", resource.ID).Count(&periodCount).Error)
			assert.Equal(t, int64(1), periodCount, "editing must not append a superseded period")
			assert.Equal(t, int64(3), confirmed.ResourceRevision)
			oldReplay, err := SaveCostPeriod(db, resource.ID, 0, 1, SubscriptionCostPeriod{PeriodStart: start, PeriodEnd: end, AmountUSDMicros: 200_000_000, PaymentStatus: "planned"}, "period-1", 1)
			require.NoError(t, err)
			assert.Equal(t, saved, oldReplay, "a corrected period does not rewrite its original idempotent response")
			// Old replacement records may exist from a previous deployment. They
			// remain stored but must not become billable, visible active periods.
			require.NoError(t, db.Create(&[]SubscriptionCostPeriod{
				{ResourceID: resource.ID, PeriodStart: start, PeriodEnd: end, AmountUSDMicros: 200_000_000, PaymentStatus: "planned", RecordStatus: "superseded", Note: "Legacy replacement history"},
				{ResourceID: resource.ID, PeriodStart: end, PeriodEnd: end + 28*86400, AmountUSDMicros: 200_000_000, PaymentStatus: "confirmed", RecordStatus: "active"},
			}).Error)
			beforeConflict, err := GetCostRevision(db)
			require.NoError(t, err)
			overlapping := period
			overlapping.PeriodEnd = end + 86400
			overlapping.Note = "An overlapping update must be rejected"
			_, err = SaveCostPeriod(db, resource.ID, confirmed.Period.ID, 3, overlapping, "", 2)
			assert.ErrorIs(t, err, ErrCostPeriodOverlap)
			var unchanged SubscriptionCostPeriod
			require.NoError(t, db.First(&unchanged, confirmed.Period.ID).Error)
			assert.Equal(t, confirmed.Period, unchanged, "a rejected update leaves the active period unchanged")
			afterConflict, err := GetCostRevision(db)
			require.NoError(t, err)
			assert.Equal(t, beforeConflict, afterConflict)
			for _, channel := range channels {
				require.NoError(t, SaveChannelCostPolicy(db, channel.Id, 0, 3, ChannelCostPolicy{CostMode: CostModeSubscription, SubscriptionResourceID: &resource.ID, EffectiveFrom: start}, 1))
			}
			middle, err := ParseCostDate("2027-02-15")
			require.NoError(t, err)
			require.NoError(t, SaveChannelCostPolicy(db, channels[0].Id, 1, 0, ChannelCostPolicy{CostMode: CostModeMetered, EffectiveFrom: middle}, 1))
			assert.ErrorIs(t, SaveChannelCostPolicy(db, channels[0].Id, 1, 0, ChannelCostPolicy{CostMode: CostModeMetered, EffectiveFrom: middle}, 1), ErrCostConflict)
			configuration, err := LoadCostConfiguration(db, start+86400, end)
			require.NoError(t, err)
			require.Len(t, configuration.Periods, 1, "one resource fee despite two channel bindings")
			assert.Equal(t, confirmed.Period.ID, configuration.Periods[0].ID)
			require.Len(t, configuration.Policies, 3)
			assert.Equal(t, &middle, configuration.Policies[0].EffectiveTo)
			assert.Equal(t, CostModeSubscription, configuration.Policies[0].CostMode)
			assert.Equal(t, CostModeMetered, configuration.Policies[1].CostMode)
			_, archived, err := UpdateCostResource(db, resource.ID, 3, func(row *SubscriptionCostResource) error { row.Status = "archived"; return nil })
			require.NoError(t, err)
			require.NoError(t, db.Delete(&Channel{}, channels[0].Id).Error)
			configuration, err = LoadCostConfiguration(db, start, end)
			require.NoError(t, err)
			assert.Len(t, configuration.Periods, 1, "archiving does not erase paid coverage")
			assert.Len(t, configuration.Policies, 3, "deleted channels retain their historical bindings")
			assert.ErrorIs(t, SaveChannelCostPolicy(db, channels[1].Id, 1, archived.Revision, ChannelCostPolicy{CostMode: CostModeSubscription, SubscriptionResourceID: &resource.ID, EffectiveFrom: middle}, 1), ErrCostConflict)
			require.NoError(t, db.AutoMigrate(models...))
			require.NoError(t, db.AutoMigrate(models...))
			var migrated SubscriptionCostResource
			require.NoError(t, db.First(&migrated, resource.ID).Error)
			assert.Equal(t, archived.MonthlyAmountUSDMicros, migrated.MonthlyAmountUSDMicros)
			assert.Equal(t, archived.Revision, migrated.Revision)

			t.Run("concurrent revision", func(t *testing.T) {
				input.IdentityKey = "concurrent"
				other, err := CreateCostResource(db, input, 1)
				require.NoError(t, err)
				results := make(chan error, 2)
				var workers sync.WaitGroup
				for _, key := range []string{"first", "second"} {
					workers.Go(func() { _, err := SaveCostPeriod(db, other.ID, 0, 1, period, key, 1); results <- err })
				}
				workers.Wait()
				close(results)
				var success, conflicts int
				for err := range results {
					if err == nil {
						success++
					} else {
						assert.ErrorIs(t, err, ErrCostConflict)
						conflicts++
					}
				}
				assert.Equal(t, 1, success)
				assert.Equal(t, 1, conflicts)
			})

			t.Run("renewal keeps original anchor", func(t *testing.T) {
				input.IdentityKey, input.RecurrenceKind, input.AnchorDate, input.AutoRenewPlanned = "renewal", "calendar_month", "2027-01-31", true
				plannedResource, err := CreateCostResource(db, input, 1)
				require.NoError(t, err)
				now, err := ParseCostDate("2027-03-15")
				require.NoError(t, err)
				created, err := GeneratePlannedCostPeriods(db, now)
				require.NoError(t, err)
				assert.Equal(t, 2, created)
				created, err = GeneratePlannedCostPeriods(db, now)
				require.NoError(t, err)
				assert.Zero(t, created)
				var periods []SubscriptionCostPeriod
				require.NoError(t, db.Where("resource_id = ? AND record_status = ?", plannedResource.ID, "active").Order("period_start").Find(&periods).Error)
				require.Len(t, periods, 2)
				assert.Equal(t, "2027-02-28", FormatCostDate(periods[0].PeriodStart))
				assert.Equal(t, "2027-03-31", FormatCostDate(periods[0].PeriodEnd))
				assert.Equal(t, "2027-04-30", FormatCostDate(periods[1].PeriodEnd))
				assert.Equal(t, "planned", periods[0].PaymentStatus)

				input.IdentityKey, input.RecurrenceKind, input.AnchorDate, input.RecurrenceDays = "fixed-renewal", "fixed_days", "2027-01-01", 30
				fixed, err := CreateCostResource(db, input, 1)
				require.NoError(t, err)
				created, err = GeneratePlannedCostPeriods(db, now)
				require.NoError(t, err)
				assert.Equal(t, 2, created)
				periods = nil
				require.NoError(t, db.Where("resource_id = ?", fixed.ID).Order("period_start").Find(&periods).Error)
				require.Len(t, periods, 2)
				assert.Equal(t, "2027-03-02", FormatCostDate(periods[0].PeriodStart))
				assert.Equal(t, "2027-04-01", FormatCostDate(periods[0].PeriodEnd))

				input.IdentityKey, input.AnchorDate = "future-renewal", "2028-01-01"
				future, err := CreateCostResource(db, input, 1)
				require.NoError(t, err)
				created, err = GeneratePlannedCostPeriods(db, now)
				require.NoError(t, err)
				assert.Equal(t, 1, created, "before the anchor only the first upcoming period is planned")
				require.NoError(t, db.First(&future, future.ID).Error)
				_, _, err = UpdateCostResource(db, future.ID, future.Revision, func(row *SubscriptionCostResource) error { row.Status = "archived"; return nil })
				require.NoError(t, err)
				created, err = GeneratePlannedCostPeriods(db, now)
				require.NoError(t, err)
				assert.Zero(t, created, "repeated maintenance and archived resources do not add periods")
			})
		})
	}
}

func TestCostInputValidation(t *testing.T) {
	for _, input := range []string{"-1", "1.0000001", "1000000.000001", "1e99999999", "NaN", "", "+1"} {
		_, err := ParseCostAmount(input)
		assert.ErrorIs(t, err, ErrCostInvalid, input)
	}
	amount, err := ParseCostAmount("200.000001")
	require.NoError(t, err)
	assert.Equal(t, int64(200_000_001), amount)
	assert.Equal(t, "200.000001", FormatCostAmount(amount))
	for _, input := range []string{"2027-02-29", "2027-1-31", "2027-01-31T00:00:00Z"} {
		_, err := ParseCostDate(input)
		assert.ErrorIs(t, err, ErrCostInvalid, input)
	}
}
