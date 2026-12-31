package model

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const CostModeMetered = "metered"
const CostModeSubscription = "subscription"
const costRevisionKey = "ChannelCostRevision"

var ErrCostConflict = errors.New("Cost configuration changed. Refresh and try again.")
var ErrCostPeriodOverlap = errors.New("The subscription period overlaps an existing period.")
var ErrCostInvalid = errors.New("Invalid cost configuration.")

// SubscriptionCostResource owns a subscription's fees, independently of its
// channel bindings. Planned renewal settings do not rewrite actual periods.
type SubscriptionCostResource struct {
	ID                     int64  `json:"id"`
	Name                   string `json:"name" gorm:"type:varchar(255);not null"`
	ProviderCode           string `json:"provider_code" gorm:"type:varchar(64);not null"`
	IdentityKind           string `json:"identity_kind" gorm:"type:varchar(16);not null"`
	IdentityKey            string `json:"identity_key" gorm:"type:varchar(128);not null"`
	IdentityFingerprint    string `json:"-" gorm:"type:char(64);not null;uniqueIndex"`
	Status                 string `json:"status" gorm:"type:varchar(16);not null"`
	Revision               int64  `json:"revision,string" gorm:"type:bigint;not null"`
	MonthlyAmountUSDMicros int64  `json:"-" gorm:"type:bigint;not null"`
	RecurrenceKind         string `json:"recurrence_kind" gorm:"type:varchar(24);not null"`
	AnchorDate             string `json:"anchor_date" gorm:"type:varchar(10);not null"`
	RecurrenceDays         int    `json:"recurrence_days" gorm:"not null"`
	AutoRenewPlanned       bool   `json:"auto_renew_planned"`
	CreateRequestHash      string `json:"-" gorm:"type:char(64);not null"`
	CreateResultJSON       string `json:"-" gorm:"type:text;not null"`
	CreatedBy              int    `json:"created_by"`
	CreatedAt              int64  `json:"created_at" gorm:"type:bigint"`
	UpdatedAt              int64  `json:"updated_at" gorm:"type:bigint"`
}

type SubscriptionCostPeriod struct {
	ID                   int64   `json:"id"`
	ResourceID           int64   `json:"resource_id" gorm:"type:bigint;not null;index:idx_cost_period_window,priority:1;uniqueIndex:uq_cost_period_request,priority:1"`
	PeriodStart          int64   `json:"period_start" gorm:"type:bigint;not null;index:idx_cost_period_window,priority:3"`
	PeriodEnd            int64   `json:"period_end" gorm:"type:bigint;not null;index"`
	AmountUSDMicros      int64   `json:"-" gorm:"type:bigint;not null"`
	PaymentStatus        string  `json:"payment_status" gorm:"type:varchar(16);not null"`
	RecordStatus         string  `json:"record_status" gorm:"type:varchar(16);not null;index:idx_cost_period_window,priority:2"`
	SupersedesID         *int64  `json:"supersedes_id" gorm:"type:bigint"`
	Note                 string  `json:"note" gorm:"type:varchar(512);not null"`
	CreateIdempotencyKey *string `json:"-" gorm:"type:varchar(64);uniqueIndex:uq_cost_period_request,priority:2"`
	CreateRequestHash    string  `json:"-" gorm:"type:char(64);not null"`
	CreateResultJSON     string  `json:"-" gorm:"type:text;not null"`
	CreatedBy            int     `json:"created_by"`
	CreatedAt            int64   `json:"created_at" gorm:"type:bigint"`
}

// ChannelCostPolicy also stores historical resource bindings. A missing policy
// means metered; an invalid subscription policy must never fall back to metered.
type ChannelCostPolicy struct {
	ID                     int64  `json:"id"`
	ChannelID              int    `json:"channel_id" gorm:"not null;index:idx_channel_cost_window,priority:1"`
	ChannelNameSnapshot    string `json:"channel_name_snapshot" gorm:"type:varchar(255);not null"`
	CostMode               string `json:"cost_mode" gorm:"type:varchar(24);not null"`
	SubscriptionResourceID *int64 `json:"subscription_resource_id" gorm:"type:bigint;index"`
	EffectiveFrom          int64  `json:"effective_from" gorm:"type:bigint;not null;index:idx_channel_cost_window,priority:3"`
	EffectiveTo            *int64 `json:"effective_to" gorm:"type:bigint;index"`
	RecordStatus           string `json:"record_status" gorm:"type:varchar(16);not null;index:idx_channel_cost_window,priority:2"`
	SupersedesID           *int64 `json:"supersedes_id" gorm:"type:bigint"`
	CreatedBy              int    `json:"created_by"`
	CreatedAt              int64  `json:"created_at" gorm:"type:bigint"`
}

