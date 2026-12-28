package setting

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
)

const UserUsableGroupScopesKey = "UserUsableGroupScopes"

type UserUsableGroupScope struct {
	Mode          string   `json:"mode"`
	UserIDs       []string `json:"user_ids"`
	DepartmentIDs []string `json:"department_ids"`
}

var userUsableGroupScopes = map[string]UserUsableGroupScope{}
var userUsableGroupScopesMutex sync.RWMutex

func NormalizeUserUsableGroupScopes(value string) (map[string]UserUsableGroupScope, string, error) {
	var scopes map[string]UserUsableGroupScope
	if err := common.UnmarshalJsonStr(value, &scopes); err != nil || scopes == nil {
		return nil, "", common.NewMessage("Invalid group selection scope")
	}
	for group, scope := range scopes {
		if strings.TrimSpace(group) == "" || strings.TrimSpace(group) != group {
			return nil, "", common.NewMessage("Invalid group selection scope")
		}
		if scope.Mode != "global" && scope.Mode != "targeted" {
			return nil, "", common.NewMessage("Invalid group selection scope")
		}
		for _, ids := range []*[]string{&scope.UserIDs, &scope.DepartmentIDs} {
			seen := make(map[string]struct{}, len(*ids))
			for i, rawID := range *ids {
				id, err := strconv.Atoi(strings.TrimSpace(rawID))
				if err != nil || id <= 0 {
					return nil, "", common.NewMessage("Invalid group selection scope")
				}
				canonicalID := strconv.Itoa(id)
				if _, exists := seen[canonicalID]; exists {
					return nil, "", common.NewMessage("Invalid group selection scope")
				}
				seen[canonicalID] = struct{}{}
				(*ids)[i] = canonicalID
			}
			slices.Sort(*ids)
			if *ids == nil {
				*ids = []string{}
			}
		}
		count := len(scope.UserIDs) + len(scope.DepartmentIDs)
		if scope.Mode == "global" && count != 0 || scope.Mode == "targeted" && count == 0 {
			return nil, "", common.NewMessage("Invalid group selection scope")
		}
		scopes[group] = scope
	}
	encoded, err := common.Marshal(scopes)
	if err != nil {
		return nil, "", err
	}
	return scopes, string(encoded), nil
}

func GetUserUsableGroupScopes() map[string]UserUsableGroupScope {
	userUsableGroupScopesMutex.RLock()
	defer userUsableGroupScopesMutex.RUnlock()
	result := maps.Clone(userUsableGroupScopes)
	for group, scope := range result {
		scope.UserIDs = slices.Clone(scope.UserIDs)
		scope.DepartmentIDs = slices.Clone(scope.DepartmentIDs)
		result[group] = scope
	}
	return result
}

func UserUsableGroupScopesJSONString() string {
	encoded, _ := common.Marshal(GetUserUsableGroupScopes())
	return string(encoded)
}

func UpdateUserUsableGroupScopes(value string) error {
	scopes, _, err := NormalizeUserUsableGroupScopes(value)
	if err != nil {
		return err
	}
	userUsableGroupScopesMutex.Lock()
	defer userUsableGroupScopesMutex.Unlock()
	userUsableGroupScopes = scopes
	return nil
}
