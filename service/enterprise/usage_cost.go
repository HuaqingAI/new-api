package enterprise

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/QuantumNous/new-api/types"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

var ErrUsageCostContextExpired = errors.New("Cost calculation expired. Refresh the usage ranking.")
var ErrUsageCostContextStale = errors.New("Cost configuration changed. Refresh the usage ranking.")
var ErrUsageCostQueryLimit = errors.New("The cost query is too large. Select a shorter date range.")
var errUsageCostPolicyBoundary = errors.New("cost policy boundaries must use Shanghai calendar days")

const UsageCostReadModeHourlyFacts = "hourly_facts_v1"
const usageCostAlgorithmVersion = "daily-resource-quota-v4"
const usageCostDepartmentAttribution = "funding_allocation_department_v1"

// UsageCostQueryError distinguishes the query safeguards in API responses.
type UsageCostQueryError struct {
	Code    string
	Message *common.Message
}

func (e *UsageCostQueryError) Error() string { return e.Message.Error() }
func (e *UsageCostQueryError) Unwrap() error { return e.Message }

var (
	ErrUsageCostQueryTimeout       = &UsageCostQueryError{Code: "COST_QUERY_TIMEOUT", Message: common.NewMessage("Cost calculation timed out (maximum wait: {{minutes}} minutes). Select a shorter date range and try again.", map[string]any{"minutes": int(usageCostQueryTimeout / time.Minute)})}
	ErrUsageCostLogRowLimit        = &UsageCostQueryError{Code: "COST_LOG_ROW_LIMIT", Message: common.NewMessage("The cost query exceeds the limit of {{limit}} consumption records. Select a shorter date range.", map[string]any{"limit": usageCostMaxLogRows})}
	ErrUsageCostDepartmentLimit    = &UsageCostQueryError{Code: "COST_DEPARTMENT_LIMIT", Message: common.NewMessage("The cost query exceeds the limit of {{limit}} departments. Contact the administrator.", map[string]any{"limit": 100_000})}
	ErrUsageCostPoolLimit          = &UsageCostQueryError{Code: "COST_POOL_LIMIT", Message: common.NewMessage("The cost query exceeds the limit of {{limit}} daily cost pools. Select a shorter date range.", map[string]any{"limit": usageCostMaxPools})}
	ErrUsageCostDepartmentDayLimit = &UsageCostQueryError{Code: "COST_DEPARTMENT_DAY_LIMIT", Message: common.NewMessage("The cost query exceeds the limit of {{limit}} department-day combinations. Select a shorter date range.", map[string]any{"limit": usageCostMaxDepartmentDays})}
	ErrUsageCostMembershipLimit    = &UsageCostQueryError{Code: "COST_MEMBERSHIP_LIMIT", Message: common.NewMessage("The cost query exceeds the limit of {{limit}} historical department memberships. Select a shorter date range.", map[string]any{"limit": 100_000})}
	ErrUsageCostResultSizeLimit    = &UsageCostQueryError{Code: "COST_RESULT_SIZE_LIMIT", Message: common.NewMessage("The cost query result exceeds {{limit}} MiB. Select a shorter date range.", map[string]any{"limit": 16})}
)

const usageCostContextLifetime = 5 * time.Minute
const usageCostQueryTimeout = 2 * time.Minute
const usageCostMaxLogRows = 1_000_000
const usageCostMaxPools = 100_000
const usageCostMaxDepartmentDays = 200_000

func validateUsageCostLogVolume(count int) error {
	if count > usageCostMaxLogRows {
		return ErrUsageCostLogRowLimit
	}
	return nil
}

func usageCostQueryFailure(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	var queryError *UsageCostQueryError
	if errors.As(err, &queryError) {
		return err
	}
	switch {
	case errors.Is(err, ErrUsageCostQueryLimit),
		errors.Is(err, model.ErrCostConflict),
		errors.Is(err, model.ErrCostInvalid),
		errors.Is(err, ErrUsageCostContextExpired),
		errors.Is(err, ErrInvalidUsageSummaryQuery),
		errors.Is(err, ErrDepartmentNotFound),
		errors.Is(err, ErrInvalidUsageDepartmentHierarchy):
		return err
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ErrUsageCostQueryTimeout
	}
	return err
}

type usageCostSnapshot struct {
	Context          types.UsageCostContext
	Coverage         *types.UsageCostCoverage
	Calculation      *types.UsageCostCalculation
	StructureVersion string
	DataThrough      int64
	IsPartial        bool
	Items            []UsageDepartmentRankingItem
	UserCosts        []usageCostUserAmount
	DefaultCost      *types.UsageCostAmounts
}

type usageCostUserDepartment struct {
	UserID       int
	DepartmentID int
}

type usageCostUserAmount struct {
	UserID       int
	DepartmentID int
	Cost         *types.UsageCostAmounts
}

type usageCostPoolKey struct {
	Day        int64
	ResourceID int64
	ChannelID  int
}

type usageCostDestination struct {
	ChannelID    int
	DepartmentID int
}

type usageCostPolicyResolution struct {
	From    int64
	To      int64
	PoolKey usageCostPoolKey
	Invalid bool
}

type usageCostMembershipScope struct {
	From              int64
	To                int64
	DirectDepartments []int
	UsageDepartments  []int
}

type usageCostPool struct {
	Budget       *big.Int
	Weights      map[string]*big.Rat
	Destinations map[string]map[string]*big.Rat
	Targets      map[string]usageCostDestination
	Departments  map[int]struct{}
	Reasons      map[string]struct{}
	Planned      bool
	Participants map[usageCostUserDepartment]struct{}
}

type usageCostDepartment struct {
	BudgetConsumedQuota big.Int
	Metered             big.Int
	Subscription        big.Int
	Reasons             map[string]struct{}
	Unknown             bool
	Planned             bool
}

type usageCostDayStats struct {
	Requests   int64
	Quota      big.Int
	Prompt     big.Int
	Completion big.Int
}

type usageCostDepartmentDay struct {
	DepartmentID int
	Day          int64
}

type usageCostCalculation struct {
	CostRevision    int64
	ReadinessToken  string
	Departments     map[int]*usageCostDepartment
	UserDepartments map[usageCostUserDepartment]*usageCostDepartment
	Idle            big.Int
	Unassigned      big.Int
	Accrued         big.Int
	Partial         bool
	GlobalIssue     bool
	Reasons         map[string]struct{}
}

// GetDepartmentRankingWithCost keeps the existing hourly usage metrics and
// freezes all rows, rather than recalculating a denominator for each branch.
func (s *UsageAggregationService) GetDepartmentRankingWithCost(query UsageDepartmentRankingQuery, userID int, isRoot bool, contextID string) (result UsageDepartmentRankingResult, err error) {
	return s.getDepartmentRankingWithCost(query, userID, isRoot, contextID, "")
}

func (s *UsageAggregationService) GetDepartmentRankingWithCostFacts(query UsageDepartmentRankingQuery, userID int, isRoot bool, contextID string) (UsageDepartmentRankingResult, error) {
	return s.getDepartmentRankingWithCost(query, userID, isRoot, contextID, UsageCostReadModeHourlyFacts)
}

