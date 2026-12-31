package enterprise

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func newGovernanceRobotTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	var dialector gorm.Dialector = sqlite.Open(":memory:")
	switch os.Getenv("TEST_GOVERNANCE_DB_DIALECT") {
	case "mysql":
		require.NotEmpty(t, os.Getenv("TEST_MYSQL_DSN"))
		dialector = mysql.Open(os.Getenv("TEST_MYSQL_DSN"))
	case "postgres":
		require.NotEmpty(t, os.Getenv("TEST_POSTGRES_DSN"))
		dialector = postgres.New(postgres.Config{DSN: os.Getenv("TEST_POSTGRES_DSN"), PreferSimpleProtocol: true})
	}
	db, err := gorm.Open(dialector, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.User{}, &entmodel.DingTalkConfig{}, &entmodel.DingTalkIdentity{}, &entmodel.GovernanceNotificationDelivery{}, &entmodel.Department{}, &entmodel.DepartmentRole{}, &entmodel.QuotaRequest{}, &entmodel.QuotaAllocation{}, &entmodel.AdminAction{}))
	require.NoError(t, i18n.Init())
	return db
}

func newGovernanceRobotDelivery(t *testing.T, db *gorm.DB) (*gorm.DB, entmodel.GovernanceNotificationDelivery) {
	t.Helper()
	tx := db.Begin()
	require.NoError(t, tx.Error)
	previousDB, previousType := model.DB, common.MainDatabaseType()
	model.DB = tx
	common.SetMainDatabaseType(common.DatabaseType(tx.Dialector.Name()))
	t.Cleanup(func() {
		require.NoError(t, tx.Rollback().Error)
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
	})
	require.NoError(t, tx.Create(&model.User{Id: 850001, Username: "robot_recipient", AffCode: "robot-recipient", Status: common.UserStatusEnabled, Setting: `{"language":"en"}`}).Error)
	require.NoError(t, tx.Create(&model.User{Id: 850002, Username: "robot_admin", AffCode: "robot-admin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled}).Error)
	require.NoError(t, tx.Create(&entmodel.DingTalkConfig{TenantId: 850001, CorpId: "corp-1", AppKey: "app-key", AppSecret: "app-secret-value", SyncScope: "{}", NotificationEnabled: true, RobotCode: "robot-code"}).Error)
	require.NoError(t, tx.Create(&entmodel.DingTalkIdentity{TenantId: 850001, CorpId: "corp-1", IdentityKey: "corp-1:staff-1", ExternalUserId: "staff-1", UserId: 850001, Status: DingTalkIdentityStatusActive}).Error)
	delivery := entmodel.GovernanceNotificationDelivery{TenantId: 850001, SourceType: GovernanceSourceQuotaRequest, SourceId: 42, TraceId: "quota_request:42", ActionType: GovernanceActionQuotaRequestApproved, RecipientUserId: 850001, RecipientKind: entmodel.GovernanceNotificationRecipientRequester, DedupeKey: "robot-approval-42", Status: entmodel.GovernanceNotificationStatusPending, MaxAttempts: 2, NextRetryAt: 1000}
	require.NoError(t, delivery.SetTracePayload(&entmodel.GovernanceNotificationTracePayload{RequestId: 42, DepartmentId: 7, DepartmentName: "华青科技 / 信息系统中心 / AI Native组", RequestedQuota: 1000000, ApprovedQuota: 500000, OccurredAt: time.Date(2026, 12, 16, 6, 27, 41, 0, time.UTC).Unix(), Summary: "项目研发需要", DetailRoute: "/enterprise-organization?request_id=42"}))
	require.NoError(t, tx.Create(&delivery).Error)
	return tx, delivery
}

func TestDingTalkRobotHTTPContract(t *testing.T) {
	tests := []struct {
		name, body, expectedError string
		status                    int
	}{
		{"accepted", `{"processQueryKey":"query-1"}`, "", 200},
		{"business rejection", `{"code":"Forbidden","message":"app-secret-value token-value"}`, "DingTalk robot message request was rejected.", 200},
		{"permission denied", `{"code":"Forbidden","message":"app-secret-value token-value"}`, "DingTalk robot message permission was denied.", 403},
		{"invalid recipient", `{"processQueryKey":"q","invalidStaffIdList":["staff-1"]}`, "DingTalk robot recipient is invalid.", 200},
		{"filtered recipient", `{"processQueryKey":"q","filteredStaffIdList":["staff-1"]}`, "DingTalk robot recipient was filtered.", 200},
		{"rate limited", `{"processQueryKey":"q","flowControlledStaffIdList":["staff-1"]}`, "DingTalk robot message rate limit was reached.", 200},
		{"acceptance missing", `{}`, "DingTalk robot response did not confirm acceptance.", 200},
		{"invalid response", `not-json`, "DingTalk robot message response is invalid.", 200},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, "/v1.0/robot/oToMessages/batchSend", r.URL.Path)
				assert.Empty(t, r.URL.RawQuery)
				assert.Equal(t, "token-value", r.Header.Get("x-acs-dingtalk-access-token"))
				var request struct {
					RobotCode string   `json:"robotCode"`
					UserIds   []string `json:"userIds"`
					MsgKey    string   `json:"msgKey"`
					MsgParam  string   `json:"msgParam"`
				}
				require.NoError(t, common.DecodeJson(r.Body, &request))
				assert.Equal(t, "robot-code", request.RobotCode)
				assert.Equal(t, []string{"staff-1"}, request.UserIds)
				assert.Equal(t, "sampleText", request.MsgKey)
				var param map[string]string
				require.NoError(t, common.UnmarshalJsonStr(request.MsgParam, &param))
				assert.Equal(t, "审批结果", param["content"])
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			t.Cleanup(server.Close)
			client := NewDingTalkClient(WithDingTalkHTTPClient(server.Client()), WithDingTalkAPIBaseURL(server.URL))
			key, err := client.SendRobotDirectMessage(context.Background(), "token-value", "robot-code", "staff-1", "审批结果")
			if test.expectedError != "" {
				require.EqualError(t, err, test.expectedError)
				assert.Empty(t, key)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "query-1", key)
		})
	}
}

func TestDingTalkRobotDoesNotFollowCredentialRedirects(t *testing.T) {
	for _, tokenRequest := range []bool{true, false} {
		t.Run(fmt.Sprint("token_request=", tokenRequest), func(t *testing.T) {
			forwarded := 0
			target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { forwarded++ }))
			t.Cleanup(target.Close)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
			}))
			t.Cleanup(server.Close)
			client := NewDingTalkClient(WithDingTalkHTTPClient(server.Client()), WithDingTalkAPIBaseURL(server.URL))
			var err error
			if tokenRequest {
				_, err = client.GetRobotAccessToken(context.Background(), "app-key", "app-secret-value")
			} else {
				_, err = client.SendRobotDirectMessage(context.Background(), "token-value", "robot-code", "staff-1", "审批结果")
			}
			require.Error(t, err)
			assert.Zero(t, forwarded, "credentials must not reach redirect targets")
		})
	}
}

