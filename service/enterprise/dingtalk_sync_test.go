package enterprise_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	controllerenterprise "github.com/QuantumNous/new-api/controller/enterprise"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/QuantumNous/new-api/service"
	entservice "github.com/QuantumNous/new-api/service/enterprise"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type fakeDingTalkSyncClient struct {
	departmentsByParent  map[int64][]entservice.DingTalkDepartmentInfo
	departmentListErrors map[int64]error
	usersByDepartment    map[int64][]entservice.DingTalkDepartmentUserInfo
	userListErrors       map[int64]error
	usersById            map[string]entservice.DingTalkDepartmentUserInfo
	userGetErrors        map[string]error
}

func (f fakeDingTalkSyncClient) GetAccessToken(context.Context, string, string) (string, error) {
	return "app-token", nil
}

func (f fakeDingTalkSyncClient) ListSubDepartments(_ context.Context, _ string, departmentId int64) ([]entservice.DingTalkDepartmentInfo, error) {
	if err := f.departmentListErrors[departmentId]; err != nil {
		return nil, err
	}
	return f.departmentsByParent[departmentId], nil
}

func (f fakeDingTalkSyncClient) ListDepartmentUsers(_ context.Context, _ string, departmentId int64) ([]entservice.DingTalkDepartmentUserInfo, error) {
	if err := f.userListErrors[departmentId]; err != nil {
		return nil, err
	}
	return f.usersByDepartment[departmentId], nil
}

func (f fakeDingTalkSyncClient) GetUserById(_ context.Context, _ string, userId string) (entservice.DingTalkDepartmentUserInfo, error) {
	if err := f.userGetErrors[userId]; err != nil {
		return entservice.DingTalkDepartmentUserInfo{}, err
	}
	if user, ok := f.usersById[userId]; ok {
		return user, nil
	}
	return entservice.DingTalkDepartmentUserInfo{}, errors.New("unexpected employee verification")
}

func TestDingTalkSyncFullSyncCreatesTreeUsersMembershipsAndIsIdempotent(t *testing.T) {
	leader := true
	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{
		departmentsByParent: map[int64][]entservice.DingTalkDepartmentInfo{
			1:  {{DeptId: 10, Name: "Engineering"}},
			10: {{DeptId: 11, Name: "Platform"}},
			11: {},
		},
		usersByDepartment: map[int64][]entservice.DingTalkDepartmentUserInfo{
			10: {{UserId: "staff-1", UnionId: "union-1", Name: "Alice", Email: "alice@example.com", LeaderInDept: &leader}},
			11: {{UserId: "staff-1", UnionId: "union-1", Name: "Alice", Email: "alice@example.com"}},
		},
	})

	first, err := svc.StartFullSync(context.Background(), entservice.DingTalkSyncStartInput{ActorId: 900, RunInline: true})
	require.NoError(t, err)
	require.Equal(t, constant.DingTalkSyncTaskStatusSucceeded, first.Status)
	require.Equal(t, 2, first.DepartmentsCreated)
	require.Equal(t, 1, first.UsersCreated)
	require.Equal(t, 2, first.MembershipsCreated)

	second, err := svc.StartFullSync(context.Background(), entservice.DingTalkSyncStartInput{ActorId: 900, RunInline: true})
	require.NoError(t, err)
	require.Equal(t, constant.DingTalkSyncTaskStatusSucceeded, second.Status)
	require.Equal(t, 0, second.DepartmentsCreated)
	require.Equal(t, 0, second.UsersCreated)
	assert.Zero(t, second.UsersUpdated, "refreshing identical identities is not a user update")
	require.Equal(t, 0, second.MembershipsCreated)
	require.Greater(t, second.SkippedCount, 0)
	assert.Contains(t, first.ObjectSummary, entservice.DingTalkSyncObjectSummary{ObjectType: "owner", Created: 1})
	assert.Contains(t, second.ObjectSummary, entservice.DingTalkSyncObjectSummary{ObjectType: "owner", Unchanged: 1})
	assert.Contains(t, second.ObjectSummary, entservice.DingTalkSyncObjectSummary{ObjectType: "user", Unchanged: 2})

	var departmentCount int64
	require.NoError(t, db.Model(&entmodel.Department{}).Where("source_type = ?", constant.DepartmentSourceTypeDingTalk).Count(&departmentCount).Error)
	require.Equal(t, int64(2), departmentCount)
	var userCount int64
	require.NoError(t, db.Model(&model.User{}).Count(&userCount).Error)
	require.Equal(t, int64(1), userCount)
	var syncedUser model.User
	require.NoError(t, db.First(&syncedUser).Error)
	require.Equal(t, "alice", syncedUser.Username)
	require.NotContains(t, syncedUser.Username, "dt_")
	var membershipCount int64
	require.NoError(t, db.Model(&entmodel.UserDepartment{}).Where("external_source = ?", constant.EnterpriseExternalSourceDingTalk).Count(&membershipCount).Error)
	require.Equal(t, int64(2), membershipCount)
	var ownerCount int64
	require.NoError(t, db.Model(&entmodel.DepartmentRole{}).Where("source = ? AND effect = ?", constant.EnterpriseDepartmentRoleSourceDingTalkOwner, constant.EnterpriseDepartmentRoleEffectAllow).Count(&ownerCount).Error)
	require.Equal(t, int64(1), ownerCount)
	require.NoError(t, db.Model(&entmodel.DepartmentRole{}).Where("source = ?", constant.EnterpriseDepartmentRoleSourceDingTalkOwner).Update("status", constant.EnterpriseDepartmentRoleStatusInactive).Error)
	third, err := svc.StartFullSync(t.Context(), entservice.DingTalkSyncStartInput{RunInline: true})
	require.NoError(t, err)
	assert.Contains(t, third.ObjectSummary, entservice.DingTalkSyncObjectSummary{ObjectType: "owner", Updated: 1})
}

