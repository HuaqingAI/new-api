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
	require.NoError(t, db.AutoMigrate(&model.User{}, &entmodel.AdminAction{}, &entmodel.Department{}, &entmodel.DepartmentRole{}, &entmodel.QuotaRequest{}, &entmodel.QuotaAllocation{}, &entmodel.BudgetDelegation{}, &entmodel.GovernanceNotificationDelivery{}))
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
	require.NoError(t, tx.Create(&[]entmodel.Department{
		{Id: 1, Name: "Engineering"},
		{Id: 2, Name: "Security"},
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
	assert.Equal(t, "quota_request:42:"+entservice.AdminActionQuotaRequestSubmit, payload.Items[0].TraceId)
	assert.EqualValues(t, 0, payload.Items[0].QuotaDelta)
	require.NotNil(t, payload.Items[0].RequestedQuota)
	assert.EqualValues(t, 220, *payload.Items[0].RequestedQuota)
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
			sourceType := "budget_delegation"
			objectType := "enterprise_budget_delegation"
			if tc.targetUserID > 0 {
				sourceType, objectType = "quota_allocation", "enterprise_quota_allocation"
				require.NoError(t, db.Create(&entmodel.QuotaAllocation{Id: 42, ActorId: tc.actorID, DepartmentId: 1, TargetUserId: tc.targetUserID, CommittedQuota: 100, CreatedAt: 1717117200}).Error)
			} else {
				require.NoError(t, db.Create(&entmodel.BudgetDelegation{Id: 42, ActorId: tc.actorID, SourceDepartmentId: 2, TargetDepartmentId: 1, CommittedQuota: 100, CreatedAt: 1717117200}).Error)
			}

			recorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/governance/timeline?source_type="+sourceType+"&department_id=1&page=1&page_size=20", nil)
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
			assert.Equal(t, objectType, item.Target.ObjectType)
			assert.Equal(t, "42", item.Target.ObjectId)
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
	require.NoError(t, db.Create(&[]entmodel.QuotaAllocation{
		{Id: 1, ActorId: 999, DepartmentId: 1, TargetUserId: 101, CommittedQuota: 100, CreatedAt: 1717117200},
		{Id: 2, ActorId: 999, DepartmentId: 1, TargetUserId: 100, CommittedQuota: 200, CreatedAt: 1717117100},
		{Id: 3, ActorId: 102, DepartmentId: 2, TargetUserId: 102, CommittedQuota: 300, CreatedAt: 1717117300},
	}).Error)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("id", 100)
		c.Set("role", common.RoleCommonUser)
		c.Next()
	})
	router.GET("/api/enterprise/governance/timeline", ListGovernanceTimeline)

	recorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/governance/timeline?source_type=quota_allocation&page=1&page_size=1", nil)
	response := decodeEnterpriseAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	result := decodeEnterpriseData[dtoenterprise.GovernanceTimelineResponse](t, response)
	require.Len(t, result.Items, 1)
	assert.Equal(t, 2, result.Total)
	assert.Equal(t, "quota_allocation:1", result.Items[0].TraceId)
	assert.Equal(t, "actor-admin", result.Items[0].ActorUsername)
	assert.Equal(t, "Actor Admin", result.Items[0].ActorDisplayName)
	assert.Equal(t, "bob", result.Items[0].Target.Username)
	assert.Equal(t, "Bob", result.Items[0].Target.DisplayName)
	assert.Equal(t, "Engineering", result.Items[0].Target.DepartmentName)
	assert.NotContains(t, string(response.Data), "hidden-user")
	assert.NotContains(t, string(response.Data), "Hidden User")
}