func (s *UsageAggregationService) getDepartmentRankingWithCost(query UsageDepartmentRankingQuery, userID int, isRoot bool, contextID, readMode string) (result UsageDepartmentRankingResult, err error) {
	defer func() { err = usageCostQueryFailure(s.db.Statement.Context, err) }()
	from, err := model.ParseCostDate(model.FormatCostDate(query.From))
	if err != nil || from != query.From {
		return UsageDepartmentRankingResult{}, ErrInvalidUsageSummaryQuery
	}
	to, err := model.ParseCostDate(model.FormatCostDate(query.To))
	if err != nil || to != query.To || to <= from || to-from > 366*86400 {
		return UsageDepartmentRankingResult{}, ErrInvalidUsageSummaryQuery
	}
	now := time.Now().Unix()
	if contextID != "" {
		var stored entmodel.UsageCostQueryContext
		err := s.db.Where("id = ? AND user_id = ? AND tenant_id = ? AND range_from = ? AND range_to = ? AND expires_at > ?", contextID, userID, query.TenantId, from, to, now).First(&stored).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return UsageDepartmentRankingResult{}, ErrUsageCostContextExpired
		}
		if err != nil {
			return UsageDepartmentRankingResult{}, err
		}
		var snapshot usageCostSnapshot
		if err := common.UnmarshalJsonStr(stored.Data, &snapshot); err != nil {
			return UsageDepartmentRankingResult{}, err
		}
		if snapshot.Context.CostReadMode != readMode || snapshot.Context.DepartmentAttribution != usageCostDepartmentAttribution || snapshot.Context.AlgorithmVersion != usageCostAlgorithmVersion {
			return UsageDepartmentRankingResult{}, ErrUsageCostContextExpired
		}
		if readMode == UsageCostReadModeHourlyFacts {
			revision, err := model.GetCostRevision(s.db)
			if err != nil {
				return UsageDepartmentRankingResult{}, err
			}
			if revision != snapshot.Context.CostRevision {
				return UsageDepartmentRankingResult{}, ErrUsageCostContextStale
			}
		}
		return usageCostRankingBranch(snapshot, query, isRoot)
	}

	if query.TenantId < 0 || query.From <= 0 {
		return UsageDepartmentRankingResult{}, ErrInvalidUsageSummaryQuery
	}
	rankingDepartments, err := s.loadUsageDepartments(query.TenantId)
	if err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	rankingStructure, err := buildUsageRankingStructure(query.TenantId, rankingDepartments)
	if err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	// A continuous watermark is different from the last non-empty department
	// bucket. Read the committed database state, not a node's OptionMap.
	settledBefore := now - now%3600
	for _, tenantID := range []int{0, query.TenantId} {
		var watermark model.Option
		err := s.db.Where(map[string]any{"key": UsageAggregationWatermarkOptionKey(tenantID)}).First(&watermark).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			settledBefore = 0
			break
		}
		if err != nil {
			return UsageDepartmentRankingResult{}, err
		}
		value, err := strconv.ParseInt(watermark.Value, 10, 64)
		if err != nil {
			return UsageDepartmentRankingResult{}, err
		}
		settledBefore = min(settledBefore, value)
	}
	asOf := min(to, settledBefore)

	var departments []entmodel.Department
	if err := s.db.Select("id", "tenant_id", "name", "parent_id", "status").Order("id").Limit(100_001).Find(&departments).Error; err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	if len(departments) > 100_000 {
		return UsageDepartmentRankingResult{}, ErrUsageCostDepartmentLimit
	}
	ids := make([]int, 0)
	hasChildren := make(map[int]bool)
	structure := struct {
		TenantID    int                        `json:"tenant_id"`
		Departments []usageDepartmentStructure `json:"departments"`
	}{TenantID: query.TenantId, Departments: make([]usageDepartmentStructure, 0)}
	for _, department := range departments {
		if department.TenantId != query.TenantId {
			continue
		}
		ids = append(ids, department.Id)
		structure.Departments = append(structure.Departments, usageDepartmentStructure{Id: department.Id, ParentId: department.ParentId, Name: department.Name, Status: department.Status})
		if department.ParentId != nil {
			hasChildren[*department.ParentId] = true
		}
	}
	structureData, err := common.Marshal(structure)
	if err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	if fmt.Sprintf("sha256:%x", sha256.Sum256(structureData)) != rankingStructure.version {
		return UsageDepartmentRankingResult{}, model.ErrCostConflict
	}
	metricTo := to
	if asOf > from {
		metricTo = asOf
	}
	aggregates, dataThrough, err := s.loadUsageRankingAggregates(query.TenantId, ids, from, metricTo)
	if err != nil {
		return UsageDepartmentRankingResult{}, err
	}

	calculation := usageCostCalculation{Departments: make(map[int]*usageCostDepartment), Reasons: make(map[string]struct{})}
	var coverage *types.UsageCostCoverage
	var calculationState *types.UsageCostCalculation
	if readMode == UsageCostReadModeHourlyFacts {
		state, coverageErr := s.GetUsageCostCoverage(query)
		if coverageErr != nil {
			return UsageDepartmentRankingResult{}, coverageErr
		}
		coverage = &state
		calculationState = &types.UsageCostCalculation{State: "not_started", ReasonCodes: append([]string{}, state.ReasonCodes...)}
		if state.State == "ready" && asOf > from {
			calculation, err = s.calculateUsageCostsFromFacts(from, asOf, settledBefore, departments)
			if err == nil {
				coverage.CostRevision = calculation.CostRevision
				coverage.ReadinessToken = calculation.ReadinessToken
				calculationState = &types.UsageCostCalculation{State: "succeeded", ReasonCodes: []string{}}
			} else {
				common.SysError(fmt.Sprintf("department cost fact calculation failed: %v", err))
				code := "COST_CALCULATION_FAILED"
				if errors.Is(err, errUsageCostPolicyBoundary) {
					code = "COST_POLICY_BOUNDARY_UNSUPPORTED"
				}
				var limit *UsageCostQueryError
				if errors.As(err, &limit) || errors.Is(err, ErrUsageCostQueryLimit) {
					code = "COST_CALCULATION_LIMIT"
				}
				calculationState = &types.UsageCostCalculation{State: "failed", Retryable: true, ReasonCodes: []string{code}}
				if errors.Is(err, ErrCostFactsNotReady) {
					current, coverageErr := s.GetUsageCostCoverage(query)
					if coverageErr != nil {
						return UsageDepartmentRankingResult{}, coverageErr
					}
					coverage = &current
					if current.State != "ready" {
						calculationState = &types.UsageCostCalculation{State: "not_started", ReasonCodes: append([]string{}, current.ReasonCodes...)}
					}
				}
				calculation = usageCostCalculation{Departments: make(map[int]*usageCostDepartment), Reasons: make(map[string]struct{})}
				err = nil
			}
		}
	} else if asOf > from {
		calculation, err = s.calculateUsageCosts(from, asOf, settledBefore, departments)
		if err != nil {
			return UsageDepartmentRankingResult{}, err
		}
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	partialDay := asOf > from && time.Unix(asOf, 0).In(location).Hour() != 0
	snapshot := usageCostSnapshot{
		Coverage:         coverage,
		Calculation:      calculationState,
		StructureVersion: rankingStructure.version,
		DataThrough:      dataThrough,
		IsPartial:        dataThrough > 0 && dataThrough < to,
		Items:            make([]UsageDepartmentRankingItem, 0, len(ids)),
		UserCosts:        make([]usageCostUserAmount, 0, len(calculation.UserDepartments)),
		Context: types.UsageCostContext{
			ID:                    uuid.NewString(),
			AsOf:                  asOf,
			ExpiresAt:             now + int64(usageCostContextLifetime/time.Second),
			Timezone:              "Asia/Shanghai",
			AlgorithmVersion:      usageCostAlgorithmVersion,
			AllocationBasis:       "daily_resource_quota",
			DepartmentAttribution: usageCostDepartmentAttribution,
			CoverageStatus:        "unverified",
			IncludesPartialDay:    partialDay,
			Currency:              "USD",
			CostReadMode:          readMode,
		},
	}
	if coverage != nil {
		snapshot.Context.CostRevision = coverage.CostRevision
		snapshot.Context.ReadinessToken = coverage.ReadinessToken
	}
	costUnavailable := calculationState != nil && calculationState.State != "succeeded"
	snapshot.DefaultCost = usageCostAmounts(&usageCostDepartment{}, calculation, partialDay)
	if asOf <= from {
		zero := "0.000000"
		snapshot.DefaultCost = &types.UsageCostAmounts{KnownCostUSD: &zero, CostStatus: "unavailable", CostReasonCodes: []string{"WAITING_FOR_USAGE_AGGREGATION"}}
	}
	if costUnavailable {
		snapshot.DefaultCost = &types.UsageCostAmounts{CostStatus: "unavailable", CostReasonCodes: append([]string{}, calculationState.ReasonCodes...)}
	}
	if asOf <= from || costUnavailable {
		snapshot.Context.CoverageStatus = "unavailable"
	} else if calculation.Partial || calculation.GlobalIssue {
		snapshot.Context.CoverageStatus = "partial"
	} else {
		idle, unassigned, accrued := formatUsageCostMicros(&calculation.Idle), formatUsageCostMicros(&calculation.Unassigned), formatUsageCostMicros(&calculation.Accrued)
		snapshot.Context.IdleCostUSD = &idle
		snapshot.Context.UnassignedCostUSD = &unassigned
		snapshot.Context.AccruedSubscriptionCostUSD = &accrued
	}
	for _, department := range departments {
		if department.TenantId != query.TenantId {
			continue
		}
		item := usageDepartmentSummaryItemFromAggregate(department.Id, department.Name, aggregates[department.Id])
		cost := calculation.Departments[department.Id]
		if cost == nil {
			cost = &usageCostDepartment{Reasons: make(map[string]struct{})}
		}
		amounts := usageCostAmounts(cost, calculation, partialDay)
		if asOf <= from {
			zero := "0.000000"
			amounts = &types.UsageCostAmounts{KnownCostUSD: &zero, CostStatus: "unavailable", CostReasonCodes: []string{"WAITING_FOR_USAGE_AGGREGATION"}}
		}
		if costUnavailable {
			amounts = &types.UsageCostAmounts{CostStatus: "unavailable", CostReasonCodes: append([]string{}, calculationState.ReasonCodes...)}
		}
		snapshot.Items = append(snapshot.Items, UsageDepartmentRankingItem{
			Cost: amounts, DeptId: department.Id, DeptName: department.Name,
			ParentId: department.ParentId, HasChildren: hasChildren[department.Id], Status: department.Status,
			RequestCount: item.RequestCount, PromptTokens: item.PromptTokens,
			CompletionTokens: item.CompletionTokens, Quota: item.Quota, UserCount: item.UserCount,
		})
	}
	for key, cost := range calculation.UserDepartments {
		_, exists := rankingStructure.departments[key.DepartmentID]
		if !exists {
			continue
		}
		// Ancestor snapshot mismatches belong to the selected ancestor view;
		// they must not invalidate a correctly aggregated child department.
		if _, changed := calculation.Departments[key.DepartmentID].Reasons["DEPARTMENT_USAGE_CHANGED"]; changed {
			cost.Unknown = true
			cost.Reasons["DEPARTMENT_USAGE_CHANGED"] = struct{}{}
		}
		snapshot.UserCosts = append(snapshot.UserCosts, usageCostUserAmount{UserID: key.UserID, DepartmentID: key.DepartmentID, Cost: usageCostAmounts(cost, calculation, partialDay)})
	}
	slices.SortFunc(snapshot.UserCosts, func(a, b usageCostUserAmount) int {
		if a.UserID != b.UserID {
			return a.UserID - b.UserID
		}
		return a.DepartmentID - b.DepartmentID
	})
	data, err := common.Marshal(snapshot)
	if err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	if len(data) > 16<<20 {
		return UsageDepartmentRankingResult{}, ErrUsageCostResultSizeLimit
	}
	if err := s.db.Create(&entmodel.UsageCostQueryContext{ID: snapshot.Context.ID, UserID: userID, TenantID: query.TenantId, From: from, To: to, ExpiresAt: snapshot.Context.ExpiresAt, Data: string(data)}).Error; err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	// This is cache expiry, not a financial-record cleanup.
	_ = s.db.Where("expires_at <= ?", now).Delete(&entmodel.UsageCostQueryContext{}).Error
	return usageCostRankingBranch(snapshot, query, isRoot)
}

