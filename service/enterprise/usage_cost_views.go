package enterprise

import (
	"math/big"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/QuantumNous/new-api/types"
)

// UsageCostViewMetadata carries the same frozen calculation used by the
// department ranking. Cost quality remains separate from usage availability.
type UsageCostViewMetadata struct {
	CostContext     *types.UsageCostContext
	CostCoverage    *types.UsageCostCoverage
	CostCalculation *types.UsageCostCalculation
}

func (s *UsageAggregationService) GetDepartmentDetail(query UsageDetailQuery) (UsageDepartmentDetailResult, error) {
	result, err := s.getDepartmentDetail(query)
	if err != nil || !query.IncludeCost {
		return result, err
	}
	snapshot, metadata, err := s.loadUsageCostViewSnapshot(query, query.UserID, query.IsRoot, query.CostContextID, query.CostReadMode)
	if err != nil {
		return UsageDepartmentDetailResult{}, err
	}
	if result.UserRankingCoverage != nil && result.UserRankingCoverage.State == "ready" {
		result.UserRanking, err = s.enrichUsageUserRankingCosts(snapshot, query, result.UserRanking)
		if err != nil {
			return UsageDepartmentDetailResult{}, err
		}
	}
	applyUsageSummaryCosts(snapshot, result.ChildDepartments, query.IncludeDescendants)
	result.CostContext, result.CostCoverage, result.CostCalculation = metadata.CostContext, metadata.CostCoverage, metadata.CostCalculation
	return result, nil
}

func (s *UsageAggregationService) GetDepartmentPeers(query UsageDepartmentPeersQuery) (UsageDepartmentPeersResult, error) {
	result, err := s.getDepartmentPeers(query)
	if err != nil || !query.IncludeCost {
		return result, err
	}
	snapshot, metadata, err := s.loadUsageCostViewSnapshot(UsageDetailQuery{TenantId: query.TenantId, From: query.From, To: query.To}, query.UserID, query.IsRoot, query.CostContextID, query.CostReadMode)
	if err != nil {
		return UsageDepartmentPeersResult{}, err
	}
	applyUsageSummaryCosts(snapshot, result.Items, query.IncludeDescendants)
	result.CostContext, result.CostCoverage, result.CostCalculation = metadata.CostContext, metadata.CostCoverage, metadata.CostCalculation
	return result, nil
}

// EnrichUsageUserRankingCosts reuses the global daily resource allocation. A
// department filter selects the funded destinations only after allocation.
func (s *UsageAggregationService) EnrichUsageUserRankingCosts(query UsageDetailQuery, userID int, isRoot bool, contextID, readMode string, ranking []UsageDepartmentUserRankItem) ([]UsageDepartmentUserRankItem, *UsageCostViewMetadata, error) {
	snapshot, metadata, err := s.loadUsageCostViewSnapshot(query, userID, isRoot, contextID, readMode)
	if err != nil {
		return nil, nil, err
	}
	ranking, err = s.enrichUsageUserRankingCosts(snapshot, query, ranking)
	return ranking, metadata, err
}

func (s *UsageAggregationService) loadUsageCostViewSnapshot(query UsageDetailQuery, userID int, isRoot bool, contextID, readMode string) (usageCostSnapshot, *UsageCostViewMetadata, error) {
	var result UsageDepartmentRankingResult
	var err error
	rankingQuery := UsageDepartmentRankingQuery{TenantId: query.TenantId, From: query.From, To: query.To}
	switch readMode {
	case "":
		result, err = s.GetDepartmentRankingWithCost(rankingQuery, userID, isRoot, contextID)
	case UsageCostReadModeHourlyFacts:
		result, err = s.GetDepartmentRankingWithCostFacts(rankingQuery, userID, isRoot, contextID)
	default:
		return usageCostSnapshot{}, nil, ErrInvalidUsageSummaryQuery
	}
	if err != nil {
		return usageCostSnapshot{}, nil, err
	}
	var stored entmodel.UsageCostQueryContext
	if err := s.db.Where("id = ? AND user_id = ? AND tenant_id = ?", result.CostContext.ID, userID, query.TenantId).First(&stored).Error; err != nil {
		return usageCostSnapshot{}, nil, err
	}
	var snapshot usageCostSnapshot
	if err := common.UnmarshalJsonStr(stored.Data, &snapshot); err != nil {
		return usageCostSnapshot{}, nil, err
	}
	// Older cached rankings have no user allocations. Refreshing creates the
	// richer snapshot without changing financial records or database schema.
	if snapshot.UserCosts == nil || snapshot.DefaultCost == nil {
		return usageCostSnapshot{}, nil, ErrUsageCostContextExpired
	}
	metadata := &UsageCostViewMetadata{CostContext: result.CostContext, CostCoverage: result.CostCoverage, CostCalculation: result.CostCalculation}
	return snapshot, metadata, nil
}