type CostConfiguration struct {
	Revision  int64
	Resources []SubscriptionCostResource
	Periods   []SubscriptionCostPeriod
	Policies  []ChannelCostPolicy
}

// LoadChannelCostModes resolves current policies in one query. A channel with
// no effective policy uses metered costs, including when its policy is future.
func LoadChannelCostModes(db *gorm.DB, channelIDs []int, at int64) (map[int]string, error) {
	modes := make(map[int]string, len(channelIDs))
	for _, id := range channelIDs {
		modes[id] = CostModeMetered
	}
	if len(channelIDs) == 0 {
		return modes, nil
	}
	var policies []ChannelCostPolicy
	err := db.Select("channel_id", "cost_mode").
		Where("channel_id IN ? AND record_status = ? AND effective_from <= ? AND (effective_to IS NULL OR effective_to > ?)", channelIDs, "active", at, at).
		Order("effective_from ASC, id ASC").Find(&policies).Error
	if err != nil {
		return nil, err
	}
	for _, policy := range policies {
		modes[policy.ChannelID] = policy.CostMode
	}
	return modes, nil
}

func GetCostRevision(db *gorm.DB) (int64, error) {
	return readCostRevision(db, costRevisionKey)
}

func GetChannelCostRevision(db *gorm.DB, channelID int) (int64, error) {
	return readCostRevision(db, fmt.Sprintf("ChannelCostRevision:%d", channelID))
}

func readCostRevision(db *gorm.DB, key string) (int64, error) {
	var row Option
	err := db.Where(map[string]any{"key": key}).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	revision, err := strconv.ParseInt(row.Value, 10, 64)
	if err != nil || revision < 0 {
		return 0, ErrCostInvalid
	}
	return revision, nil
}

// costTransaction serializes the low-frequency configuration writes across
// instances. The database row, rather than OptionMap, is authoritative.
func costTransaction(db *gorm.DB, write func(*gorm.DB) error) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&Option{Key: costRevisionKey, Value: "0"}).Error; err != nil {
			return err
		}
		var row Option
		if err := lockForUpdate(tx).Where(map[string]any{"key": costRevisionKey}).First(&row).Error; err != nil {
			return err
		}
		revision, err := strconv.ParseInt(row.Value, 10, 64)
		if err != nil || revision < 0 || revision == int64(^uint64(0)>>1) {
			return ErrCostInvalid
		}
		result := tx.Model(&Option{}).Where(map[string]any{"key": costRevisionKey, "value": row.Value}).Update("value", strconv.FormatInt(revision+1, 10))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrCostConflict
		}
		return write(tx)
	})
}

func ParseCostDate(value string) (int64, error) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return 0, err
	}
	date, err := time.ParseInLocation("2006-01-02", value, location)
	if err != nil || date.Format("2006-01-02") != value || date.Unix() <= 0 {
		return 0, ErrCostInvalid
	}
	return date.Unix(), nil
}

func FormatCostDate(value int64) string {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return ""
	}
	return time.Unix(value, 0).In(location).Format("2006-01-02")
}

func ParseCostAmount(value string) (int64, error) {
	if value == "" || len(value) > 30 {
		return 0, ErrCostInvalid
	}
	dots := 0
	for _, char := range value {
		if char == '.' {
			dots++
			continue
		}
		if char < '0' || char > '9' {
			return 0, ErrCostInvalid
		}
	}
	if dots > 1 {
		return 0, ErrCostInvalid
	}
	amount, err := decimal.NewFromString(value)
	if err != nil || amount.IsNegative() || amount.GreaterThan(decimal.NewFromInt(1_000_000)) || !amount.Equal(amount.Truncate(6)) {
		return 0, ErrCostInvalid
	}
	return amount.Mul(decimal.NewFromInt(1_000_000)).IntPart(), nil
}

func FormatCostAmount(micros int64) string {
	return decimal.NewFromInt(micros).Div(decimal.NewFromInt(1_000_000)).StringFixed(6)
}

