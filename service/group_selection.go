package service

import (
	"slices"
	"strconv"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/QuantumNous/new-api/setting"
)

// GetTokenSelectableGroups applies selection scopes only to API key management.
// Relay authorization intentionally continues to use GetUserUsableGroups.
func GetTokenSelectableGroups(userID int, userGroup string) (map[string]string, error) {
	groups := GetUserUsableGroups(userGroup)
	scopes := setting.GetUserUsableGroupScopes()
	userSubject := strconv.Itoa(userID)
	needsDepartments := false
	for group := range groups {
		scope, exists := scopes[group]
		if !exists || scope.Mode == "global" {
			continue
		}
		if slices.Contains(scope.UserIDs, userSubject) {
			continue
		}
		if len(scope.DepartmentIDs) == 0 {
			delete(groups, group)
			continue
		}
		needsDepartments = true
	}
	if !needsDepartments {
		return groups, nil
	}
	var memberships []entmodel.UserDepartment
	if err := model.DB.Where("user_id = ? AND status = ?", userID, constant.EnterpriseMembershipStatusActive).Find(&memberships).Error; err != nil {
		return nil, err
	}
	var departments []entmodel.Department
	if err := model.DB.Select("id", "tenant_id", "parent_id", "status", "deleted_at").Find(&departments).Error; err != nil {
		return nil, err
	}
	departmentsByID := make(map[int]entmodel.Department, len(departments))
	for _, department := range departments {
		departmentsByID[department.Id] = department
	}
	departmentSubjects := make(map[string]struct{})
	for _, membership := range memberships {
		chain := make([]int, 0)
		seen := make(map[int]struct{})
		id := membership.DepartmentId
		valid := true
		for id > 0 {
			if _, exists := seen[id]; exists {
				valid = false
				break
			}
			seen[id] = struct{}{}
			department, exists := departmentsByID[id]
			if !exists || department.TenantId != membership.TenantId || department.Status != constant.DepartmentStatusEnabled || department.DeletedAt != 0 {
				valid = false
				break
			}
			chain = append(chain, id)
			if department.ParentId == nil {
				break
			}
			id = *department.ParentId
		}
		if valid {
			for _, departmentID := range chain {
				departmentSubjects[strconv.Itoa(departmentID)] = struct{}{}
			}
		}
	}
	for group := range groups {
		scope, exists := scopes[group]
		if !exists || scope.Mode == "global" || slices.Contains(scope.UserIDs, userSubject) {
			continue
		}
		matched := slices.ContainsFunc(scope.DepartmentIDs, func(id string) bool {
			_, exists := departmentSubjects[id]
			return exists
		})
		if !matched {
			delete(groups, group)
		}
	}
	return groups, nil
}