func TestGovernanceTimelineAPIIncludesOnlyBusinessRecords(t *testing.T) {
	router, db := setupGovernanceIdentityTest(t)
	require.NoError(t, db.Create(&entmodel.QuotaRequest{
		Id: 42, DepartmentId: 1, RequesterUserId: 100, ApproverUserId: 999,
		RequestedQuota: 100, ApprovedQuota: 60, Status: entmodel.QuotaRequestStatusFulfilled,
		SubmittedAt: 1717117200, CreatedAt: 1717117200, ProcessedAt: 1717117300,
	}).Error)
	require.NoError(t, db.Create(&entmodel.QuotaAllocation{
		Id: 8, DepartmentId: 1, TargetUserId: 100, ActorId: 999,
		CommittedQuota: 60, CreatedAt: 1717117400,
	}).Error)
	require.NoError(t, db.Create(&entmodel.BudgetDelegation{
		Id: 9, SourceDepartmentId: 1, TargetDepartmentId: 2, ActorId: 999,
		CommittedQuota: 200, CreatedAt: 1717117500,
	}).Error)
	require.NoError(t, db.Create(&entmodel.QuotaAllocation{
		Id: 10, TenantId: 7, DepartmentId: 1, TargetUserId: 100, ActorId: 999,
		CommittedQuota: 999, CreatedAt: 1717117800,
	}).Error)
	require.NoError(t, db.Create(&[]entmodel.AdminAction{
		{ActionId: 1, ActorId: 999, ActionType: entservice.AdminActionDingTalkConfigSet, ObjectType: entservice.AdminObjectDingTalkConfig, ObjectId: "0", Payload: "{}", CreatedAt: 1717117600},
		{ActionId: 2, ActorId: 999, ActionType: entservice.AdminActionQuotaRequestApprove, ObjectType: entservice.AdminObjectQuotaRequest, ObjectId: "42", Payload: `{"department_id":1,"requester_user_id":100,"approved_quota":60,"status":"fulfilled"}`, CreatedAt: 1717117300},
		{ActionId: 3, ActorId: 999, ActionType: entservice.AdminActionQuotaRequestSubmit, ObjectType: entservice.AdminObjectQuotaRequest, ObjectId: "43", Payload: `{"department_id":1,"requester_user_id":100,"requested_quota":999,"status":"submitted"}`, CreatedAt: 1717117700},
	}).Error)

	recorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/governance/timeline?page=1&page_size=20", nil)
	response := decodeEnterpriseAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	result := decodeEnterpriseData[dtoenterprise.GovernanceTimelineResponse](t, response)
	require.Len(t, result.Items, 4)
	assert.Equal(t, 4, result.Total)
	assert.Equal(t, "budget_delegation", result.Items[0].SourceType)
	assert.Equal(t, "enterprise_budget_delegation", result.Items[0].Target.ObjectType)
	assert.Equal(t, "9", result.Items[0].Target.ObjectId)
	assert.Equal(t, "Security", result.Items[0].Target.DepartmentName)
	assert.Equal(t, "quota_allocation", result.Items[1].SourceType)
	assert.Equal(t, "alice", result.Items[1].Target.Username)
	assert.Equal(t, "Alice", result.Items[1].Target.DisplayName)
	assert.Equal(t, "Engineering", result.Items[1].Target.DepartmentName)
	assert.Equal(t, entservice.AdminActionQuotaRequestApprove, result.Items[2].ActionType)
	assert.Equal(t, entservice.AdminActionQuotaRequestSubmit, result.Items[3].ActionType)
	for _, item := range result.Items {
		assert.NotEqual(t, "admin_action", item.SourceType)
		assert.Zero(t, item.TenantId)
	}
	var auditCount int64
	require.NoError(t, db.Model(&entmodel.AdminAction{}).Count(&auditCount).Error)
	assert.EqualValues(t, 3, auditCount, "audit records remain available independently of the business timeline")

	for _, target := range []string{
		"/api/enterprise/governance/timeline?source_type=admin_action",
		"/api/enterprise/governance/timeline?source_type=admin_action&source_id=1",
	} {
		recorder = performEnterpriseRequest(t, router, http.MethodGet, target, nil)
		response = decodeEnterpriseAPIResponse(t, recorder)
		assert.False(t, response.Success, "the business timeline must reject an audit-only source")
	}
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
		TraceId:         "quota_request:42",
		SourceType:      entservice.GovernanceSourceQuotaRequest,
		SourceId:        42,
		ActionType:      entservice.GovernanceActionQuotaRequestApproved,
		DepartmentId:    1,
		DepartmentName:  "Engineering",
		Status:          "fulfilled",
		ProcessQueryKey: "robot-query-42",
	}))
	require.NoError(t, db.Create(&delivery).Error)

	list := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/governance/notifications?department_id=1&status=final_failed", nil)
	listResponse := decodeEnterpriseAPIResponse(t, list)
	require.True(t, listResponse.Success, listResponse.Message)
	listPayload := decodeEnterpriseData[dtoenterprise.GovernanceNotificationResponse](t, listResponse)
	require.Len(t, listPayload.Items, 1)
	require.Equal(t, "webhook request failed", listPayload.Items[0].ErrorReason)
	require.Equal(t, "quota_request:42", listPayload.Items[0].TraceId)
	require.NotNil(t, listPayload.Items[0].Trace)
	require.Equal(t, "robot-query-42", listPayload.Items[0].Trace.ProcessQueryKey)

	resend := performEnterpriseRequest(t, router, http.MethodPost, "/api/enterprise/governance/notifications/1/resend", nil)
	resendResponse := decodeEnterpriseAPIResponse(t, resend)
	require.True(t, resendResponse.Success, resendResponse.Message)
	resendPayload := decodeEnterpriseData[dtoenterprise.GovernanceNotificationResendResponse](t, resendResponse)
	require.True(t, resendPayload.Created)
	require.Equal(t, entmodel.GovernanceNotificationStatusPending, resendPayload.Item.Status)
	require.NotNil(t, resendPayload.Item.Trace)
	require.Empty(t, resendPayload.Item.Trace.ProcessQueryKey)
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
	require.True(t, resendResponse.Success, resendResponse.Message)
	resendPayload := decodeEnterpriseData[dtoenterprise.GovernanceNotificationResendResponse](t, resendResponse)
	require.True(t, resendPayload.Created)
	require.Equal(t, entmodel.GovernanceNotificationStatusPending, resendPayload.Item.Status)
	require.Equal(t, &delivery.Id, resendPayload.Item.ManualParentId)

	resendAgain := performEnterpriseRequest(t, router, http.MethodPost, "/api/enterprise/governance/notifications/1/resend", nil)
	resendAgainResponse := decodeEnterpriseAPIResponse(t, resendAgain)
	require.True(t, resendAgainResponse.Success, resendAgainResponse.Message)
	resendAgainPayload := decodeEnterpriseData[dtoenterprise.GovernanceNotificationResendResponse](t, resendAgainResponse)
	require.False(t, resendAgainPayload.Created)
	require.Equal(t, resendPayload.Item.Id, resendAgainPayload.Item.Id)

	var manualCount int64
	require.NoError(t, db.Model(&entmodel.GovernanceNotificationDelivery{}).
		Where("manual_parent_id = ? AND trigger_source = ?", delivery.Id, entmodel.GovernanceNotificationTriggerManual).
		Count(&manualCount).Error)
	require.Equal(t, int64(1), manualCount)
}
