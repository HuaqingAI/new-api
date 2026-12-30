package enterprise

import (
	"fmt"
	"net/http"
	"net/url"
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

func setupQuotaRequestApplicantSearchTest(t *testing.T) *gorm.DB {
	t.Helper()
	var dialector gorm.Dialector
	switch dialect := os.Getenv("NEW_API_QUOTA_REQUEST_TEST_DIALECT"); dialect {
	case "":
		dialector = sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_")))
	case "mysql":
		dsn := os.Getenv("NEW_API_QUOTA_REQUEST_TEST_DSN")
		require.NotEmpty(t, dsn)
		dialector = mysql.Open(dsn)
	case "postgres":
		dsn := os.Getenv("NEW_API_QUOTA_REQUEST_TEST_DSN")
		require.NotEmpty(t, dsn)
		dialector = postgres.Open(dsn)
	default:
		t.Fatalf("unsupported quota request test dialect %q", dialect)
	}
	db, err := gorm.Open(dialector, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	versionQuery := "SELECT version()"
	if db.Dialector.Name() == "sqlite" {
		versionQuery = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database: %s %s", db.Dialector.Name(), version)
	require.NoError(t, db.AutoMigrate(&model.User{}, &entmodel.Department{}, &entmodel.DepartmentBudget{}, &entmodel.DepartmentRole{}, &entmodel.QuotaRequest{}))
	tx := db.Begin()
	require.NoError(t, tx.Error)
	previousDB := model.DB
	model.DB = tx
	t.Cleanup(func() {
		model.DB = previousDB
		require.NoError(t, tx.Rollback().Error)
	})
	return tx
}

func TestQuotaRequestApplicantSearch(t *testing.T) {
	db := setupQuotaRequestApplicantSearchTest(t)
	require.NoError(t, db.Create(&[]model.User{
		{Id: 100, Username: "zhuchaoli_hqkj_com", DisplayName: "朱超力", AffCode: "search-zhu"},
		{Id: 101, Username: "alice_qa", DisplayName: "Alice QA", AffCode: "search-alice"},
		{Id: 102, Username: "aliceXqa", DisplayName: "Alice Design", AffCode: "search-design"},
		{Id: 103, Username: "progress", DisplayName: "Progress 50%!", AffCode: "search-progress"},
		{Id: 104, Username: "outside", DisplayName: "Outside Alice", AffCode: "search-outside"},
		{Id: 105, Username: "archived", DisplayName: "Élodie", AffCode: "search-archived"},
		{Id: 500, Username: "owner", DisplayName: "Department Owner", AffCode: "search-owner"},
		{Id: 999, Username: "admin", DisplayName: "Administrator", AffCode: "search-admin", Role: common.RoleAdminUser},
	}).Error)
	require.NoError(t, db.Delete(&model.User{}, 105).Error)
	require.NoError(t, db.Create(&[]entmodel.Department{
		{Id: 1, Name: "Engineering", Status: constant.EnterpriseDepartmentStatusActive},
		{Id: 2, Name: "Security", Status: constant.EnterpriseDepartmentStatusActive},
	}).Error)
	require.NoError(t, db.Create(&entmodel.DepartmentRole{
		UserId: 500, DepartmentId: 1, Role: constant.EnterpriseDepartmentRoleDeptAdmin,
	}).Error)
	require.NoError(t, db.Create(&[]entmodel.QuotaRequest{
		{Id: 1, DepartmentId: 1, RequesterUserId: 100, Status: entmodel.QuotaRequestStatusSubmitted},
		{Id: 2, DepartmentId: 1, RequesterUserId: 101, Status: entmodel.QuotaRequestStatusSubmitted},
		{Id: 3, DepartmentId: 1, RequesterUserId: 101, Status: entmodel.QuotaRequestStatusRejected},
		{Id: 4, DepartmentId: 1, RequesterUserId: 102, Status: entmodel.QuotaRequestStatusSubmitted},
		{Id: 5, DepartmentId: 1, RequesterUserId: 103, Status: entmodel.QuotaRequestStatusFulfilled},
		{Id: 6, DepartmentId: 2, RequesterUserId: 104, Status: entmodel.QuotaRequestStatusSubmitted},
		{Id: 7, DepartmentId: 1, RequesterUserId: 100, Status: entmodel.QuotaRequestStatusRejected},
		{Id: 8, DepartmentId: 2, RequesterUserId: 104, Status: entmodel.QuotaRequestStatusRejected},
		{Id: 9, DepartmentId: 1, RequesterUserId: 105, Status: entmodel.QuotaRequestStatusFulfilled},
	}).Error)
	routers := make(map[int]*gin.Engine)
	for _, actorID := range []int{999, 500, 100} {
		router := gin.New()
		router.Use(func(c *gin.Context) {
			c.Set("id", actorID)
			c.Set("role", common.RoleCommonUser)
			if actorID == 999 {
				c.Set("role", common.RoleAdminUser)
			}
			c.Next()
		})
		router.GET("/api/enterprise/quota-requests", ListQuotaRequests)
		routers[actorID] = router
	}

	for _, tc := range []struct {
		name    string
		actorID int
		keyword string
		query   string
		total   int64
		ids     []int
	}{
		{name: "display name substring", actorID: 999, keyword: "超力", total: 2, ids: []int{7, 1}},
		{name: "username substring", actorID: 999, keyword: "chaoli_hq", total: 2, ids: []int{7, 1}},
		{name: "case insensitive username with literal underscore", actorID: 999, keyword: "ALICE_QA", total: 2, ids: []int{3, 2}},
		{name: "case insensitive display name", actorID: 999, keyword: "aLiCe", total: 5, ids: []int{8, 6, 4, 3, 2}},
		{name: "trimmed keyword", actorID: 999, keyword: " 朱超力 ", total: 2, ids: []int{7, 1}},
		{name: "unmatched keyword", actorID: 999, keyword: "nobody", ids: []int{}},
		{name: "empty keyword", actorID: 999, total: 9, ids: []int{9, 8, 7, 6, 5, 4, 3, 2, 1}},
		{name: "whitespace keyword", actorID: 999, keyword: "  ", total: 9, ids: []int{9, 8, 7, 6, 5, 4, 3, 2, 1}},
		{name: "literal percent and escape character", actorID: 999, keyword: "50%!", total: 1, ids: []int{5}},
		{name: "SQL syntax is literal", actorID: 999, keyword: "' OR 1=1 --", ids: []int{}},
		{name: "legacy user ID", actorID: 999, query: "requester_user_id=100", total: 2, ids: []int{7, 1}},
		{name: "legacy ID and keyword intersect", actorID: 999, query: "requester_user_id=100", keyword: "Alice", ids: []int{}},
		{name: "filtered count before pagination", actorID: 999, keyword: "Alice", query: "page=2&page_size=2", total: 5, ids: []int{4, 3}},
		{name: "status filter intersects", actorID: 999, keyword: "Alice", query: "status=rejected", total: 2, ids: []int{8, 3}},
		{name: "approval view keeps pending status", actorID: 999, keyword: "Alice", query: "view=approval&status=rejected", total: 3, ids: []int{6, 4, 2}},
		{name: "department filter intersects", actorID: 999, keyword: "Alice", query: "department_id=1", total: 3, ids: []int{4, 3, 2}},
		{name: "owner approval stays in managed departments", actorID: 500, keyword: "Alice", query: "view=approval", total: 2, ids: []int{4, 2}},
		{name: "owner history stays in managed departments", actorID: 500, keyword: "Alice", total: 3, ids: []int{4, 3, 2}},
		{name: "owner cannot search outside scope", actorID: 500, keyword: "outside", ids: []int{}},
		{name: "member cannot search another applicant", actorID: 100, keyword: "Alice", ids: []int{}},
		{name: "member can search own history", actorID: 100, keyword: "朱", total: 2, ids: []int{7, 1}},
		{name: "member does not gain approval scope", actorID: 100, keyword: "朱", query: "view=approval", ids: []int{}},
		{name: "archived applicant identity remains searchable", actorID: 999, keyword: "Archived", total: 1, ids: []int{9}},
		{name: "non ASCII display name keeps literal matching", actorID: 999, keyword: "Élo", total: 1, ids: []int{9}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := "/api/enterprise/quota-requests?requester_keyword=" + url.QueryEscape(tc.keyword)
			if tc.query != "" {
				target += "&" + tc.query
			}
			response := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, routers[tc.actorID], http.MethodGet, target, nil))
			require.True(t, response.Success, response.Message)
			result := decodeEnterpriseData[dtoenterprise.QuotaRequestListResponse](t, response)
			assert.Equal(t, tc.total, result.Total)
			ids := make([]int, 0, len(result.Items))
			for _, item := range result.Items {
				ids = append(ids, item.Id)
			}
			assert.Equal(t, tc.ids, ids)
		})
	}
}