func TestDingTalkSyncResultDetails(t *testing.T) {
	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{})
	router := gin.New()
	router.GET("/sync/tasks/latest", controllerenterprise.GetLatestDingTalkSyncTask)
	router.GET("/sync/tasks/:id", controllerenterprise.GetDingTalkSyncTask)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/sync/tasks/latest", nil))
	var payload struct {
		Success bool                             `json:"success"`
		Data    *entservice.DingTalkSyncTaskItem `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
	assert.True(t, payload.Success)
	assert.Nil(t, payload.Data, "no previous task is a successful empty result")

	departments := []entmodel.Department{
		{TenantId: 0, Name: "Engineering", SourceType: constant.DepartmentSourceTypeDingTalk, ExternalId: "10"},
		{TenantId: 1, Name: "Other company", SourceType: constant.DepartmentSourceTypeDingTalk, ExternalId: "10"},
	}
	require.NoError(t, db.Create(&departments).Error)
	users := []model.User{
		{Username: "alice", DisplayName: "Alice", AffCode: "alice"},
		{Username: "other", DisplayName: "Other user", AffCode: "other"},
		{Username: "oauth-only", DisplayName: "Unrelated OAuth user", AffCode: "oauth"},
	}
	require.NoError(t, db.Create(&users).Error)
	identities := []entmodel.DingTalkIdentity{
		{TenantId: 0, IdentityKey: "user:staff", ExternalUserId: "staff", UserId: users[0].Id},
		{TenantId: 1, IdentityKey: "user:staff", ExternalUserId: "staff", UserId: users[1].Id},
		{TenantId: 0, IdentityKey: "open:unrelated", UserId: users[2].Id},
	}
	require.NoError(t, db.Create(&identities).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkSyncConflict{TenantId: 0, ExternalUserId: "pending", Name: "Pending employee", ConflictType: "email"}).Error)
	old := entmodel.DingTalkSyncTask{TenantId: 0, Status: "succeeded"}
	latest := entmodel.DingTalkSyncTask{TenantId: 0, Status: "failed", FailedCount: 2, TriggerSource: "scheduled"}
	other := entmodel.DingTalkSyncTask{TenantId: 1, Status: "succeeded"}
	require.NoError(t, db.Create(&old).Error)
	require.NoError(t, db.Create(&latest).Error)
	require.NoError(t, db.Create(&other).Error)
	logs := []entmodel.DingTalkSyncLog{
		{TaskId: latest.Id, ObjectType: "department", ObjectExternalId: "10", Action: "skipped", Status: "skipped", Message: "department_unchanged"},
		{TaskId: latest.Id, ObjectType: "user", ObjectExternalId: "staff", Action: "skipped", Status: "skipped", Message: "user_identity_unchanged"},
		{TaskId: latest.Id, ObjectType: "membership", ObjectExternalId: "staff", Action: "updated", Status: "success", Message: "membership_updated"},
		{TaskId: latest.Id, ObjectType: "user", ObjectExternalId: "10", Action: "failed", Status: "failed", Message: "department_users_failed"},
		{TaskId: latest.Id, ObjectType: "conflict", ObjectExternalId: "pending", Action: "conflict_pending", Status: "warning", Message: "user_conflict_pending"},
		{TaskId: latest.Id, ObjectType: "owner", ObjectExternalId: "staff", Action: "created", Status: "success", Message: "owner_fact_created"},
		{TaskId: latest.Id, ObjectType: "sync", Action: "failed", Status: "failed", Message: "sync_failed"},
		{TaskId: other.Id, TenantId: 1, ObjectType: "department", ObjectExternalId: "10", Action: "created", Status: "success", Message: "department_created"},
	}
	require.NoError(t, db.Create(&logs).Error)

	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/sync/tasks/latest", nil))
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	require.NotNil(t, payload.Data)
	assert.Equal(t, latest.Id, payload.Data.Id)
	assert.ElementsMatch(t, []entservice.DingTalkSyncObjectSummary{
		{ObjectType: "department", Unchanged: 1}, {ObjectType: "user", Unchanged: 1, Failed: 1},
		{ObjectType: "membership", Updated: 1}, {ObjectType: "owner", Created: 1},
		{ObjectType: "conflict", Skipped: 1}, {ObjectType: "sync", Failed: 1},
	}, payload.Data.ObjectSummary)
	otherResult, err := svc.GetLatestTask(t.Context(), 1)
	require.NoError(t, err)
	require.NotNil(t, otherResult)
	assert.Equal(t, other.Id, otherResult.Id)
	assert.Contains(t, otherResult.ObjectSummary, entservice.DingTalkSyncObjectSummary{ObjectType: "department", Created: 1})
	empty, err := svc.GetLatestTask(t.Context(), 2)
	require.NoError(t, err)
	assert.Nil(t, empty)
	oldResult, err := svc.GetTask(t.Context(), old.Id)
	require.NoError(t, err)
	assert.Contains(t, oldResult.ObjectSummary, entservice.DingTalkSyncObjectSummary{ObjectType: "department"})

	tenantId := 0
	page, err := svc.ListLogs(t.Context(), entservice.DingTalkSyncLogQuery{TenantId: &tenantId, TaskId: &latest.Id, PageSize: 3})
	require.NoError(t, err)
	assert.Equal(t, 7, page.Total)
	require.Len(t, page.Items, 3)
	assert.Equal(t, "", page.Items[0].ObjectName)
	assert.Equal(t, "Alice", page.Items[1].ObjectName)
	assert.Equal(t, "Pending employee", page.Items[2].ObjectName)
	page, err = svc.ListLogs(t.Context(), entservice.DingTalkSyncLogQuery{TenantId: &tenantId, TaskId: &latest.Id, Page: 2, PageSize: 3})
	require.NoError(t, err)
	require.Len(t, page.Items, 3)
	assert.Equal(t, "Engineering", page.Items[0].ObjectName, "a department user-list error names the department")
	assert.Equal(t, "Alice", page.Items[1].ObjectName)
	assert.Equal(t, "Alice", page.Items[2].ObjectName)
	failed, err := svc.ListLogs(t.Context(), entservice.DingTalkSyncLogQuery{TenantId: &tenantId, TaskId: &latest.Id, Status: "failed"})
	require.NoError(t, err)
	assert.Equal(t, 2, failed.Total)
	for _, item := range failed.Items {
		assert.Equal(t, latest.Id, item.TaskId)
		assert.Equal(t, "failed", item.Status)
	}
	collidingUsers := []model.User{
		{Username: "old-company-user", DisplayName: "Old company user", AffCode: "oldco"},
		{Username: "new-company-user", DisplayName: "New company user", AffCode: "newco"},
	}
	require.NoError(t, db.Create(&collidingUsers).Error)
	collidingIdentities := []entmodel.DingTalkIdentity{
		{TenantId: 0, CorpId: "old-corp", IdentityKey: "union:old", ExternalUserId: "reused", UserId: collidingUsers[0].Id},
		{TenantId: 0, CorpId: "new-corp", IdentityKey: "union:new", ExternalUserId: "reused", UserId: collidingUsers[1].Id},
	}
	require.NoError(t, db.Create(&collidingIdentities).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkSyncConflict{TenantId: 0, ExternalUserId: "reused", Name: "Ambiguous conflict name", ConflictType: "email"}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkSyncLog{TaskId: old.Id, ObjectType: "user", ObjectExternalId: "reused", Action: "updated", Status: "success", Message: "user_identity_updated"}).Error)
	ambiguous, err := svc.ListLogs(t.Context(), entservice.DingTalkSyncLogQuery{TenantId: &tenantId, TaskId: &old.Id})
	require.NoError(t, err)
	require.Len(t, ambiguous.Items, 1)
	assert.Empty(t, ambiguous.Items[0].ObjectName, "an external ID reused across companies must not name an arbitrary user or fall back to an ambiguous conflict")
}

func TestDingTalkSyncIdentityRefresh(t *testing.T) {
	client := fakeDingTalkSyncClient{
		departmentsByParent: map[int64][]entservice.DingTalkDepartmentInfo{1: {{DeptId: 10, Name: "Engineering"}}},
		usersByDepartment:   map[int64][]entservice.DingTalkDepartmentUserInfo{10: {{UserId: "staff", UnionId: "union", Name: "Alice", Email: "alice@example.com", Mobile: "13800000000"}}},
	}
	t.Run("only real identity differences count as updates", func(t *testing.T) {
		svc, db := newDingTalkSyncTestService(t, client)
		_, err := svc.StartFullSync(t.Context(), entservice.DingTalkSyncStartInput{RunInline: true})
		require.NoError(t, err)
		var before model.User
		require.NoError(t, db.First(&before).Error)
		task, err := svc.StartFullSync(t.Context(), entservice.DingTalkSyncStartInput{RunInline: true})
		require.NoError(t, err)
		assert.Zero(t, task.UsersUpdated)
		assert.Contains(t, task.ObjectSummary, entservice.DingTalkSyncObjectSummary{ObjectType: "user", Unchanged: 1})
		client.usersByDepartment[10][0].Mobile = "13900000000"
		task, err = svc.StartFullSync(t.Context(), entservice.DingTalkSyncStartInput{RunInline: true})
		require.NoError(t, err)
		assert.Equal(t, 1, task.UsersUpdated)
		assert.Contains(t, task.ObjectSummary, entservice.DingTalkSyncObjectSummary{ObjectType: "user", Updated: 1})
		var identity entmodel.DingTalkIdentity
		require.NoError(t, db.First(&identity).Error)
		assert.Equal(t, "13900000000", identity.Mobile)
		assert.Equal(t, before.Id, identity.UserId)
		var after model.User
		require.NoError(t, db.First(&after, before.Id).Error)
		assert.Equal(t, before, after, "identity refresh must not modify local credentials, role, status or profile")
	})
	for _, operation := range []string{"create", "update", "lookup"} {
		t.Run(operation+" failure cannot report success or leave a partial binding", func(t *testing.T) {
			failureClient := client
			failureClient.usersByDepartment = map[int64][]entservice.DingTalkDepartmentUserInfo{10: {{UserId: "staff", UnionId: "union", Name: "Alice", Email: "alice@example.com", Mobile: "13800000000"}}}
			svc, db := newDingTalkSyncTestService(t, failureClient)
			if operation != "create" {
				_, err := svc.StartFullSync(t.Context(), entservice.DingTalkSyncStartInput{RunInline: true})
				require.NoError(t, err)
				failureClient.usersByDepartment[10][0].Mobile = "13700000000"
			}
			callback := func(tx *gorm.DB) {
				if tx.Statement.Schema != nil && tx.Statement.Schema.Table == (entmodel.DingTalkIdentity{}).TableName() {
					tx.AddError(errors.New("database write denied with secret details"))
				}
			}
			switch operation {
			case "create":
				require.NoError(t, db.Callback().Create().Before("gorm:create").Register("test:identity_failure", callback))
			case "update":
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register("test:identity_failure", callback))
			case "lookup":
				require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:identity_failure", callback))
			}
			task, err := svc.StartFullSync(t.Context(), entservice.DingTalkSyncStartInput{RunInline: true})
			require.NoError(t, err)
			require.NoError(t, db.Callback().Create().Remove("test:identity_failure"))
			require.NoError(t, db.Callback().Update().Remove("test:identity_failure"))
			require.NoError(t, db.Callback().Query().Remove("test:identity_failure"))
			assert.Equal(t, "failed", task.Status)
			assert.Equal(t, 1, task.FailedCount)
			assert.Zero(t, task.UsersCreated)
			assert.Zero(t, task.UsersUpdated)
			assert.Contains(t, task.ObjectSummary, entservice.DingTalkSyncObjectSummary{ObjectType: "user", Failed: 1})
			assert.NotContains(t, task.ErrorSummary, "secret")
			logs, err := svc.ListLogs(t.Context(), entservice.DingTalkSyncLogQuery{TaskId: &task.Id, ObjectType: "user"})
			require.NoError(t, err)
			require.Len(t, logs.Items, 1)
			assert.Equal(t, "failed", logs.Items[0].Status)
			assert.NotContains(t, logs.Items[0].Message, "secret")
			if operation == "create" {
				var users, identities, memberships int64
				require.NoError(t, db.Model(&model.User{}).Count(&users).Error)
				require.NoError(t, db.Model(&entmodel.DingTalkIdentity{}).Count(&identities).Error)
				require.NoError(t, db.Model(&entmodel.UserDepartment{}).Count(&memberships).Error)
				assert.Zero(t, users)
				assert.Zero(t, identities)
				assert.Zero(t, memberships)
			}
		})
	}
	for _, reassigned := range []bool{false, true} {
		t.Run(fmt.Sprintf("concurrent refresh reassigned=%t", reassigned), func(t *testing.T) {
			raceClient := client
			raceClient.usersByDepartment = map[int64][]entservice.DingTalkDepartmentUserInfo{10: {{UserId: "staff", UnionId: "union", Name: "Alice", Email: "alice@example.com", Mobile: "13800000000"}}}
			svc, db := newDingTalkSyncTestService(t, raceClient)
			_, err := svc.StartFullSync(t.Context(), entservice.DingTalkSyncStartInput{RunInline: true})
			require.NoError(t, err)
			var original entmodel.DingTalkIdentity
			require.NoError(t, db.First(&original).Error)
			other := model.User{Username: "different-user", DisplayName: "Different user", AffCode: "diff"}
			require.NoError(t, db.Create(&other).Error)
			raceClient.usersByDepartment[10][0].Mobile = "13600000000"
			fixedTime := time.Unix(1800000000, 0)
			frozenDB := db.Session(&gorm.Session{NowFunc: func() time.Time { return fixedTime }})
			svc = entservice.NewDingTalkSyncService(frozenDB, raceClient)
			interleaving, interleaved := false, false
			var affectedRows int64 = -1
			require.NoError(t, db.Callback().Update().Before("gorm:update").Register("test:concurrent_identity_refresh", func(tx *gorm.DB) {
				if interleaving || interleaved || tx.Statement.Schema == nil || tx.Statement.Schema.Table != (entmodel.DingTalkIdentity{}).TableName() {
					return
				}
				interleaving, interleaved = true, true
				updates := make(map[string]any)
				maps.Copy(updates, tx.Statement.Dest.(map[string]any))
				if reassigned {
					updates["user_id"] = other.Id
				}
				// Interleave the competing write on the same connection, with a fixed
				// timestamp so MySQL observes an update with zero changed rows.
				tx.AddError(tx.Session(&gorm.Session{NewDB: true, SkipDefaultTransaction: true}).Model(&entmodel.DingTalkIdentity{}).Where("id = ?", original.Id).Updates(updates).Error)
				interleaving = false
			}))
			require.NoError(t, db.Callback().Update().After("gorm:update").Register("test:concurrent_identity_result", func(tx *gorm.DB) {
				if !interleaving && tx.Statement.Schema != nil && tx.Statement.Schema.Table == (entmodel.DingTalkIdentity{}).TableName() {
					affectedRows = tx.RowsAffected
				}
			}))
			task, err := svc.StartFullSync(t.Context(), entservice.DingTalkSyncStartInput{RunInline: true})
			require.NoError(t, err)
			require.NoError(t, db.Callback().Update().Remove("test:concurrent_identity_refresh"))
			require.NoError(t, db.Callback().Update().Remove("test:concurrent_identity_result"))
			require.True(t, interleaved)
			var current entmodel.DingTalkIdentity
			require.NoError(t, db.First(&current, original.Id).Error)
			assert.Equal(t, "13600000000", current.Mobile)
			if reassigned {
				assert.Zero(t, affectedRows)
				assert.Equal(t, "failed", task.Status)
				assert.Equal(t, 1, task.FailedCount)
				assert.Equal(t, other.Id, current.UserId, "sync must not restore a binding that another operation reassigned")
			} else {
				assert.Equal(t, "succeeded", task.Status)
				assert.Zero(t, task.FailedCount)
				assert.Equal(t, original.UserId, current.UserId)
				if db.Dialector.Name() == "mysql" {
					assert.Zero(t, affectedRows, "exercise MySQL changed-row semantics with a real no-op write")
					assert.Zero(t, task.UsersUpdated)
					assert.Contains(t, task.ObjectSummary, entservice.DingTalkSyncObjectSummary{ObjectType: "user", Unchanged: 1})
				}
			}
		})
	}
}

func TestDingTalkSyncInactivatesStaleOwnerFactWithoutTouchingManualOverrides(t *testing.T) {
	leader := true
	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{
		departmentsByParent: map[int64][]entservice.DingTalkDepartmentInfo{
			1: {{DeptId: 10, Name: "Engineering"}},
		},
		usersByDepartment: map[int64][]entservice.DingTalkDepartmentUserInfo{
			10: {{UserId: "staff-owner", UnionId: "union-owner", Name: "Owner", LeaderInDept: &leader}},
		},
	})

	_, err := svc.StartFullSync(context.Background(), entservice.DingTalkSyncStartInput{RunInline: true})
	require.NoError(t, err)
	var owner model.User
	require.NoError(t, db.Where("username = ?", "owner").First(&owner).Error)
	var department entmodel.Department
	require.NoError(t, db.Where("external_id = ?", "10").First(&department).Error)
	require.NoError(t, db.Create(&entmodel.DepartmentRole{
		TenantId:     0,
		UserId:       owner.Id,
		DepartmentId: department.Id,
		Role:         constant.EnterpriseDepartmentRoleDeptAdmin,
		Source:       constant.EnterpriseDepartmentRoleSourceManualDenyOverride,
		Effect:       constant.EnterpriseDepartmentRoleEffectDeny,
		Status:       constant.EnterpriseDepartmentRoleStatusActive,
	}).Error)

	svc, _ = newDingTalkSyncTestServiceWithDB(t, db, fakeDingTalkSyncClient{
		departmentsByParent: map[int64][]entservice.DingTalkDepartmentInfo{
			1: {{DeptId: 10, Name: "Engineering"}},
		},
		usersByDepartment: map[int64][]entservice.DingTalkDepartmentUserInfo{
			10: {{UserId: "staff-owner", UnionId: "union-owner", Name: "Owner"}},
		},
	})
	_, err = svc.StartFullSync(context.Background(), entservice.DingTalkSyncStartInput{RunInline: true})
	require.NoError(t, err)

	var dingTalkRole entmodel.DepartmentRole
	require.NoError(t, db.Where("user_id = ? AND department_id = ? AND source = ?", owner.Id, department.Id, constant.EnterpriseDepartmentRoleSourceDingTalkOwner).First(&dingTalkRole).Error)
	require.Equal(t, constant.EnterpriseDepartmentRoleStatusInactive, dingTalkRole.Status)
	var manualDeny entmodel.DepartmentRole
	require.NoError(t, db.Where("user_id = ? AND department_id = ? AND source = ?", owner.Id, department.Id, constant.EnterpriseDepartmentRoleSourceManualDenyOverride).First(&manualDeny).Error)
	require.Equal(t, constant.EnterpriseDepartmentRoleStatusActive, manualDeny.Status)
}

func TestDingTalkSyncDisablesStaleRecords(t *testing.T) {
	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{
		departmentsByParent: map[int64][]entservice.DingTalkDepartmentInfo{
			1: {{DeptId: 10, Name: "Engineering"}},
		},
		usersByDepartment: map[int64][]entservice.DingTalkDepartmentUserInfo{
			10: {{UserId: "staff-active", UnionId: "union-active", Name: "Active"}},
		},
	})
	require.NoError(t, db.Create(&model.User{Id: 700, Username: "stale", Status: common.UserStatusEnabled, Group: "default", AffCode: "sta1"}).Error)
	require.NoError(t, db.Create(&entmodel.Department{Id: 99, TenantId: 0, Name: "Old", Status: constant.DepartmentStatusEnabled, SourceType: constant.DepartmentSourceTypeDingTalk, ExternalId: "99"}).Error)
	require.NoError(t, db.Create(&entmodel.UserDepartment{TenantId: 0, UserId: 700, DepartmentId: 99, ExternalUserId: "staff-stale", ExternalSource: constant.EnterpriseExternalSourceDingTalk, Status: constant.EnterpriseMembershipStatusActive}).Error)

	task, err := svc.StartFullSync(context.Background(), entservice.DingTalkSyncStartInput{RunInline: true})

	require.NoError(t, err)
	require.Equal(t, 1, task.DepartmentsDisabled)
	require.Equal(t, 1, task.MembershipsDisabled)
	var staleDepartment entmodel.Department
	require.NoError(t, db.Where("external_id = ?", "99").First(&staleDepartment).Error)
	require.Equal(t, constant.DepartmentStatusDisabled, staleDepartment.Status)
	var staleMembership entmodel.UserDepartment
	require.NoError(t, db.Where("external_user_id = ?", "staff-stale").First(&staleMembership).Error)
	require.Equal(t, constant.EnterpriseMembershipStatusLeft, staleMembership.Status)
}

func TestDingTalkSyncMarksEmailConflictWithoutBindingUnsafeUser(t *testing.T) {
	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{
		departmentsByParent: map[int64][]entservice.DingTalkDepartmentInfo{
			1: {{DeptId: 10, Name: "Engineering"}},
		},
		usersByDepartment: map[int64][]entservice.DingTalkDepartmentUserInfo{
			10: {{UserId: "staff-conflict", UnionId: "union-conflict", Name: "Conflict", Email: "taken@example.com"}},
		},
	})
	require.NoError(t, db.Create(&model.User{Id: 701, Username: "taken", Email: "taken@example.com", Status: common.UserStatusEnabled, Group: "default", AffCode: "take"}).Error)

	task, err := svc.StartFullSync(context.Background(), entservice.DingTalkSyncStartInput{RunInline: true})

	require.NoError(t, err)
	require.Equal(t, constant.DingTalkSyncTaskStatusSucceeded, task.Status)
	require.Equal(t, 0, task.UsersCreated)
	require.Equal(t, 1, task.SkippedCount)

	var conflict entmodel.DingTalkSyncConflict
	require.NoError(t, db.Where("external_user_id = ?", "staff-conflict").First(&conflict).Error)
	require.Equal(t, constant.DingTalkSyncConflictStatusPending, conflict.Status)
	require.Equal(t, "email", conflict.ConflictType)
	require.Equal(t, 701, conflict.CandidateUserId)

	var bindingCount int64
	require.NoError(t, db.Model(&entmodel.DingTalkIdentity{}).Where("identity_key = ?", "union:union-conflict").Count(&bindingCount).Error)
	require.Zero(t, bindingCount)
	var membershipCount int64
	require.NoError(t, db.Model(&entmodel.UserDepartment{}).Where("external_user_id = ?", "staff-conflict").Count(&membershipCount).Error)
	require.Zero(t, membershipCount)
}

func TestDingTalkSyncMarksMobileConflictWithoutBindingUnsafeUser(t *testing.T) {
	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{
		departmentsByParent: map[int64][]entservice.DingTalkDepartmentInfo{
			1: {{DeptId: 10, Name: "Engineering"}},
		},
		usersByDepartment: map[int64][]entservice.DingTalkDepartmentUserInfo{
			10: {{UserId: "staff-mobile-conflict", UnionId: "union-mobile-conflict", Name: "Mobile Conflict", Mobile: "13800000000"}},
		},
	})
	require.NoError(t, db.Create(&model.User{Id: 702, Username: "mobile", Status: common.UserStatusEnabled, Group: "default", AffCode: "mobi"}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkIdentity{TenantId: 0, IdentityKey: "union:existing-mobile", UnionId: "existing-mobile", ExternalUserId: "staff-existing", Mobile: "13800000000", UserId: 702, Status: entservice.DingTalkIdentityStatusActive}).Error)

	task, err := svc.StartFullSync(context.Background(), entservice.DingTalkSyncStartInput{RunInline: true})

	require.NoError(t, err)
	require.Equal(t, constant.DingTalkSyncTaskStatusSucceeded, task.Status)
	require.Equal(t, 0, task.UsersCreated)
	var conflict entmodel.DingTalkSyncConflict
	require.NoError(t, db.Where("external_user_id = ?", "staff-mobile-conflict").First(&conflict).Error)
	require.Equal(t, "mobile", conflict.ConflictType)
	require.Equal(t, 702, conflict.CandidateUserId)
}

func TestDingTalkSyncMarksEmailMobileConflictWithoutSingleCandidate(t *testing.T) {
	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{
		departmentsByParent: map[int64][]entservice.DingTalkDepartmentInfo{
			1: {{DeptId: 10, Name: "Engineering"}},
		},
		usersByDepartment: map[int64][]entservice.DingTalkDepartmentUserInfo{
			10: {{UserId: "staff-split", UnionId: "union-split", Name: "Split Candidate", Email: "split@example.com", Mobile: "13822222222"}},
		},
	})
	require.NoError(t, db.Create(&model.User{Id: 708, Username: "email-candidate", Email: "split@example.com", Status: common.UserStatusEnabled, Group: "default", AffCode: "emca"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 709, Username: "mobile-owner", Status: common.UserStatusEnabled, Group: "default", AffCode: "mown"}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkIdentity{
		TenantId:       0,
		IdentityKey:    "union:mobile-owner",
		UnionId:        "mobile-owner",
		ExternalUserId: "staff-mobile-owner",
		Mobile:         "13822222222",
		UserId:         709,
		Status:         entservice.DingTalkIdentityStatusActive,
	}).Error)

	task, err := svc.StartFullSync(context.Background(), entservice.DingTalkSyncStartInput{RunInline: true})

	require.NoError(t, err)
	require.Equal(t, constant.DingTalkSyncTaskStatusSucceeded, task.Status)
	var conflict entmodel.DingTalkSyncConflict
	require.NoError(t, db.Where("external_user_id = ?", "staff-split").First(&conflict).Error)
	require.Equal(t, "email_mobile", conflict.ConflictType)
	require.Zero(t, conflict.CandidateUserId)
}

func TestDingTalkSyncResolveConflictByCandidateBindsIdentityAndMarksResolved(t *testing.T) {
	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{})
	require.NoError(t, db.Create(&model.User{Id: 704, Username: "candidate", Email: "candidate@example.com", Status: common.UserStatusEnabled, Group: "default", AffCode: "cand"}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkSyncConflict{
		TenantId:        0,
		TaskId:          12,
		LastTaskId:      12,
		ExternalUserId:  "staff-resolve",
		UnionId:         "union-resolve",
		Mobile:          "13900000000",
		Email:           "candidate@example.com",
		Name:            "Candidate",
		ConflictType:    "email",
		CandidateUserId: 704,
		Details:         "email_matches_existing_local_user",
		Status:          constant.DingTalkSyncConflictStatusPending,
	}).Error)

	resolved, err := svc.ResolveConflictByCandidate(context.Background(), entservice.DingTalkSyncConflictResolveInput{
		TenantId:   0,
		ConflictId: 1,
		ActorId:    999,
	})

	require.NoError(t, err)
	require.Equal(t, constant.DingTalkSyncConflictStatusResolved, resolved.Status)
	require.Equal(t, 999, resolved.ResolvedBy)
	require.NotZero(t, resolved.ResolvedAt)

	var binding entmodel.DingTalkIdentity
	require.NoError(t, db.Where("tenant_id = ? AND identity_key = ?", 0, "union:union-resolve").First(&binding).Error)
	require.Equal(t, 704, binding.UserId)
	require.Equal(t, "staff-resolve", binding.ExternalUserId)
	require.Equal(t, entservice.DingTalkIdentityStatusActive, binding.Status)
}

func TestDingTalkSyncResolveConflictUpdatesCandidateExistingBinding(t *testing.T) {
	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{})
	require.NoError(t, db.Create(&model.User{Id: 705, Username: "mobile-candidate", Status: common.UserStatusEnabled, Group: "default", AffCode: "mbca"}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkIdentity{
		TenantId:       0,
		IdentityKey:    "union:old-mobile",
		UnionId:        "old-mobile",
		ExternalUserId: "staff-old",
		Mobile:         "13811111111",
		UserId:         705,
		Status:         entservice.DingTalkIdentityStatusActive,
	}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkSyncConflict{
		TenantId:        0,
		TaskId:          13,
		LastTaskId:      13,
		ExternalUserId:  "staff-new",
		UnionId:         "union-new",
		Mobile:          "13811111111",
		Name:            "Mobile Candidate",
		ConflictType:    "mobile",
		CandidateUserId: 705,
		Status:          constant.DingTalkSyncConflictStatusPending,
	}).Error)

	_, err := svc.ResolveConflictByCandidate(context.Background(), entservice.DingTalkSyncConflictResolveInput{
		TenantId:   0,
		ConflictId: 1,
		ActorId:    999,
	})

	require.NoError(t, err)
	var bindings []entmodel.DingTalkIdentity
	require.NoError(t, db.Where("tenant_id = ? AND user_id = ?", 0, 705).Find(&bindings).Error)
	require.Len(t, bindings, 1)
	require.Equal(t, "union:union-new", bindings[0].IdentityKey)
	require.Equal(t, "staff-new", bindings[0].ExternalUserId)
}

func TestDingTalkSyncResolveConflictRejectsMissingCandidateAndIdentityConflict(t *testing.T) {
	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{})
	require.NoError(t, db.Create(&model.User{Id: 706, Username: "candidate-a", Email: "candidate-a@example.com", Status: common.UserStatusEnabled, Group: "default", AffCode: "cana"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 707, Username: "candidate-b", Status: common.UserStatusEnabled, Group: "default", AffCode: "canb"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 708, Username: "candidate-c", Status: common.UserStatusEnabled, Group: "default", AffCode: "canc"}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkIdentity{
		TenantId:       0,
		IdentityKey:    "union:already-bound",
		UnionId:        "already-bound",
		ExternalUserId: "staff-bound",
		UserId:         707,
		Status:         entservice.DingTalkIdentityStatusActive,
	}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkSyncConflict{
		TenantId:       0,
		TaskId:         14,
		LastTaskId:     14,
		ExternalUserId: "staff-no-candidate",
		UnionId:        "union-no-candidate",
		ConflictType:   "email",
		Status:         constant.DingTalkSyncConflictStatusPending,
	}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkSyncConflict{
		TenantId:        0,
		TaskId:          15,
		LastTaskId:      15,
		ExternalUserId:  "staff-bound",
		UnionId:         "already-bound",
		Email:           "candidate-a@example.com",
		ConflictType:    "email",
		CandidateUserId: 706,
		Status:          constant.DingTalkSyncConflictStatusPending,
	}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkIdentity{
		TenantId:       0,
		IdentityKey:    "union:split-mobile",
		UnionId:        "split-mobile",
		ExternalUserId: "staff-split-mobile",
		Mobile:         "13833333333",
		UserId:         708,
		Status:         entservice.DingTalkIdentityStatusActive,
	}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkSyncConflict{
		TenantId:        0,
		TaskId:          16,
		LastTaskId:      16,
		ExternalUserId:  "staff-split-bind",
		UnionId:         "union-split-bind",
		Mobile:          "13833333333",
		Email:           "candidate-a@example.com",
		ConflictType:    "email_mobile",
		CandidateUserId: 706,
		Status:          constant.DingTalkSyncConflictStatusPending,
	}).Error)

	_, err := svc.ResolveConflictByCandidate(context.Background(), entservice.DingTalkSyncConflictResolveInput{
		TenantId:   0,
		ConflictId: 1,
		ActorId:    999,
	})
	require.ErrorIs(t, err, entservice.ErrDingTalkSyncConflictNoCandidate)

	_, err = svc.ResolveConflictByCandidate(context.Background(), entservice.DingTalkSyncConflictResolveInput{
		TenantId:   0,
		ConflictId: 2,
		ActorId:    999,
	})
	require.ErrorIs(t, err, entservice.ErrDingTalkOAuthBindingConflict)

	_, err = svc.ResolveConflictByCandidate(context.Background(), entservice.DingTalkSyncConflictResolveInput{
		TenantId:   0,
		ConflictId: 3,
		ActorId:    999,
	})
	require.ErrorIs(t, err, entservice.ErrDingTalkSyncConflictNoCandidate)
}

func TestDingTalkSyncTracksDepartmentRenameAndMoveHistory(t *testing.T) {
	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{
		departmentsByParent: map[int64][]entservice.DingTalkDepartmentInfo{
			1:  {{DeptId: 10, Name: "Engineering"}},
			10: {{DeptId: 11, Name: "Platform"}},
			11: {},
		},
	})
	parentId := 99
	require.NoError(t, db.Create(&entmodel.Department{Id: 99, TenantId: 0, Name: "Legacy Parent", Status: constant.DepartmentStatusEnabled, SourceType: constant.DepartmentSourceTypeDingTalk, ExternalId: "99"}).Error)
	require.NoError(t, db.Create(&entmodel.Department{Id: 11, TenantId: 0, Name: "Old Platform", ParentId: &parentId, Status: constant.DepartmentStatusEnabled, SourceType: constant.DepartmentSourceTypeDingTalk, ExternalId: "11"}).Error)

	task, err := svc.StartFullSync(context.Background(), entservice.DingTalkSyncStartInput{RunInline: true})

	require.NoError(t, err)
	require.Equal(t, 1, task.DepartmentsUpdated)
	var platform entmodel.Department
	require.NoError(t, db.Where("external_id = ?", "11").First(&platform).Error)
	require.Equal(t, "Platform", platform.Name)
	var engineering entmodel.Department
	require.NoError(t, db.Where("external_id = ?", "10").First(&engineering).Error)
	require.NotNil(t, platform.ParentId)
	require.Equal(t, engineering.Id, *platform.ParentId)
	history, err := platform.ParsedNameHistory()
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, "Old Platform", history[0].Name)
	require.NotZero(t, history[0].ChangedAt)
}

func TestDingTalkSyncMarksOldMembershipLeftOnTransfer(t *testing.T) {
	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{
		departmentsByParent: map[int64][]entservice.DingTalkDepartmentInfo{
			1:  {{DeptId: 10, Name: "Engineering"}, {DeptId: 20, Name: "Security"}},
			10: {},
			20: {},
		},
		usersByDepartment: map[int64][]entservice.DingTalkDepartmentUserInfo{
			20: {{UserId: "staff-transfer", UnionId: "union-transfer", Name: "Transfer"}},
		},
	})
	require.NoError(t, db.Create(&model.User{Id: 703, Username: "transfer", Status: common.UserStatusEnabled, Group: "default", AffCode: "tran"}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkIdentity{TenantId: 0, IdentityKey: "union:union-transfer", UnionId: "union-transfer", ExternalUserId: "staff-transfer", UserId: 703, Status: entservice.DingTalkIdentityStatusActive}).Error)
	require.NoError(t, db.Create(&entmodel.Department{Id: 10, TenantId: 0, Name: "Engineering", Status: constant.DepartmentStatusEnabled, SourceType: constant.DepartmentSourceTypeDingTalk, ExternalId: "10"}).Error)
	require.NoError(t, db.Create(&entmodel.UserDepartment{TenantId: 0, UserId: 703, DepartmentId: 10, ExternalUserId: "staff-transfer", ExternalSource: constant.EnterpriseExternalSourceDingTalk, Status: constant.EnterpriseMembershipStatusActive}).Error)

	task, err := svc.StartFullSync(context.Background(), entservice.DingTalkSyncStartInput{RunInline: true})

	require.NoError(t, err)
	require.Equal(t, 1, task.MembershipsCreated)
	require.Equal(t, 1, task.MembershipsDisabled)
	var oldMembership entmodel.UserDepartment
	require.NoError(t, db.Where("user_id = ? AND department_id = ?", 703, 10).First(&oldMembership).Error)
	require.Equal(t, constant.EnterpriseMembershipStatusLeft, oldMembership.Status)
	require.NotZero(t, oldMembership.LeftAt)
	var newDepartment entmodel.Department
	require.NoError(t, db.Where("external_id = ?", "20").First(&newDepartment).Error)
	var newMembership entmodel.UserDepartment
	require.NoError(t, db.Where("user_id = ? AND department_id = ?", 703, newDepartment.Id).First(&newMembership).Error)
	require.Equal(t, constant.EnterpriseMembershipStatusActive, newMembership.Status)
}

func TestDingTalkSyncDisablesDepartedOrdinaryUsers(t *testing.T) {
	var dialector gorm.Dialector
	switch os.Getenv("TEST_DINGTALK_DB_DIALECT") {
	case "mysql":
		require.NotEmpty(t, os.Getenv("TEST_MYSQL_DSN"))
		dialector = mysql.Open(os.Getenv("TEST_MYSQL_DSN"))
	case "postgres":
		require.NotEmpty(t, os.Getenv("TEST_POSTGRES_DSN"))
		dialector = postgres.Open(os.Getenv("TEST_POSTGRES_DSN"))
	default:
		dialector = sqlite.Open(":memory:")
	}
	db, err := gorm.Open(dialector, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, entmodel.AutoMigrate(db))
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.Token{}))
	t.Cleanup(func() {
		require.NoError(t, db.Migrator().DropTable(&model.Token{}, &model.UserSession{}, &model.User{}, &entmodel.DingTalkIdentity{}, &entmodel.DingTalkConfig{}, &entmodel.DingTalkSyncTask{}, &entmodel.DingTalkSyncLog{}, &entmodel.UserDepartment{}, &entmodel.DepartmentRole{}, &entmodel.Department{}))
	})
	t.Setenv("LOG_SQL_DSN", "")
	previousDB, previousLogDB, previousRedis, previousRDB := model.DB, model.LOG_DB, common.RedisEnabled, common.RDB
	previousType, previousLogType, previousMaster := common.MainDatabaseType(), common.LogDatabaseType(), common.IsMasterNode
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.RedisEnabled, common.RDB = previousDB, previousLogDB, previousRedis, previousRDB
		common.SetDatabaseTypes(previousType, previousLogType)
		common.IsMasterNode = false
		_ = model.InitLogDB()
		model.LOG_DB = previousLogDB
		common.IsMasterNode = previousMaster
	})

	missing := &entservice.DingTalkAPIError{Stage: "user_get", HTTPStatus: http.StatusOK, ErrCode: 60121}
	inactive := false
	client := fakeDingTalkSyncClient{
		departmentsByParent: map[int64][]entservice.DingTalkDepartmentInfo{1: {{DeptId: 20, Name: "New department"}}},
		usersByDepartment:   map[int64][]entservice.DingTalkDepartmentUserInfo{20: {{UserId: "transfer", UnionId: "transfer", Name: "Transfer"}}},
		usersById: map[string]entservice.DingTalkDepartmentUserInfo{
			"outside-scope": {UserId: "outside-scope"},
			"not-activated": {UserId: "not-activated", Active: &inactive},
		},
		userGetErrors: map[string]error{
			"departed": missing, "historical-left": missing, "already-disabled": missing,
			"admin": missing, "root": missing, "other-corp": missing, "other-tenant": missing,
			"transfer":   missing,
			"permission": &entservice.DingTalkAPIError{Stage: "user_get", HTTPStatus: http.StatusOK, ErrCode: 50002},
			"network":    &entservice.DingTalkAPIError{Stage: "user_get", HTTPStatus: http.StatusOK, ErrCode: 60121, Network: true},
			"http-error": &entservice.DingTalkAPIError{Stage: "user_get", HTTPStatus: http.StatusInternalServerError, ErrCode: 60121},
		},
	}
	svc, _ := newDingTalkSyncTestServiceWithDB(t, db, client)
	// Initialize dialect-dependent token column quoting without startup migrations.
	common.SetMainDatabaseType(common.DatabaseType(db.Dialector.Name()))
	common.IsMasterNode = false
	require.NoError(t, model.InitLogDB())
	common.IsMasterNode = previousMaster
	redisServer := miniredis.RunT(t)
	common.RDB = redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	common.RedisEnabled = true
	t.Cleanup(func() { _ = common.RDB.Close() })

	password := "DingTalk-offboarding-test-password"
	passwordHash, err := common.HashAccountPassword(password)
	require.NoError(t, err)
	cases := []struct {
		name        string
		role        int
		status      int
		left        bool
		corpId      string
		tenantId    int
		manual      bool
		wantDisable bool
	}{
		{name: "departed", wantDisable: true},
		{name: "historical-left", left: true, wantDisable: true},
		{name: "already-disabled", status: common.UserStatusDisabled, wantDisable: true},
		{name: "admin", role: common.RoleAdminUser},
		{name: "root", role: common.RoleRootUser},
		{name: "transfer"},
		{name: "outside-scope"},
		{name: "not-activated"},
		{name: "permission"},
		{name: "network"},
		{name: "http-error"},
		{name: "other-corp", corpId: "other-corp"},
		{name: "other-tenant", tenantId: 9},
		{name: "manual", manual: true},
	}
	users := make([]model.User, len(cases))
	identities := make([]service.AuthIdentity, len(cases))
	for i, tc := range cases {
		role, status, corpId := tc.role, tc.status, tc.corpId
		if role == 0 {
			role = common.RoleCommonUser
		}
		if status == 0 {
			status = common.UserStatusEnabled
		}
		if corpId == "" {
			corpId = "corp-id"
		}
		user := model.User{Username: tc.name, DisplayName: tc.name, Password: passwordHash, Role: role, Status: status, Group: "default", AuthVersion: 1, AffCode: fmt.Sprintf("dt%d", i)}
		require.NoError(t, db.Create(&user).Error)
		users[i] = user
		if !tc.manual {
			unionId := tc.name
			if tc.name == "departed" {
				unionId = "union-1"
			}
			require.NoError(t, db.Create(&entmodel.DingTalkIdentity{TenantId: tc.tenantId, CorpId: corpId, IdentityKey: "union:" + unionId, UnionId: unionId, ExternalUserId: tc.name, UserId: user.Id, Status: entservice.DingTalkIdentityStatusActive}).Error)
		}
		membershipStatus, source := constant.EnterpriseMembershipStatusActive, constant.EnterpriseExternalSourceDingTalk
		if tc.left {
			membershipStatus = constant.EnterpriseMembershipStatusLeft
		}
		if tc.manual {
			source = constant.EnterpriseExternalSourceManual
		}
		require.NoError(t, db.Create(&entmodel.UserDepartment{TenantId: tc.tenantId, UserId: user.Id, DepartmentId: 99, ExternalUserId: tc.name, ExternalSource: source, Status: membershipStatus}).Error)
		session := model.UserSession{SID: fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1), UserID: user.Id, Version: 1, UserAuthVersion: 1, Status: model.UserSessionStatusActive, ExpiresAt: time.Now().Add(time.Hour).Unix()}
		require.NoError(t, db.Create(&session).Error)
		identities[i] = service.AuthIdentity{UserID: user.Id, SessionID: session.SID, UserAuthVersion: 1, SessionVersion: 1}
		if status == common.UserStatusEnabled {
			_, _, err := service.ValidateLoginSession(identities[i])
			require.NoError(t, err)
		}
	}
	apiKey := model.Token{UserId: users[0].Id, Key: "dingtalkoffboardingkey", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}
	require.NoError(t, db.Create(&apiKey).Error)
	router := gin.New()
	router.GET("/v1/models", middleware.TokenAuth(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	before := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	request.Header.Set("Authorization", "Bearer sk-"+apiKey.Key)
	router.ServeHTTP(before, request)
	require.Equal(t, http.StatusNoContent, before.Code, before.Body.String())

	for run := range 2 {
		task, err := svc.StartFullSync(t.Context(), entservice.DingTalkSyncStartInput{RunInline: true})
		require.NoError(t, err)
		assert.Equal(t, constant.DingTalkSyncTaskStatusFailed, task.Status)
		assert.Equal(t, 3, task.FailedCount, "verification errors remain failures, never departures")
		for i, tc := range cases {
			var user model.User
			require.NoError(t, db.First(&user, users[i].Id).Error)
			var session model.UserSession
			require.NoError(t, db.First(&session, "sid = ?", identities[i].SessionID).Error)
			if tc.wantDisable {
				assert.Equal(t, common.UserStatusDisabled, user.Status, tc.name)
				wantVersion := int64(2)
				if tc.status == common.UserStatusDisabled {
					wantVersion = 1
				}
				assert.Equal(t, wantVersion, user.AuthVersion, "%s, run %d", tc.name, run)
				assert.Equal(t, model.UserSessionStatusRevoked, session.Status, tc.name)
				_, _, err = service.ValidateLoginSession(identities[i])
				assert.ErrorIs(t, err, service.ErrLoginSessionRevoked, tc.name)
			} else {
				assert.Equal(t, common.UserStatusEnabled, user.Status, tc.name)
				assert.EqualValues(t, 1, user.AuthVersion, tc.name)
				assert.Equal(t, model.UserSessionStatusActive, session.Status, tc.name)
				_, _, err = service.ValidateLoginSession(identities[i])
				assert.NoError(t, err, tc.name)
			}
			assert.Equal(t, users[i].Role, user.Role, tc.name)
			assert.Equal(t, users[i].Password, user.Password, tc.name)
		}
	}
	login := model.User{Username: users[0].Username, Password: password}
	assert.ErrorIs(t, login.ValidateAndFill(), model.ErrInvalidCredentials)
	_, err = service.CreateLoginSession(users[0].Id, "password", "127.0.0.1", "test")
	assert.ErrorIs(t, err, service.ErrLoginSessionInvalid)
	_, _, err = service.RefreshLoginSession(identities[0].SessionID+".refresh", identities[0].SessionID, "127.0.0.1", "test")
	assert.ErrorIs(t, err, service.ErrLoginSessionRevoked)
	oauthService := entservice.NewDingTalkOAuthService(db, &fakeDingTalkOAuthClient{})
	identity, err := oauthService.ResolveIdentity(t.Context(), 0, "test-code")
	require.NoError(t, err)
	_, err = oauthService.LoginWithIdentity(t.Context(), 0, identity, "")
	assert.ErrorIs(t, err, entservice.ErrDingTalkOAuthUserDisabled)
	after := httptest.NewRecorder()
	router.ServeHTTP(after, request.Clone(t.Context()))
	assert.Equal(t, http.StatusForbidden, after.Code, after.Body.String())

	for _, name := range []string{"outside-scope", "not-activated"} {
		var binding entmodel.DingTalkIdentity
		require.NoError(t, db.Where("external_user_id = ?", name).First(&binding).Error)
		if name == "outside-scope" {
			require.NoError(t, db.Model(&binding).Update("external_user_id", "rebound-employee").Error)
			binding.ExternalUserId = name
		} else {
			require.NoError(t, db.Model(&model.User{}).Where("id = ?", binding.UserId).Update("role", common.RoleAdminUser).Error)
		}
		disabled, err := model.DisableDepartedDingTalkUserWithDB(db, binding)
		require.NoError(t, err)
		assert.False(t, disabled, "changed binding or role must invalidate the offboarding decision")
		var user model.User
		require.NoError(t, db.First(&user, binding.UserId).Error)
		assert.Equal(t, common.UserStatusEnabled, user.Status, name)
		assert.EqualValues(t, 1, user.AuthVersion, name)
		var session model.UserSession
		require.NoError(t, db.Where("user_id = ?", user.Id).First(&session).Error)
		assert.Equal(t, model.UserSessionStatusActive, session.Status, name)
	}
}

func TestDingTalkSyncLogsFailuresWithoutRollback(t *testing.T) {
	var serverLogs bytes.Buffer
	common.LogWriterMu.Lock()
	previousErrorWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &serverLogs
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultErrorWriter = previousErrorWriter
		common.LogWriterMu.Unlock()
	})

	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{
		departmentsByParent: map[int64][]entservice.DingTalkDepartmentInfo{
			1: {{DeptId: 10, Name: "Engineering"}, {DeptId: 20, Name: "Broken"}, {DeptId: 30, Name: "Unavailable"}},
		},
		departmentListErrors: map[int64]error{30: errors.New("Get https://example.test?access_token=app-token: plain-secret")},
		usersByDepartment: map[int64][]entservice.DingTalkDepartmentUserInfo{
			10: {{UserId: "staff-1", UnionId: "union-1", Name: "Alice"}},
		},
		userListErrors: map[int64]error{20: &entservice.DingTalkAPIError{
			Stage: "app-token", HTTPStatus: http.StatusOK, ErrCode: 50002, Summary: "permission denied: plain-secret", Attempts: 1,
		}},
		userGetErrors: map[string]error{"departed": &entservice.DingTalkAPIError{Stage: "user_get", HTTPStatus: http.StatusOK, ErrCode: 60121}},
	})
	user := model.User{Username: "departed", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "old", AuthVersion: 1}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkIdentity{TenantId: 0, CorpId: "corp-id", IdentityKey: "union:departed", ExternalUserId: "departed", UserId: user.Id, Status: entservice.DingTalkIdentityStatusActive}).Error)

	task, err := svc.StartFullSync(context.Background(), entservice.DingTalkSyncStartInput{RunInline: true})

	require.NoError(t, err)
	require.Equal(t, constant.DingTalkSyncTaskStatusFailed, task.Status)
	require.Equal(t, 2, task.FailedCount)
	require.Equal(t, 3, task.DepartmentsCreated)
	require.Equal(t, 1, task.UsersCreated)
	assert.Equal(t, "department_users_failed", task.ErrorSummary)
	assert.Contains(t, serverLogs.String(), fmt.Sprintf("task_id=%d tenant_id=0 department_id=20 stage=department_users reason=provider http_status=200 err_code=50002 network=false timeout=false attempts=1", task.Id))
	assert.Contains(t, serverLogs.String(), fmt.Sprintf("task_id=%d tenant_id=0 department_id=30 stage=department_list reason=unknown http_status=0 err_code=0 network=false timeout=false attempts=0", task.Id))
	assert.NotContains(t, serverLogs.String(), "app-token")
	assert.NotContains(t, serverLogs.String(), "plain-secret")
	assert.NotContains(t, serverLogs.String(), "https://")

	logs, err := svc.ListLogs(context.Background(), entservice.DingTalkSyncLogQuery{Status: constant.DingTalkSyncLogStatusFailed})
	require.NoError(t, err)
	require.Equal(t, 2, logs.Total)
	messages := make([]string, 0, len(logs.Items))
	for _, log := range logs.Items {
		messages = append(messages, log.Message)
	}
	assert.ElementsMatch(t, []string{"department_users_failed", "department_list_failed"}, messages)

	var userCount int64
	require.NoError(t, db.Model(&model.User{}).Count(&userCount).Error)
	require.Equal(t, int64(2), userCount)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, common.UserStatusEnabled, user.Status, "partial directory sync cannot disable accounts")
}

func newDingTalkSyncTestService(t *testing.T, client fakeDingTalkSyncClient) (*entservice.DingTalkSyncService, *gorm.DB) {
	t.Helper()
	var db *gorm.DB
	switch os.Getenv("TEST_DINGTALK_DB_DIALECT") {
	case "mysql", "postgres":
		var dialector gorm.Dialector
		if os.Getenv("TEST_DINGTALK_DB_DIALECT") == "mysql" {
			require.NotEmpty(t, os.Getenv("TEST_MYSQL_DSN"))
			dialector = mysql.Open(os.Getenv("TEST_MYSQL_DSN"))
		} else {
			require.NotEmpty(t, os.Getenv("TEST_POSTGRES_DSN"))
			dialector = postgres.Open(os.Getenv("TEST_POSTGRES_DSN"))
		}
		var err error
		db, err = gorm.Open(dialector, &gorm.Config{})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		tables := []any{&model.User{}, &model.Log{}, &entmodel.Department{}, &entmodel.UserDepartment{}, &entmodel.DepartmentRole{}, &entmodel.DingTalkConfig{}, &entmodel.DingTalkIdentity{}, &entmodel.DingTalkSyncTask{}, &entmodel.DingTalkSyncLog{}, &entmodel.DingTalkSyncConflict{}}
		require.NoError(t, db.Migrator().DropTable(tables...))
		require.NoError(t, db.AutoMigrate(tables...))
		t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(tables...)) })
	default:
		_, db = newDingTalkConfigTestService(t)
	}
	previousDB, previousLogDB, previousRedis := model.DB, model.LOG_DB, common.RedisEnabled
	previousType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.RedisEnabled = previousDB, previousLogDB, previousRedis
		common.SetDatabaseTypes(previousType, previousLogType)
	})
	common.SetMainDatabaseType(common.DatabaseType(db.Dialector.Name()))
	model.DB = db
	model.LOG_DB = db
	common.RedisEnabled = false
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Log{}))
	return newDingTalkSyncTestServiceWithDB(t, db, client)
}

func newDingTalkSyncTestServiceWithDB(t *testing.T, db *gorm.DB, client fakeDingTalkSyncClient) (*entservice.DingTalkSyncService, *gorm.DB) {
	t.Helper()
	model.DB = db
	model.LOG_DB = db
	common.RedisEnabled = false
	var existingConfig int64
	require.NoError(t, db.Model(&entmodel.DingTalkConfig{}).Where("tenant_id = ?", 0).Count(&existingConfig).Error)
	if existingConfig == 0 {
		require.NoError(t, db.Create(&entmodel.DingTalkConfig{
			TenantId:     0,
			CorpId:       "corp-id",
			AppKey:       "app-key",
			AppSecret:    "plain-secret",
			CallbackUrl:  "https://example.com/api/oauth/dingtalk",
			SyncScope:    "1",
			LoginEnabled: true,
			SyncEnabled:  true,
		}).Error)
	}
	if client.departmentsByParent == nil {
		client.departmentsByParent = map[int64][]entservice.DingTalkDepartmentInfo{}
	}
	if client.usersByDepartment == nil {
		client.usersByDepartment = map[int64][]entservice.DingTalkDepartmentUserInfo{}
	}
	if client.userListErrors == nil {
		client.userListErrors = map[int64]error{}
	}
	return entservice.NewDingTalkSyncService(db, client), db
}