func LoadCostConfiguration(db *gorm.DB, from, to int64) (CostConfiguration, error) {
	result := CostConfiguration{Resources: []SubscriptionCostResource{}, Periods: []SubscriptionCostPeriod{}, Policies: []ChannelCostPolicy{}}
	var err error
	if result.Revision, err = GetCostRevision(db); err != nil {
		return result, err
	}
	if err = db.Order("id").Find(&result.Resources).Error; err != nil {
		return result, err
	}
	if err = db.Where("record_status = ? AND payment_status <> ? AND period_start < ? AND period_end > ?", "active", "void", to, from).Order("resource_id, period_start, id").Find(&result.Periods).Error; err != nil {
		return result, err
	}
	err = db.Where("record_status = ? AND effective_from < ? AND (effective_to IS NULL OR effective_to > ?)", "active", to, from).Order("channel_id, effective_from, id").Find(&result.Policies).Error
	return result, err
}

func ValidateCostResource(resource *SubscriptionCostResource) error {
	resource.Name = strings.TrimSpace(resource.Name)
	resource.ProviderCode = strings.ToLower(strings.TrimSpace(resource.ProviderCode))
	resource.IdentityKey = strings.TrimSpace(resource.IdentityKey)
	if resource.Name == "" || len([]rune(resource.Name)) > 255 || resource.ProviderCode == "" || len(resource.ProviderCode) > 64 || resource.IdentityKey == "" || len(resource.IdentityKey) > 128 || (resource.IdentityKind != "managed" && resource.IdentityKind != "provider") {
		return ErrCostInvalid
	}
	if resource.Status != "active" && resource.Status != "archived" {
		return ErrCostInvalid
	}
	if resource.MonthlyAmountUSDMicros < 0 || resource.MonthlyAmountUSDMicros > 1_000_000_000_000 {
		return ErrCostInvalid
	}
	switch resource.RecurrenceKind {
	case "manual":
		if resource.AutoRenewPlanned {
			return ErrCostInvalid
		}
	case "calendar_month", "fixed_days":
		if _, err := ParseCostDate(resource.AnchorDate); err != nil {
			return err
		}
		if resource.RecurrenceKind == "fixed_days" && (resource.RecurrenceDays < 1 || resource.RecurrenceDays > 366) {
			return ErrCostInvalid
		}
	default:
		return ErrCostInvalid
	}
	identity, _ := common.Marshal([]string{resource.ProviderCode, resource.IdentityKind, resource.IdentityKey})
	resource.IdentityFingerprint = fmt.Sprintf("%x", sha256.Sum256(identity))
	return nil
}

func CreateCostResource(db *gorm.DB, resource SubscriptionCostResource, actorID int) (SubscriptionCostResource, error) {
	if err := ValidateCostResource(&resource); err != nil {
		return resource, err
	}
	encoded, err := common.Marshal(resource)
	if err != nil {
		return resource, err
	}
	// Amount is intentionally absent from the public model JSON.
	requestHash := fmt.Sprintf("%x", sha256.Sum256(append(encoded, []byte(strconv.FormatInt(resource.MonthlyAmountUSDMicros, 10))...)))
	err = costTransaction(db, func(tx *gorm.DB) error {
		var existing SubscriptionCostResource
		findErr := tx.Where("identity_fingerprint = ?", resource.IdentityFingerprint).First(&existing).Error
		if findErr == nil {
			if existing.CreateRequestHash != requestHash {
				return ErrCostConflict
			}
			var replay struct {
				SubscriptionCostResource
				AmountMicros int64 `json:"amount_micros"`
			}
			if err := common.UnmarshalJsonStr(existing.CreateResultJSON, &replay); err != nil {
				return err
			}
			resource = replay.SubscriptionCostResource
			resource.MonthlyAmountUSDMicros = replay.AmountMicros
			return nil
		}
		if !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}
		resource.ID = 0
		resource.Revision = 1
		resource.CreatedBy = actorID
		resource.CreatedAt = common.GetTimestamp()
		resource.UpdatedAt = resource.CreatedAt
		resource.CreateRequestHash = requestHash
		if err := tx.Create(&resource).Error; err != nil {
			return err
		}
		// Preserve all financial fields for exact idempotent replay.
		result, err := common.Marshal(struct {
			SubscriptionCostResource
			AmountMicros int64 `json:"amount_micros"`
		}{resource, resource.MonthlyAmountUSDMicros})
		if err != nil {
			return err
		}
		resource.CreateResultJSON = string(result)
		return tx.Model(&resource).Update("create_result_json", resource.CreateResultJSON).Error
	})
	return resource, err
}