func TestGovernanceRobotNotificationDelivery(t *testing.T) {
	db := newGovernanceRobotTestDB(t)
	oldAddress, oldUnit, oldDisplay := system_setting.ServerAddress, common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType
	system_setting.ServerAddress, common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = "https://gateway.example", 500000, operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		system_setting.ServerAddress, common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldAddress, oldUnit, oldDisplay
	})
	tests := []struct {
		name, field string
		value       any
		rejected    bool
		reason      string
	}{
		{name: "approved"}, {name: "rejected", rejected: true},
		{name: "cross tenant", field: "tenant_id", value: 850002, reason: "DingTalk notification recipient has no active identity in this enterprise."},
		{name: "cross enterprise", field: "corp_id", value: "corp-other", reason: "DingTalk notification recipient has no active identity in this enterprise."},
		{name: "disabled identity", field: "status", value: DingTalkIdentityStatusDisabled, reason: "DingTalk notification recipient has no active identity in this enterprise."},
		{name: "missing staff ID", field: "external_user_id", value: "", reason: "DingTalk notification recipient has no active identity in this enterprise."},
		{name: "disabled user", reason: "DingTalk notification recipient account is unavailable."},
		{name: "disabled notifications", reason: "DingTalk application robot notifications are disabled."},
		{name: "missing config", reason: "DingTalk application robot notifications are not configured."},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tx, delivery := newGovernanceRobotDelivery(t, db)
			if test.field != "" {
				require.NoError(t, tx.Model(&entmodel.DingTalkIdentity{}).Where("user_id = ?", delivery.RecipientUserId).Update(test.field, test.value).Error)
			}
			switch test.name {
			case "disabled user":
				require.NoError(t, tx.Model(&model.User{}).Where("id = ?", delivery.RecipientUserId).Update("status", common.UserStatusDisabled).Error)
			case "disabled notifications":
				require.NoError(t, tx.Model(&entmodel.DingTalkConfig{}).Where("tenant_id = ?", delivery.TenantId).Update("notification_enabled", false).Error)
			case "missing config":
				require.NoError(t, tx.Where("tenant_id = ?", delivery.TenantId).Delete(&entmodel.DingTalkConfig{}).Error)
			}
			if test.rejected {
				require.NoError(t, tx.Model(&delivery).Update("action_type", GovernanceActionQuotaRequestRejected).Error)
			}
			var message string
			tokenCalls, sendCalls := 0, 0
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Empty(t, test.reason, "an unavailable recipient must never cause an external call")
				assert.Empty(t, r.URL.RawQuery)
				assert.Equal(t, http.MethodPost, r.Method)
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/v1.0/oauth2/accessToken" {
					tokenCalls++
					var credentials map[string]string
					require.NoError(t, common.DecodeJson(r.Body, &credentials))
					assert.Equal(t, map[string]string{"appKey": "app-key", "appSecret": "app-secret-value"}, credentials)
					_, _ = w.Write([]byte(`{"accessToken":"token-value","expireIn":7200}`))
					return
				}
				sendCalls++
				assert.Equal(t, "/v1.0/robot/oToMessages/batchSend", r.URL.Path)
				assert.Equal(t, "token-value", r.Header.Get("x-acs-dingtalk-access-token"))
				var request struct {
					UserIds  []string `json:"userIds"`
					MsgParam string   `json:"msgParam"`
				}
				require.NoError(t, common.DecodeJson(r.Body, &request))
				assert.Equal(t, []string{"staff-1"}, request.UserIds)
				var param map[string]string
				require.NoError(t, common.UnmarshalJsonStr(request.MsgParam, &param))
				message = param["content"]
				_, _ = w.Write([]byte(`{"processQueryKey":"query-42"}`))
			}))
			t.Cleanup(server.Close)
			svc := NewGovernanceNotificationDispatchServiceForTest(tx, func() time.Time { return time.Unix(1000, 0) }, NewDingTalkClient(WithDingTalkHTTPClient(server.Client()), WithDingTalkAPIBaseURL(server.URL)))
			result, err := svc.DispatchDueDeliveries(context.Background(), 10)
			require.NoError(t, err)
			assert.Equal(t, 1, result.Processed)
			var stored entmodel.GovernanceNotificationDelivery
			require.NoError(t, tx.First(&stored, delivery.Id).Error)
			if test.reason != "" {
				assert.Zero(t, tokenCalls)
				assert.Zero(t, sendCalls)
				assert.Equal(t, entmodel.GovernanceNotificationStatusUnconfigured, stored.Status)
				assert.Equal(t, test.reason, stored.ErrorReason)
				assert.Zero(t, stored.AttemptCount)
				assert.Zero(t, stored.NextRetryAt)
				return
			}
			assert.Equal(t, 1, tokenCalls)
			assert.Equal(t, 1, sendCalls)
			assert.Equal(t, entmodel.GovernanceNotificationStatusSent, stored.Status)
			trace, err := stored.ParsedTracePayload()
			require.NoError(t, err)
			assert.Equal(t, "query-42", trace.ProcessQueryKey)
			assert.Contains(t, message, "申请额度：$2")
			assert.Contains(t, message, "部门：华青科技 / 信息系统中心 / AI Native组")
			assert.Contains(t, message, "2026-12-16 14:27:41")
			for _, unwanted := range []string{"#", "ID", "Details", "http", "/enterprise-organization", "request_id", "额度申请编号", "Quota request", "Approval"} {
				assert.NotContains(t, message, unwanted)
			}
			assert.NotContains(t, message, "1000000")
			if test.rejected {
				assert.Contains(t, message, "你的额度申请已被拒绝")
				assert.Contains(t, message, "拒绝原因：项目研发需要")
			} else {
				assert.Contains(t, message, "你的额度申请已通过")
				assert.Contains(t, message, "批准额度：$1")
				assert.Contains(t, message, "审批说明：项目研发需要")
			}
		})
	}
}

func TestGovernanceRobotTokenFailureAndExpiry(t *testing.T) {
	db := newGovernanceRobotTestDB(t)
	for _, test := range []struct {
		name                           string
		tokenFails, sendFails, expires bool
	}{{name: "token rejected", tokenFails: true}, {name: "message rejected", sendFails: true}, {name: "cache within expiry"}, {name: "expired token is refreshed", expires: true}} {
		t.Run(test.name, func(t *testing.T) {
			tx, delivery := newGovernanceRobotDelivery(t, db)
			if !test.tokenFails && !test.sendFails {
				second := delivery
				second.Id, second.SourceId, second.DedupeKey = 0, 43, "second-delivery"
				require.NoError(t, tx.Create(&second).Error)
			}
			now := time.Unix(1000, 0)
			tokenCalls, sendCalls := 0, 0
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/v1.0/oauth2/accessToken" {
					tokenCalls++
					if test.tokenFails {
						w.WriteHeader(http.StatusUnauthorized)
						_, _ = w.Write([]byte(`{"code":"InvalidCredentials","message":"app-secret-value token-value"}`))
						return
					}
					_, _ = fmt.Fprintf(w, `{"accessToken":"token-%d","expireIn":1}`, tokenCalls)
					return
				}
				sendCalls++
				assert.Equal(t, fmt.Sprintf("token-%d", tokenCalls), r.Header.Get("x-acs-dingtalk-access-token"))
				if test.sendFails {
					w.WriteHeader(http.StatusForbidden)
					_, _ = w.Write([]byte(`{"code":"Forbidden","message":"app-secret-value token-value"}`))
					return
				}
				if test.expires {
					now = now.Add(2 * time.Second)
				}
				_, _ = w.Write([]byte(`{"processQueryKey":"query"}`))
			}))
			t.Cleanup(server.Close)
			svc := NewGovernanceNotificationDispatchServiceForTest(tx, func() time.Time { return now }, NewDingTalkClient(WithDingTalkHTTPClient(server.Client()), WithDingTalkAPIBaseURL(server.URL)))
			result, err := svc.DispatchDueDeliveries(context.Background(), 10)
			require.NoError(t, err)
			if test.tokenFails || test.sendFails {
				if test.tokenFails {
					assert.Zero(t, sendCalls)
				} else {
					assert.Equal(t, 1, sendCalls)
				}
				assert.Equal(t, 1, result.Retried)
				assert.Zero(t, result.Sent)
				var stored entmodel.GovernanceNotificationDelivery
				require.NoError(t, tx.First(&stored, delivery.Id).Error)
				if test.tokenFails {
					assert.Equal(t, "DingTalk application token request was rejected.", stored.ErrorReason)
				} else {
					assert.Equal(t, "DingTalk robot message permission was denied.", stored.ErrorReason)
				}
				assert.Equal(t, int64(1030), stored.NextRetryAt)
				now = time.Unix(1030, 0)
				result, err = svc.DispatchDueDeliveries(context.Background(), 10)
				require.NoError(t, err)
				assert.Equal(t, 1, result.FinalFailed)
				return
			}
			assert.Equal(t, 2, sendCalls)
			assert.Equal(t, 2, result.Sent)
			if test.expires {
				assert.Equal(t, 2, tokenCalls)
			} else {
				assert.Equal(t, 1, tokenCalls)
			}
		})
	}
}