func TestQuotaRequestAPIWorkflow(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)
	router.GET("/api/enterprise/quota-requests", ListQuotaRequests)
	router.POST("/api/enterprise/quota-requests", SubmitQuotaRequest)
	router.GET("/api/enterprise/quota-requests/:id", GetQuotaRequest)
	router.POST("/api/enterprise/quota-requests/:id/decision", DecideQuotaRequest)

	require.NoError(t, db.Create(&entmodel.DepartmentBudget{
		Id:           1,
		TenantId:     0,
		DepartmentId: 1,
		Type:         entmodel.DepartmentBudgetTypeBalance,
		Status:       entmodel.DepartmentBudgetStatusActive,
		TotalQuota:   1000,
		Remaining:    1000,
	}).Error)
	require.NoError(t, db.Create(&entmodel.UserDepartment{
		TenantId:     0,
		UserId:       999,
		DepartmentId: 1,
		Status:       constant.EnterpriseMembershipStatusActive,
	}).Error)
	require.NoError(t, db.Create(&model.User{
		Id:          3001,
		Username:    "owner-3001",
		DisplayName: "Owner 3001",
		Password:    "pwd",
		Group:       "default",
		AffCode:     "owner-3001-aff",
	}).Error)
	require.NoError(t, db.Create(&entmodel.DepartmentRole{
		TenantId:     0,
		UserId:       3001,
		DepartmentId: 1,
		Role:         constant.EnterpriseDepartmentRoleDeptAdmin,
		Source:       constant.EnterpriseDepartmentRoleSourceManualGrant,
		Effect:       constant.EnterpriseDepartmentRoleEffectAllow,
		Status:       constant.EnterpriseDepartmentRoleStatusActive,
	}).Error)

	submit := performEnterpriseRequest(t, router, http.MethodPost, "/api/enterprise/quota-requests", dtoenterprise.SubmitQuotaRequestRequest{
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         "department_budget",
		RequestedQuota:     int64Ptr(220),
		RequestReason:      "need more quota for delivery",
	})
	submitResponse := decodeEnterpriseAPIResponse(t, submit)
	require.False(t, submitResponse.Success)
	assert.Equal(t, "Sign in with DingTalk to submit a quota request", submitResponse.Message)
	_, err := entservice.NewQuotaRequestService(db).Submit(entservice.SubmitQuotaRequestInput{TenantId: 0, DepartmentId: 1, DepartmentBudgetId: 1, BudgetMode: "department_budget", RequesterUserId: 999, RequestedQuota: 220, RequestReason: "need more quota for delivery"})
	require.NoError(t, err)

	list := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/quota-requests?department_id=1", nil)
	listResponse := decodeEnterpriseAPIResponse(t, list)
	require.True(t, listResponse.Success, listResponse.Message)
	require.Contains(t, string(listResponse.Data), `"budget_mode":"department_budget"`)
	require.Contains(t, string(listResponse.Data), `"requester_username":"actor-admin"`)
	require.Contains(t, string(listResponse.Data), `"requester_display_name":"Actor Admin"`)

	router.Use(func(c *gin.Context) {
		c.Set("id", 3001)
		c.Set("role", common.RoleCommonUser)
		c.Next()
	})

	decision := performEnterpriseRequest(t, router, http.MethodPost, "/api/enterprise/quota-requests/1/decision", dtoenterprise.DecideQuotaRequestRequest{
		Action:         "approve",
		ApprovedQuota:  int64Ptr(180),
		ApprovalReason: "approve smaller amount",
	})
	decisionResponse := decodeEnterpriseAPIResponse(t, decision)
	require.True(t, decisionResponse.Success, decisionResponse.Message)
	require.Contains(t, string(decisionResponse.Data), `"status":"fulfilled"`)
	require.Contains(t, string(decisionResponse.Data), `"allocation"`)
	require.Contains(t, string(decisionResponse.Data), `"approved_quota":180`)
	require.Contains(t, string(decisionResponse.Data), `"approver_display_name":"Actor Admin"`)
	require.Contains(t, string(decisionResponse.Data), `"approver_username":"actor-admin"`)
}