func UpdateCostResource(db *gorm.DB, id, expectedRevision int64, update func(*SubscriptionCostResource) error) (SubscriptionCostResource, SubscriptionCostResource, error) {
	var before, after SubscriptionCostResource
	err := costTransaction(db, func(tx *gorm.DB) error {
		if err := tx.First(&before, id).Error; err != nil {
			return err
		}
		if before.Revision != expectedRevision {
			return ErrCostConflict
		}
		after = before
		if err := update(&after); err != nil {
			return err
		}
		if err := ValidateCostResource(&after); err != nil {
			return err
		}
		after.Revision++
		after.UpdatedAt = common.GetTimestamp()
		return tx.Save(&after).Error
	})
	return before, after, err
}

func SaveChannelCostPolicy(db *gorm.DB, channelID int, expectedChannelRevision, expectedResourceRevision int64, policy ChannelCostPolicy, actorID int) error {
	date, err := ParseCostDate(FormatCostDate(policy.EffectiveFrom))
	if err != nil || date != policy.EffectiveFrom || (policy.CostMode != CostModeMetered && policy.CostMode != CostModeSubscription) || (policy.CostMode == CostModeMetered && policy.SubscriptionResourceID != nil) || (policy.CostMode == CostModeSubscription && (policy.SubscriptionResourceID == nil || *policy.SubscriptionResourceID <= 0)) {
		return ErrCostInvalid
	}
	return costTransaction(db, func(tx *gorm.DB) error {
		var channel Channel
		if err := tx.Select("id", "name").First(&channel, channelID).Error; err != nil {
			return err
		}
		revision, err := GetChannelCostRevision(tx, channelID)
		if err != nil {
			return err
		}
		if revision != expectedChannelRevision {
			return ErrCostConflict
		}
		if policy.CostMode == CostModeSubscription {
			var resource SubscriptionCostResource
			if err := tx.First(&resource, *policy.SubscriptionResourceID).Error; err != nil {
				return err
			}
			if resource.Status != "active" || resource.Revision != expectedResourceRevision {
				return ErrCostConflict
			}
		}
		var policies []ChannelCostPolicy
		if err := tx.Where("channel_id = ? AND record_status = ?", channelID, "active").Order("effective_from").Find(&policies).Error; err != nil {
			return err
		}
		// A change takes effect until the next already-scheduled boundary.
		// Earlier facts are preserved as new historical interval versions.
		for _, old := range policies {
			if old.EffectiveFrom > policy.EffectiveFrom {
				boundary := old.EffectiveFrom
				policy.EffectiveTo = &boundary
				break
			}
		}
		for _, old := range policies {
			if old.EffectiveFrom > policy.EffectiveFrom || (old.EffectiveTo != nil && *old.EffectiveTo <= policy.EffectiveFrom) {
				continue
			}
			if err := tx.Model(&old).Update("record_status", "superseded").Error; err != nil {
				return err
			}
			if old.EffectiveFrom < policy.EffectiveFrom {
				oldID := old.ID
				old.ID = 0
				old.SupersedesID = &oldID
				old.RecordStatus = "active"
				boundary := policy.EffectiveFrom
				old.EffectiveTo = &boundary
				old.CreatedBy = actorID
				old.CreatedAt = common.GetTimestamp()
				if err := tx.Create(&old).Error; err != nil {
					return err
				}
			}
		}
		policy.ID = 0
		policy.ChannelID = channelID
		policy.ChannelNameSnapshot = channel.Name
		policy.RecordStatus = "active"
		policy.CreatedBy = actorID
		policy.CreatedAt = common.GetTimestamp()
		if err := tx.Create(&policy).Error; err != nil {
			return err
		}
		key := fmt.Sprintf("ChannelCostRevision:%d", channelID)
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value"})}).Create(&Option{Key: key, Value: strconv.FormatInt(revision+1, 10)}).Error
	})
}

type CostPeriodResult struct {
	Period           SubscriptionCostPeriod
	ResourceRevision int64
	PreviousPeriod   *SubscriptionCostPeriod `json:"-"`
}

