package enterprise

import (
	"slices"
	"sort"

	entmodel "github.com/QuantumNous/new-api/model/enterprise"
)

// Each dashboard section selects only the snapshot columns it needs. Scope
// fallback stays within snapshots and never reads the consumption log store.
func (s *UsageAggregationService) loadDepartmentUsageSnapshots(query UsageDetailQuery, columns []string) (DepartmentScope, []entmodel.UsageScopeSnapshot, error) {
	if query.DeptId == nil || query.From < 0 || query.To <= query.From {
		return DepartmentScope{}, nil, ErrInvalidUsageDetailQuery
	}
	scope, err := ResolveDepartmentScope(s.db, query.TenantId, query.DeptId, query.IncludeDescendants)
	if err != nil {
		return scope, nil, err
	}
	var snapshots []entmodel.UsageScopeSnapshot
	if query.IncludeDescendants {
		err = s.db.Model(&entmodel.UsageScopeSnapshot{}).Select(columns).
			Where("tenant_id = ? AND scope_type = ? AND department_id = ? AND window_start >= ? AND window_end <= ?", query.TenantId, entmodel.UsageScopeTypeDepartment, *query.DeptId, query.From, query.To).
			Order("window_start ASC, id ASC").Find(&snapshots).Error
		if err != nil || len(snapshots) > 0 {
			return scope, snapshots, err
		}
	}
	var direct []entmodel.UsageSnapshot
	err = s.db.Select(columns).Where("tenant_id = ? AND dept_id IN ? AND window_start >= ? AND window_end <= ?", query.TenantId, scope.DepartmentIds, query.From, query.To).
		Order("window_start ASC, id ASC").Find(&direct).Error
	if err != nil {
		return scope, nil, err
	}
	if !query.IncludeDescendants {
		for _, snapshot := range direct {
			snapshots = append(snapshots, entmodel.UsageScopeSnapshot{WindowStart: snapshot.WindowStart, WindowEnd: snapshot.WindowEnd, RequestCount: snapshot.RequestCount, PromptTokens: snapshot.PromptTokens, CompletionTokens: snapshot.CompletionTokens, Quota: snapshot.Quota, UserCount: snapshot.UserCount, UserIds: snapshot.UserIds, ModelDistribution: snapshot.ModelDistribution})
		}
		return scope, snapshots, nil
	}
	snapshots, err = directSnapshotsToScopeSnapshots(direct, query.DeptId, scope.DepartmentName)
	return scope, snapshots, err
}

func (s *UsageAggregationService) GetDepartmentUsageContext(query UsageDetailQuery) (UsageDepartmentDetailResult, error) {
	scope, snapshots, err := s.loadDepartmentUsageSnapshots(query, []string{"window_start", "window_end", "request_count", "prompt_tokens", "completion_tokens", "quota", "user_count", "user_ids"})
	if err != nil {
		return UsageDepartmentDetailResult{}, err
	}
	result := UsageDepartmentDetailResult{
		DeptId: query.DeptId, DeptName: scope.DepartmentName, WindowStart: query.From, WindowEnd: query.To,
		UserRanking: []UsageDepartmentUserRankItem{}, ModelDistribution: []entmodel.UsageSnapshotModelStat{}, Trend: []UsageDepartmentTrendPoint{}, ChildDepartments: []UsageDepartmentSummaryItem{},
		Scope:          UsageDepartmentDetailScope{DepartmentIds: scope.DepartmentIds, IncludeDescendants: query.IncludeDescendants, MetricBasis: "direct", DepartmentCount: int64(len(scope.DepartmentIds))},
		RecentLogsLink: UsageRecentLogsLink{Path: "/usage-logs/common", Section: "common", DepartmentId: query.DeptId, DepartmentName: scope.DepartmentName, StartTimestamp: query.From, EndTimestamp: query.To - 1, Usernames: []string{}, UserOptions: []UsageRecentLogsUserOption{}},
	}
	if query.IncludeDescendants {
		result.Scope.MetricBasis = "subtree"
	}
	users := make(map[int]struct{})
	for _, snapshot := range snapshots {
		result.RequestCount += snapshot.RequestCount
		result.PromptTokens += snapshot.PromptTokens
		result.CompletionTokens += snapshot.CompletionTokens
		result.Quota += snapshot.Quota
		result.Scope.DataThrough = max(result.Scope.DataThrough, snapshot.WindowEnd)
		ids, err := snapshot.ParsedUserIds()
		if err != nil {
			return UsageDepartmentDetailResult{}, err
		}
		for _, id := range ids {
			users[id] = struct{}{}
		}
	}
	result.TokenCount = result.PromptTokens + result.CompletionTokens
	result.UserCount = int64(len(users))
	result.Scope.IsPartial = result.Scope.DataThrough > 0 && result.Scope.DataThrough < query.To
	result.Scope.ConsumingDepartmentCount, err = s.countConsumingDirectDepartmentsInScope(query.TenantId, scope.DepartmentIds, query.From, query.To)
	if err != nil {
		return UsageDepartmentDetailResult{}, err
	}
	identities, err := loadCurrentUserIdentities(s.db, sortedUsageBucketUserIDs(users))
	if err != nil {
		return UsageDepartmentDetailResult{}, err
	}
	for _, identity := range identities {
		if identity.Username != "" {
			result.RecentLogsLink.Usernames = append(result.RecentLogsLink.Usernames, identity.Username)
			result.RecentLogsLink.UserOptions = append(result.RecentLogsLink.UserOptions, UsageRecentLogsUserOption{UserId: identity.Id, Username: identity.Username, DisplayName: identity.DisplayName})
		}
	}
	slices.Sort(result.RecentLogsLink.Usernames)
	sort.Slice(result.RecentLogsLink.UserOptions, func(i, j int) bool {
		return result.RecentLogsLink.UserOptions[i].Username < result.RecentLogsLink.UserOptions[j].Username
	})
	return result, nil
}

