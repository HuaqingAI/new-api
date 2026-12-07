package enterprise

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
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
var ErrUsageCostQueryLimit = errors.New("The cost query is too large. Select a shorter date range.")

const usageCostContextLifetime = 5 * time.Minute
const usageCostMaxLogRows = 1_000_000
const usageCostMaxPools = 100_000
const usageCostMaxDepartmentDays = 200_000

type usageCostSnapshot struct {
	Context          types.UsageCostContext
	StructureVersion string
	DataThrough      int64
	IsPartial        bool
	Items            []UsageDepartmentRankingItem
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

type usageCostPool struct {
	Budget       *big.Int
	Weights      map[string]*big.Rat
	Destinations map[string]map[string]*big.Rat
	Targets      map[string]usageCostDestination
	Departments  map[int]struct{}
	Reasons      map[string]struct{}
	Planned      bool
}

type usageCostDepartment struct {
	Metered      big.Int
	Subscription big.Int
	Reasons      map[string]struct{}
	Unknown      bool
	Planned      bool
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
	Departments map[int]*usageCostDepartment
	Idle        big.Int
	Unassigned  big.Int
	Accrued     big.Int
	Partial     bool
	GlobalIssue bool
	Reasons     map[string]struct{}
}

// GetDepartmentRankingWithCost keeps the existing hourly usage metrics and
// freezes all rows, rather than recalculating a denominator for each branch.
func (s *UsageAggregationService) GetDepartmentRankingWithCost(query UsageDepartmentRankingQuery, userID int, isRoot bool, contextID string) (UsageDepartmentRankingResult, error) {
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
		return usageCostRankingBranch(snapshot, query, isRoot)
	}

	rootQuery := query
	rootQuery.ParentId = nil
	root, err := s.GetDepartmentRanking(rootQuery)
	if err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	// A continuous watermark is different from the last non-empty department
	// bucket. Read the committed database state, not a node's OptionMap.
	asOf := min(to, now-now%3600)
	for _, tenantID := range []int{0, query.TenantId} {
		var watermark model.Option
		err := s.db.Where(map[string]any{"key": UsageAggregationWatermarkOptionKey(tenantID)}).First(&watermark).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			asOf = 0
			break
		}
		if err != nil {
			return UsageDepartmentRankingResult{}, err
		}
		value, err := strconv.ParseInt(watermark.Value, 10, 64)
		if err != nil {
			return UsageDepartmentRankingResult{}, err
		}
		asOf = min(asOf, value)
	}

	var departments []entmodel.Department
	if err := s.db.Select("id", "tenant_id", "name", "parent_id", "status").Order("id").Limit(100_001).Find(&departments).Error; err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	if len(departments) > 100_000 {
		return UsageDepartmentRankingResult{}, ErrUsageCostQueryLimit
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
	if fmt.Sprintf("sha256:%x", sha256.Sum256(structureData)) != root.StructureVersion {
		return UsageDepartmentRankingResult{}, model.ErrCostConflict
	}
	metricTo := to
	if asOf > from {
		metricTo = asOf
	}
	aggregates, dataThrough, err := s.loadUsageScopeAggregates(query.TenantId, ids, from, metricTo)
	if err != nil {
		return UsageDepartmentRankingResult{}, err
	}

	calculation := usageCostCalculation{Departments: make(map[int]*usageCostDepartment), Reasons: make(map[string]struct{})}
	if asOf > from {
		calculation, err = s.calculateUsageCosts(from, asOf, departments)
		if errors.Is(err, context.DeadlineExceeded) {
			return UsageDepartmentRankingResult{}, ErrUsageCostQueryLimit
		}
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
		StructureVersion: root.StructureVersion,
		DataThrough:      dataThrough,
		IsPartial:        dataThrough > 0 && dataThrough < to,
		Items:            make([]UsageDepartmentRankingItem, 0, len(ids)),
		Context: types.UsageCostContext{
			ID:                    uuid.NewString(),
			AsOf:                  asOf,
			ExpiresAt:             now + int64(usageCostContextLifetime/time.Second),
			Timezone:              "Asia/Shanghai",
			AlgorithmVersion:      "daily-resource-quota-v1",
			AllocationBasis:       "daily_resource_quota",
			DepartmentAttribution: "equal_effective_direct_departments",
			CoverageStatus:        "unverified",
			IncludesPartialDay:    partialDay,
			Currency:              "USD",
		},
	}
	if asOf <= from {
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
			amounts = &types.UsageCostAmounts{KnownCostUSD: "0.000000", CostStatus: "unavailable", CostReasonCodes: []string{"WAITING_FOR_USAGE_AGGREGATION"}}
		}
		snapshot.Items = append(snapshot.Items, UsageDepartmentRankingItem{
			Cost: amounts, DeptId: department.Id, DeptName: department.Name,
			ParentId: department.ParentId, HasChildren: hasChildren[department.Id], Status: department.Status,
			RequestCount: item.RequestCount, PromptTokens: item.PromptTokens,
			CompletionTokens: item.CompletionTokens, Quota: item.Quota, UserCount: item.UserCount,
		})
	}
	data, err := common.Marshal(snapshot)
	if err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	if len(data) > 16<<20 {
		return UsageDepartmentRankingResult{}, ErrUsageCostQueryLimit
	}
	if err := s.db.Create(&entmodel.UsageCostQueryContext{ID: snapshot.Context.ID, UserID: userID, TenantID: query.TenantId, From: from, To: to, ExpiresAt: snapshot.Context.ExpiresAt, Data: string(data)}).Error; err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	// This is cache expiry, not a financial-record cleanup.
	_ = s.db.Where("expires_at <= ?", now).Delete(&entmodel.UsageCostQueryContext{}).Error
	return usageCostRankingBranch(snapshot, query, isRoot)
}

