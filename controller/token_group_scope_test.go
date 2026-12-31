package controller

import (
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokenGroupSelectionScopeDatabaseMatrix(t *testing.T) {
	for _, database := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(database.kind, func(t *testing.T) {
			if database.env != "" && os.Getenv(database.env) == "" {
				t.Skip(database.env + " is not configured")
			}
			previousGroups := setting.UserUsableGroups2JSONString()
			previousScopes := setting.UserUsableGroupScopesJSONString()
			previousAuto := setting.AutoGroups2JsonString()
			previousRatios := ratio_setting.GroupRatio2JSONString()
			previousMax := setting.GetMaxTokenAutoGroups()
			t.Cleanup(func() {
				require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(previousGroups))
				require.NoError(t, setting.UpdateUserUsableGroupScopes(previousScopes))
				require.NoError(t, setting.UpdateAutoGroupsByJsonString(previousAuto))
				require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousRatios))
				require.NoError(t, setting.UpdateMaxTokenAutoGroups(fmt.Sprint(previousMax)))
			})
			db := modelManagementDB(t, database.kind, os.Getenv(database.env))
			require.NoError(t, db.AutoMigrate(&model.Token{}, &model.SystemTask{}, &entmodel.Department{}, &entmodel.UserDepartment{}))
			users := []model.User{
				{Id: 8101, Username: "scope-owner", AffCode: "scope-owner", Group: "default", Status: common.UserStatusEnabled},
				{Id: 8102, Username: "scope-other", AffCode: "scope-other", Group: "default", Status: common.UserStatusEnabled},
				{Id: 8103, Username: "scope-disabled", AffCode: "scope-disabled", Group: "default", Status: common.UserStatusDisabled},
			}
			require.NoError(t, db.Create(&users).Error)
			parentID := 8201
			departments := []entmodel.Department{
				{Id: parentID, Name: "Scope parent", Status: constant.DepartmentStatusEnabled},
				{Id: 8202, Name: "Scope child", ParentId: &parentID, Status: constant.DepartmentStatusEnabled},
				{Id: 8203, Name: "Scope disabled", Status: constant.DepartmentStatusDisabled},
				{Id: 8204, Name: "Scope deleted", Status: constant.DepartmentStatusEnabled, DeletedAt: 1},
			}
			require.NoError(t, db.Create(&departments).Error)
			require.NoError(t, db.Create(&entmodel.UserDepartment{UserId: 8101, DepartmentId: 8202, Status: constant.EnterpriseMembershipStatusActive}).Error)
			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP","direct":"Direct","hidden":"Hidden","public":"Public","auto":"Auto"}`))
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1,"direct":1,"hidden":1,"public":1}`))
			require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["hidden","vip","public"]`))
			require.NoError(t, setting.UpdateMaxTokenAutoGroups("5"))
			const scopeJSON = `{"default":{"mode":"targeted","user_ids":["8102"],"department_ids":[]},"vip":{"mode":"targeted","user_ids":[],"department_ids":["8201"]},"direct":{"mode":"targeted","user_ids":["08101"],"department_ids":[]},"hidden":{"mode":"targeted","user_ids":["8102"],"department_ids":[]}}`
			var optionResponse tokenAPIResponse
			modelManagementRequest(t, UpdateOption, http.MethodPut, "/api/option/", OptionUpdateRequest{Key: setting.UserUsableGroupScopesKey, Value: scopeJSON}, &optionResponse)
			require.True(t, optionResponse.Success, optionResponse.Message)
			var saved model.Option
			require.NoError(t, db.Where(&model.Option{Key: setting.UserUsableGroupScopesKey}).First(&saved).Error)
			assert.Contains(t, saved.Value, `"user_ids":["8101"]`)
			for range 2 {
				require.NoError(t, setting.UpdateUserUsableGroupScopes("{}"))
				require.NoError(t, model.LoadOptionsFromDatabase())
				assert.Equal(t, []string{"8101"}, setting.GetUserUsableGroupScopes()["direct"].UserIDs)
			}
			for _, invalid := range []string{
				`null`, `[]`, `{"vip":{"mode":"invalid"}}`,
				`{"vip":{"mode":"targeted","user_ids":[],"department_ids":[]}}`,
				`{"vip":{"mode":"global","user_ids":["8101"]}}`,
				`{"vip":{"mode":"targeted","user_ids":["8101","08101"]}}`,
				`{"vip":{"mode":"targeted","user_ids":["-1"]}}`,
				`{"vip":{"mode":"targeted","user_ids":["999999"]}}`,
				`{"vip":{"mode":"targeted","user_ids":["8103"]}}`,
				`{"vip":{"mode":"targeted","department_ids":["8203"]}}`,
				`{"vip":{"mode":"targeted","department_ids":["8204"]}}`,
			} {
				assert.Error(t, model.UpdateOption(setting.UserUsableGroupScopesKey, invalid), invalid)
				assert.Equal(t, "targeted", setting.GetUserUsableGroupScopes()["vip"].Mode)
			}
			var preserved model.Option
			require.NoError(t, db.Where(&model.Option{Key: setting.UserUsableGroupScopesKey}).First(&preserved).Error)
			assert.Equal(t, saved.Value, preserved.Value, "invalid scope saves must preserve persisted settings")

			groupsCtx, groupsRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodGet, "/api/token/groups", nil, 8101)
			GetTokenGroups(groupsCtx)
			groupsResponse := decodeAPIResponse(t, groupsRecorder)
			require.True(t, groupsResponse.Success, groupsResponse.Message)
			var groups map[string]any
			require.NoError(t, common.Unmarshal(groupsResponse.Data, &groups))
			assert.ElementsMatch(t, []string{"auto", "vip", "direct", "public"}, slices.Collect(maps.Keys(groups)))
			autoCtx, autoRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodGet, "/api/token/auto-groups", nil, 8101)
			GetTokenAutoGroups(autoCtx)
			var autoResponse struct {
				Success bool
				Data    struct {
					Groups []string `json:"groups"`
				}
			}
			require.NoError(t, common.Unmarshal(autoRecorder.Body.Bytes(), &autoResponse))
			assert.Equal(t, []string{"hidden", "vip", "public"}, autoResponse.Data.Groups)
			assert.Contains(t, service.GetUserUsableGroups("default"), "hidden", "runtime groups must ignore selection scopes")
			assert.Equal(t, []string{"hidden", "vip", "public"}, service.GetUserAutoGroup("default"))

			for _, tc := range []struct {
				name, group string
				allowed     bool
			}{
				{"direct-user", "direct", true}, {"descendant-department", "vip", true}, {"all-users", "public", true},
				{"unauthorized-group", "hidden", false}, {"implicit-user-group", "", false},
			} {
				body := baseAutoTokenRequest(tc.name)
				body["group"] = tc.group
				ctx, recorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", body, 8101)
				AddToken(ctx)
				response := decodeAPIResponse(t, recorder)
				assert.Equal(t, tc.allowed, response.Success, response.Message)
			}
			autoBody := baseAutoTokenRequest("scope-auto")
			createCtx, createRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", autoBody, 8101)
			AddToken(createCtx)
			require.True(t, decodeAPIResponse(t, createRecorder).Success, createRecorder.Body.String())
			var automatic model.Token
			require.NoError(t, db.Where("name = ?", "scope-auto").First(&automatic).Error)
			assert.Empty(t, automatic.AutoGroups, "authorized auto groups retain global inheritance regardless of candidate scopes")

			legacy := model.Token{UserId: 8101, Name: "legacy", Key: "scopelegacykey", Group: "hidden", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}
			require.NoError(t, db.Create(&legacy).Error)
			edit := baseAutoTokenRequest("renamed legacy")
			edit["id"], edit["group"] = legacy.Id, "hidden"
			editCtx, editRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", edit, 8101)
			UpdateToken(editCtx)
			assert.False(t, decodeAPIResponse(t, editRecorder).Success, editRecorder.Body.String())
			delete(edit, "group")
			omittedCtx, omittedRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", edit, 8101)
			UpdateToken(omittedCtx)
			assert.False(t, decodeAPIResponse(t, omittedRecorder).Success, "omitted groups must validate the stored group")
			statusCtx, statusRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/?status_only=true", map[string]any{"id": legacy.Id, "status": common.TokenStatusDisabled, "group": "public"}, 8101)
			UpdateToken(statusCtx)
			assert.False(t, decodeAPIResponse(t, statusRecorder).Success, "status-only updates must validate the stored group")
			edit["id"], edit["group"] = automatic.Id, "hidden"
			denyCtx, denyRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", edit, 8101)
			UpdateToken(denyCtx)
			assert.False(t, decodeAPIResponse(t, denyRecorder).Success)
			edit["id"], edit["group"] = legacy.Id, "public"
			foreignCtx, foreignRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", edit, 8102)
			UpdateToken(foreignCtx)
			assert.False(t, decodeAPIResponse(t, foreignRecorder).Success)

			legacyAuto := model.Token{UserId: 8101, Name: "legacy-auto", Key: "scopelegacyautokey", Group: "auto", AutoGroups: `["hidden","public"]`, Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}
			require.NoError(t, db.Create(&legacyAuto).Error)
			omittedAuto := baseAutoTokenRequest("omitted auto candidates")
			omittedAuto["id"] = legacyAuto.Id
			omittedAutoCtx, omittedAutoRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", omittedAuto, 8101)
			UpdateToken(omittedAutoCtx)
			assert.True(t, decodeAPIResponse(t, omittedAutoRecorder).Success, "candidate scopes must not restrict authorized auto groups")
			autoStatusCtx, autoStatusRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/?status_only=true", map[string]any{"id": legacyAuto.Id, "status": common.TokenStatusDisabled}, 8101)
			UpdateToken(autoStatusCtx)
			assert.True(t, decodeAPIResponse(t, autoStatusRecorder).Success)
			for _, tc := range []struct {
				name    string
				groups  []string
				allowed bool
			}{
				{"keep exact", []string{"hidden", "public"}, true},
				{"reorder old", []string{"public", "hidden"}, true},
				{"keep scoped fixed group", []string{"hidden"}, true},
				{"add scoped fixed group", []string{"hidden", "default"}, true},
				{"remove scoped fixed group", []string{"public"}, true},
			} {
				request := baseAutoTokenRequest(tc.name)
				request["id"], request["auto_groups"] = legacyAuto.Id, tc.groups
				ctx, recorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", request, 8101)
				UpdateToken(ctx)
				assert.Equal(t, tc.allowed, decodeAPIResponse(t, recorder).Success, recorder.Body.String())
			}
			request := baseAutoTokenRequest("reset inherited")
			request["id"], request["auto_groups"] = legacyAuto.Id, []string{}
			resetCtx, resetRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", request, 8101)
			UpdateToken(resetCtx)
			require.True(t, decodeAPIResponse(t, resetRecorder).Success, resetRecorder.Body.String())
			require.NoError(t, db.First(&legacyAuto, legacyAuto.Id).Error)
			assert.Empty(t, legacyAuto.AutoGroups)
			allowedEdit := baseAutoTokenRequest("allowed name change")
			allowedEdit["id"] = automatic.Id
			allowedCtx, allowedRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", allowedEdit, 8101)
			UpdateToken(allowedCtx)
			assert.True(t, decodeAPIResponse(t, allowedRecorder).Success, allowedRecorder.Body.String())
			customCreate := baseAutoTokenRequest("scoped fixed group as auto candidate")
			customCreate["auto_groups"] = []string{"hidden"}
			customCtx, customRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", customCreate, 8101)
			AddToken(customCtx)
			assert.True(t, decodeAPIResponse(t, customRecorder).Success)

			relayCtx, relayRecorder := newAuthenticatedContext(t, http.MethodPost, "/v1/chat/completions", nil, 0)
			relayCtx.Request.Header.Set("Authorization", "Bearer "+legacy.Key)
			relayCtx.Request.Header.Set("Accept-Language", "en")
			middleware.TokenAuth()(relayCtx)
			assert.False(t, relayCtx.IsAborted(), relayRecorder.Body.String())
			assert.Equal(t, "hidden", common.GetContextKeyString(relayCtx, constant.ContextKeyUsingGroup))
			assert.True(t, service.IsUserSelectableGroup("default", "hidden"))

			require.NoError(t, setting.UpdateMaxTokenAutoGroups("1"))
			limitCtx, limitRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", baseAutoTokenRequest("inherited order exceeds custom limit"), 8101)
			AddToken(limitCtx)
			assert.True(t, decodeAPIResponse(t, limitRecorder).Success, limitRecorder.Body.String())
			customCreate["auto_groups"] = []string{"hidden", "public"}
			customLimitCtx, customLimitRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", customCreate, 8101)
			AddToken(customLimitCtx)
			assert.False(t, decodeAPIResponse(t, customLimitRecorder).Success, "custom auto group limits still apply")
			require.NoError(t, setting.UpdateMaxTokenAutoGroups("5"))
			require.NoError(t, setting.UpdateAutoGroupsByJsonString(`[]`))
			emptyCtx, emptyRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", baseAutoTokenRequest("empty inherited auto order"), 8101)
			AddToken(emptyCtx)
			assert.True(t, decodeAPIResponse(t, emptyRecorder).Success, emptyRecorder.Body.String())

			scopes := setting.GetUserUsableGroupScopes()
			scopes["auto"] = setting.UserUsableGroupScope{Mode: "targeted", UserIDs: []string{"8102"}, DepartmentIDs: []string{}}
			encodedScopes, err := common.Marshal(scopes)
			require.NoError(t, err)
			require.NoError(t, model.UpdateOption(setting.UserUsableGroupScopesKey, string(encodedScopes)))
			revokedCtx, revokedRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", baseAutoTokenRequest("revoked auto"), 8101)
			AddToken(revokedCtx)
			assert.False(t, decodeAPIResponse(t, revokedRecorder).Success)
			for _, path := range []string{"response update", "status update"} {
				body := baseAutoTokenRequest("revoked auto edit")
				body["id"], body["status"] = automatic.Id, common.TokenStatusDisabled
				target := "/api/token/"
				if path == "status update" {
					target += "?status_only=true"
				}
				ctx, recorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, target, body, 8101)
				UpdateToken(ctx)
				assert.False(t, decodeAPIResponse(t, recorder).Success, "auto itself must remain authorized")
			}
			require.NoError(t, db.Model(&entmodel.Department{}).Where("id = ?", parentID).Update("status", constant.DepartmentStatusDisabled).Error)
			selectable, err := service.GetTokenSelectableGroups(8101, "default")
			require.NoError(t, err)
			assert.NotContains(t, selectable, "vip", "disabled ancestors must invalidate department targeting")
			assert.Contains(t, selectable, "direct")
			require.NoError(t, db.Model(&entmodel.Department{}).Where("id = ?", parentID).Update("status", constant.DepartmentStatusEnabled).Error)
			require.NoError(t, db.Model(&entmodel.UserDepartment{}).Where("user_id = ?", 8101).Update("status", constant.EnterpriseMembershipStatusInactive).Error)
			selectable, err = service.GetTokenSelectableGroups(8101, "default")
			require.NoError(t, err)
			assert.NotContains(t, selectable, "vip", "inactive memberships must not authorize group selection")
			require.NoError(t, db.Model(&entmodel.UserDepartment{}).Where("user_id = ?", 8101).Update("status", constant.EnterpriseMembershipStatusActive).Error)
			require.NoError(t, db.Model(&entmodel.Department{}).Where("id = ?", 8202).Update("tenant_id", 1).Error)
			selectable, err = service.GetTokenSelectableGroups(8101, "default")
			require.NoError(t, err)
			assert.NotContains(t, selectable, "vip", "memberships must not cross tenants")
			require.NoError(t, db.Model(&entmodel.Department{}).Where("id = ?", 8202).Update("tenant_id", 0).Error)
			require.NoError(t, db.Model(&entmodel.Department{}).Where("id = ?", parentID).Update("parent_id", 8202).Error)
			selectable, err = service.GetTokenSelectableGroups(8101, "default")
			require.NoError(t, err)
			assert.NotContains(t, selectable, "vip", "cyclic department trees must fail closed")
		})
	}
}
