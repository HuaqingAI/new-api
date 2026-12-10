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

func setupGovernanceIdentityTest(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	var dialector gorm.Dialector
	switch dialect := os.Getenv("NEW_API_GOVERNANCE_TEST_DIALECT"); dialect {
	case "":
		dialector = sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_")))
	case "mysql":
		dsn := os.Getenv("NEW_API_GOVERNANCE_TEST_DSN")
		require.NotEmpty(t, dsn)
		dialector = mysql.Open(dsn)
	case "postgres":
		dsn := os.Getenv("NEW_API_GOVERNANCE_TEST_DSN")
		require.NotEmpty(t, dsn)
		dialector = postgres.Open(dsn)
	default:
		t.Fatalf("unsupported governance identity test dialect %q", dialect)
	}
	db, err := gorm.Open(dialector, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.User{}, &entmodel.AdminAction{}))
	tx := db.Begin()
	require.NoError(t, tx.Error)
	previousDB := model.DB
	model.DB = tx
	t.Cleanup(func() {
		model.DB = previousDB
		require.NoError(t, tx.Rollback().Error)
	})
	require.NoError(t, tx.Create(&[]model.User{
		{Id: 100, Username: "alice", DisplayName: "Alice", AffCode: "identity-alice"},
		{Id: 999, Username: "actor-admin", DisplayName: "Actor Admin", AffCode: "identity-admin", Role: common.RoleAdminUser},
	}).Error)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("id", 999)
		c.Set("role", common.RoleAdminUser)
		c.Next()
	})
	router.GET("/api/enterprise/governance/timeline", ListGovernanceTimeline)
	return router, tx
}

func TestGovernanceTimelineAPIReturnsEmptyArray(t *testing.T) {
	router, _ := setupEnterpriseControllerTest(t)

	recorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/governance/timeline?department_id=1&page=1&page_size=20", nil)
	response := decodeEnterpriseAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	require.JSONEq(t, `{"items":[],"total":0,"page":1,"page_size":20}`, string(response.Data))
}

func TestGovernanceTimelineAPIReturnsRequesterDisplayIdentity(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)

	require.NoError(t, db.Create(&entmodel.UserDepartment{
		TenantId:       0,
		UserId:         100,
		DepartmentId:   1,
		ExternalSource: constant.EnterpriseExternalSourceManual,
		Status:         constant.EnterpriseMembershipStatusActive,
		JoinedAt:       0,
		LeftAt:         0,
	}).Error)
	require.NoError(t, db.Create(&entmodel.QuotaRequest{
		Id:                 42,
		TenantId:           0,
		DepartmentId:       1,
		DepartmentBudgetId: 3,
		BudgetMode:         "department_budget",
		RequesterUserId:    100,
		RequestedQuota:     220,
		Status:             entmodel.QuotaRequestStatusSubmitted,
		OwnerCountSnapshot: 1,
		SubmittedAt:        1717117200,
		CreatedAt:          1717117200,
		UpdatedAt:          1717117200,
	}).Error)

	recorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/governance/timeline?source_type=quota_request&department_id=1&page=1&page_size=20", nil)
	response := decodeEnterpriseAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	payload := decodeEnterpriseData[dtoenterprise.GovernanceTimelineResponse](t, response)
	require.Len(t, payload.Items, 1)
	assert.Equal(t, "quota_request:42", payload.Items[0].TraceId)
	assert.Equal(t, "alice", payload.Items[0].ActorName)
	assert.Equal(t, "alice", payload.Items[0].ActorUsername)
	assert.Equal(t, "Alice", payload.Items[0].ActorDisplayName)
	assert.Equal(t, "alice", payload.Items[0].Target.Username)
	assert.Equal(t, "Alice", payload.Items[0].Target.DisplayName)
	assert.Equal(t, 100, payload.Items[0].Target.UserId)
	assert.Contains(t, string(response.Data), `"actor_username":"alice"`)
	assert.Contains(t, string(response.Data), `"actor_display_name":"Alice"`)
}