func usageCostRankingBranch(snapshot usageCostSnapshot, query UsageDepartmentRankingQuery, isRoot bool) (UsageDepartmentRankingResult, error) {
	result := UsageDepartmentRankingResult{CostCoverage: snapshot.Coverage, CostCalculation: snapshot.Calculation, StructureVersion: snapshot.StructureVersion, DataThrough: snapshot.DataThrough, IsPartial: snapshot.IsPartial, Items: []UsageDepartmentRankingItem{}}
	foundParent := query.ParentId == nil
	for _, item := range snapshot.Items {
		if query.ParentId != nil && item.DeptId == *query.ParentId {
			foundParent = true
		}
		if sameUsageParent(item.ParentId, query.ParentId) {
			result.Items = append(result.Items, item)
		}
	}
	if !foundParent {
		return result, ErrDepartmentNotFound
	}
	slices.SortFunc(result.Items, func(a, b UsageDepartmentRankingItem) int {
		if a.Quota != b.Quota {
			if a.Quota > b.Quota {
				return -1
			}
			return 1
		}
		if a.DeptId < b.DeptId {
			return -1
		}
		if a.DeptId > b.DeptId {
			return 1
		}
		return 0
	})
	metadata := snapshot.Context
	if !isRoot {
		metadata.IdleCostUSD, metadata.UnassignedCostUSD, metadata.AccruedSubscriptionCostUSD = nil, nil, nil
	}
	result.CostContext = &metadata
	return result, nil
}

func formatUsageCostMicros(amount *big.Int) string {
	whole, fraction := new(big.Int), new(big.Int)
	whole.QuoRem(amount, big.NewInt(1_000_000), fraction)
	return fmt.Sprintf("%s.%06d", whole.String(), fraction.Int64())
}

