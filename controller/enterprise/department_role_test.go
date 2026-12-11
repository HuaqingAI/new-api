package enterprise

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	dtoenterprise "github.com/QuantumNous/new-api/dto/enterprise"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	entservice "github.com/QuantumNous/new-api/service/enterprise"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func setupDepartmentOwnerIdentityTest(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	var dialector gorm.Dialector
	switch dialect := os.Getenv("NEW_API_USAGE_TEST_DIALECT"); dialect {
	case "":
		dialector = sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_")))
	case "mysql":
		dsn := os.Getenv("NEW_API_USAGE_TEST_DSN")
		require.NotEmpty(t, dsn)
		dialector = mysql.Open(dsn)
	case "postgres":
		dsn := os.Getenv("NEW_API_USAGE_TEST_DSN")
		require.NotEmpty(t, dsn)
		dialector = postgres.Open(dsn)
	default:
		t.Fatalf("unsupported department owner test dialect %q", dialect)
	}
	db, err := gorm.Open(dialector, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.User{}, &entmodel.Department{}, &entmodel.DepartmentRole{}))
	tx := db.Begin()
	require.NoError(t, tx.Error)
	previousDB := model.DB
	model.DB = tx
	t.Cleanup(func() {
		model.DB = previousDB
		require.NoError(t, tx.Rollback().Error)
	})
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("id", 999)
		c.Set("role", common.RoleAdminUser)
		c.Next()
	})
	router.GET("/api/enterprise/departments/:id/owners", ListDepartmentOwners)
	return router, tx
}

func TestDepartmentOwnerAPIListsFactsEffectiveOwnersAndFallback(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)
	require.NoError(t, db.Create(&entmodel.DepartmentRole{
		TenantId:       0,
		UserId:         100,
		DepartmentId:   1,
		Role:           constant.EnterpriseDepartmentRoleDeptAdmin,
		Source:         constant.EnterpriseDepartmentRoleSourceDingTalkOwner,
		Effect:         constant.EnterpriseDepartmentRoleEffectAllow,
		ExternalSource: constant.EnterpriseExternalSourceDingTalk,
		Status:         constant.EnterpriseDepartmentRoleStatusActive,
	}).Error)
	require.NoError(t, db.Create(&entmodel.DepartmentRole{
		TenantId:     0,
		UserId:       100,
		DepartmentId: 1,
		Role:         constant.EnterpriseDepartmentRoleDeptAdmin,
		Source:       constant.EnterpriseDepartmentRoleSourceManualDenyOverride,
		Effect:       constant.EnterpriseDepartmentRoleEffectDeny,
		Status:       constant.EnterpriseDepartmentRoleStatusActive,
	}).Error)

	recorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/departments/1/owners", nil)
	response := decodeEnterpriseAPIResponse(t, recorder)

	require.True(t, response.Success, response.Message)
	data := decodeEnterpriseData[dtoenterprise.DepartmentOwnersResponse](t, response)
	require.Len(t, data.Facts, 2)
	require.Empty(t, data.EffectiveOwners)
	require.Equal(t, 0, data.OwnerCount)
	require.Equal(t, "admin", data.Fallback)
	require.Contains(t, recorder.Body.String(), "manual_deny_override")
	require.Contains(t, recorder.Body.String(), "dingtalk_synced_owner")
}

func TestDepartmentOwnerAPIGrantDenyAndRevokeWritesAudit(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)

	grantRecorder := performEnterpriseRequest(t, router, http.MethodPost, "/api/enterprise/departments/1/owners/grants", dtoenterprise.DepartmentOwnerMutationRequest{
		UserId: 100,
	})
	grantResponse := decodeEnterpriseAPIResponse(t, grantRecorder)
	require.True(t, grantResponse.Success, grantResponse.Message)
	grant := decodeEnterpriseData[dtoenterprise.DepartmentRoleItem](t, grantResponse)
	require.Equal(t, constant.EnterpriseDepartmentRoleSourceManualGrant, grant.Source)

	denyRecorder := performEnterpriseRequest(t, router, http.MethodPost, "/api/enterprise/departments/1/owners/denies", dtoenterprise.DepartmentOwnerMutationRequest{
		UserId: 100,
	})
	denyResponse := decodeEnterpriseAPIResponse(t, denyRecorder)
	require.True(t, denyResponse.Success, denyResponse.Message)
	deny := decodeEnterpriseData[dtoenterprise.DepartmentRoleItem](t, denyResponse)
	require.Equal(t, constant.EnterpriseDepartmentRoleSourceManualDenyOverride, deny.Source)
	require.Equal(t, constant.EnterpriseDepartmentRoleEffectDeny, deny.Effect)

	revokeRecorder := performEnterpriseRequest(t, router, http.MethodDelete, "/api/enterprise/departments/1/owners/denies/100", dtoenterprise.DepartmentOwnerMutationRequest{
		UserId: 100,
	})
	revokeResponse := decodeEnterpriseAPIResponse(t, revokeRecorder)
	require.True(t, revokeResponse.Success, revokeResponse.Message)

	var actions []entmodel.AdminAction
	require.NoError(t, db.Order("action_id ASC").Find(&actions).Error)
	require.Len(t, actions, 3)
	require.Equal(t, entservice.AdminActionDeptOwnerManualGrant, actions[0].ActionType)
	require.Equal(t, entservice.AdminActionDeptOwnerManualDeny, actions[1].ActionType)
	require.Equal(t, entservice.AdminActionDeptOwnerManualDenyRevoke, actions[2].ActionType)
	require.Contains(t, actions[1].Payload, `"source":"manual_deny_override"`)
	require.Contains(t, actions[1].Payload, `"actor_id":999`)
}