func (s *UsageAggregationService) enrichUsageUserRankingCosts(snapshot usageCostSnapshot, query UsageDetailQuery, ranking []UsageDepartmentUserRankItem) ([]UsageDepartmentUserRankItem, error) {
	departmentIDs := usageCostDepartmentScope(snapshot, query.DeptId, query.IncludeDescendants)
	if query.DeptId != nil && len(departmentIDs) == 0 {
		return nil, ErrDepartmentNotFound
	}
	byUser := make(map[int]*usageCostAmountSum)
	for _, item := range snapshot.UserCosts {
		if _, selected := departmentIDs[item.DepartmentID]; !selected {
			continue
		}
		if byUser[item.UserID] == nil {
			byUser[item.UserID] = &usageCostAmountSum{}
		}
		byUser[item.UserID].add(item.Cost)
	}
	defaultCost := snapshot.DefaultCost
	for _, department := range snapshot.Items {
		if query.DeptId == nil || department.DeptId != *query.DeptId || department.Cost == nil || !slices.Contains(department.Cost.CostReasonCodes, "DEPARTMENT_USAGE_CHANGED") {
			continue
		}
		// Keep the selected scope's incomplete source visible while preserving
		// valid amounts when the same users are inspected in a healthy child.
		for _, sum := range byUser {
			sum.sourceChanged()
		}
		fallback := &usageCostAmountSum{}
		fallback.add(defaultCost)
		fallback.sourceChanged()
		defaultCost = fallback.amounts()
		break
	}
	result := slices.Clone(ranking)
	seen := make(map[int]struct{}, len(result))
	for i := range result {
		seen[result[i].UserId] = struct{}{}
		result[i].Cost = defaultCost
		if sum := byUser[result[i].UserId]; sum != nil {
			result[i].Cost = sum.amounts()
		}
	}
	missing := make([]int, 0)
	for userID := range byUser {
		if _, exists := seen[userID]; !exists {
			missing = append(missing, userID)
		}
	}
	if len(missing) == 0 {
		return result, nil
	}
	slices.Sort(missing)
	var users []model.User
	if err := s.db.Select("id", "username", "display_name").Where("id IN ?", missing).Find(&users).Error; err != nil {
		return nil, err
	}
	usersByID := make(map[int]model.User, len(users))
	for _, user := range users {
		usersByID[user.Id] = user
	}
	for _, userID := range missing {
		user := usersByID[userID]
		result = append(result, UsageDepartmentUserRankItem{UserId: userID, Username: user.Username, DisplayName: user.DisplayName, Cost: byUser[userID].amounts()})
	}
	return result, nil
}

func usageCostDepartmentScope(snapshot usageCostSnapshot, departmentID *int, includeDescendants bool) map[int]struct{} {
	selected := make(map[int]struct{})
	children := make(map[int][]int)
	for _, item := range snapshot.Items {
		if departmentID == nil || item.DeptId == *departmentID {
			selected[item.DeptId] = struct{}{}
		}
		if item.ParentId != nil {
			children[*item.ParentId] = append(children[*item.ParentId], item.DeptId)
		}
	}
	if departmentID == nil || !includeDescendants || len(selected) == 0 {
		return selected
	}
	pending := []int{*departmentID}
	for len(pending) > 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for _, child := range children[current] {
			if _, exists := selected[child]; exists {
				continue
			}
			selected[child] = struct{}{}
			pending = append(pending, child)
		}
	}
	return selected
}

