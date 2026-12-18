package enterprise

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

const CostFactVersion = "hourly-facts-funding-v2"

// CostFactSourceStoreID identifies a source without storing its credentials.
// Credentials and connection options do not identify a database. An explicit
// identity also supports a logical source accessed through changing endpoints.
func CostFactSourceStoreID() string {
	if configured := os.Getenv("COST_FACT_SOURCE_STORE_ID"); configured != "" {
		digest := sha256.Sum256([]byte(configured))
		return fmt.Sprintf("source:%x", digest)
	}
	source := os.Getenv("LOG_SQL_DSN")
	if source == "" {
		source = os.Getenv("SQL_DSN")
	}
	identity := []string{"invalid-source"}
	switch {
	case source == "" || strings.HasPrefix(source, "local"):
		// chooseDB uses SQLitePath, including its default and CLI initialization,
		// rather than reading SQLITE_PATH directly at connection time.
		file, _, _ := strings.Cut(common.SQLitePath, "?")
		if parsed, err := url.Parse(file); err == nil && parsed.Scheme == "file" {
			if parsed.Opaque != "" {
				file = parsed.Opaque
			} else {
				file = parsed.Path
				if parsed.Host != "" && parsed.Host != "localhost" {
					file = "//" + parsed.Host + file
				}
			}
		}
		if file != ":memory:" {
			if runtime.GOOS == "windows" && len(file) >= 3 && file[0] == '/' && file[2] == ':' {
				file = file[1:]
			}
			file = filepath.FromSlash(file)
			if absolute, err := filepath.Abs(file); err == nil {
				file = absolute
			}
		}
		identity = []string{"sqlite", file}
	case strings.HasPrefix(source, "postgres://") || strings.HasPrefix(source, "postgresql://"):
		if configuration, err := pgconn.ParseConfig(source); err == nil {
			database := configuration.Database
			if database == "" {
				// PostgreSQL defaults the database to the authenticated user.
				database = configuration.User
			}
			host := configuration.Host
			if !strings.ContainsAny(host, "/\\") {
				host = strings.ToLower(host)
			}
			identity = []string{"postgres", host, strconv.Itoa(int(configuration.Port)), database}
		}
	case strings.HasPrefix(source, "clickhouse://"), strings.HasPrefix(source, "tcp://"), strings.HasPrefix(source, "http://"), strings.HasPrefix(source, "https://"):
		if parsed, err := url.Parse(source); err == nil {
			database := strings.TrimPrefix(parsed.Path, "/")
			if values, exists := parsed.Query()["database"]; exists && len(values) > 0 {
				database = values[0]
			}
			if database == "" {
				database = "default"
			}
			identity = []string{"clickhouse", strings.ToLower(parsed.Host), database}
		}
	default:
		if configuration, err := mysqldriver.ParseDSN(source); err == nil {
			address := configuration.Addr
			if configuration.Net == "tcp" {
				address = strings.ToLower(address)
			}
			identity = []string{"mysql", configuration.Net, address, configuration.DBName}
		}
	}
	// Invalid DSNs cannot open a source. Never hash the original DSN as a
	// fallback, which would make even credential changes alter its identity.
	return fmt.Sprintf("source:%x", sha256.Sum256(fmt.Appendf(nil, "%q", identity)))
}

type CostFactDataset struct {
	ID                 int64  `json:"id" gorm:"primaryKey"`
	SourceStoreID      string `json:"source_store_id" gorm:"type:varchar(72);not null;uniqueIndex:uq_cost_fact_dataset,priority:1"`
	FactVersion        string `json:"fact_version" gorm:"type:varchar(32);not null;uniqueIndex:uq_cost_fact_dataset,priority:2"`
	State              string `json:"state" gorm:"type:varchar(32);not null"`
	BootstrapFrom      int64  `json:"bootstrap_from" gorm:"type:bigint;not null"`
	BootstrapTo        int64  `json:"bootstrap_to" gorm:"type:bigint;not null"`
	LiveStart          int64  `json:"live_start" gorm:"type:bigint;not null"`
	LivePlannedThrough int64  `json:"live_planned_through" gorm:"type:bigint;not null"`
	CoverageRevision   int64  `json:"coverage_revision" gorm:"type:bigint;not null"`
	MetadataRevision   int64  `json:"metadata_revision" gorm:"type:bigint;not null"`
	PauseHistory       bool   `json:"pause_history" gorm:"not null"`
	Paused             bool   `json:"paused" gorm:"not null"`
	CreatedAt          int64  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt          int64  `json:"updated_at" gorm:"autoUpdateTime"`
}

func (CostFactDataset) TableName() string { return "enterprise_cost_fact_datasets" }