func TestGovernanceRobotManualResend(t *testing.T) {
	db := newGovernanceRobotTestDB(t)
	for _, status := range []string{entmodel.GovernanceNotificationStatusUnconfigured, entmodel.GovernanceNotificationStatusFinalFailed} {
		t.Run(status, func(t *testing.T) {
			tx, delivery := newGovernanceRobotDelivery(t, db)
			require.NoError(t, tx.Create(&entmodel.Department{Id: 850007, TenantId: delivery.TenantId, Name: "研发部", Status: constant.DepartmentStatusEnabled, SourceType: constant.DepartmentSourceTypeManual, NameHistory: "[]"}).Error)
			trace, err := delivery.ParsedTracePayload()
			require.NoError(t, err)
			trace.DepartmentId, trace.ProcessQueryKey = 850007, "previous-query"
			require.NoError(t, delivery.SetTracePayload(trace))
			require.NoError(t, tx.Model(&delivery).Updates(map[string]any{"status": status, "trace_payload": delivery.TracePayload}).Error)
			service := NewGovernanceNotificationService(tx)
			service.now = func() time.Time { return time.Unix(1000, 0) }
			_, err = service.ResendDelivery(delivery.TenantId, delivery.Id, 850001)
			require.Error(t, err)
			_, err = service.ResendDelivery(850002, delivery.Id, 850002)
			require.ErrorIs(t, err, ErrGovernanceNotificationDeliveryNotFound)
			result, err := service.ResendDelivery(delivery.TenantId, delivery.Id, 850002)
			require.NoError(t, err)
			assert.True(t, result.Created)
			assert.Empty(t, result.Item.Trace.ProcessQueryKey)
			duplicate, err := service.ResendDelivery(delivery.TenantId, delivery.Id, 850002)
			require.NoError(t, err)
			assert.False(t, duplicate.Created)
			assert.Equal(t, result.Item.Id, duplicate.Item.Id)
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/v1.0/oauth2/accessToken" {
					_, _ = w.Write([]byte(`{"accessToken":"token-value","expireIn":7200}`))
					return
				}
				_, _ = w.Write([]byte(`{"processQueryKey":"new-query"}`))
			}))
			t.Cleanup(server.Close)
			dispatch := NewGovernanceNotificationDispatchServiceForTest(tx, service.now, NewDingTalkClient(WithDingTalkHTTPClient(server.Client()), WithDingTalkAPIBaseURL(server.URL)))
			dispatched, err := dispatch.DispatchDueDeliveries(context.Background(), 10)
			require.NoError(t, err)
			assert.Equal(t, 1, dispatched.Sent)
			var child entmodel.GovernanceNotificationDelivery
			require.NoError(t, tx.First(&child, result.Item.Id).Error)
			assert.Equal(t, entmodel.GovernanceNotificationStatusResent, child.Status)
			childTrace, err := child.ParsedTracePayload()
			require.NoError(t, err)
			assert.Equal(t, "new-query", childTrace.ProcessQueryKey)
			var parent entmodel.GovernanceNotificationDelivery
			require.NoError(t, tx.First(&parent, delivery.Id).Error)
			assert.Equal(t, status, parent.Status)
			parentTrace, err := parent.ParsedTracePayload()
			require.NoError(t, err)
			assert.Equal(t, "previous-query", parentTrace.ProcessQueryKey)
		})
	}
}

func TestGovernanceQuotaSubmissionIdentifiesRequester(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, test := range []struct {
		name, displayName, username, requester string
	}{
		{name: "display name takes priority", displayName: "李雅君", username: "li_yajun", requester: "李雅君"},
		{name: "missing display name uses username", username: "li_yajun", requester: "li_yajun"},
	} {
		t.Run(test.name, func(t *testing.T) {
			delivery := entmodel.GovernanceNotificationDelivery{ActionType: GovernanceActionQuotaRequestSubmitted}
			trace := entmodel.GovernanceNotificationTracePayload{
				DepartmentName:    "信息系统中心 / AI Native组",
				TargetDisplayName: test.displayName,
				TargetUsername:    test.username,
			}
			message := buildGovernanceNotificationPayload(&delivery, &trace)
			assert.Contains(t, strings.Split(message, "\n"), "申请人："+test.requester)
		})
	}
}

func TestGovernanceQuotaApprovalNotifiesRequesterOnceAndKeepsOwner(t *testing.T) {
	db := newGovernanceRobotTestDB(t)
	tx, existing := newGovernanceRobotDelivery(t, db)
	require.NoError(t, tx.Delete(&existing).Error)
	require.NoError(t, tx.Create(&entmodel.Department{Id: 850007, TenantId: 850001, Name: "研发部", Status: constant.DepartmentStatusEnabled, SourceType: constant.DepartmentSourceTypeManual, NameHistory: "[]"}).Error)
	for _, id := range []int{850001, 850002} {
		require.NoError(t, tx.Create(&entmodel.DepartmentRole{TenantId: 850001, DepartmentId: 850007, UserId: id, Role: constant.EnterpriseDepartmentRoleDeptAdmin, Status: constant.EnterpriseDepartmentRoleStatusActive}).Error)
	}
	svc := NewGovernanceNotificationService(tx)
	decision := QuotaRequestDecisionResult{Request: QuotaRequestItem{Id: 42, TenantId: 850001, DepartmentId: 850007, RequesterUserId: 850001, RequestedQuota: 1000000, ApprovedQuota: 500000, Status: entmodel.QuotaRequestStatusFulfilled}, Allocation: &QuotaAllocationItem{Id: 43, TenantId: 850001, DepartmentId: 850007, TargetUserId: 850001, CommittedQuota: 500000}}
	svc.EnqueueQuotaRequestDecision(decision, 850002, QuotaRequestActionApprove)
	svc.EnqueueQuotaRequestDecision(decision, 850002, QuotaRequestActionApprove)
	var deliveries []entmodel.GovernanceNotificationDelivery
	require.NoError(t, tx.Order("id ASC").Find(&deliveries).Error)
	require.Len(t, deliveries, 2)
	assert.Equal(t, 850001, deliveries[0].RecipientUserId)
	assert.Equal(t, GovernanceActionQuotaRequestApproved, deliveries[0].ActionType)
	trace, err := deliveries[0].ParsedTracePayload()
	require.NoError(t, err)
	require.NotNil(t, trace)
	assert.EqualValues(t, 500000, trace.QuotaDelta)
	assert.Equal(t, 850002, deliveries[1].RecipientUserId)
	assert.Equal(t, GovernanceActionAllocationCreated, deliveries[1].ActionType)
}

func TestGovernanceDirectAllocationNotifiesEachUserOnce(t *testing.T) {
	db := newGovernanceRobotTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.SubscriptionPlan{}, &model.UserSubscription{}, &entmodel.DepartmentBudget{}, &entmodel.UserDepartment{}))
	tx, existing := newGovernanceRobotDelivery(t, db)
	require.NoError(t, tx.Delete(&existing).Error)
	const departmentId, budgetId = 850007, 850008
	require.NoError(t, tx.Create(&entmodel.Department{Id: departmentId, TenantId: existing.TenantId, Name: "研发部", NameHistory: "[]"}).Error)
	require.NoError(t, tx.Create(&entmodel.UserDepartment{TenantId: existing.TenantId, DepartmentId: departmentId, UserId: 850001, ExternalSource: constant.EnterpriseExternalSourceManual, Status: constant.EnterpriseMembershipStatusActive}).Error)
	for _, userId := range []int{850001, 850002} {
		require.NoError(t, tx.Create(&entmodel.DepartmentRole{TenantId: existing.TenantId, DepartmentId: departmentId, UserId: userId, Role: constant.EnterpriseDepartmentRoleDeptAdmin, Status: constant.EnterpriseDepartmentRoleStatusActive}).Error)
	}
	require.NoError(t, tx.Create(&entmodel.DepartmentBudget{Id: budgetId, TenantId: existing.TenantId, DepartmentId: departmentId, Type: entmodel.DepartmentBudgetTypeBalance, Status: entmodel.DepartmentBudgetStatusActive, TotalQuota: 1000000, Remaining: 1000000}).Error)
	allocation, err := NewQuotaAllocationService(tx).Create(CreateQuotaAllocationInput{
		TenantId: existing.TenantId, DepartmentId: departmentId, DepartmentBudgetId: budgetId,
		TargetUserId: 850001, ActorId: 850002, CommittedQuota: 500000,
	})
	require.NoError(t, err)
	var deliveries []entmodel.GovernanceNotificationDelivery
	require.NoError(t, tx.Order("recipient_user_id ASC").Find(&deliveries).Error)
	require.Len(t, deliveries, 2, "a member who is also an owner must receive only one allocation notification")
	assert.Equal(t, 850001, deliveries[0].RecipientUserId)
	assert.Equal(t, entmodel.GovernanceNotificationRecipientMember, deliveries[0].RecipientKind)
	assert.Equal(t, 850002, deliveries[1].RecipientUserId)
	assert.Equal(t, entmodel.GovernanceNotificationRecipientOwner, deliveries[1].RecipientKind)
	// Older releases used the recipient's role in the persistent dedupe key.
	// Re-entering the event must reuse that delivery even if the role changes.
	require.NoError(t, tx.Model(&deliveries[0]).Updates(map[string]any{
		"recipient_kind": entmodel.GovernanceNotificationRecipientOwner,
		"dedupe_key":     fmt.Sprintf("%d:quota_allocation:%d:%s:850001:owner", existing.TenantId, allocation.Id, GovernanceActionAllocationCreated),
	}).Error)
	notifications := NewGovernanceNotificationService(tx)
	notifications.EnqueueAllocationGovernance(allocation, 850002, GovernanceActionAllocationCreated)
	notifications.EnqueueAllocationGovernance(allocation, 850002, GovernanceActionAllocationCreated)
	require.NoError(t, tx.Order("recipient_user_id ASC").Find(&deliveries).Error)
	require.Len(t, deliveries, 2, "repeated enqueue must not add another delivery for a different role")
	for _, delivery := range deliveries {
		assert.Equal(t, allocation.Id, delivery.SourceId)
		assert.Equal(t, GovernanceActionAllocationCreated, delivery.ActionType)
	}
	_, err = NewQuotaAllocationService(tx).Reclaim(ReclaimQuotaAllocationInput{
		TenantId: allocation.TenantId, DepartmentId: departmentId, AllocationId: allocation.Id, ActorId: 850002,
	})
	require.NoError(t, err)
	var reclaimed []entmodel.GovernanceNotificationDelivery
	require.NoError(t, tx.Where("action_type = ?", GovernanceActionAllocationReclaim).Order("recipient_user_id ASC").Find(&reclaimed).Error)
	require.Len(t, reclaimed, 2, "a later business action must still notify each affected user")
	assert.Equal(t, 850001, reclaimed[0].RecipientUserId)
	assert.Equal(t, 850002, reclaimed[1].RecipientUserId)
}