func applyUsageSummaryCosts(snapshot usageCostSnapshot, items []UsageDepartmentSummaryItem, includeDescendants bool) {
	byDepartment := make(map[int]*types.UsageCostAmounts)
	if includeDescendants {
		for _, item := range snapshot.Items {
			byDepartment[item.DeptId] = item.Cost
		}
	} else {
		sums := make(map[int]*usageCostAmountSum)
		for _, item := range snapshot.UserCosts {
			if sums[item.DepartmentID] == nil {
				sums[item.DepartmentID] = &usageCostAmountSum{}
			}
			sums[item.DepartmentID].add(item.Cost)
		}
		for departmentID, sum := range sums {
			byDepartment[departmentID] = sum.amounts()
		}
	}
	for i := range items {
		items[i].Cost = snapshot.DefaultCost
		if items[i].DeptId != nil && byDepartment[*items[i].DeptId] != nil {
			items[i].Cost = byDepartment[*items[i].DeptId]
		}
	}
}

// usageCostAmountSum retains decimal precision and incomplete-cost semantics
// when combining already allocated user or department amounts.
type usageCostAmountSum struct {
	values              [4]big.Rat
	missing             [4]bool
	budgetConsumedQuota big.Int
	budgetQuotaMissing  bool
	status              string
	reasonCodes         map[string]struct{}
}

func (sum *usageCostAmountSum) sourceChanged() {
	sum.status = "partial"
	sum.missing = [4]bool{true, true, true, false}
	sum.values[3].SetInt64(0)
	sum.budgetQuotaMissing = true
	sum.reasonCodes["DEPARTMENT_USAGE_CHANGED"] = struct{}{}
}

func (sum *usageCostAmountSum) add(amount *types.UsageCostAmounts) {
	if sum.reasonCodes == nil {
		sum.reasonCodes = make(map[string]struct{})
	}
	if sum.status == "" {
		sum.status = "estimated"
	}
	if amount == nil {
		amount = &types.UsageCostAmounts{CostStatus: "unavailable"}
	}
	if amount.BudgetConsumedQuota == nil {
		sum.budgetQuotaMissing = true
	} else if value, ok := new(big.Int).SetString(*amount.BudgetConsumedQuota, 10); !ok || value.Sign() < 0 {
		sum.budgetQuotaMissing = true
	} else {
		sum.budgetConsumedQuota.Add(&sum.budgetConsumedQuota, value)
	}
	if amount.CostStatus == "unavailable" || amount.CostStatus == "partial" && sum.status != "unavailable" {
		sum.status = amount.CostStatus
	}
	for i, value := range [4]*string{amount.CostUSD, amount.MeteredCostUSD, amount.SubscriptionCostUSD, amount.KnownCostUSD} {
		if value == nil {
			sum.missing[i] = true
			continue
		}
		parsed, ok := new(big.Rat).SetString(*value)
		if !ok {
			sum.missing[i] = true
			sum.status = "unavailable"
			continue
		}
		sum.values[i].Add(&sum.values[i], parsed)
	}
	for _, reason := range amount.CostReasonCodes {
		sum.reasonCodes[reason] = struct{}{}
	}
}

func (sum *usageCostAmountSum) amounts() *types.UsageCostAmounts {
	var values [4]*string
	for i := range values {
		if !sum.missing[i] {
			value := sum.values[i].FloatString(6)
			values[i] = &value
		}
	}
	reasons := make([]string, 0, len(sum.reasonCodes))
	for reason := range sum.reasonCodes {
		reasons = append(reasons, reason)
	}
	slices.Sort(reasons)
	var budgetConsumedQuota *string
	if !sum.budgetQuotaMissing {
		value := sum.budgetConsumedQuota.String()
		budgetConsumedQuota = &value
	}
	return &types.UsageCostAmounts{BudgetConsumedQuota: budgetConsumedQuota, CostUSD: values[0], MeteredCostUSD: values[1], SubscriptionCostUSD: values[2], KnownCostUSD: values[3], CostStatus: sum.status, CostReasonCodes: reasons}
}