func usageCostRankingBranch(snapshot usageCostSnapshot, query UsageDepartmentRankingQuery, isRoot bool) (UsageDepartmentRankingResult, error) {
	result := UsageDepartmentRankingResult{StructureVersion: snapshot.StructureVersion, DataThrough: snapshot.DataThrough, IsPartial: snapshot.IsPartial, Items: []UsageDepartmentRankingItem{}}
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
	result := &types.UsageCostAmounts{CostUSD: &total, MeteredCostUSD: &metered, SubscriptionCostUSD: &subscription, KnownCostUSD: total, CostStatus: "estimated", CostReasonCodes: make([]string, 0, len(reasons))}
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

func (s *UsageAggregationService) calculateUsageCosts(from, asOf int64, departments []entmodel.Department) (usageCostCalculation, error) {
	result := usageCostCalculation{Departments: make(map[int]*usageCostDepartment), Reasons: make(map[string]struct{})}
	ctx, cancel := context.WithTimeout(s.db.Statement.Context, 10*time.Second)
	defer cancel()
	db, logDB := s.db.WithContext(ctx), s.logDB.WithContext(ctx)
	configuration, err := model.LoadCostConfiguration(db, from, asOf)
	if err != nil {
		return result, err
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return result, err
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
				key := usageCostPoolKey{Day: day, ResourceID: *policy.SubscriptionResourceID}
				if pools[key] == nil {
					if len(pools) >= usageCostMaxPools {
						return result, ErrUsageCostQueryLimit
					}
					pools[key] = newUsageCostPool()
				}
			}
		}
	}
	for _, period := range configuration.Periods {
		if period.PeriodEnd <= period.PeriodStart || period.AmountUSDMicros < 0 {
			result.GlobalIssue = true
			result.Reasons["INVALID_COST_CONFIGURATION"] = struct{}{}
			continue
		}
		start := max(from, period.PeriodStart)
		end := min(asOf, period.PeriodEnd)
		for day := usageCostDayStart(start, location); day < end; day = time.Unix(day, 0).In(location).AddDate(0, 0, 1).Unix() {
			key := usageCostPoolKey{Day: day, ResourceID: period.ResourceID}
			pool := pools[key]
			if pool == nil {
				if len(pools) >= usageCostMaxPools {
					return result, ErrUsageCostQueryLimit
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
	rows, err := logDB.Model(&model.Log{}).
		Select("user_id", "channel_id", "created_at", "quota", "prompt_tokens", "completion_tokens", "other").
		Where("type = ? AND created_at >= ? AND created_at < ?", model.LogTypeConsume, from, asOf).Rows()
	if err != nil {
		return result, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		if count > usageCostMaxLogRows {
			return result, ErrUsageCostQueryLimit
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
		key := usageCostPoolKey{Day: day, ChannelID: row.ChannelId}
		matched := false
		for _, policy := range policies[row.ChannelId] {
			if row.CreatedAt < policy.EffectiveFrom || policy.EffectiveTo != nil && row.CreatedAt >= *policy.EffectiveTo {
				continue
			}
			if matched {
				result.GlobalIssue = true
				result.Reasons["INVALID_COST_BINDING"] = struct{}{}
			}
			matched = true
			if policy.CostMode == model.CostModeSubscription {
				key.ResourceID, key.ChannelID = -1, 0
				if policy.SubscriptionResourceID != nil && *policy.SubscriptionResourceID > 0 {
					key.ResourceID = *policy.SubscriptionResourceID
				}
			} else if policy.CostMode != model.CostModeMetered || policy.SubscriptionResourceID != nil {
				result.GlobalIssue = true
				result.Reasons["INVALID_COST_BINDING"] = struct{}{}
			}
		}
		pool := pools[key]
		if pool == nil {
			if len(pools) >= usageCostMaxPools {
				return result, ErrUsageCostQueryLimit
			}
			pool = newUsageCostPool()
			pools[key] = pool
		}
		if row.Quota < 0 {
			pool.Reasons["INVALID_USAGE"] = struct{}{}
		}
		if gjson.Get(row.Other, "is_task").Bool() || gjson.Get(row.Other, "task_id").Exists() || gjson.Get(row.Other, "task_billing").Exists() {
			pool.Reasons["UNSUPPORTED_TASK_COST"] = struct{}{}
		}
		direct := make(map[int]struct{})
		for _, membership := range membersByUser[row.UserId] {
			department, exists := departmentByID[membership.DepartmentId]
			if usageMembershipEffectiveAt(membership, row.CreatedAt) && exists && department.TenantId == membership.TenantId {
				direct[department.Id] = struct{}{}
			}
		}
		if len(direct) == 0 {
			direct[0] = struct{}{}
		}
		// Usage attribution deliberately counts a full request in every direct
		// department, with one copy per ancestor. Cost attribution below splits
		// the financial amount instead. Compare each against its own contract.
		usageDepartments := make(map[int]struct{})
		for departmentID := range direct {
			for _, ancestorID := range ancestors[departmentID] {
				usageDepartments[ancestorID] = struct{}{}
			}
		}
		for departmentID := range usageDepartments {
			key := usageCostDepartmentDay{DepartmentID: departmentID, Day: day}
			if departmentStats[key] == nil {
				if len(departmentStats) >= usageCostMaxDepartmentDays {
					return result, ErrUsageCostQueryLimit
				}
				departmentStats[key] = &usageCostDayStats{}
			}
			departmentStats[key].add(1, int64(row.Quota), int64(row.PromptTokens), int64(row.CompletionTokens))
		}
		userKey := fmt.Sprintf("%020d", row.UserId)
		if row.Quota > 0 {
			quota := new(big.Rat).SetInt64(int64(row.Quota))
			addUsageCostWeight(pool.Weights, userKey, quota)
			if pool.Destinations[userKey] == nil {
				pool.Destinations[userKey] = make(map[string]*big.Rat)
			}
			share := new(big.Rat).Quo(quota, new(big.Rat).SetInt64(int64(len(direct))))
			for departmentID := range direct {
				tenantID := departmentByID[departmentID].TenantId
				targetKey := fmt.Sprintf("%020d/%020d/%020d", row.ChannelId, tenantID, departmentID)
				pool.Targets[targetKey] = usageCostDestination{ChannelID: row.ChannelId, DepartmentID: departmentID}
				addUsageCostWeight(pool.Destinations[userKey], targetKey, share)
			}
		}
		for departmentID := range direct {
			pool.Departments[departmentID] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if err := rows.Close(); err != nil {
		return result, err
	}

	quotaUnit, ok := new(big.Rat).SetString(strconv.FormatFloat(common.QuotaPerUnit, 'f', -1, 64))
	if !ok || quotaUnit.Sign() <= 0 {
		return result, model.ErrCostInvalid
	}
	for key, pool := range pools {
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
			for destinationKey, share := range allocateUsageCostMicros(amount, pool.Destinations[userKey]) {
				target := pool.Targets[destinationKey]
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
	return result, nil
}

func loadUsageCostMemberships(db *gorm.DB, from, to int64) ([]entmodel.UserDepartment, error) {
	var rows []entmodel.UserDepartment
	err := db.Select("id", "tenant_id", "user_id", "department_id", "status", "joined_at", "left_at").Where("(joined_at = 0 OR joined_at < ?) AND (left_at = 0 OR left_at >= ?)", to, from).Order("id").Limit(100_001).Find(&rows).Error
	if len(rows) > 100_000 {
		return nil, ErrUsageCostQueryLimit
	}
	return rows, err
}

func newUsageCostPool() *usageCostPool {
	return &usageCostPool{Weights: make(map[string]*big.Rat), Destinations: make(map[string]map[string]*big.Rat), Targets: make(map[string]usageCostDestination), Departments: make(map[int]struct{}), Reasons: make(map[string]struct{})}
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
	left := new(big.Int).Sub(amount, allocated).Int64() // bounded by len(keys)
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