func TestGovernanceNotificationSnapshotsDepartmentPathAndActionReason(t *testing.T) {
	db := newGovernanceRobotTestDB(t)
	for _, test := range []struct {
		name, action                                    string
		requestReason, approvalReason, allocationReason string
		wantReason, wantMessageReason                   string
		omitApprovalNote                                bool
	}{
		{name: "empty submitted reason ignores internal fallback", action: GovernanceActionQuotaRequestSubmitted},
		{name: "submitted reason preserves user admin text", action: GovernanceActionQuotaRequestSubmitted, requestReason: "admin", wantReason: "admin"},
		{name: "approval uses approval explanation", action: GovernanceActionQuotaRequestApproved, requestReason: "原始申请理由", approvalReason: "审批后同意", wantReason: "审批后同意"},
		{name: "rejection uses rejection explanation", action: GovernanceActionQuotaRequestRejected, requestReason: "原始申请理由", approvalReason: "额度不足，暂不批准", wantReason: "额度不足，暂不批准"},
		{name: "empty approval explanation stays empty", action: GovernanceActionQuotaRequestApproved, requestReason: "原始申请理由", omitApprovalNote: true},
		{name: "English workspace approval note is omitted", action: GovernanceActionQuotaRequestApproved, approvalReason: "Approved in workspace", wantReason: "Approved in workspace", omitApprovalNote: true},
		{name: "Chinese workspace approval note is omitted", action: GovernanceActionQuotaRequestApproved, approvalReason: "工作区内已批准", wantReason: "工作区内已批准", omitApprovalNote: true},
		{name: "traditional Chinese workspace approval note is omitted", action: GovernanceActionQuotaRequestApproved, approvalReason: "已在工作區核准", wantReason: "已在工作區核准", omitApprovalNote: true},
		{name: "workspace rejection explanation is Chinese", action: GovernanceActionQuotaRequestRejected, approvalReason: "Rejected in workspace", wantReason: "Rejected in workspace", wantMessageReason: "工作区内已拒绝"},
		{name: "empty allocation reason ignores admin source", action: GovernanceActionAllocationCreated},
		{name: "allocation preserves user admin reason", action: GovernanceActionAllocationCreated, allocationReason: "admin", wantReason: "admin"},
	} {
		t.Run(test.name, func(t *testing.T) {
			tx, original := newGovernanceRobotDelivery(t, db)
			require.NoError(t, tx.Delete(&original).Error)
			rootId, parentId, departmentId := 850005, 850006, 850007
			require.NoError(t, tx.Create(&[]entmodel.Department{
				{Id: rootId, TenantId: original.TenantId, Name: "华青科技", Status: constant.DepartmentStatusEnabled, SourceType: constant.DepartmentSourceTypeManual, NameHistory: "[]"},
				{Id: parentId, TenantId: original.TenantId, ParentId: &rootId, Name: "信息系统中心", Status: constant.DepartmentStatusEnabled, SourceType: constant.DepartmentSourceTypeManual, NameHistory: "[]"},
				{Id: departmentId, TenantId: original.TenantId, ParentId: &parentId, Name: "AI Native组", Status: constant.DepartmentStatusEnabled, SourceType: constant.DepartmentSourceTypeManual, NameHistory: "[]"},
			}).Error)
			if test.action == GovernanceActionQuotaRequestSubmitted {
				require.NoError(t, tx.Create(&entmodel.DepartmentRole{TenantId: original.TenantId, DepartmentId: departmentId, UserId: original.RecipientUserId, Role: constant.EnterpriseDepartmentRoleDeptAdmin, Status: constant.EnterpriseDepartmentRoleStatusActive}).Error)
			}
			svc := NewGovernanceNotificationService(tx)
			if test.action == GovernanceActionAllocationCreated {
				svc.EnqueueAllocationGovernance(QuotaAllocationItem{
					Id: 43, TenantId: original.TenantId, DepartmentId: departmentId,
					TargetUserId: original.RecipientUserId, CommittedQuota: 500000,
					Reason: test.allocationReason, ProcessedSource: "admin",
				}, 850002, test.action)
			} else {
				item := QuotaRequestItem{
					Id: 42, TenantId: original.TenantId, DepartmentId: departmentId, DepartmentName: "AI Native组",
					RequesterUserId: original.RecipientUserId, RequestedQuota: 1000000, ApprovedQuota: 500000,
					RequestReason: test.requestReason, ApprovalReason: test.approvalReason, Fallback: "admin",
				}
				if test.action == GovernanceActionQuotaRequestSubmitted {
					svc.EnqueueQuotaRequestSubmitted(item, original.RecipientUserId)
				} else {
					action := QuotaRequestActionApprove
					if test.action == GovernanceActionQuotaRequestRejected {
						action = QuotaRequestActionReject
					}
					svc.EnqueueQuotaRequestDecision(QuotaRequestDecisionResult{Request: item}, 850002, action)
				}
			}
			var deliveries []entmodel.GovernanceNotificationDelivery
			require.NoError(t, tx.Find(&deliveries).Error)
			require.Len(t, deliveries, 1)
			trace, err := deliveries[0].ParsedTracePayload()
			require.NoError(t, err)
			require.NotNil(t, trace)
			assert.Equal(t, "华青科技 / 信息系统中心 / AI Native组", trace.DepartmentName)
			assert.Equal(t, test.wantReason, trace.Summary)
			if test.action == GovernanceActionAllocationCreated {
				require.NoError(t, tx.Create(&entmodel.QuotaAllocation{
					Id: 43, TenantId: original.TenantId, DepartmentId: departmentId,
					TargetUserId: original.RecipientUserId, Reason: test.allocationReason, ProcessedSource: "admin",
				}).Error)
			} else {
				require.NoError(t, tx.Create(&entmodel.QuotaRequest{
					Id: 42, TenantId: original.TenantId, DepartmentId: departmentId,
					RequesterUserId: original.RecipientUserId, RequestReason: test.requestReason,
					ApprovalReason: test.approvalReason, Fallback: "admin",
				}).Error)
			}
			legacy := *trace
			legacy.DepartmentName, legacy.Summary, legacy.Fallback = "AI Native组", "admin", "admin"
			legacy.ReasonSnapshot = nil
			prepared, err := svc.prepareNotificationTrace(&deliveries[0], &legacy)
			require.NoError(t, err)
			assert.Equal(t, "华青科技 / 信息系统中心 / AI Native组", prepared.DepartmentName)
			assert.Equal(t, test.wantReason, prepared.Summary, "legacy queued messages use the actual source reason")
			assert.Equal(t, "admin", legacy.Summary, "preparing a message must preserve the stored snapshot")
			message := buildGovernanceNotificationPayload(&deliveries[0], trace)
			if test.omitApprovalNote {
				assert.Contains(t, message, "你的额度申请已通过")
				assert.NotContains(t, message, "审批说明：")
				assert.NotContains(t, message, "\n\n")
				if test.wantReason != "" {
					assert.NotContains(t, message, test.wantReason)
				}
				return
			}
			reasonLabel := "说明："
			switch test.action {
			case GovernanceActionQuotaRequestSubmitted:
				reasonLabel = "申请理由："
			case GovernanceActionQuotaRequestApproved:
				reasonLabel = "审批说明："
			case GovernanceActionQuotaRequestRejected:
				reasonLabel = "拒绝原因："
			}
			messageReason := test.wantReason
			if test.wantMessageReason != "" {
				messageReason = test.wantMessageReason
			}
			assert.Contains(t, strings.Split(message, "\n"), reasonLabel+messageReason)
		})
	}
	t.Run("missing source retains the department snapshot and removes only the matching routing fallback", func(t *testing.T) {
		tx, delivery := newGovernanceRobotDelivery(t, db)
		for _, test := range []struct{ summary, fallback, want string }{
			{summary: "admin", fallback: "admin"},
			{summary: "admin", want: "admin"},
			{summary: "用户填写的原因", fallback: "admin", want: "用户填写的原因"},
		} {
			trace, err := delivery.ParsedTracePayload()
			require.NoError(t, err)
			trace.Summary, trace.Fallback = test.summary, test.fallback
			prepared, err := NewGovernanceNotificationService(tx).prepareNotificationTrace(&delivery, trace)
			require.NoError(t, err)
			assert.Equal(t, "华青科技 / 信息系统中心 / AI Native组", prepared.DepartmentName)
			assert.Equal(t, test.want, prepared.Summary)
			message := buildGovernanceNotificationPayload(&delivery, prepared)
			if test.want == "" {
				assert.NotContains(t, message, "审批说明：")
			} else {
				assert.Contains(t, strings.Split(message, "\n"), "审批说明："+test.want)
			}
		}
	})
}

