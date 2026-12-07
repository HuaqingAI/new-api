package enterprise

import (
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/QuantumNous/new-api/types"
)

var ErrInvalidUsageDepartmentHierarchy = errors.New("enterprise usage department hierarchy invalid")

type UsageDepartmentRankingQuery struct {
	TenantId int
	ParentId *int
	From     int64
	To       int64
}

type UsageDepartmentRankingItem struct {
	Cost             *types.UsageCostAmounts
	DeptId           int
	DeptName         string
	ParentId         *int
	HasChildren      bool
	Status           int
	RequestCount     int64
	PromptTokens     int64
	CompletionTokens int64
	Quota            int64
	UserCount        int64
}

type UsageDepartmentRankingResult struct {
	CostContext      *types.UsageCostContext
	StructureVersion string
	DataThrough      int64
	IsPartial        bool
	Items            []UsageDepartmentRankingItem
}

type usageDepartmentStructure struct {
	Id       int    `json:"id"`
	ParentId *int   `json:"parent_id"`
	Name     string `json:"name"`
	Status   int    `json:"status"`
}

func (s *UsageAggregationService) GetDepartmentRanking(query UsageDepartmentRankingQuery) (UsageDepartmentRankingResult, error) {
	if query.TenantId < 0 || query.From <= 0 || query.To <= query.From || (query.ParentId != nil && *query.ParentId <= 0) {
		return UsageDepartmentRankingResult{}, ErrInvalidUsageSummaryQuery
	}
	departments, err := s.loadUsageDepartments(query.TenantId)
	if err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	byID := make(map[int]entmodel.Department, len(departments))
	hasChildren := make(map[int]bool, len(departments))
	for _, department := range departments {
		byID[department.Id] = department
		if department.ParentId != nil {
			hasChildren[*department.ParentId] = true
		}
	}
	// Validate the entire tenant forest before serving any branch. Following
	// parents iteratively keeps deep hierarchies safe and visits each node once.
	state := make(map[int]uint8, len(departments))
	for _, department := range departments {
		if state[department.Id] == 2 {
			continue
		}
		path := make([]int, 0)
		current := &department.Id
		for current != nil && state[*current] != 2 {
			node, exists := byID[*current]
			if !exists || state[*current] == 1 {
				return UsageDepartmentRankingResult{}, ErrInvalidUsageDepartmentHierarchy
			}
			state[node.Id] = 1
			path = append(path, node.Id)
			current = node.ParentId
		}
		for _, id := range path {
			state[id] = 2
		}
	}
	if query.ParentId != nil {
		if _, exists := byID[*query.ParentId]; !exists {
			return UsageDepartmentRankingResult{}, ErrDepartmentNotFound
		}
	}

	// loadUsageDepartments returns ID order. Use only structural fields in the
	// canonical JSON; usage changes must not invalidate an expansion session.
	structure := struct {
		TenantId    int                        `json:"tenant_id"`
		Departments []usageDepartmentStructure `json:"departments"`
	}{TenantId: query.TenantId, Departments: make([]usageDepartmentStructure, 0, len(departments))}
	departmentIDs := make([]int, 0)
	for _, department := range departments {
		structure.Departments = append(structure.Departments, usageDepartmentStructure{
			Id: department.Id, ParentId: department.ParentId, Name: department.Name, Status: department.Status,
		})
		if sameUsageParent(department.ParentId, query.ParentId) {
			departmentIDs = append(departmentIDs, department.Id)
		}
	}
	canonical, err := common.Marshal(structure)
	if err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	aggregates, dataThrough, err := s.loadUsageScopeAggregates(query.TenantId, departmentIDs, query.From, query.To)
	if err != nil {
		return UsageDepartmentRankingResult{}, err
	}
	items := make([]UsageDepartmentSummaryItem, 0, len(departmentIDs))
	for _, id := range departmentIDs {
		items = append(items, usageDepartmentSummaryItemFromAggregate(id, byID[id].Name, aggregates[id]))
	}
	items = SortUsageDepartmentSummaryItems(items, UsageSummarySort{Field: UsageSummarySortByQuota, Order: UsageSortOrderDesc})
	result := UsageDepartmentRankingResult{
		StructureVersion: fmt.Sprintf("sha256:%x", sha256.Sum256(canonical)),
		DataThrough:      dataThrough,
		IsPartial:        dataThrough > 0 && dataThrough < query.To,
		Items:            make([]UsageDepartmentRankingItem, 0, len(items)),
	}
	for _, item := range items {
		department := byID[*item.DeptId]
		result.Items = append(result.Items, UsageDepartmentRankingItem{
			DeptId:           department.Id,
			DeptName:         department.Name,
			ParentId:         department.ParentId,
			HasChildren:      hasChildren[department.Id],
			Status:           department.Status,
			RequestCount:     item.RequestCount,
			PromptTokens:     item.PromptTokens,
			CompletionTokens: item.CompletionTokens,
			Quota:            item.Quota,
			UserCount:        item.UserCount,
		})
	}
	return result, nil
}