func SaveCostPeriod(db *gorm.DB, resourceID, periodID, expectedRevision int64, period SubscriptionCostPeriod, idempotencyKey string, actorID int) (CostPeriodResult, error) {
	result := CostPeriodResult{}
	start, err := ParseCostDate(FormatCostDate(period.PeriodStart))
	if err != nil || start != period.PeriodStart {
		return result, ErrCostInvalid
	}
	end, err := ParseCostDate(FormatCostDate(period.PeriodEnd))
	location, locationErr := time.LoadLocation("Asia/Shanghai")
	if err != nil || locationErr != nil || end != period.PeriodEnd || end <= start || time.Unix(end, 0).After(time.Unix(start, 0).In(location).AddDate(0, 0, 366)) || period.AmountUSDMicros < 0 || period.AmountUSDMicros > 1_000_000_000_000 || len([]rune(period.Note)) > 512 || (period.PaymentStatus != "planned" && period.PaymentStatus != "confirmed" && period.PaymentStatus != "void") {
		return result, ErrCostInvalid
	}
	if periodID == 0 && (idempotencyKey == "" || len(idempotencyKey) > 64) || periodID > 0 && strings.TrimSpace(period.Note) == "" {
		return result, ErrCostInvalid
	}
	request, _ := common.Marshal([]any{resourceID, start, end, period.AmountUSDMicros, period.PaymentStatus, period.Note})
	requestHash := fmt.Sprintf("%x", sha256.Sum256(request))
	err = costTransaction(db, func(tx *gorm.DB) error {
		if periodID == 0 {
			var existing SubscriptionCostPeriod
			findErr := tx.Where("resource_id = ? AND create_idempotency_key = ?", resourceID, idempotencyKey).First(&existing).Error
			if findErr == nil {
				if existing.CreateRequestHash != requestHash {
					return ErrCostConflict
				}
				var replay struct {
					Period           SubscriptionCostPeriod
					AmountMicros     int64
					ResourceRevision int64
				}
				if err := common.UnmarshalJsonStr(existing.CreateResultJSON, &replay); err != nil {
					return err
				}
				replay.Period.AmountUSDMicros = replay.AmountMicros
				replay.Period.CreateIdempotencyKey = existing.CreateIdempotencyKey
				replay.Period.CreateRequestHash = existing.CreateRequestHash
				result = CostPeriodResult{Period: replay.Period, ResourceRevision: replay.ResourceRevision}
				return nil
			}
			if !errors.Is(findErr, gorm.ErrRecordNotFound) {
				return findErr
			}
		}
		var resource SubscriptionCostResource
		if err := tx.First(&resource, resourceID).Error; err != nil {
			return err
		}
		if resource.Revision != expectedRevision {
			return ErrCostConflict
		}
		var previous *SubscriptionCostPeriod
		if periodID > 0 {
			previous = &SubscriptionCostPeriod{}
			if err := tx.Where("id = ? AND resource_id = ? AND record_status = ?", periodID, resourceID, "active").First(previous).Error; err != nil {
				return err
			}
		}
		if period.PaymentStatus != "void" {
			var count int64
			if err := tx.Model(&SubscriptionCostPeriod{}).Where("resource_id = ? AND record_status = ? AND payment_status <> ? AND period_start < ? AND period_end > ? AND id <> ?", resourceID, "active", "void", end, start, periodID).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return ErrCostPeriodOverlap
			}
		}
		if previous != nil {
			// Only financial inputs change. Preserve the original identity,
			// creator and POST replay metadata, including on legacy active rows.
			updated := *previous
			updated.PeriodStart = period.PeriodStart
			updated.PeriodEnd = period.PeriodEnd
			updated.AmountUSDMicros = period.AmountUSDMicros
			updated.PaymentStatus = period.PaymentStatus
			updated.Note = period.Note
			period = updated
			if err := tx.Model(&SubscriptionCostPeriod{}).Where("id = ?", period.ID).Updates(map[string]any{
				"period_start": period.PeriodStart, "period_end": period.PeriodEnd,
				"amount_usd_micros": period.AmountUSDMicros, "payment_status": period.PaymentStatus, "note": period.Note,
			}).Error; err != nil {
				return err
			}
		} else {
			period.ID = 0
			period.ResourceID = resourceID
			period.RecordStatus = "active"
			period.CreatedBy = actorID
			period.CreatedAt = common.GetTimestamp()
			period.CreateIdempotencyKey = &idempotencyKey
			period.CreateRequestHash = requestHash
			if err := tx.Create(&period).Error; err != nil {
				return err
			}
		}
		resource.Revision++
		if err := tx.Model(&resource).Updates(map[string]any{"revision": resource.Revision, "updated_at": common.GetTimestamp()}).Error; err != nil {
			return err
		}
		result = CostPeriodResult{Period: period, ResourceRevision: resource.Revision, PreviousPeriod: previous}
		if periodID > 0 {
			return nil
		}
		replay, err := common.Marshal(struct {
			Period           SubscriptionCostPeriod
			AmountMicros     int64
			ResourceRevision int64
		}{period, period.AmountUSDMicros, resource.Revision})
		if err != nil {
			return err
		}
		return tx.Model(&period).Update("create_result_json", string(replay)).Error
	})
	return result, err
}