func TestGovernanceWalletNotificationContent(t *testing.T) {
	db := newGovernanceRobotTestDB(t)
	oldUnit, oldDisplay := common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = 500000, operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldUnit, oldDisplay
	})
	for _, test := range []struct {
		name, action, title, reason, amountLine string
		reclaimedQuota                          int64
		usernameOnly                            bool
	}{
		{name: "created without reason", action: GovernanceActionAllocationCreated, title: "成员钱包已分配", amountLine: "分配额度：$1"},
		{name: "created with username fallback", action: GovernanceActionAllocationCreated, title: "成员钱包已分配", amountLine: "分配额度：$1", usernameOnly: true},
		{name: "reclaimed with actual reason", action: GovernanceActionAllocationReclaim, title: "成员钱包额度已回收", reason: "回收未使用额度", amountLine: "回收额度：$0.4", reclaimedQuota: 200000},
		{name: "zero reclaim is not the original allocation", action: GovernanceActionAllocationReclaim, title: "成员钱包额度已回收", amountLine: "回收额度：$0"},
		{name: "cancelled without reason", action: GovernanceActionAllocationCancel, title: "成员钱包分配已取消", amountLine: "回收额度：$0.4", reclaimedQuota: 200000},
		{name: "revoked with actual reason", action: GovernanceActionAllocationRevoke, title: "成员钱包分配已撤销", reason: "项目已结束", amountLine: "回收额度：$0.4", reclaimedQuota: 200000},
	} {
		t.Run(test.name, func(t *testing.T) {
			tx, original := newGovernanceRobotDelivery(t, db)
			require.NoError(t, tx.Delete(&original).Error)
			displayName, memberName := "李雅君", "李雅君"
			if test.usernameOnly {
				displayName, memberName = "", "li_yajun"
			}
			require.NoError(t, tx.Model(&model.User{}).Where("id = ?", original.RecipientUserId).Updates(map[string]any{"display_name": displayName, "username": "li_yajun"}).Error)
			rootId, parentId, departmentId := 850005, 850006, 850007
			require.NoError(t, tx.Create(&[]entmodel.Department{
				{Id: rootId, TenantId: original.TenantId, Name: "华青科技", NameHistory: "[]"},
				{Id: parentId, TenantId: original.TenantId, ParentId: &rootId, Name: "信息系统中心", NameHistory: "[]"},
				{Id: departmentId, TenantId: original.TenantId, ParentId: &parentId, Name: "AI Native组", NameHistory: "[]"},
			}).Error)
			occurredAt := time.Date(2026, 12, 16, 6, 27, 41, 0, time.UTC)
			item := QuotaAllocationItem{
				Id: 43, TenantId: original.TenantId, DepartmentId: departmentId, TargetUserId: original.RecipientUserId,
				CommittedQuota: 500000, ReclaimedQuota: test.reclaimedQuota, ProcessedSource: "admin",
				CreatedAt: occurredAt.Unix(), ProcessedAt: occurredAt.Unix(), Reason: "原分配说明", RevokeReason: test.reason,
			}
			if test.action == GovernanceActionAllocationCreated {
				item.Reason = test.reason
			}
			require.NoError(t, tx.Create(&entmodel.QuotaAllocation{
				Id: item.Id, TenantId: item.TenantId, DepartmentId: item.DepartmentId, TargetUserId: item.TargetUserId,
				CommittedQuota: item.CommittedQuota, ReclaimedQuota: item.ReclaimedQuota, Reason: item.Reason,
				RevokeReason: item.RevokeReason, ProcessedSource: item.ProcessedSource,
			}).Error)
			svc := NewGovernanceNotificationService(tx)
			svc.now = func() time.Time { return occurredAt }
			svc.EnqueueAllocationGovernance(item, 850002, test.action)
			var deliveries []entmodel.GovernanceNotificationDelivery
			require.NoError(t, tx.Find(&deliveries).Error)
			require.Len(t, deliveries, 1)
			trace, err := deliveries[0].ParsedTracePayload()
			require.NoError(t, err)
			prepared, err := svc.prepareNotificationTrace(&deliveries[0], trace)
			require.NoError(t, err)
			message := buildGovernanceNotificationPayload(&deliveries[0], prepared)
			lines := strings.Split(message, "\n")
			assert.Equal(t, test.title, lines[0])
			assert.Contains(t, lines, "成员："+memberName)
			assert.Contains(t, lines, "部门：华青科技 / 信息系统中心 / AI Native组")
			assert.Contains(t, lines, test.amountLine)
			assert.Contains(t, lines, "说明："+test.reason)
			assert.Contains(t, message, "2026-12-16 14:27:41")
			for _, unwanted := range []string{"#", "ID", "http", "/enterprise-organization", "admin", "Actor:", "Target:", "Details:", "-0.4"} {
				assert.NotContains(t, message, unwanted)
			}
		})
	}
}