func usageCostAmounts(cost *usageCostDepartment, calculation usageCostCalculation, partialDay bool) *types.UsageCostAmounts {
	known := new(big.Int).Add(&cost.Metered, &cost.Subscription)
	if calculation.GlobalIssue {
		// A missing participant can inflate every subscription share. Retained
		// metered charges remain a known portion; an unreliable denominator does
		// not make the computed subscription allocation a known amount.
		known.Set(&cost.Metered)
	}
	if _, changed := cost.Reasons["DEPARTMENT_USAGE_CHANGED"]; changed {
		known.SetInt64(0)
	}
	total, metered, subscription := formatUsageCostMicros(known), formatUsageCostMicros(&cost.Metered), formatUsageCostMicros(&cost.Subscription)
	budgetConsumedQuota := cost.BudgetConsumedQuota.String()
	reasons := map[string]struct{}{"HISTORICAL_COVERAGE_UNVERIFIED": {}}
	for reason := range cost.Reasons {
		reasons[reason] = struct{}{}
	}
	for reason := range calculation.Reasons {
		reasons[reason] = struct{}{}
	}
	if partialDay {
		reasons["OPEN_DAY"] = struct{}{}
	}
	if cost.Planned {
		reasons["PLANNED_SUBSCRIPTION_PERIOD"] = struct{}{}
	}
	result := &types.UsageCostAmounts{BudgetConsumedQuota: &budgetConsumedQuota, CostUSD: &total, MeteredCostUSD: &metered, SubscriptionCostUSD: &subscription, KnownCostUSD: &total, CostStatus: "estimated", CostReasonCodes: make([]string, 0, len(reasons))}
	if _, changed := cost.Reasons["DEPARTMENT_USAGE_CHANGED"]; changed {
		result.BudgetConsumedQuota = nil
	}
	if _, incomplete := calculation.Reasons["SOURCE_LOGS_INCOMPLETE"]; incomplete {
		result.BudgetConsumedQuota = nil
	}
	if cost.Unknown || calculation.GlobalIssue {
		result.CostUSD = nil
		result.CostStatus = "partial"
		// The known portion is available separately; do not label an incomplete
		// component as its complete total.
		result.MeteredCostUSD, result.SubscriptionCostUSD = nil, nil
	}
	for reason := range reasons {
		result.CostReasonCodes = append(result.CostReasonCodes, reason)
	}
	slices.Sort(result.CostReasonCodes)
	return result
}

func (s *UsageAggregationService) calculateUsageCosts(from, asOf, settledBefore int64, departments []entmodel.Department) (result usageCostCalculation, err error) {
	return s.calculateUsageCostsWithSource(from, asOf, settledBefore, departments, false)
}

func (s *UsageAggregationService) calculateUsageCostsFromFacts(from, asOf, settledBefore int64, departments []entmodel.Department) (usageCostCalculation, error) {
	return s.calculateUsageCostsWithSource(from, asOf, settledBefore, departments, true)
}