func TestQuotaRequestAPIRejectWorkflow(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)
	router.POST("/api/enterprise/quota-requests", SubmitQuotaRequest)
	router.POST("/api/enterprise/quota-requests/:id/decision", DecideQuotaRequest)

	require.NoError(t, db.Create(&entmodel.DepartmentBudget{
		Id:           1,
		TenantId:     0,
		DepartmentId: 1,
		Type:         entmodel.DepartmentBudgetTypeBalance,
		Status:       entmodel.DepartmentBudgetStatusActive,
		TotalQuota:   1000,
		Remaining:    1000,
	}).Error)
	require.NoError(t, db.Create(&entmodel.UserDepartment{
		TenantId:     0,
		UserId:       999,
		DepartmentId: 1,
		Status:       constant.EnterpriseMembershipStatusActive,
	}).Error)

	submit := performEnterpriseRequest(t, router, http.MethodPost, "/api/enterprise/quota-requests", dtoenterprise.SubmitQuotaRequestRequest{
		DepartmentId:       1,
		DepartmentBudgetId: 1,
		BudgetMode:         "department_budget",
		RequestedQuota:     int64Ptr(120),
	})
	submitResponse := decodeEnterpriseAPIResponse(t, submit)
	require.False(t, submitResponse.Success)
	_, err := entservice.NewQuotaRequestService(db).Submit(entservice.SubmitQuotaRequestInput{TenantId: 0, DepartmentId: 1, DepartmentBudgetId: 1, BudgetMode: "department_budget", RequesterUserId: 999, RequestedQuota: 120, RequestReason: "test quota request"})
	require.NoError(t, err)

	reject := performEnterpriseRequest(t, router, http.MethodPost, "/api/enterprise/quota-requests/1/decision", dtoenterprise.DecideQuotaRequestRequest{
		Action:         "reject",
		RejectedReason: "budget unavailable",
	})
	rejectResponse := decodeEnterpriseAPIResponse(t, reject)
	require.True(t, rejectResponse.Success, rejectResponse.Message)
	require.Contains(t, string(rejectResponse.Data), `"status":"rejected"`)
	require.Contains(t, string(rejectResponse.Data), `"approval_reason":"budget unavailable"`)
}

func TestQuotaRequestCapabilityRouteDoesNotCollideWithRequestDetail(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)
	router.GET("/api/enterprise/quota-requests/capability/:department_id", GetQuotaRequestCapability)
	router.GET("/api/enterprise/quota-requests/:id", GetQuotaRequest)

	require.NoError(t, db.Create(&entmodel.DepartmentBudget{
		Id:           1,
		TenantId:     0,
		DepartmentId: 1,
		Type:         entmodel.DepartmentBudgetTypeBalance,
		Status:       entmodel.DepartmentBudgetStatusActive,
		TotalQuota:   1000,
		Remaining:    1000,
	}).Error)
	require.NoError(t, db.Create(&entmodel.UserDepartment{
		TenantId:     0,
		UserId:       999,
		DepartmentId: 1,
		Status:       constant.EnterpriseMembershipStatusActive,
	}).Error)

	recorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/quota-requests/capability/1", nil)
	response := decodeEnterpriseAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	require.Contains(t, string(response.Data), `"can_submit":true`)
	require.Contains(t, string(response.Data), `"budgets":[`)
}
