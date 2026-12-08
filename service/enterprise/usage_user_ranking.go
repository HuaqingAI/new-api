package enterprise

import (
	"context"
	"errors"
	"math/big"
	"slices"
	"sort"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/QuantumNous/new-api/types"
)

var ErrHourlyUsageNotReady = errors.New("Hourly usage data is not ready. Please try again after aggregation completes.")

// Hourly facts retain raw consumption totals and the department memberships at
// consumption time. A fact belongs to a selected subtree once, even when the
// user belongs to several departments in that subtree.
func (s *UsageAggregationService) buildHourlyUsageUserRanking(query UsageDetailQuery, departmentIDs []int) ([]UsageDepartmentUserRankItem, []string, []UsageRecentLogsUserOption, *types.UsageCostCoverage, error) {
	ctx, cancel := context.WithTimeout(s.db.Statement.Context, usageCostQueryTimeout)
	defer cancel()
	s = &UsageAggregationService{db: s.db.WithContext(ctx), logDB: s.logDB}
	ranking := []UsageDepartmentUserRankItem{}
	usernames := []string{}
	options := []UsageRecentLogsUserOption{}
	if query.TenantId < 0 || query.From <= 0 || query.To <= query.From || query.To-query.From > 366*86400 {
		return nil, nil, nil, nil, ErrInvalidUsageSummaryQuery
	}
	to := min(query.To, time.Now().Unix())
	to -= to % 3600
	coverage := &types.UsageCostCoverage{State: "waiting_usage", RequestedFrom: query.From, RequestedTo: query.To, TargetThrough: to, ContinuousReadyThrough: query.From, FactVersion: entmodel.CostFactVersion, ReasonCodes: []string{"WAITING_FOR_USAGE_AGGREGATION"}}
	if query.From >= to {
		return ranking, usernames, options, coverage, nil
	}
	from := query.From - query.From%3600
	if from < query.From {
		from += 3600
	}
	if from >= to {
		return ranking, usernames, options, coverage, nil
	}
	state, err := s.getUsageFactCoverage(UsageDepartmentRankingQuery{TenantId: query.TenantId, From: from, To: to})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	state.RequestedFrom, state.RequestedTo = query.From, query.To
	coverage = &state
	if coverage.State != "ready" {
		return ranking, usernames, options, coverage, nil
	}
	manifest, err := s.LoadCostFactManifest(from, coverage.TargetThrough)
	if errors.Is(err, ErrCostFactsNotReady) {
		coverage.State = "rebuilding"
		coverage.ReasonCodes = []string{"COST_FACTS_REBUILDING"}
		return ranking, usernames, options, coverage, nil
	}
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if query.DeptId == nil && query.TenantId != 0 {
		departments, err := s.loadUsageDepartments(query.TenantId)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		departmentIDs = make([]int, 0, len(departments))
		for _, department := range departments {
			departmentIDs = append(departmentIDs, department.Id)
		}
	}
	allowed := make(map[int]struct{}, len(departmentIDs))
	for _, id := range departmentIDs {
		allowed[id] = struct{}{}
	}
	var userIDs []int
	if query.DeptId != nil || query.TenantId != 0 {
		// Membership changes invalidate facts, but older usage snapshots may
		// still contain the previous user set. Select candidates from membership
		// history so rebuilt facts cannot silently lose newly attributed users.
		if len(departmentIDs) > 0 {
			if err := s.db.Model(&entmodel.UserDepartment{}).Distinct("user_id").
				Where("tenant_id = ? AND department_id IN ? AND status <> ? AND (joined_at = 0 OR joined_at < ?) AND (left_at = 0 OR left_at >= ?)", query.TenantId, departmentIDs, constant.EnterpriseMembershipStatusPending, coverage.TargetThrough, from).
				Pluck("user_id", &userIDs).Error; err != nil {
				return nil, nil, nil, nil, err
			}
		}
	}
	// Keep arbitrary precision until all buckets have been combined. The DTO is
	// int64, so reject an unrepresentable total rather than wrapping it.
	totals := make(map[int]*[4]big.Int)
	if query.DeptId == nil && query.TenantId == 0 || len(userIDs) > 0 {
		err = s.loadCostFactRows(manifest, userIDs, []string{"user_id", "direct_department_ids", "raw_request_count", "raw_quota", "raw_prompt_tokens", "raw_completion_tokens"}, func(fact entmodel.CostHourFact) error {
			if query.DeptId != nil || query.TenantId != 0 {
				var direct []int
				if err := common.UnmarshalJsonStr(fact.DirectDepartmentIDs, &direct); err != nil {
					return ErrCostFactDataInvalid
				}
				matches := false
				for _, id := range direct {
					if _, ok := allowed[id]; ok {
						matches = true
						break
					}
				}
				if !matches {
					return nil
				}
			}
			if totals[fact.UserID] == nil {
				totals[fact.UserID] = &[4]big.Int{}
			}
			for i, text := range [...]string{fact.RawRequestCount, fact.RawQuota, fact.RawPromptTokens, fact.RawCompletionTokens} {
				value, ok := new(big.Int).SetString(text, 10)
				if !ok || i == 0 && value.Sign() < 0 {
					return ErrCostFactDataInvalid
				}
				totals[fact.UserID][i].Add(&totals[fact.UserID][i], value)
			}
			return nil
		})
	}
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if err := s.VerifyCostFactManifest(manifest); err != nil {
		if errors.Is(err, ErrCostFactsNotReady) {
			coverage.State = "rebuilding"
			coverage.ReasonCodes = []string{"COST_FACTS_REBUILDING"}
			return ranking, usernames, options, coverage, nil
		}
		return nil, nil, nil, nil, err
	}
	ids := make([]int, 0, len(totals))
	for id := range totals {
		ids = append(ids, id)
	}
	identities, err := loadCurrentUserIdentities(s.db, ids)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for id, total := range totals {
		for i := range total {
			if !total[i].IsInt64() {
				return nil, nil, nil, nil, ErrUsageCostQueryLimit
			}
		}
		tokens := new(big.Int).Add(&total[2], &total[3])
		if !tokens.IsInt64() {
			return nil, nil, nil, nil, ErrUsageCostQueryLimit
		}
		user := identities[id]
		ranking = append(ranking, UsageDepartmentUserRankItem{UserId: id, Username: user.Username, DisplayName: user.DisplayName, RequestCount: total[0].Int64(), Quota: total[1].Int64(), PromptTokens: total[2].Int64(), CompletionTokens: total[3].Int64(), TokenCount: tokens.Int64()})
		if user.Username != "" {
			usernames = append(usernames, user.Username)
			options = append(options, UsageRecentLogsUserOption{UserId: id, Username: user.Username, DisplayName: user.DisplayName})
		}
	}
	ranking = SortUsageUserRankItems(ranking, UsageUserRankSortByQuota)
	slices.Sort(usernames)
	sort.Slice(options, func(i, j int) bool { return options[i].Username < options[j].Username })
	return ranking, usernames, options, coverage, nil
}