func (s *UsageAggregationService) calculateUsageCostsWithSource(from, asOf, settledBefore int64, departments []entmodel.Department, useFacts bool) (result usageCostCalculation, err error) {
	result = usageCostCalculation{Departments: make(map[int]*usageCostDepartment), UserDepartments: make(map[usageCostUserDepartment]*usageCostDepartment), Reasons: make(map[string]struct{})}
	ctx, cancel := context.WithTimeout(s.db.Statement.Context, usageCostQueryTimeout)
	defer cancel()
	defer func() { err = usageCostQueryFailure(ctx, err) }()
	db, logDB := s.db.WithContext(ctx), s.logDB.WithContext(ctx)
	factsService := &UsageAggregationService{db: db, logDB: logDB}
	configuration, err := model.LoadCostConfiguration(db, from, asOf)
	if err != nil {
		return result, err
	}
	result.CostRevision = configuration.Revision
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return result, err
	}
	if useFacts {
		for _, policy := range configuration.Policies {
			if usageCostDayStart(policy.EffectiveFrom, location) != policy.EffectiveFrom || policy.EffectiveTo != nil && usageCostDayStart(*policy.EffectiveTo, location) != *policy.EffectiveTo {
				return result, errUsageCostPolicyBoundary
			}
		}
	}
	memberships, err := loadUsageCostMemberships(db, from, asOf)
	if err != nil {
		return result, err
	}
	metadata, err := common.Marshal([]any{departments, memberships})
	if err != nil {
		return result, err
	}
	fingerprint := sha256.Sum256(metadata)
	membersByUser := make(map[int][]entmodel.UserDepartment)
	departmentByID := make(map[int]entmodel.Department)
	ancestors := make(map[int][]int)
	for _, membership := range memberships {
		membersByUser[membership.UserId] = append(membersByUser[membership.UserId], membership)
	}
	for _, department := range departments {
		departmentByID[department.Id] = department
		result.Departments[department.Id] = &usageCostDepartment{Reasons: make(map[string]struct{})}
	}
	for _, department := range departments {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		seen := make(map[int]bool)
		current := department.Id
		for {
			if seen[current] || len(seen) > 1000 {
				return result, ErrInvalidUsageDepartmentHierarchy
			}
			node, exists := departmentByID[current]
			if !exists || node.TenantId != department.TenantId {
				return result, ErrInvalidUsageDepartmentHierarchy
			}
			seen[current] = true
			ancestors[department.Id] = append(ancestors[department.Id], current)
			if node.ParentId == nil {
				break
			}
			current = *node.ParentId
		}
	}
	resources := make(map[int64]model.SubscriptionCostResource)
	policies := make(map[int][]model.ChannelCostPolicy)
	pools := make(map[usageCostPoolKey]*usageCostPool)
	for _, resource := range configuration.Resources {
		resources[resource.ID] = resource
	}
	for _, policy := range configuration.Policies {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		policies[policy.ChannelID] = append(policies[policy.ChannelID], policy)
		// Even an unused subscription binding must report a missing period;
		// absence of a fee is not a zero-dollar subscription.
		if policy.CostMode == model.CostModeSubscription && policy.SubscriptionResourceID != nil {
			end := asOf
			if policy.EffectiveTo != nil {
				end = min(end, *policy.EffectiveTo)
			}
			start := max(from, policy.EffectiveFrom)
			for day := usageCostDayStart(start, location); day < end; day = time.Unix(day, 0).In(location).AddDate(0, 0, 1).Unix() {
				if err := ctx.Err(); err != nil {
					return result, err
				}
				key := usageCostPoolKey{Day: day, ResourceID: *policy.SubscriptionResourceID}
				if pools[key] == nil {
					if len(pools) >= usageCostMaxPools {
						return result, ErrUsageCostPoolLimit
					}
					pools[key] = newUsageCostPool()
				}
			}
		}
	}
	for _, period := range configuration.Periods {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if period.PeriodEnd <= period.PeriodStart || period.AmountUSDMicros < 0 {
			result.GlobalIssue = true
			result.Reasons["INVALID_COST_CONFIGURATION"] = struct{}{}
			continue
		}
		start := max(from, period.PeriodStart)
		end := min(asOf, period.PeriodEnd)
		for day := usageCostDayStart(start, location); day < end; day = time.Unix(day, 0).In(location).AddDate(0, 0, 1).Unix() {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			key := usageCostPoolKey{Day: day, ResourceID: period.ResourceID}
			pool := pools[key]
			if pool == nil {
				if len(pools) >= usageCostMaxPools {
					return result, ErrUsageCostPoolLimit
				}
				pool = newUsageCostPool()
				pools[key] = pool
			}
			if pool.Budget != nil {
				pool.Reasons["RESOURCE_PERIOD_OVERLAP"] = struct{}{}
				continue
			}
			pool.Budget, err = usageCostDailyBudget(period, day, asOf, location)
			if err != nil {
				pool.Reasons["INVALID_COST_CONFIGURATION"] = struct{}{}
				continue
			}
			pool.Planned = period.PaymentStatus == "planned"
		}
	}

	stats := make(map[int64]*usageCostDayStats)
	departmentStats := make(map[usageCostDepartmentDay]*usageCostDayStats)
	policyResolutions := make(map[usageCostPoolKey]usageCostPolicyResolution)
	membershipScopes := make(map[int]usageCostMembershipScope)
	userKeys := make(map[int]string)
	targetKeys := make(map[usageCostDestination]string)
	var quota big.Rat
	resolveMembershipScope := func(userID int, createdAt int64) usageCostMembershipScope {
		scope, cached := membershipScopes[userID]
		if !cached || createdAt < scope.From || createdAt >= scope.To {
			scope = usageCostMembershipScope{From: from, To: asOf}
			direct := make(map[int]struct{})
			for _, membership := range membersByUser[userID] {
				if membership.JoinedAt > 0 {
					if membership.JoinedAt <= createdAt {
						scope.From = max(scope.From, membership.JoinedAt)
					} else {
						scope.To = min(scope.To, membership.JoinedAt)
					}
				}
				// A membership remains effective at left_at itself. Bound the
				// addition by this query's end to avoid overflowing old timestamps.
				if membership.LeftAt > 0 && membership.LeftAt < asOf-1 {
					boundary := membership.LeftAt + 1
					if boundary <= createdAt {
						scope.From = max(scope.From, boundary)
					} else {
						scope.To = min(scope.To, boundary)
					}
				}
				department, exists := departmentByID[membership.DepartmentId]
				if usageMembershipEffectiveAt(membership, createdAt) && exists && department.TenantId == membership.TenantId {
					direct[department.Id] = struct{}{}
				}
			}
			if len(direct) == 0 {
				direct[0] = struct{}{}
			}
			usageDepartments := make(map[int]struct{})
			for departmentID := range direct {
				scope.DirectDepartments = append(scope.DirectDepartments, departmentID)
				for _, ancestorID := range ancestors[departmentID] {
					usageDepartments[ancestorID] = struct{}{}
				}
			}
			for departmentID := range usageDepartments {
				scope.UsageDepartments = append(scope.UsageDepartments, departmentID)
			}
			membershipScopes[userID] = scope
		}
		return scope
	}
	addCost := func(userID, channelID int, createdAt int64, costQuota *big.Int, ownerDepartmentID int, invalid bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		day := usageCostDayStart(createdAt, location)
		if _, exists := departmentByID[ownerDepartmentID]; !exists {
			ownerDepartmentID = 0
		}
		key := usageCostPoolKey{Day: day, ChannelID: channelID}
		resolution, cached := policyResolutions[key]
		if !cached || createdAt < resolution.From || createdAt >= resolution.To {
			resolution = usageCostPolicyResolution{From: day, To: time.Unix(day, 0).In(location).AddDate(0, 0, 1).Unix(), PoolKey: key}
			matched := false
			for _, policy := range policies[channelID] {
				// Supported policies change at midnight. Keep exact boundaries for
				// malformed historical records and unordered log rows as well.
				if policy.EffectiveFrom <= createdAt {
					resolution.From = max(resolution.From, policy.EffectiveFrom)
				} else {
					resolution.To = min(resolution.To, policy.EffectiveFrom)
				}
				if policy.EffectiveTo != nil {
					if *policy.EffectiveTo <= createdAt {
						resolution.From = max(resolution.From, *policy.EffectiveTo)
					} else {
						resolution.To = min(resolution.To, *policy.EffectiveTo)
					}
				}
				if createdAt < policy.EffectiveFrom || policy.EffectiveTo != nil && createdAt >= *policy.EffectiveTo {
					continue
				}
				resolution.Invalid = resolution.Invalid || matched
				matched = true
				if policy.CostMode == model.CostModeSubscription {
					resolution.PoolKey.ResourceID, resolution.PoolKey.ChannelID = -1, 0
					if policy.SubscriptionResourceID != nil && *policy.SubscriptionResourceID > 0 {
						resolution.PoolKey.ResourceID = *policy.SubscriptionResourceID
					}
				} else if policy.CostMode != model.CostModeMetered || policy.SubscriptionResourceID != nil {
					resolution.Invalid = true
				}
			}
			policyResolutions[key] = resolution
		}
		if resolution.Invalid {
			result.GlobalIssue = true
			result.Reasons["INVALID_COST_BINDING"] = struct{}{}
		}
		key = resolution.PoolKey
		pool := pools[key]
		if pool == nil {
			if len(pools) >= usageCostMaxPools {
				return ErrUsageCostPoolLimit
			}
			pool = newUsageCostPool()
			pools[key] = pool
		}
		if invalid || costQuota.Sign() < 0 {
			pool.Reasons["INVALID_USAGE"] = struct{}{}
		}
		if costQuota.Sign() > 0 {
			userKey := userKeys[userID]
			if userKey == "" {
				userKey = fmt.Sprintf("%020d", userID)
				userKeys[userID] = userKey
			}
			quota.SetInt(costQuota)
			addUsageCostWeight(pool.Weights, userKey, &quota)
			if pool.Destinations[userKey] == nil {
				pool.Destinations[userKey] = make(map[string]*big.Rat)
			}
			// Excluded funding retains its resource weight. Its share remains
			// unassigned instead of being transferred to enterprise departments.
			target := usageCostDestination{ChannelID: channelID, DepartmentID: ownerDepartmentID}
			targetKey := targetKeys[target]
			if targetKey == "" {
				tenantID := departmentByID[ownerDepartmentID].TenantId
				targetKey = fmt.Sprintf("%020d/%020d/%020d", channelID, tenantID, ownerDepartmentID)
				targetKeys[target] = targetKey
			}
			pool.Targets[targetKey] = target
			addUsageCostWeight(pool.Destinations[userKey], targetKey, &quota)
		}
		pool.Departments[ownerDepartmentID] = struct{}{}
		participant := usageCostUserDepartment{UserID: userID, DepartmentID: ownerDepartmentID}
		pool.Participants[participant] = struct{}{}
		if result.UserDepartments[participant] == nil {
			result.UserDepartments[participant] = &usageCostDepartment{Reasons: make(map[string]struct{})}
		}
		if costQuota.Sign() > 0 && ownerDepartmentID > 0 {
			// Keep the funding-owned quota before cost allocation and rounding.
			// Missing resource prices must not erase known budget consumption.
			userCost := result.UserDepartments[participant]
			userCost.BudgetConsumedQuota.Add(&userCost.BudgetConsumedQuota, costQuota)
			for _, ancestorID := range ancestors[ownerDepartmentID] {
				cost := result.Departments[ancestorID]
				cost.BudgetConsumedQuota.Add(&cost.BudgetConsumedQuota, costQuota)
			}
		}
		return nil
	}

	var taskLogs []usageCostTaskLog
	var manifest []entmodel.CostFactWindow
	taskOwners := make(map[usageCostTaskKey]int)
	taskFunding := make(map[usageCostTaskKey]CostFundingAttribution)
	taskFundingConflicts := make(map[usageCostTaskKey]bool)
	if useFacts {
		manifest, err = factsService.LoadCostFactManifest(from, asOf)
		if err != nil {
			return result, err
		}
		manifestKeys := make([]string, 0, len(manifest))
		for _, window := range manifest {
			manifestKeys = append(manifestKeys, fmt.Sprintf("%d/%s/%d", window.HourStart, window.ActiveGeneration, window.ProcessedSeq))
		}
		result.ReadinessToken = costFactReadinessToken(manifest[0].DatasetID, asOf, manifestKeys, "ready")
		err = factsService.LoadCostFactRows(manifest, func(fact entmodel.CostHourFact) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			direct, err := usageCostFactDepartments(fact.DirectDepartmentIDs, departmentByID)
			if err != nil {
				return err
			}
			var raw [4]big.Int
			for i, text := range [...]string{fact.RawRequestCount, fact.RawQuota, fact.RawPromptTokens, fact.RawCompletionTokens} {
				if _, ok := raw[i].SetString(text, 10); !ok {
					return model.ErrCostInvalid
				}
			}
			if !raw[0].IsInt64() || raw[0].Sign() < 0 {
				return ErrUsageCostQueryLimit
			}
			day := usageCostDayStart(fact.HourStart, location)
			if stats[day] == nil {
				stats[day] = &usageCostDayStats{}
			}
			if err := stats[day].addFact(raw[0].Int64(), &raw[1], &raw[2], &raw[3]); err != nil {
				return err
			}
			usageDepartments := make(map[int]struct{})
			for _, departmentID := range direct {
				for _, ancestorID := range ancestors[departmentID] {
					usageDepartments[ancestorID] = struct{}{}
				}
			}
			for departmentID := range usageDepartments {
				key := usageCostDepartmentDay{DepartmentID: departmentID, Day: day}
				if departmentStats[key] == nil {
					if len(departmentStats) >= usageCostMaxDepartmentDays {
						return ErrUsageCostDepartmentDayLimit
					}
					departmentStats[key] = &usageCostDayStats{}
				}
				if err := departmentStats[key].addFact(raw[0].Int64(), &raw[1], &raw[2], &raw[3]); err != nil {
					return err
				}
			}
			positive, ok := new(big.Int).SetString(fact.NormalPositiveQuota, 10)
			if !ok || positive.Sign() < 0 || fact.NormalCount < 0 || fact.NormalNegativeCount < 0 || fact.NormalNegativeCount > fact.NormalCount {
				return model.ErrCostInvalid
			}
			if fact.NormalCount > 0 {
				owner := costFundingFromFact(fact).departmentOwner(departmentByID)
				return addCost(fact.UserID, fact.ChannelID, fact.SegmentFrom, positive, owner, fact.NormalNegativeCount > 0)
			}
			return nil
		})
		if err != nil {
			return result, err
		}
		refs, err := factsService.LoadCostFactTaskRefs(manifest)
		if err != nil {
			return result, err
		}
		initial := make(map[usageCostTaskKey]usageCostTaskLog)
		for _, ref := range refs {
			key := usageCostTaskKey{TaskID: ref.TaskID, UserID: ref.UserID, ChannelID: ref.ChannelID}
			attribution := costFundingFromRef(ref)
			if previous, exists := taskFunding[key]; exists && previous != attribution {
				taskFundingConflicts[key] = true
			}
			taskFunding[key] = attribution
			previous, exists := initial[key]
			if exists && previous.CreatedAt < ref.FirstCreatedAt {
				continue
			}
			if exists && previous.CreatedAt == ref.FirstCreatedAt {
				if taskOwners[key] != attribution.departmentOwner(departmentByID) {
					taskOwners[key] = 0
				}
				continue
			}
			initial[key] = usageCostTaskLog{TaskID: ref.TaskID, UserID: ref.UserID, ChannelID: ref.ChannelID, CreatedAt: ref.FirstCreatedAt}
			taskOwners[key] = attribution.departmentOwner(departmentByID)
		}
		for _, row := range initial {
			taskLogs = append(taskLogs, row)
		}
	} else {
		funding, err := PrepareCostFundingResolver(ctx, db, logDB, from, asOf)
		if err != nil {
			return result, err
		}
		initialTasks := make(map[usageCostTaskKey]usageCostTaskLog)
		rows, err := logDB.Model(&model.Log{}).
			Select("user_id", "channel_id", "created_at", "quota", "prompt_tokens", "completion_tokens", "other", "request_id").
			Where("type = ? AND created_at >= ? AND created_at < ?", model.LogTypeConsume, from, asOf).Rows()
		if err != nil {
			return result, err
		}
		defer rows.Close()
		count := 0
		for rows.Next() {
			count++
			if err := validateUsageCostLogVolume(count); err != nil {
				return result, err
			}
			if err := ctx.Err(); err != nil {
				return result, err
			}
			var row model.Log
			if err := logDB.ScanRows(rows, &row); err != nil {
				return result, err
			}
			day := usageCostDayStart(row.CreatedAt, location)
			stat := stats[day]
			if stat == nil {
				stat = &usageCostDayStats{}
				stats[day] = stat
			}
			stat.add(1, int64(row.Quota), int64(row.PromptTokens), int64(row.CompletionTokens))
			scope := resolveMembershipScope(row.UserId, row.CreatedAt)
			// Usage attribution deliberately counts a full request in every direct
			// department, with one copy per ancestor. Funding attribution below
			// uses the allocation's department and does not change usage metrics.
			for _, departmentID := range scope.UsageDepartments {
				key := usageCostDepartmentDay{DepartmentID: departmentID, Day: day}
				if departmentStats[key] == nil {
					if len(departmentStats) >= usageCostMaxDepartmentDays {
						return result, ErrUsageCostDepartmentDayLimit
					}
					departmentStats[key] = &usageCostDayStats{}
				}
				departmentStats[key].add(1, int64(row.Quota), int64(row.PromptTokens), int64(row.CompletionTokens))
			}
			isTask := gjson.Get(row.Other, "is_task").Bool() || gjson.Get(row.Other, "task_id").Exists() || gjson.Get(row.Other, "task_billing").Exists()
			attribution := funding.Resolve(row)
			if isTask {
				// The submission log can contain a reservation. Resolve successful
				// tasks in batches after scanning, and count their final quota once.
				if !gjson.Get(row.Other, "actual_quota").Exists() {
					initial := usageCostTaskLog{
						UserID: row.UserId, ChannelID: row.ChannelId, CreatedAt: row.CreatedAt,
						// Copy the identifier so buffering it does not retain the full
						// potentially large log JSON behind gjson's string slice.
						TaskID: strings.Clone(gjson.Get(row.Other, "task_id").String()),
					}
					key := usageCostTaskKey{TaskID: initial.TaskID, UserID: initial.UserID, ChannelID: initial.ChannelID}
					if previous, exists := taskFunding[key]; exists && previous != attribution {
						taskFundingConflicts[key] = true
					}
					taskFunding[key] = attribution
					previous, exists := initialTasks[key]
					if !exists || initial.CreatedAt < previous.CreatedAt {
						initialTasks[key] = initial
						taskOwners[key] = attribution.CostOwnerDepartmentID
					} else if initial.CreatedAt == previous.CreatedAt && taskOwners[key] != attribution.CostOwnerDepartmentID {
						taskOwners[key] = 0
					}
				}
				continue
			}
			if err := addCost(row.UserId, row.ChannelId, row.CreatedAt, big.NewInt(int64(row.Quota)), attribution.CostOwnerDepartmentID, false); err != nil {
				return result, err
			}
		}
		if err := rows.Err(); err != nil {
			return result, err
		}
		if err := rows.Close(); err != nil {
			return result, err
		}
		for _, initial := range initialTasks {
			taskLogs = append(taskLogs, initial)
		}
	}

	// Completed tasks correct their original consumption day, even when they
	// finish after the selected date range. Use the current aggregation cutoff
	// so a cross-month task does not disappear from both monthly reports.
	charges, err := resolveUsageCostTaskCharges(db, taskLogs, settledBefore)
	if err != nil {
		return result, err
	}
	for _, charge := range charges {
		key := usageCostTaskKey{TaskID: charge.TaskID, UserID: charge.UserID, ChannelID: charge.ChannelID}
		owner := taskOwners[key]
		if taskFundingConflicts[key] {
			owner = 0
		}
		if err := addCost(charge.UserID, charge.ChannelID, charge.CreatedAt, big.NewInt(int64(charge.Quota)), owner, false); err != nil {
			return result, err
		}
	}

	quotaUnit, ok := new(big.Rat).SetString(strconv.FormatFloat(common.QuotaPerUnit, 'f', -1, 64))
	if !ok || quotaUnit.Sign() <= 0 {
		return result, model.ErrCostInvalid
	}
	for key, pool := range pools {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if key.ResourceID != 0 {
			if _, exists := resources[key.ResourceID]; !exists {
				pool.Reasons["COST_RESOURCE_MISSING"] = struct{}{}
			}
			if pool.Budget == nil {
				pool.Reasons["SUBSCRIPTION_PERIOD_MISSING"] = struct{}{}
			}
		} else {
			weight := new(big.Rat)
			for _, quota := range pool.Weights {
				weight.Add(weight, quota)
			}
			micros := new(big.Rat).Mul(weight, big.NewRat(1_000_000, 1))
			micros.Quo(micros, quotaUnit)
			pool.Budget = roundUsageCostMicros(micros)
		}
		if len(pool.Reasons) > 0 {
			result.Partial = true
			for participant := range pool.Participants {
				cost := result.UserDepartments[participant]
				cost.Unknown = true
				for reason := range pool.Reasons {
					cost.Reasons[reason] = struct{}{}
				}
				if key.ResourceID != 0 {
					cost.Reasons["RESOURCE_DENOMINATOR_INCOMPLETE"] = struct{}{}
				}
			}
			for departmentID := range pool.Departments {
				for _, ancestorID := range ancestors[departmentID] {
					cost := result.Departments[ancestorID]
					cost.Unknown = true
					for reason := range pool.Reasons {
						cost.Reasons[reason] = struct{}{}
					}
					if key.ResourceID != 0 {
						cost.Reasons["RESOURCE_DENOMINATOR_INCOMPLETE"] = struct{}{}
					}
				}
			}
			continue
		}
		if key.ResourceID != 0 {
			result.Accrued.Add(&result.Accrued, pool.Budget)
		}
		users := allocateUsageCostMicros(pool.Budget, pool.Weights)
		if len(users) == 0 {
			if key.ResourceID != 0 {
				result.Idle.Add(&result.Idle, pool.Budget)
			}
			continue
		}
		for userKey, amount := range users {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			for destinationKey, share := range allocateUsageCostMicros(amount, pool.Destinations[userKey]) {
				target := pool.Targets[destinationKey]
				userID, err := strconv.Atoi(userKey)
				if err != nil {
					return result, err
				}
				userCost := result.UserDepartments[usageCostUserDepartment{UserID: userID, DepartmentID: target.DepartmentID}]
				if key.ResourceID == 0 {
					userCost.Metered.Add(&userCost.Metered, share)
				} else {
					userCost.Subscription.Add(&userCost.Subscription, share)
				}
				userCost.Planned = userCost.Planned || pool.Planned
				if target.DepartmentID == 0 {
					result.Unassigned.Add(&result.Unassigned, share)
					continue
				}
				for _, ancestorID := range ancestors[target.DepartmentID] {
					cost := result.Departments[ancestorID]
					if key.ResourceID == 0 {
						cost.Metered.Add(&cost.Metered, share)
					} else {
						cost.Subscription.Add(&cost.Subscription, share)
					}
					cost.Planned = cost.Planned || pool.Planned
				}
			}
		}
	}
	if err := s.checkUsageCostSource(db, from, asOf, stats, departmentStats, &result, location); err != nil {
		return result, err
	}
	if !common.LogConsumeEnabled {
		result.GlobalIssue = true
		result.Reasons["SOURCE_LOGS_INCOMPLETE"] = struct{}{}
	}
	if useFacts {
		if err := factsService.VerifyCostFactManifest(manifest); err != nil {
			return result, err
		}
	}
	currentRevision, err := model.GetCostRevision(db)
	if err != nil {
		return result, err
	}
	currentMembers, err := loadUsageCostMemberships(db, from, asOf)
	if err != nil {
		return result, err
	}
	var currentDepartments []entmodel.Department
	if err := db.Select("id", "tenant_id", "name", "parent_id", "status").Order("id").Limit(100_001).Find(&currentDepartments).Error; err != nil {
		return result, err
	}
	currentMetadata, err := common.Marshal([]any{currentDepartments, currentMembers})
	if err != nil {
		return result, err
	}
	if currentRevision != configuration.Revision || sha256.Sum256(currentMetadata) != fingerprint {
		return result, model.ErrCostConflict
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	return result, nil
}