func (s *UsageAggregationService) GetDepartmentUsageTrend(query UsageDetailQuery) (UsageDepartmentDetailResult, error) {
	scope, snapshots, err := s.loadDepartmentUsageSnapshots(query, []string{"window_start", "window_end", "request_count", "prompt_tokens", "completion_tokens", "quota", "user_count", "user_ids"})
	if err != nil {
		return UsageDepartmentDetailResult{}, err
	}
	trend, err := usageScopeSnapshotsToTrend(snapshots)
	result := UsageDepartmentDetailResult{Trend: trend, Scope: UsageDepartmentDetailScope{DepartmentIds: scope.DepartmentIds, IncludeDescendants: query.IncludeDescendants, MetricBasis: "direct", DepartmentCount: int64(len(scope.DepartmentIds))}}
	if query.IncludeDescendants {
		result.Scope.MetricBasis = "subtree"
	}
	for _, snapshot := range snapshots {
		result.Scope.DataThrough = max(result.Scope.DataThrough, snapshot.WindowEnd)
	}
	result.Scope.IsPartial = result.Scope.DataThrough > 0 && result.Scope.DataThrough < query.To
	return result, err
}

func (s *UsageAggregationService) GetDepartmentUsageModels(query UsageDetailQuery) (UsageDepartmentDetailResult, error) {
	_, snapshots, err := s.loadDepartmentUsageSnapshots(query, []string{"window_start", "window_end", "model_distribution"})
	if err != nil {
		return UsageDepartmentDetailResult{}, err
	}
	result := UsageDepartmentDetailResult{ModelDistribution: []entmodel.UsageSnapshotModelStat{}}
	for _, snapshot := range snapshots {
		stats, err := snapshot.ParsedModelDistribution()
		if err != nil {
			return UsageDepartmentDetailResult{}, err
		}
		result.ModelDistribution = mergeUsageModelStats(result.ModelDistribution, stats)
	}
	sort.Slice(result.ModelDistribution, func(i, j int) bool {
		left, right := result.ModelDistribution[i], result.ModelDistribution[j]
		if left.Quota != right.Quota {
			return left.Quota > right.Quota
		}
		if left.RequestCount != right.RequestCount {
			return left.RequestCount > right.RequestCount
		}
		return left.ModelName < right.ModelName
	})
	return result, nil
}

func (s *UsageAggregationService) GetDepartmentUsageUsers(query UsageDetailQuery) (UsageDepartmentDetailResult, error) {
	if query.DeptId == nil || query.From < 0 || query.To <= query.From {
		return UsageDepartmentDetailResult{}, ErrInvalidUsageDetailQuery
	}
	scope, err := ResolveDepartmentScope(s.db, query.TenantId, query.DeptId, query.IncludeDescendants)
	if err != nil {
		return UsageDepartmentDetailResult{}, err
	}
	ranking, names, options, coverage, err := s.buildHourlyUsageUserRanking(query, scope.DepartmentIds)
	if err != nil {
		return UsageDepartmentDetailResult{}, err
	}
	result := UsageDepartmentDetailResult{DeptId: query.DeptId, DeptName: scope.DepartmentName, UserRanking: ranking, UserRankingCoverage: coverage, RecentLogsLink: UsageRecentLogsLink{Usernames: names, UserOptions: options}}
	if !query.IncludeCost || coverage.State != "ready" {
		return result, nil
	}
	snapshot, metadata, err := s.loadUsageCostViewSnapshot(query, query.UserID, query.IsRoot, query.CostContextID, UsageCostReadModeHourlyFacts)
	if err != nil {
		return UsageDepartmentDetailResult{}, err
	}
	result.UserRanking, err = s.enrichUsageUserRankingCosts(snapshot, query, result.UserRanking)
	result.CostContext, result.CostCoverage, result.CostCalculation = metadata.CostContext, metadata.CostCoverage, metadata.CostCalculation
	return result, err
}

func (s *UsageAggregationService) GetDepartmentUsageChildren(query UsageDetailQuery) (UsageDepartmentDetailResult, error) {
	if query.DeptId == nil || query.From < 0 || query.To <= query.From {
		return UsageDepartmentDetailResult{}, ErrInvalidUsageDetailQuery
	}
	if _, err := ResolveDepartmentScope(s.db, query.TenantId, query.DeptId, false); err != nil {
		return UsageDepartmentDetailResult{}, err
	}
	children, err := s.loadDepartmentChildrenUsage(query)
	result := UsageDepartmentDetailResult{ChildDepartments: children}
	if err != nil || !query.IncludeCost {
		return result, err
	}
	snapshot, metadata, err := s.loadUsageCostViewSnapshot(query, query.UserID, query.IsRoot, query.CostContextID, UsageCostReadModeHourlyFacts)
	if err != nil {
		return UsageDepartmentDetailResult{}, err
	}
	applyUsageSummaryCosts(snapshot, result.ChildDepartments, query.IncludeDescendants)
	result.CostContext, result.CostCoverage, result.CostCalculation = metadata.CostContext, metadata.CostCoverage, metadata.CostCalculation
	return result, nil
}