type CostFactPlan struct {
	ID               int64  `json:"id" gorm:"primaryKey"`
	DatasetID        int64  `json:"dataset_id" gorm:"type:bigint;not null;index:idx_cost_fact_plan_dataset"`
	Kind             string `json:"kind" gorm:"type:varchar(32);not null"`
	State            string `json:"state" gorm:"type:varchar(32);not null"`
	Trigger          string `json:"trigger" gorm:"type:varchar(32);not null"`
	From             int64  `json:"from" gorm:"column:range_from;type:bigint;not null"`
	To               int64  `json:"to" gorm:"column:range_to;type:bigint;not null"`
	TotalHours       int64  `json:"total_hours" gorm:"type:bigint;not null"`
	MaterializedFrom int64  `json:"materialized_from" gorm:"type:bigint;not null"`
	ProcessedHours   int64  `json:"processed_hours" gorm:"type:bigint;not null"`
	ReadyHours       int64  `json:"ready_hours" gorm:"type:bigint;not null"`
	SkippedHours     int64  `json:"skipped_hours" gorm:"type:bigint;not null"`
	FailedHours      int64  `json:"failed_hours" gorm:"type:bigint;not null"`
	PauseRequested   bool   `json:"pause_requested" gorm:"not null"`
	Priority         int    `json:"priority" gorm:"not null"`
	SourceEvidence   string `json:"source_evidence" gorm:"type:text"`
	LastRunTaskID    string `json:"last_run_task_id" gorm:"type:varchar(64)"`
	LastErrorCode    string `json:"last_error_code" gorm:"type:varchar(64)"`
	CreatedBy        int    `json:"created_by"`
	CreatedAt        int64  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt        int64  `json:"updated_at" gorm:"autoUpdateTime"`
	CompletedAt      int64  `json:"completed_at" gorm:"type:bigint;not null"`
}

func (CostFactPlan) TableName() string { return "enterprise_cost_fact_plans" }

type CostFactWindow struct {
	ID                    int64  `json:"id" gorm:"primaryKey"`
	DatasetID             int64  `json:"dataset_id" gorm:"type:bigint;not null;uniqueIndex:uq_cost_fact_window,priority:1;index:idx_cost_fact_window_state,priority:1"`
	HourStart             int64  `json:"hour_start" gorm:"type:bigint;not null;uniqueIndex:uq_cost_fact_window,priority:2;index:idx_cost_fact_window_state,priority:3"`
	HourEnd               int64  `json:"hour_end" gorm:"type:bigint;not null"`
	State                 string `json:"state" gorm:"type:varchar(32);not null;index:idx_cost_fact_window_state,priority:2"`
	SourceStatus          string `json:"source_status" gorm:"type:varchar(32);not null"`
	ActiveGeneration      string `json:"active_generation" gorm:"type:varchar(64)"`
	BuildingGeneration    string `json:"building_generation" gorm:"type:varchar(64)"`
	DirtySeq              int64  `json:"dirty_seq" gorm:"type:bigint;not null"`
	ProcessedSeq          int64  `json:"processed_seq" gorm:"type:bigint;not null"`
	ClaimEpoch            int64  `json:"claim_epoch" gorm:"type:bigint;not null"`
	ClaimOwner            string `json:"claim_owner" gorm:"type:varchar(128)"`
	ClaimTaskID           string `json:"claim_task_id" gorm:"type:varchar(64)"`
	ClaimUntil            int64  `json:"claim_until" gorm:"type:bigint;not null"`
	MembershipRevision    int64  `json:"membership_revision" gorm:"type:bigint;not null"`
	MembershipFingerprint string `json:"membership_fingerprint" gorm:"type:varchar(64)"`
	SourceSignature       string `json:"source_signature" gorm:"type:text"`
	FactDigest            string `json:"fact_digest" gorm:"type:varchar(64)"`
	RawRequestCount       string `json:"raw_request_count" gorm:"type:text"`
	RawQuota              string `json:"raw_quota" gorm:"type:text"`
	RawPromptTokens       string `json:"raw_prompt_tokens" gorm:"type:text"`
	RawCompletionTokens   string `json:"raw_completion_tokens" gorm:"type:text"`
	FactCount             int64  `json:"fact_count" gorm:"type:bigint;not null"`
	TaskRefCount          int64  `json:"task_ref_count" gorm:"type:bigint;not null"`
	RowCount              int64  `json:"row_count" gorm:"type:bigint;not null"`
	AttemptCount          int64  `json:"attempt_count" gorm:"type:bigint;not null"`
	SkipReasonCode        string `json:"skip_reason_code" gorm:"type:varchar(64)"`
	LastErrorSummary      string `json:"last_error_summary" gorm:"type:varchar(512)"`
	PublishedAt           int64  `json:"published_at" gorm:"type:bigint;not null"`
	LastAuditedAt         int64  `json:"last_audited_at" gorm:"type:bigint;not null"`
	CreatedAt             int64  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt             int64  `json:"updated_at" gorm:"autoUpdateTime"`
}