func TestDepartmentAdminCompatibilityRoutesUseManualGrantSemantics(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)

	grantRecorder := performEnterpriseRequest(t, router, http.MethodPost, "/api/enterprise/departments/1/admins", dtoenterprise.DepartmentAdminRoleRequest{
		UserId: 101,
	})
	grantResponse := decodeEnterpriseAPIResponse(t, grantRecorder)
	require.True(t, grantResponse.Success, grantResponse.Message)
	grant := decodeEnterpriseData[dtoenterprise.DepartmentRoleItem](t, grantResponse)
	require.Equal(t, constant.EnterpriseDepartmentRoleSourceManualGrant, grant.Source)
	require.Equal(t, constant.EnterpriseDepartmentRoleEffectAllow, grant.Effect)

	revokeRecorder := performEnterpriseRequest(t, router, http.MethodDelete, "/api/enterprise/departments/1/admins/101", nil)
	revokeResponse := decodeEnterpriseAPIResponse(t, revokeRecorder)
	require.True(t, revokeResponse.Success, revokeResponse.Message)

	var role entmodel.DepartmentRole
	require.NoError(t, db.Where("user_id = ? AND department_id = ? AND source = ?", 101, 1, constant.EnterpriseDepartmentRoleSourceManualGrant).First(&role).Error)
	require.Equal(t, constant.EnterpriseDepartmentRoleStatusInactive, role.Status)
}

func TestDepartmentOwnerAPIIncludesCurrentNamesOutsideCurrentMemberships(t *testing.T) {
	router, db := setupDepartmentOwnerIdentityTest(t)
	parentID := 1
	require.NoError(t, db.Create(&[]entmodel.Department{
		{Id: parentID, Name: "Parent"},
		{Id: 2, ParentId: &parentID, Name: "Child"},
	}).Error)
	require.NoError(t, db.Create(&[]model.User{
		{Id: 100, Username: "alice", DisplayName: "Alice", AffCode: "owner-alice"},
		{Id: 101, Username: "bob", AffCode: "owner-bob"},
		{Id: 102, Username: "deleted", DisplayName: "Deleted User", AffCode: "owner-deleted"},
	}).Error)
	require.NoError(t, db.Delete(&model.User{}, 102).Error)
	require.NoError(t, db.Create(&[]entmodel.DepartmentRole{
		{UserId: 100, DepartmentId: parentID},
		{UserId: 101, DepartmentId: 2, Status: constant.EnterpriseDepartmentRoleStatusInactive},
		{UserId: 102, DepartmentId: parentID},
		{UserId: 103, DepartmentId: parentID},
	}).Error)

	type ownerIdentity struct {
		UserID      int    `json:"user_id"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
	}
	for _, fixture := range []struct {
		name        string
		username    string
		displayName string
	}{
		{name: "inherited owner without child membership", username: "alice", displayName: "Alice"},
		{name: "renamed inherited owner", username: "alice-new", displayName: "Alice New"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			require.NoError(t, db.Model(&model.User{}).Where("id = ?", 100).Updates(map[string]any{
				"username": fixture.username, "display_name": fixture.displayName,
			}).Error)
			response := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet,
				"/api/enterprise/departments/2/owners", nil))
			require.True(t, response.Success, response.Message)
			data := decodeEnterpriseData[struct {
				Facts           []ownerIdentity `json:"facts"`
				EffectiveOwners []ownerIdentity `json:"effective_owners"`
				OwnerCount      int             `json:"owner_count"`
			}](t, response)
			assert.ElementsMatch(t, []ownerIdentity{
				{UserID: 100, Username: fixture.username, DisplayName: fixture.displayName},
				{UserID: 101, Username: "bob"},
				{UserID: 102},
				{UserID: 103},
			}, data.Facts)
			assert.ElementsMatch(t, []ownerIdentity{
				{UserID: 100, Username: fixture.username, DisplayName: fixture.displayName},
				{UserID: 102},
				{UserID: 103},
			}, data.EffectiveOwners)
			assert.Equal(t, 3, data.OwnerCount)
		})
	}
}