func loadUsageCostMemberships(db *gorm.DB, from, to int64) ([]entmodel.UserDepartment, error) {
	var rows []entmodel.UserDepartment
	err := db.Select("id", "tenant_id", "user_id", "department_id", "status", "joined_at", "left_at").Where("(joined_at = 0 OR joined_at < ?) AND (left_at = 0 OR left_at >= ?)", to, from).Order("id").Limit(100_001).Find(&rows).Error
	if len(rows) > 100_000 {
		return nil, ErrUsageCostMembershipLimit
	}
	return rows, err
}

func newUsageCostPool() *usageCostPool {
	return &usageCostPool{Weights: make(map[string]*big.Rat), Destinations: make(map[string]map[string]*big.Rat), Targets: make(map[string]usageCostDestination), Departments: make(map[int]struct{}), Participants: make(map[usageCostUserDepartment]struct{}), Reasons: make(map[string]struct{})}
}

func usageCostDayStart(timestamp int64, location *time.Location) int64 {
	date := time.Unix(timestamp, 0).In(location)
	return time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, location).Unix()
}

func usageCostCalendarDay(timestamp int64, location *time.Location) int64 {
	date := time.Unix(timestamp, 0).In(location)
	return time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400
}

func usageCostDailyBudget(period model.SubscriptionCostPeriod, day, asOf int64, location *time.Location) (*big.Int, error) {
	days := usageCostCalendarDay(period.PeriodEnd, location) - usageCostCalendarDay(period.PeriodStart, location)
	if days < 1 || days > 366 || usageCostDayStart(period.PeriodStart, location) != period.PeriodStart || usageCostDayStart(period.PeriodEnd, location) != period.PeriodEnd {
		return nil, model.ErrCostInvalid
	}
	offset := usageCostCalendarDay(day, location) - usageCostCalendarDay(period.PeriodStart, location)
	amount := period.AmountUSDMicros / days
	if offset < period.AmountUSDMicros%days {
		amount++
	}
	next := time.Unix(day, 0).In(location).AddDate(0, 0, 1).Unix()
	elapsed := max(int64(0), min(asOf, next)-day)
	value := new(big.Rat).Mul(new(big.Rat).SetInt64(amount), big.NewRat(elapsed, next-day))
	return roundUsageCostMicros(value), nil
}