func TestGovernanceWalletCreateNotifiesOnlyAfterSuccess(t *testing.T) {
	db := newGovernanceRobotTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.SubscriptionPlan{}, &model.UserSubscription{}, &entmodel.DepartmentBudget{}, &entmodel.UserDepartment{}))
	oldUnit, oldDisplay := common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = 500000, operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldUnit, oldDisplay
	})
	for _, test := range []struct {
		name, action, reason string
		quota                int64
		fullyUsed            bool
		supersede            bool
		want                 error
	}{
		{name: "successful allocation", quota: 500000},
		{name: "insufficient budget", quota: 1500000, want: ErrQuotaAllocationBudgetInsufficient},
		{name: "cancel does not inherit the original reason", quota: 500000, action: GovernanceActionAllocationCancel},
		{name: "reclaim does not inherit the original reason", quota: 500000, action: GovernanceActionAllocationReclaim},
		{name: "revoke does not inherit the original reason", quota: 500000, action: GovernanceActionAllocationRevoke},
		{name: "later cancellation does not replace the creation reason", quota: 500000, action: GovernanceActionAllocationCancel, reason: "新的取消说明"},
		{name: "fully used wallet reclaims zero", quota: 500000, action: GovernanceActionAllocationReclaim, fullyUsed: true},
		{name: "adjustment notifies actual old refund and new allocation", quota: 500000, action: GovernanceActionAllocationCancel, supersede: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			tx, original := newGovernanceRobotDelivery(t, db)
			require.NoError(t, tx.Delete(&original).Error)
			require.NoError(t, tx.Create(&entmodel.Department{Id: 850007, TenantId: original.TenantId, Name: "AI Native组", NameHistory: "[]"}).Error)
			require.NoError(t, tx.Create(&entmodel.UserDepartment{TenantId: original.TenantId, DepartmentId: 850007, UserId: original.RecipientUserId, ExternalSource: constant.EnterpriseExternalSourceManual, Status: constant.EnterpriseMembershipStatusActive}).Error)
			require.NoError(t, tx.Create(&entmodel.DepartmentBudget{Id: 850008, TenantId: original.TenantId, DepartmentId: 850007, Type: entmodel.DepartmentBudgetTypeBalance, Status: entmodel.DepartmentBudgetStatusActive, TotalQuota: 1000000, Remaining: 1000000}).Error)
			svc := NewQuotaAllocationService(tx)
			item, err := svc.Create(CreateQuotaAllocationInput{
				TenantId: original.TenantId, DepartmentId: 850007, DepartmentBudgetId: 850008,
				TargetUserId: original.RecipientUserId, ActorId: 850002, CommittedQuota: test.quota, Reason: "原始分配说明",
			})
			var deliveries []entmodel.GovernanceNotificationDelivery
			if test.want != nil {
				require.ErrorIs(t, err, test.want)
				require.NoError(t, tx.Find(&deliveries).Error)
				assert.Empty(t, deliveries)
				return
			}
			require.NoError(t, err)
			require.Positive(t, item.WalletId)
			require.NoError(t, tx.Find(&deliveries).Error)
			require.Len(t, deliveries, 1)
			assert.Equal(t, item.Id, deliveries[0].SourceId)
			assert.Equal(t, GovernanceActionAllocationCreated, deliveries[0].ActionType)
			assert.Equal(t, original.RecipientUserId, deliveries[0].RecipientUserId)
			assert.Equal(t, entmodel.GovernanceNotificationStatusPending, deliveries[0].Status)
			if test.action == "" {
				return
			}
			usedQuota := int64(300000)
			if test.fullyUsed {
				usedQuota = item.CommittedQuota
			}
			require.NoError(t, tx.Model(&model.UserSubscription{}).Where("id = ?", item.WalletId).Update("amount_used", usedQuota).Error)
			processedAt := time.Date(2026, 12, 16, 6, 27, 41, 0, time.UTC).Unix()
			if test.supersede {
				_, err = svc.Supersede(SupersedeQuotaAllocationInput{TenantId: item.TenantId, DepartmentId: item.DepartmentId, AllocationId: item.Id, ActorId: 850002, NewCommittedQuota: 300000, Reason: test.reason})
			} else {
				switch test.action {
				case GovernanceActionAllocationCancel:
					_, err = svc.Cancel(CancelQuotaAllocationInput{TenantId: item.TenantId, DepartmentId: item.DepartmentId, AllocationId: item.Id, ActorId: 850002, Reason: test.reason, ProcessedTime: processedAt})
				case GovernanceActionAllocationReclaim:
					_, err = svc.Reclaim(ReclaimQuotaAllocationInput{TenantId: item.TenantId, DepartmentId: item.DepartmentId, AllocationId: item.Id, ActorId: 850002, Reason: test.reason, ProcessedTime: processedAt})
				case GovernanceActionAllocationRevoke:
					_, err = svc.Revoke(RevokeQuotaAllocationInput{TenantId: item.TenantId, DepartmentId: item.DepartmentId, AllocationId: item.Id, ActorId: 850002, RevokeReason: test.reason, TriggeredTime: processedAt})
				}
			}
			require.NoError(t, err)
			require.NoError(t, tx.Order("id ASC").Find(&deliveries).Error)
			wantDeliveries := 2
			if test.supersede {
				wantDeliveries = 3
			}
			require.Len(t, deliveries, wantDeliveries)
			for i, delivery := range deliveries {
				trace, err := delivery.ParsedTracePayload()
				require.NoError(t, err)
				prepared, err := NewGovernanceNotificationService(tx).prepareNotificationTrace(&delivery, trace)
				require.NoError(t, err)
				lines := strings.Split(buildGovernanceNotificationPayload(&delivery, prepared), "\n")
				if i == 0 {
					assert.Contains(t, lines, "说明：原始分配说明")
					continue
				}
				if i == 2 {
					assert.Equal(t, GovernanceActionAllocationCreated, delivery.ActionType)
					assert.Contains(t, lines, "分配额度：$0.6")
					assert.Contains(t, lines, "说明："+test.reason)
					continue
				}
				assert.Equal(t, test.action, delivery.ActionType)
				assert.Contains(t, lines, "说明："+test.reason)
				amount := "回收额度：$0.4"
				if test.fullyUsed {
					amount = "回收额度：$0"
				}
				assert.Contains(t, lines, amount)
			}
		})
	}
}

func TestGovernanceTimelineNotificationDelivery(t *testing.T) {
	db := newGovernanceRobotTestDB(t)
	require.NoError(t, db.AutoMigrate(&entmodel.AdminAction{}, &entmodel.QuotaRequest{}))
	tx, original := newGovernanceRobotDelivery(t, db)
	require.NoError(t, tx.Create(&entmodel.Department{Id: 7, TenantId: original.TenantId, Name: "Engineering", NameHistory: "[]"}).Error)
	require.NoError(t, tx.Create(&entmodel.QuotaRequest{Id: 42, TenantId: original.TenantId, DepartmentId: 7, RequesterUserId: 850001, ApproverUserId: 850002, Status: entmodel.QuotaRequestStatusFulfilled, SubmittedAt: 1000, CreatedAt: 1000, ProcessedAt: 1100}).Error)
	for _, action := range []entmodel.AdminAction{
		{ActionId: 851001, ActionType: GovernanceActionQuotaRequestApproved, ObjectId: "42", CreatedAt: 1200},
		{ActionId: 851002, ActionType: GovernanceActionQuotaRequestApproved, ObjectId: "43", CreatedAt: 1300},
		{ActionId: 851003, ActionType: GovernanceActionQuotaRequestSubmitted, ObjectId: "42", CreatedAt: 1150},
	} {
		action.TenantId, action.ActorId, action.ObjectType = original.TenantId, 850002, AdminObjectQuotaRequest
		action.Payload = `{"department_id":7,"requester_user_id":850001}`
		require.NoError(t, tx.Create(&action).Error)
	}
	require.NoError(t, tx.Model(&original).Update("status", entmodel.GovernanceNotificationStatusFinalFailed).Error)
	for _, delivery := range []entmodel.GovernanceNotificationDelivery{
		{Status: entmodel.GovernanceNotificationStatusResent, RecipientUserId: 850001, ActionType: GovernanceActionQuotaRequestApproved, TenantId: original.TenantId, SourceId: 42},
		{Status: entmodel.GovernanceNotificationStatusFailed, RecipientUserId: 850001, ActionType: GovernanceActionQuotaRequestApproved, TenantId: original.TenantId, SourceId: 42},
		{Status: entmodel.GovernanceNotificationStatusPending, RecipientUserId: 850003, ActionType: GovernanceActionQuotaRequestApproved, TenantId: original.TenantId, SourceId: 42},
		{Status: entmodel.GovernanceNotificationStatusPending, RecipientUserId: 850001, ActionType: GovernanceActionQuotaRequestSubmitted, TenantId: original.TenantId, SourceId: 42},
		{Status: entmodel.GovernanceNotificationStatusSent, RecipientUserId: 850003, ActionType: GovernanceActionQuotaRequestApproved, TenantId: 850002, SourceId: 43},
	} {
		delivery.SourceType, delivery.TracePayload = GovernanceSourceQuotaRequest, original.TracePayload
		delivery.DedupeKey = fmt.Sprintf("timeline:%d:%d:%d:%s:%s", delivery.TenantId, delivery.SourceId, delivery.RecipientUserId, delivery.ActionType, delivery.Status)
		require.NoError(t, tx.Create(&delivery).Error)
	}
	svc := NewGovernanceTimelineService(tx)
	query := GovernanceTimelineQuery{TenantId: original.TenantId, ViewerId: 850002, SourceType: GovernanceSourceQuotaRequest, Page: 1, PageSize: 20}
	result, err := svc.List(query)
	require.NoError(t, err)
	require.Len(t, result.Items, 2, "audit-only targets must not create business events")
	assert.Equal(t, 42, result.Items[0].SourceId)
	assert.Equal(t, &GovernanceNotificationDeliverySummary{Total: 2, Sent: 1}, result.Items[0].NotificationDelivery, "retries do not add recipients or undo a success")
	assert.Equal(t, &GovernanceNotificationDeliverySummary{Total: 1, Sent: 0}, result.Items[1].NotificationDelivery, "a submission must not reuse the approval status")
	query.SourceType = "admin_action"
	_, err = svc.List(query)
	require.ErrorIs(t, err, ErrInvalidGovernanceTimelineQuery)
	query.SourceType, query.PageSize = GovernanceSourceQuotaRequest, 1
	result, err = svc.List(query)
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	assert.Equal(t, &GovernanceNotificationDeliverySummary{Total: 2, Sent: 1}, result.Items[0].NotificationDelivery)
	query.Page = 2
	result, err = svc.List(query)
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	assert.Equal(t, &GovernanceNotificationDeliverySummary{Total: 1, Sent: 0}, result.Items[0].NotificationDelivery)
}