func (CostFactWindow) TableName() string { return "enterprise_cost_fact_windows" }

type CostHourFact struct {
	ID                      int64  `json:"id" gorm:"primaryKey"`
	DatasetID               int64  `json:"dataset_id" gorm:"type:bigint;not null;index:idx_cost_hour_fact_window,priority:1;uniqueIndex:uq_cost_hour_fact_bucket,priority:1"`
	HourStart               int64  `json:"hour_start" gorm:"type:bigint;not null;index:idx_cost_hour_fact_window,priority:2"`
	Generation              string `json:"generation" gorm:"type:varchar(64);not null;index:idx_cost_hour_fact_window,priority:3;uniqueIndex:uq_cost_hour_fact_bucket,priority:2"`
	BucketKey               string `json:"bucket_key" gorm:"type:varchar(64);not null;uniqueIndex:uq_cost_hour_fact_bucket,priority:3"`
	UserID                  int    `json:"user_id"`
	ChannelID               int    `json:"channel_id"`
	SegmentFrom             int64  `json:"segment_from" gorm:"type:bigint;not null"`
	SegmentTo               int64  `json:"segment_to" gorm:"type:bigint;not null"`
	DirectDepartmentIDs     string `json:"direct_department_ids" gorm:"type:text;not null"`
	DirectDepartmentSetHash string `json:"direct_department_set_hash" gorm:"type:varchar(64);not null"`
	BillingSource           string `json:"billing_source" gorm:"type:varchar(32)"`
	SubscriptionID          int    `json:"subscription_id"`
	SubscriptionSourceType  string `json:"subscription_source_type" gorm:"type:varchar(32)"`
	AllocationID            int    `json:"allocation_id"`
	TenantID                int    `json:"tenant_id"`
	DepartmentBudgetID      int    `json:"department_budget_id"`
	BudgetScope             string `json:"budget_scope" gorm:"type:varchar(16)"`
	BudgetType              string `json:"budget_type" gorm:"type:varchar(32)"`
	CostOwnerDepartmentID   int    `json:"cost_owner_department_id"`
	AttributionStatus       string `json:"attribution_status" gorm:"type:varchar(16)"`
	RawRequestCount         string `json:"raw_request_count" gorm:"type:text;not null"`
	RawQuota                string `json:"raw_quota" gorm:"type:text;not null"`
	RawPromptTokens         string `json:"raw_prompt_tokens" gorm:"type:text;not null"`
	RawCompletionTokens     string `json:"raw_completion_tokens" gorm:"type:text;not null"`
	NormalCount             int64  `json:"normal_count" gorm:"type:bigint;not null"`
	NormalPositiveQuota     string `json:"normal_positive_quota" gorm:"type:text;not null"`
	NormalNegativeCount     int64  `json:"normal_negative_count" gorm:"type:bigint;not null"`
	TaskClassifiedCount     int64  `json:"task_classified_count" gorm:"type:bigint;not null"`
	UnidentifiedTaskCount   int64  `json:"unidentified_task_count" gorm:"type:bigint;not null"`
	CreatedAt               int64  `json:"created_at" gorm:"autoCreateTime"`
}

func (CostHourFact) TableName() string { return "enterprise_cost_hour_facts" }

type CostHourTaskRef struct {
	ID                     int64  `json:"id" gorm:"primaryKey"`
	DatasetID              int64  `json:"dataset_id" gorm:"type:bigint;not null;index:idx_cost_hour_task_window,priority:1;uniqueIndex:uq_cost_hour_task_bucket,priority:1"`
	HourStart              int64  `json:"hour_start" gorm:"type:bigint;not null;index:idx_cost_hour_task_window,priority:2"`
	Generation             string `json:"generation" gorm:"type:varchar(64);not null;index:idx_cost_hour_task_window,priority:3;uniqueIndex:uq_cost_hour_task_bucket,priority:2"`
	TaskKey                string `json:"task_key" gorm:"type:varchar(64);not null;uniqueIndex:uq_cost_hour_task_bucket,priority:3"`
	TaskID                 string `json:"task_id" gorm:"type:text;not null"`
	UserID                 int    `json:"user_id"`
	ChannelID              int    `json:"channel_id"`
	FirstCreatedAt         int64  `json:"first_created_at" gorm:"type:bigint;not null"`
	DirectDepartmentIDs    string `json:"direct_department_ids" gorm:"type:text;not null"`
	BillingSource          string `json:"billing_source" gorm:"type:varchar(32)"`
	SubscriptionID         int    `json:"subscription_id"`
	SubscriptionSourceType string `json:"subscription_source_type" gorm:"type:varchar(32)"`
	AllocationID           int    `json:"allocation_id"`
	TenantID               int    `json:"tenant_id"`
	DepartmentBudgetID     int    `json:"department_budget_id"`
	BudgetScope            string `json:"budget_scope" gorm:"type:varchar(16)"`
	BudgetType             string `json:"budget_type" gorm:"type:varchar(32)"`
	CostOwnerDepartmentID  int    `json:"cost_owner_department_id"`
	AttributionStatus      string `json:"attribution_status" gorm:"type:varchar(16)"`
	InitialLogCount        int64  `json:"initial_log_count" gorm:"type:bigint;not null"`
	CreatedAt              int64  `json:"created_at" gorm:"autoCreateTime"`
}