func roundUsageCostMicros(value *big.Rat) *big.Int {
	whole, remainder := new(big.Int), new(big.Int)
	whole.QuoRem(value.Num(), value.Denom(), remainder)
	if new(big.Int).Lsh(remainder, 1).Cmp(value.Denom()) >= 0 {
		whole.Add(whole, big.NewInt(1))
	}
	return whole
}

func addUsageCostWeight(weights map[string]*big.Rat, key string, value *big.Rat) {
	if weights[key] == nil {
		weights[key] = new(big.Rat)
	}
	weights[key].Add(weights[key], value)
}

// allocateUsageCostMicros uses the entire pool and stable keys, so filtering a
// report never changes its rounding or creates an extra subscription charge.
func allocateUsageCostMicros(amount *big.Int, weights map[string]*big.Rat) map[string]*big.Int {
	result := make(map[string]*big.Int)
	total := new(big.Rat)
	for _, weight := range weights {
		if weight.Sign() > 0 {
			total.Add(total, weight)
		}
	}
	if total.Sign() == 0 {
		return result
	}
	keys := make([]string, 0, len(weights))
	remainders := make(map[string]*big.Rat, len(weights))
	allocated := new(big.Int)
	for key, weight := range weights {
		if weight.Sign() <= 0 {
			continue
		}
		exact := new(big.Rat).Mul(new(big.Rat).SetInt(amount), weight)
		exact.Quo(exact, total)
		whole := new(big.Int).Quo(exact.Num(), exact.Denom())
		result[key] = whole
		allocated.Add(allocated, whole)
		remainders[key] = new(big.Rat).Sub(exact, new(big.Rat).SetInt(whole))
		keys = append(keys, key)
	}
	left := new(big.Int).Sub(amount, allocated).Int64() // bounded by len(keys)
	if left == 0 {
		return result
	}
	slices.SortFunc(keys, func(a, b string) int {
		if comparison := remainders[b].Cmp(remainders[a]); comparison != 0 {
			return comparison
		}
		if a < b {
			return -1
		}
		if a > b {
			return 1
		}
		return 0
	})
	for i := range left {
		result[keys[i]].Add(result[keys[i]], big.NewInt(1))
	}
	return result
}