func TestGovernanceTimelineAPIResolvesCurrentActorAndUserTargets(t *testing.T) {
	for _, tc := range []struct {
		name             string
		actorID          int
		targetUserID     int
		actorName        string
		actorUsername    string
		actorDisplayName string
		targetUsername   string
		targetDisplay    string
	}{
		{
			name:             "user target",
			actorID:          999,
			targetUserID:     100,
			actorName:        "Actor Admin",
			actorUsername:    "actor-admin",
			actorDisplayName: "Actor Admin",
			targetUsername:   "alice",
			targetDisplay:    "Alice",
		},
		{name: "missing users", actorID: 4003, targetUserID: 4004},
		{
			name:             "department target",
			actorID:          999,
			actorName:        "Actor Admin",
			actorUsername:    "actor-admin",
			actorDisplayName: "Actor Admin",
		},
		{name: "system actor and department target"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router, db := setupGovernanceIdentityTest(t)
			payload, err := common.Marshal(map[string]any{
				"department_id": 1,
				"user_id":       tc.targetUserID,
			})
			require.NoError(t, err)
			require.NoError(t, db.Create(&entmodel.AdminAction{
				ActionId:   42,
				ActorId:    tc.actorID,
				ActionType: entservice.AdminActionMembershipAdd,
				ObjectType: "enterprise_department",
				ObjectId:   "1",
				Payload:    string(payload),
				CreatedAt:  1717117200,
			}).Error)

			recorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/governance/timeline?source_type=admin_action&department_id=1&page=1&page_size=20", nil)
			response := decodeEnterpriseAPIResponse(t, recorder)
			require.True(t, response.Success, response.Message)
			result := decodeEnterpriseData[dtoenterprise.GovernanceTimelineResponse](t, response)
			require.Len(t, result.Items, 1)
			item := result.Items[0]
			assert.Equal(t, tc.actorID, item.ActorId)
			assert.Equal(t, tc.actorName, item.ActorName)
			assert.Equal(t, tc.actorUsername, item.ActorUsername)
			assert.Equal(t, tc.actorDisplayName, item.ActorDisplayName)
			assert.Equal(t, tc.targetUserID, item.Target.UserId)
			assert.Equal(t, tc.targetUsername, item.Target.Username)
			assert.Equal(t, tc.targetDisplay, item.Target.DisplayName)
			assert.Equal(t, 1, item.Target.DepartmentId)
			assert.Equal(t, "enterprise_department", item.Target.ObjectType)
			assert.Equal(t, "1", item.Target.ObjectId)
		})
	}
}

func TestGovernanceTimelineAPIKeepsIdentityEnrichmentWithinVisiblePage(t *testing.T) {
	_, db := setupEnterpriseControllerTest(t)
	require.NoError(t, db.Create(&model.User{
		Id: 102, Username: "hidden-user", DisplayName: "Hidden User", AffCode: "hidden-api",
	}).Error)
	require.NoError(t, db.Create(&entmodel.DepartmentRole{
		UserId:       100,
		DepartmentId: 1,
		Role:         constant.EnterpriseDepartmentRoleDeptAdmin,
		Source:       constant.EnterpriseDepartmentRoleSourceManualGrant,
		Effect:       constant.EnterpriseDepartmentRoleEffectAllow,
		Status:       constant.EnterpriseDepartmentRoleStatusActive,
	}).Error)
	require.NoError(t, db.Create(&[]entmodel.AdminAction{
		{ActionId: 1, ActorId: 999, ActionType: entservice.AdminActionMembershipAdd, ObjectType: "enterprise_department", ObjectId: "1", Payload: `{"department_id":1,"user_id":101}`, CreatedAt: 1717117200},
		{ActionId: 2, ActorId: 999, ActionType: entservice.AdminActionMembershipAdd, ObjectType: "enterprise_department", ObjectId: "1", Payload: `{"department_id":1,"user_id":100}`, CreatedAt: 1717117100},
		{ActionId: 3, ActorId: 102, ActionType: entservice.AdminActionMembershipAdd, ObjectType: "enterprise_department", ObjectId: "2", Payload: `{"department_id":2,"user_id":102}`, CreatedAt: 1717117300},
	}).Error)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("id", 100)
		c.Set("role", common.RoleCommonUser)
		c.Next()
	})
	router.GET("/api/enterprise/governance/timeline", ListGovernanceTimeline)

	recorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/governance/timeline?source_type=admin_action&page=1&page_size=1", nil)
	response := decodeEnterpriseAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	result := decodeEnterpriseData[dtoenterprise.GovernanceTimelineResponse](t, response)
	require.Len(t, result.Items, 1)
	assert.Equal(t, 2, result.Total)
	assert.Equal(t, "admin_action:1", result.Items[0].TraceId)
	assert.Equal(t, "actor-admin", result.Items[0].ActorUsername)
	assert.Equal(t, "Actor Admin", result.Items[0].ActorDisplayName)
	assert.Equal(t, "bob", result.Items[0].Target.Username)
	assert.Equal(t, "Bob", result.Items[0].Target.DisplayName)
	assert.NotContains(t, string(response.Data), "hidden-user")
	assert.NotContains(t, string(response.Data), "Hidden User")
}