// costRenewalBoundary always refers back to the original anchor. January 31
// therefore becomes February 28 and then March 31, rather than March 28.
func costRenewalBoundary(anchor time.Time, kind string, days, index int) time.Time {
	if kind == "fixed_days" {
		return anchor.AddDate(0, 0, index*days)
	}
	month := time.Date(anchor.Year(), anchor.Month()+time.Month(index), 1, 0, 0, 0, 0, anchor.Location())
	day := min(anchor.Day(), month.AddDate(0, 1, -1).Day())
	return time.Date(month.Year(), month.Month(), day, 0, 0, 0, 0, anchor.Location())
}

// GeneratePlannedCostPeriods fills only the current and next anchor-based
// periods, once per resource. It neither confirms payment nor backfills an
// unbounded historical/future series. Manual or already-covered periods win.
func GeneratePlannedCostPeriods(db *gorm.DB, now int64) (int, error) {
	var resources []SubscriptionCostResource
	if err := db.Where("status = ? AND auto_renew_planned = ?", "active", true).Find(&resources).Error; err != nil {
		return 0, err
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return 0, err
	}
	today := time.Unix(now, 0).In(location)
	created := 0
	for _, resource := range resources {
		if resource.RecurrenceKind == "manual" {
			continue
		}
		if err := ValidateCostResource(&resource); err != nil {
			return created, err
		}
		anchor, err := time.ParseInLocation("2006-01-02", resource.AnchorDate, location)
		if err != nil {
			return created, err
		}
		index := max(0, (today.Year()-anchor.Year())*12+int(today.Month()-anchor.Month()))
		if resource.RecurrenceKind == "fixed_days" {
			// Calendar-day ordinals avoid historical Shanghai DST offsets
			// changing an N-day renewal boundary.
			day := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
			anchorDay := time.Date(anchor.Year(), anchor.Month(), anchor.Day(), 0, 0, 0, 0, time.UTC)
			index = max(0, int(day.Sub(anchorDay).Hours()/24)/resource.RecurrenceDays)
		}
		if index > 0 && costRenewalBoundary(anchor, resource.RecurrenceKind, resource.RecurrenceDays, index).After(today) {
			index--
		}
		count := 2
		if today.Before(anchor) {
			count = 1
		}
		for offset := range count {
			start := costRenewalBoundary(anchor, resource.RecurrenceKind, resource.RecurrenceDays, index+offset).Unix()
			end := costRenewalBoundary(anchor, resource.RecurrenceKind, resource.RecurrenceDays, index+offset+1).Unix()
			key := fmt.Sprintf("renewal:%d:%d:%d", resource.ID, start, end)
			var existing int64
			if err := db.Model(&SubscriptionCostPeriod{}).Where("resource_id = ? AND ((record_status = ? AND payment_status <> ? AND period_start < ? AND period_end > ?) OR create_idempotency_key = ?)", resource.ID, "active", "void", end, start, key).Count(&existing).Error; err != nil {
				return created, err
			}
			if existing > 0 {
				continue
			}
			result, err := SaveCostPeriod(db, resource.ID, 0, resource.Revision, SubscriptionCostPeriod{PeriodStart: start, PeriodEnd: end, AmountUSDMicros: resource.MonthlyAmountUSDMicros, PaymentStatus: "planned"}, key, 0)
			if errors.Is(err, ErrCostConflict) || errors.Is(err, ErrCostPeriodOverlap) {
				// Another maintainer or an administrator won. Retry the fresh
				// configuration on the next scheduled pass.
				break
			}
			if err != nil {
				return created, err
			}
			resource.Revision = result.ResourceRevision
			created++
		}
	}
	return created, nil
}