func (stats *usageCostDayStats) add(requests, quota, prompt, completion int64) {
	stats.Requests += requests
	stats.Quota.Add(&stats.Quota, big.NewInt(quota))
	stats.Prompt.Add(&stats.Prompt, big.NewInt(prompt))
	stats.Completion.Add(&stats.Completion, big.NewInt(completion))
}

func (stats *usageCostDayStats) addFact(requests int64, quota, prompt, completion *big.Int) error {
	if requests < 0 || stats.Requests > math.MaxInt64-requests {
		return ErrUsageCostQueryLimit
	}
	stats.Requests += requests
	stats.Quota.Add(&stats.Quota, quota)
	stats.Prompt.Add(&stats.Prompt, prompt)
	stats.Completion.Add(&stats.Completion, completion)
	return nil
}

func usageCostFactDepartments(data string, departments map[int]entmodel.Department) ([]int, error) {
	var ids []int
	if err := common.UnmarshalJsonStr(data, &ids); err != nil || len(ids) == 0 || !slices.IsSorted(ids) {
		return nil, model.ErrCostInvalid
	}
	for i, id := range ids {
		if id < 0 || i > 0 && ids[i-1] == id || id == 0 && len(ids) != 1 {
			return nil, model.ErrCostInvalid
		}
		if id != 0 {
			if _, exists := departments[id]; !exists {
				return nil, model.ErrCostInvalid
			}
		}
	}
	return ids, nil
}

func (s *UsageAggregationService) checkUsageCostSource(db *gorm.DB, from, asOf int64, observed map[int64]*usageCostDayStats, observedDepartments map[usageCostDepartmentDay]*usageCostDayStats, calculation *usageCostCalculation, location *time.Location) error {
	var snapshots []entmodel.UsageScopeSnapshot
	if err := db.Select("window_start", "request_count", "quota", "prompt_tokens", "completion_tokens").Where("tenant_id = ? AND scope_type = ? AND window_start >= ? AND window_end <= ?", 0, entmodel.UsageScopeTypeTenant, from, asOf).Find(&snapshots).Error; err != nil {
		return err
	}
	expected := make(map[int64]*usageCostDayStats)
	for _, snapshot := range snapshots {
		day := usageCostDayStart(snapshot.WindowStart, location)
		if expected[day] == nil {
			expected[day] = &usageCostDayStats{}
		}
		expected[day].add(snapshot.RequestCount, snapshot.Quota, snapshot.PromptTokens, snapshot.CompletionTokens)
	}
	for day := from; day < asOf; day = time.Unix(day, 0).In(location).AddDate(0, 0, 1).Unix() {
		actual, saved := observed[day], expected[day]
		if actual == nil {
			actual = &usageCostDayStats{}
		}
		if saved == nil {
			saved = &usageCostDayStats{}
		}
		if actual.Requests != saved.Requests || actual.Quota.Cmp(&saved.Quota) != 0 || actual.Prompt.Cmp(&saved.Prompt) != 0 || actual.Completion.Cmp(&saved.Completion) != 0 {
			calculation.GlobalIssue = true
			calculation.Reasons["SOURCE_LOGS_INCOMPLETE"] = struct{}{}
		}
	}
	var departmentSnapshots []entmodel.UsageScopeSnapshot
	if err := db.Select("department_id", "window_start", "request_count", "quota", "prompt_tokens", "completion_tokens").Where("scope_type = ? AND window_start >= ? AND window_end <= ?", entmodel.UsageScopeTypeDepartment, from, asOf).Find(&departmentSnapshots).Error; err != nil {
		return err
	}
	expectedDepartments := make(map[usageCostDepartmentDay]*usageCostDayStats)
	for _, snapshot := range departmentSnapshots {
		if snapshot.DepartmentId == nil || calculation.Departments[*snapshot.DepartmentId] == nil {
			continue
		}
		key := usageCostDepartmentDay{DepartmentID: *snapshot.DepartmentId, Day: usageCostDayStart(snapshot.WindowStart, location)}
		if expectedDepartments[key] == nil {
			expectedDepartments[key] = &usageCostDayStats{}
		}
		expectedDepartments[key].add(snapshot.RequestCount, snapshot.Quota, snapshot.PromptTokens, snapshot.CompletionTokens)
		if observedDepartments[key] == nil {
			observedDepartments[key] = &usageCostDayStats{}
		}
	}
	for key, actual := range observedDepartments {
		saved := expectedDepartments[key]
		if saved == nil {
			saved = &usageCostDayStats{}
		}
		if actual.Requests != saved.Requests || actual.Quota.Cmp(&saved.Quota) != 0 || actual.Prompt.Cmp(&saved.Prompt) != 0 || actual.Completion.Cmp(&saved.Completion) != 0 {
			cost := calculation.Departments[key.DepartmentID]
			cost.Unknown = true
			cost.Reasons["DEPARTMENT_USAGE_CHANGED"] = struct{}{}
			calculation.Partial = true
		}
	}
	return nil
}