func TestGovernanceNotificationListAndResendAPI(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)

	delivery := entmodel.GovernanceNotificationDelivery{
		TenantId:        0,
		SourceType:      entservice.GovernanceSourceQuotaRequest,
		SourceId:        42,
		TraceId:         "quota_request:42",
		ActionType:      entservice.GovernanceActionQuotaRequestApproved,
		RecipientUserId: 100,
		RecipientKind:   entmodel.GovernanceNotificationRecipientRequester,
		ChannelType:     entmodel.GovernanceNotificationChannelDingTalkRobot,
		Status:          entmodel.GovernanceNotificationStatusFinalFailed,
		AttemptCount:    4,
		MaxAttempts:     4,
		FinalFailedAt:   1717117200,
		ErrorReason:     "webhook request failed",
		DedupeKey:       "quota_request:42:requester",
		CreatedAt:       1717117200,
		UpdatedAt:       1717117201,
	}
	require.NoError(t, delivery.SetTracePayload(&entmodel.GovernanceNotificationTracePayload{
		TraceId:        "quota_request:42",
		SourceType:     entservice.GovernanceSourceQuotaRequest,
		SourceId:       42,
		ActionType:     entservice.GovernanceActionQuotaRequestApproved,
		DepartmentId:   1,
		DepartmentName: "Engineering",
		Status:         "fulfilled",
	}))
	require.NoError(t, db.Create(&delivery).Error)

	list := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/governance/notifications?department_id=1&status=final_failed", nil)
	listResponse := decodeEnterpriseAPIResponse(t, list)
	require.True(t, listResponse.Success, listResponse.Message)
	listPayload := decodeEnterpriseData[dtoenterprise.GovernanceNotificationResponse](t, listResponse)
	require.Len(t, listPayload.Items, 1)
	require.Equal(t, "webhook request failed", listPayload.Items[0].ErrorReason)
	require.Equal(t, "quota_request:42", listPayload.Items[0].TraceId)

	resend := performEnterpriseRequest(t, router, http.MethodPost, "/api/enterprise/governance/notifications/1/resend", nil)
	resendResponse := decodeEnterpriseAPIResponse(t, resend)
	require.True(t, resendResponse.Success, resendResponse.Message)
	resendPayload := decodeEnterpriseData[dtoenterprise.GovernanceNotificationResendResponse](t, resendResponse)
	require.True(t, resendPayload.Created)
	require.Equal(t, entmodel.GovernanceNotificationStatusPending, resendPayload.Item.Status)
	require.NotNil(t, resendPayload.Item.ManualParentId)
	require.Equal(t, 1, *resendPayload.Item.ManualParentId)
}

func TestGovernanceNotificationUnconfiguredListAndResendBoundary(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)

	delivery := entmodel.GovernanceNotificationDelivery{
		TenantId:        0,
		SourceType:      entservice.GovernanceSourceQuotaRequest,
		SourceId:        42,
		TraceId:         "quota_request:42",
		ActionType:      entservice.GovernanceActionQuotaRequestApproved,
		RecipientUserId: 100,
		RecipientKind:   entmodel.GovernanceNotificationRecipientRequester,
		ChannelType:     entmodel.GovernanceNotificationChannelDingTalkRobot,
		Status:          entmodel.GovernanceNotificationStatusUnconfigured,
		AttemptCount:    0,
		MaxAttempts:     4,
		NextRetryAt:     0,
		ErrorReason:     "governance notification channel is not configured",
		DedupeKey:       "quota_request:42:requester",
		CreatedAt:       1717117200,
		UpdatedAt:       1717117201,
	}
	require.NoError(t, delivery.SetTracePayload(&entmodel.GovernanceNotificationTracePayload{
		TraceId:        "quota_request:42",
		SourceType:     entservice.GovernanceSourceQuotaRequest,
		SourceId:       42,
		ActionType:     entservice.GovernanceActionQuotaRequestApproved,
		DepartmentId:   1,
		DepartmentName: "Engineering",
		Status:         "fulfilled",
	}))
	require.NoError(t, db.Create(&delivery).Error)

	list := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/governance/notifications?department_id=1&status=unconfigured", nil)
	listResponse := decodeEnterpriseAPIResponse(t, list)
	require.True(t, listResponse.Success, listResponse.Message)
	listPayload := decodeEnterpriseData[dtoenterprise.GovernanceNotificationResponse](t, listResponse)
	require.Len(t, listPayload.Items, 1)
	require.Equal(t, entmodel.GovernanceNotificationStatusUnconfigured, listPayload.Items[0].Status)
	require.Equal(t, "fulfilled", listPayload.Items[0].Trace.Status)
	require.Equal(t, int64(0), listPayload.Items[0].NextRetryAt)

	resend := performEnterpriseRequest(t, router, http.MethodPost, "/api/enterprise/governance/notifications/1/resend", nil)
	resendResponse := decodeEnterpriseAPIResponse(t, resend)
	require.False(t, resendResponse.Success)
	require.Equal(t, "common.forbidden", resendResponse.Message)

	var manualCount int64
	require.NoError(t, db.Model(&entmodel.GovernanceNotificationDelivery{}).
		Where("manual_parent_id = ? AND trigger_source = ?", delivery.Id, entmodel.GovernanceNotificationTriggerManual).
		Count(&manualCount).Error)
	require.Equal(t, int64(0), manualCount)
}