func (CostHourTaskRef) TableName() string { return "enterprise_cost_hour_task_refs" }

type CostFactSourceEvent struct {
	ID               int64  `json:"id" gorm:"primaryKey"`
	DatasetID        int64  `json:"dataset_id" gorm:"type:bigint;not null;uniqueIndex:uq_cost_fact_event_request,priority:1;index:idx_cost_fact_event_pending,priority:1"`
	SourceStoreID    string `json:"source_store_id" gorm:"type:varchar(72)"`
	RequestKey       string `json:"request_key" gorm:"type:varchar(64);not null;uniqueIndex:uq_cost_fact_event_request,priority:2"`
	RequestHash      string `json:"request_hash" gorm:"type:varchar(64);not null"`
	Kind             string `json:"kind" gorm:"type:varchar(32);not null"`
	State            string `json:"state" gorm:"type:varchar(32);not null;index:idx_cost_fact_event_pending,priority:2"`
	Effect           string `json:"effect" gorm:"type:varchar(32);not null"`
	RangeFrom        int64  `json:"range_from" gorm:"type:bigint;not null"`
	RangeTo          int64  `json:"range_to" gorm:"type:bigint;not null"`
	UserID           int    `json:"user_id"`
	CreatedBy        int    `json:"created_by"`
	MetadataRevision int64  `json:"metadata_revision" gorm:"type:bigint;not null"`
	Cursor           int64  `json:"cursor" gorm:"type:bigint;not null"`
	Result           string `json:"result" gorm:"type:text"`
	CreatedAt        int64  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt        int64  `json:"updated_at" gorm:"autoUpdateTime"`
}

func (CostFactSourceEvent) TableName() string { return "enterprise_cost_fact_source_events" }

// InvalidateCostFactRange must share the transaction that changes membership or
// records a source mutation. Its persistent intent fences reads immediately.
func InvalidateCostFactRange(tx *gorm.DB, from, to int64, kind string, userID int) error {
	if from < 0 || to <= from || !tx.Migrator().HasTable(&CostFactDataset{}) {
		return nil
	}
	var datasets []CostFactDataset
	if err := tx.Where("source_store_id = ? AND fact_version = ?", CostFactSourceStoreID(), CostFactVersion).Find(&datasets).Error; err != nil {
		return err
	}
	for _, dataset := range datasets {
		start := dataset.BootstrapFrom
		var earliest struct{ Start *int64 }
		if err := tx.Model(&CostFactPlan{}).Select("MIN(range_from) AS start").Where("dataset_id = ?", dataset.ID).Scan(&earliest).Error; err != nil {
			return err
		}
		if earliest.Start != nil {
			start = min(start, *earliest.Start)
		}
		windowFrom := max(from-from%3600, start)
		closed := time.Now().Unix() / 3600 * 3600
		windowTo := min(to, closed)
		if windowFrom >= windowTo {
			continue
		}
		if err := tx.Model(&CostFactDataset{}).Where("id = ?", dataset.ID).Updates(map[string]any{"metadata_revision": gorm.Expr("metadata_revision + 1"), "coverage_revision": gorm.Expr("coverage_revision + 1")}).Error; err != nil {
			return err
		}
		now := time.Now().UnixNano()
		key := fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%d/%d/%d/%d/%s", dataset.ID, from, to, now, kind)))
		event := CostFactSourceEvent{DatasetID: dataset.ID, SourceStoreID: dataset.SourceStoreID, RequestKey: key, RequestHash: key, Kind: kind, State: "intent", Effect: "invalidate", RangeFrom: windowFrom, RangeTo: windowTo, UserID: userID}
		if err := tx.Create(&event).Error; err != nil {
			return err
		}
	}
	return nil
}