func TestGovernanceTimelineBusinessRecordsOnly(t *testing.T) {
	db := newGovernanceRobotTestDB(t)
	require.NoError(t, db.AutoMigrate(&entmodel.BudgetDelegation{}))
	tx, original := newGovernanceRobotDelivery(t, db)
	require.NoError(t, tx.Create(&[]entmodel.Department{
		{Id: 7, TenantId: original.TenantId, Name: "Engineering", NameHistory: "[]"},
		{Id: 8, TenantId: original.TenantId, Name: "Platform", NameHistory: "[]"},
	}).Error)
	require.NoError(t, tx.Create(&entmodel.QuotaRequest{Id: 42, TenantId: original.TenantId, DepartmentId: 7, RequesterUserId: 850001, RequestedQuota: 100, Status: entmodel.QuotaRequestStatusSubmitted, CreatedAt: 1000, SubmittedAt: 1000}).Error)
	require.NoError(t, tx.Create(&entmodel.QuotaAllocation{Id: 43, TenantId: original.TenantId, DepartmentId: 7, ActorId: 850002, TargetUserId: 850001, CommittedQuota: 200, Status: entmodel.QuotaAllocationStatusActive, CreatedAt: 1100}).Error)
	require.NoError(t, tx.Create(&entmodel.BudgetDelegation{Id: 44, TenantId: original.TenantId, SourceDepartmentId: 7, TargetDepartmentId: 8, ActorId: 850002, CommittedQuota: 300, Status: entmodel.BudgetDelegationStatusActive, CreatedAt: 1200}).Error)
	for index, action := range []entmodel.AdminAction{
		{ActionType: AdminActionDingTalkConfigSet, ObjectType: AdminObjectDingTalkConfig, ObjectId: "0"},
		{ActionType: AdminActionQuotaRequestSubmit, ObjectType: AdminObjectQuotaRequest, ObjectId: "42"},
		{ActionType: AdminActionQuotaRequestApprove, ObjectType: AdminObjectQuotaRequest, ObjectId: "99"},
		{ActionType: AdminActionBudgetDelegationCreate, ObjectType: AdminObjectBudgetDelegation, ObjectId: "44"},
		{ActionType: GovernanceActionAllocationCreated, ObjectType: "enterprise_quota_allocation", ObjectId: "43"},
	} {
		action.ActionId, action.TenantId, action.ActorId = 851001+index, original.TenantId, 850002
		action.CreatedAt, action.Payload = 2000+int64(index), `{"department_id":7,"requester_user_id":850001}`
		require.NoError(t, tx.Create(&action).Error)
	}
	svc := NewGovernanceTimelineService(tx)
	query := GovernanceTimelineQuery{TenantId: original.TenantId, ViewerId: 850002, PageSize: 1}
	for index, expected := range []struct {
		sourceType string
		id         int
		action     string
		occurredAt int64
	}{
		{GovernanceSourceBudgetDelegation, 44, AdminActionBudgetDelegationCreate, 1200},
		{GovernanceSourceQuotaAllocation, 43, GovernanceActionAllocationCreated, 1100},
		{GovernanceSourceQuotaRequest, 42, AdminActionQuotaRequestSubmit, 1000},
	} {
		query.Page = index + 1
		result, err := svc.List(query)
		require.NoError(t, err)
		assert.Equal(t, 3, result.Total, "audit rows must not affect totals or page boundaries")
		require.Len(t, result.Items, 1)
		assert.Equal(t, expected.sourceType, result.Items[0].SourceType)
		assert.Equal(t, expected.id, result.Items[0].SourceId)
		assert.Equal(t, expected.action, result.Items[0].ActionType)
		assert.Equal(t, expected.occurredAt, result.Items[0].OccurredAt)
	}
	query.Page = 4
	result, err := svc.List(query)
	require.NoError(t, err)
	assert.Empty(t, result.Items)
	assert.Equal(t, 3, result.Total)
	for _, sourceId := range []*int{nil, new(851001)} {
		query.SourceType, query.SourceId, query.Page = "admin_action", sourceId, 1
		_, err := svc.List(query)
		require.ErrorIs(t, err, ErrInvalidGovernanceTimelineQuery)
	}
	var audits int64
	require.NoError(t, tx.Model(&entmodel.AdminAction{}).Where("tenant_id = ?", original.TenantId).Count(&audits).Error)
	assert.EqualValues(t, 5, audits, "audit retention is independent of the business timeline")
	require.NoError(t, tx.Model(&entmodel.BudgetDelegation{}).Where("id = ?", 44).Updates(map[string]any{
		"status": entmodel.BudgetDelegationStatusRevoked, "processed_at": 1300,
	}).Error)
	query.SourceType, query.SourceId = GovernanceSourceBudgetDelegation, nil
	query.StartAt, query.EndAt = new(int64(1250)), new(int64(1350))
	result, err = svc.List(query)
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	assert.Equal(t, AdminActionBudgetDelegationRevoke, result.Items[0].ActionType)
	assert.Equal(t, entmodel.BudgetDelegationStatusRevoked, result.Items[0].Status)
	assert.EqualValues(t, 1300, result.Items[0].OccurredAt, "filter business changes by their processing time rather than creation time")
}

