package enterprise_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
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
	departmentsByParent map[int64][]entservice.DingTalkDepartmentInfo
	usersByDepartment   map[int64][]entservice.DingTalkDepartmentUserInfo
	userListErrors      map[int64]error
	usersById           map[string]entservice.DingTalkDepartmentUserInfo
	userGetErrors       map[string]error
}

func (f fakeDingTalkSyncClient) GetAccessToken(context.Context, string, string) (string, error) {
	return "app-token", nil
}

func (f fakeDingTalkSyncClient) ListSubDepartments(_ context.Context, _ string, departmentId int64) ([]entservice.DingTalkDepartmentInfo, error) {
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
	require.Equal(t, 0, second.MembershipsCreated)
	require.Greater(t, second.SkippedCount, 0)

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
	svc, db := newDingTalkSyncTestService(t, fakeDingTalkSyncClient{
		departmentsByParent: map[int64][]entservice.DingTalkDepartmentInfo{
			1: {{DeptId: 10, Name: "Engineering"}, {DeptId: 20, Name: "Broken"}},
		},
		usersByDepartment: map[int64][]entservice.DingTalkDepartmentUserInfo{
			10: {{UserId: "staff-1", UnionId: "union-1", Name: "Alice"}},
		},
		userListErrors: map[int64]error{20: errors.New("permission denied")},
		userGetErrors:  map[string]error{"departed": &entservice.DingTalkAPIError{Stage: "user_get", HTTPStatus: http.StatusOK, ErrCode: 60121}},
	})
	user := model.User{Username: "departed", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "old", AuthVersion: 1}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkIdentity{TenantId: 0, CorpId: "corp-id", IdentityKey: "union:departed", ExternalUserId: "departed", UserId: user.Id, Status: entservice.DingTalkIdentityStatusActive}).Error)

	task, err := svc.StartFullSync(context.Background(), entservice.DingTalkSyncStartInput{RunInline: true})

	require.NoError(t, err)
	require.Equal(t, constant.DingTalkSyncTaskStatusFailed, task.Status)
	require.Equal(t, 1, task.FailedCount)
	require.Equal(t, 2, task.DepartmentsCreated)
	require.Equal(t, 1, task.UsersCreated)

	logs, err := svc.ListLogs(context.Background(), entservice.DingTalkSyncLogQuery{Status: constant.DingTalkSyncLogStatusFailed})
	require.NoError(t, err)
	require.Equal(t, 1, logs.Total)
	require.Equal(t, "department_users_failed", logs.Items[0].Message)

	var userCount int64
	require.NoError(t, db.Model(&model.User{}).Count(&userCount).Error)
	require.Equal(t, int64(2), userCount)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, common.UserStatusEnabled, user.Status, "partial directory sync cannot disable accounts")
}

func newDingTalkSyncTestService(t *testing.T, client fakeDingTalkSyncClient) (*entservice.DingTalkSyncService, *gorm.DB) {
	t.Helper()
	_, db := newDingTalkConfigTestService(t)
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