func TestGovernanceTimelineQuotaRequestEvents(t *testing.T) {
	for _, test := range []struct {
		name   string
		status string
		audit  bool
	}{
		{name: "submitted", status: entmodel.QuotaRequestStatusSubmitted, audit: true},
		{name: "approved", status: entmodel.QuotaRequestStatusFulfilled, audit: true},
		{name: "rejected", status: entmodel.QuotaRequestStatusRejected, audit: true},
		{name: "legacy approval", status: entmodel.QuotaRequestStatusFulfilled},
		{name: "legacy rejection", status: entmodel.QuotaRequestStatusRejected},
		{name: "canceled after submission", status: entmodel.QuotaRequestStatusCanceled, audit: true},
		{name: "expired after submission", status: entmodel.QuotaRequestStatusExpired, audit: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := newGovernanceRobotTestDB(t)
			require.NoError(t, db.AutoMigrate(&entmodel.BudgetDelegation{}))
			tx, delivery := newGovernanceRobotDelivery(t, db)
			require.NoError(t, tx.Create(&entmodel.Department{Id: 7, TenantId: delivery.TenantId, Name: "Engineering", NameHistory: "[]"}).Error)
			request := entmodel.QuotaRequest{Id: 42, TenantId: delivery.TenantId, DepartmentId: 7, RequesterUserId: 850001, RequestedQuota: 100, Status: test.status, CreatedAt: 1000, SubmittedAt: 1000}
			expectedCount := 1
			expectedAction := AdminActionQuotaRequestSubmit
			if test.status != entmodel.QuotaRequestStatusSubmitted {
				request.ApproverUserId, request.ProcessedAt = 850002, 1100
				expectedCount = 2
				expectedAction = AdminActionQuotaRequestReject
			}
			if test.status == entmodel.QuotaRequestStatusFulfilled {
				request.ApprovedQuota = 60
				expectedAction = AdminActionQuotaRequestApprove
			}
			if test.status == entmodel.QuotaRequestStatusCanceled {
				expectedAction = AdminActionQuotaRequestCancel
			}
			if test.status == entmodel.QuotaRequestStatusExpired {
				expectedAction = AdminActionQuotaRequestExpire
			}
			decisionAudited := test.audit && (test.status == entmodel.QuotaRequestStatusFulfilled || test.status == entmodel.QuotaRequestStatusRejected)
			require.NoError(t, tx.Create(&request).Error)
			if test.audit {
				actions := []entmodel.AdminAction{
					{ActionId: 851001, ActorId: 850001, ActionType: AdminActionQuotaRequestSubmit, CreatedAt: 1010, Payload: `{"department_id":7,"requester_user_id":850001,"requested_quota":100,"status":"submitted"}`},
				}
				if decisionAudited {
					payload, err := common.Marshal(map[string]any{"department_id": 7, "requester_user_id": 850001, "approved_quota": request.ApprovedQuota, "status": request.Status})
					require.NoError(t, err)
					actions = append(actions,
						entmodel.AdminAction{ActionId: 851002, ActorId: 850002, ActionType: expectedAction, CreatedAt: 1110, Payload: string(payload)},
						entmodel.AdminAction{ActionId: 851003, ActorId: 850002, ActionType: expectedAction, CreatedAt: 1210, Payload: string(payload)},
					)
				}
				for _, action := range actions {
					action.TenantId, action.ObjectType, action.ObjectId = request.TenantId, AdminObjectQuotaRequest, "42"
					require.NoError(t, tx.Create(&action).Error)
				}
				// Another tenant's identical request ID must not join this history.
				require.NoError(t, tx.Create(&entmodel.AdminAction{ActionId: 851004, TenantId: request.TenantId + 1, ActorId: 850002, ObjectType: AdminObjectQuotaRequest, ObjectId: "42", ActionType: AdminActionQuotaRequestReject, CreatedAt: 1300}).Error)
			}
			svc := NewGovernanceTimelineService(tx)
			query := GovernanceTimelineQuery{TenantId: request.TenantId, ViewerId: 850001, PageSize: 1}
			result, err := svc.List(query)
			require.NoError(t, err)
			assert.Equal(t, expectedCount, result.Total, "only business events count toward pagination")
			require.Len(t, result.Items, 1)
			latest := result.Items[0]
			assert.Equal(t, GovernanceSourceQuotaRequest, latest.SourceType)
			assert.Equal(t, 42, latest.SourceId)
			assert.Equal(t, expectedAction, latest.ActionType)
			assert.Equal(t, test.status, latest.Status)
			assert.Equal(t, request.ApprovedQuota, latest.QuotaDelta)
			require.NotNil(t, latest.RequestedQuota)
			assert.EqualValues(t, 100, *latest.RequestedQuota)
			if expectedCount == 2 {
				assert.Equal(t, 850002, latest.ActorId)
				assert.Equal(t, int64(1100), latest.OccurredAt, "audit timestamps must not change business history")
				query.Page = 2
				result, err = svc.List(query)
				require.NoError(t, err)
				require.Len(t, result.Items, 1)
				assert.NotEqual(t, latest.TraceId, result.Items[0].TraceId)
			}
			submission := result.Items[0]
			assert.Equal(t, AdminActionQuotaRequestSubmit, submission.ActionType)
			assert.Equal(t, entmodel.QuotaRequestStatusSubmitted, submission.Status)
			assert.Equal(t, 850001, submission.ActorId)
			assert.Zero(t, submission.QuotaDelta)
			query.SourceType, query.Page = GovernanceSourceQuotaRequest, 1
			query.Status, query.ActorId = entmodel.QuotaRequestStatusSubmitted, &request.RequesterUserId
			query.StartAt, query.EndAt = new(int64(1000)), new(int64(1050))
			result, err = svc.List(query)
			require.NoError(t, err)
			assert.Equal(t, 1, result.Total, "filter the submission event rather than the request's current state")
			query.SourceType, query.Status, query.ActorId, query.StartAt, query.EndAt = "admin_action", "", nil, nil, nil
			_, err = svc.List(query)
			require.ErrorIs(t, err, ErrInvalidGovernanceTimelineQuery)
		})
	}
}

func TestGovernanceTimelineNotificationDeliveryVisibility(t *testing.T) {
	db := newGovernanceRobotTestDB(t)
	require.NoError(t, db.AutoMigrate(&entmodel.QuotaRequest{}))
	tx, original := newGovernanceRobotDelivery(t, db)
	require.NoError(t, tx.Create(&entmodel.Department{Id: 7, TenantId: original.TenantId, Name: "Engineering", NameHistory: "[]"}).Error)
	require.NoError(t, tx.Create(&model.User{Id: 850003, Username: "timeline_owner", AffCode: "timeline-owner", Status: common.UserStatusEnabled}).Error)
	require.NoError(t, tx.Create(&entmodel.DepartmentRole{TenantId: original.TenantId, DepartmentId: 7, UserId: 850003, Role: constant.EnterpriseDepartmentRoleDeptAdmin}).Error)
	require.NoError(t, tx.Create(&entmodel.QuotaRequest{Id: 42, TenantId: original.TenantId, DepartmentId: 7, RequesterUserId: 850001, ApproverUserId: 850002, Status: entmodel.QuotaRequestStatusFulfilled}).Error)
	require.NoError(t, tx.Model(&original).Update("status", entmodel.GovernanceNotificationStatusSent).Error)
	for i, departmentId := range []int{7, 8} {
		delivery := original
		delivery.Id, delivery.RecipientUserId, delivery.Status = 0, 850004+i, entmodel.GovernanceNotificationStatusFailed
		delivery.DedupeKey = fmt.Sprintf("visibility:%d", i)
		require.NoError(t, delivery.SetTracePayload(&entmodel.GovernanceNotificationTracePayload{DepartmentId: departmentId}))
		require.NoError(t, tx.Create(&delivery).Error)
	}
	for _, test := range []struct {
		name     string
		viewerId int
		rows     int
		summary  *GovernanceNotificationDeliverySummary
	}{
		{name: "requester sees own delivery", viewerId: 850001, rows: 2, summary: &GovernanceNotificationDeliverySummary{Total: 1, Sent: 1}},
		{name: "owner sees manageable department deliveries", viewerId: 850003, rows: 2, summary: &GovernanceNotificationDeliverySummary{Total: 2, Sent: 1}},
		{name: "administrator sees tenant deliveries", viewerId: 850002, rows: 2, summary: &GovernanceNotificationDeliverySummary{Total: 3, Sent: 1}},
		{name: "unrelated viewer sees no event", viewerId: 850004},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := NewGovernanceTimelineService(tx).List(GovernanceTimelineQuery{TenantId: original.TenantId, ViewerId: test.viewerId, SourceType: GovernanceSourceQuotaRequest})
			require.NoError(t, err)
			require.Len(t, result.Items, test.rows)
			if test.rows > 0 {
				assert.Equal(t, test.summary, result.Items[0].NotificationDelivery)
			}
		})
	}
}

func TestGovernanceTimelineAllocationNotificationAliases(t *testing.T) {
	db := newGovernanceRobotTestDB(t)
	require.NoError(t, db.AutoMigrate(&entmodel.QuotaAllocation{}))
	tx, original := newGovernanceRobotDelivery(t, db)
	require.NoError(t, tx.Create(&entmodel.Department{Id: 7, TenantId: original.TenantId, Name: "Engineering", NameHistory: "[]"}).Error)
	for _, allocation := range []entmodel.QuotaAllocation{
		{Id: 42, TenantId: original.TenantId, DepartmentId: 7, TargetUserId: 850001, Status: entmodel.QuotaAllocationStatusSuperseded, ProcessedSource: entmodel.QuotaAllocationProcessedSupersede, ProcessedAt: 1000},
		{Id: 43, TenantId: original.TenantId, DepartmentId: 7, TargetUserId: 850001, Status: entmodel.QuotaAllocationStatusActive, SupersedesAllocationId: 42, CreatedAt: 1100},
	} {
		require.NoError(t, tx.Create(&allocation).Error)
	}
	for _, test := range []struct {
		id             int
		action, status string
	}{
		{42, GovernanceActionAllocationCancel, entmodel.GovernanceNotificationStatusSent},
		{42, GovernanceActionAllocationCreated, entmodel.GovernanceNotificationStatusPending},
		{43, GovernanceActionAllocationCreated, entmodel.GovernanceNotificationStatusPending},
	} {
		delivery := original
		delivery.Id, delivery.SourceType, delivery.SourceId = 0, GovernanceSourceQuotaAllocation, test.id
		delivery.ActionType, delivery.Status, delivery.DedupeKey = test.action, test.status, strconv.Itoa(test.id)+test.action
		require.NoError(t, tx.Create(&delivery).Error)
	}
	result, err := NewGovernanceTimelineService(tx).List(GovernanceTimelineQuery{TenantId: original.TenantId, ViewerId: 850002, SourceType: GovernanceSourceQuotaAllocation})
	require.NoError(t, err)
	require.Len(t, result.Items, 2)
	assert.Equal(t, 43, result.Items[0].SourceId)
	assert.Equal(t, &GovernanceNotificationDeliverySummary{Total: 1, Sent: 0}, result.Items[0].NotificationDelivery)
	assert.Equal(t, 42, result.Items[1].SourceId)
	assert.Equal(t, &GovernanceNotificationDeliverySummary{Total: 1, Sent: 1}, result.Items[1].NotificationDelivery)
}
