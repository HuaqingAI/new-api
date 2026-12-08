package enterprise

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	managementcontroller "github.com/QuantumNous/new-api/controller"
	dtoenterprise "github.com/QuantumNous/new-api/dto/enterprise"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	entservice "github.com/QuantumNous/new-api/service/enterprise"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func setupUsageRankingTest(t *testing.T) (*gin.Engine, *gorm.DB) {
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
		t.Fatalf("unsupported ranking test dialect %q", dialect)
	}
	db, err := gorm.Open(dialector, &gorm.Config{})
	require.NoError(t, err)
	oldDatabaseType := common.MainDatabaseType()
	switch db.Dialector.Name() {
	case "mysql":
		common.SetMainDatabaseType(common.DatabaseTypeMySQL)
	case "postgres":
		common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)
	default:
		common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	}
	t.Cleanup(func() { common.SetMainDatabaseType(oldDatabaseType) })
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&entmodel.Department{}, &entmodel.UsageSnapshot{}, &entmodel.UsageScopeSnapshot{}))
	tx := db.Begin()
	require.NoError(t, tx.Error)
	oldDB := model.DB
	model.DB = tx
	t.Cleanup(func() {
		model.DB = oldDB
		require.NoError(t, tx.Rollback().Error)
	})
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("role", common.RoleAdminUser)
		c.Next()
	})
	router.GET("/api/enterprise/usage/department-ranking", middleware.EnterpriseAdmin(), GetDepartmentUsageRanking)
	return router, tx
}

func seedUsageControllerHourlyFacts(t *testing.T, db *gorm.DB, from, to int64, facts []entmodel.CostHourFact) {
	t.Helper()
	dataset := entmodel.CostFactDataset{SourceStoreID: entmodel.CostFactSourceStoreID(), FactVersion: entmodel.CostFactVersion, State: "active", BootstrapFrom: from, BootstrapTo: to, LiveStart: to, LivePlannedThrough: to}
	require.NoError(t, db.Create(&dataset).Error)
	require.NoError(t, db.Create(&model.Option{Key: entservice.UsageAggregationWatermarkOptionKey(0), Value: strconv.FormatInt(to, 10)}).Error)
	for hour := from; hour < to; hour += 3600 {
		require.NoError(t, db.Create(&entmodel.CostFactWindow{
			DatasetID: dataset.ID, HourStart: hour, HourEnd: hour + 3600,
			State: "ready", ActiveGeneration: fmt.Sprintf("controller-hour-%d", hour),
		}).Error)
	}
	for i := range facts {
		fact := &facts[i]
		fact.DatasetID = dataset.ID
		fact.Generation = fmt.Sprintf("controller-hour-%d", fact.HourStart)
		fact.BucketKey = fmt.Sprintf("controller-bucket-%d", i)
		fact.SegmentFrom, fact.SegmentTo = fact.HourStart, fact.HourStart+3600
		fact.NormalPositiveQuota = "0"
		if fact.DirectDepartmentIDs == "" {
			fact.DirectDepartmentIDs = "[]"
		}
		require.NoError(t, db.Create(fact).Error)
	}
}

func TestUsageRankingAPIReadsSubtreesAtEveryDepthAndSortsByQuota(t *testing.T) {
	router, db := setupUsageRankingTest(t)
	root, child, grandchild, fourth := 1, 11, 111, 1111
	require.NoError(t, db.Create(&[]entmodel.Department{
		{Id: 1, Name: "Root A"},
		{Id: 2, Name: "Root B"},
		{Id: 3, Name: "Zero usage", Status: 2, DeletedAt: 1},
		{Id: 11, ParentId: &root, Name: "Child A"},
		{Id: 12, ParentId: &root, Name: "Child B"},
		{Id: 111, ParentId: &child, Name: "Third level"},
		{Id: 1111, ParentId: &grandchild, Name: "Fourth level"},
		{Id: 11111, ParentId: &fourth, Name: "Fifth level"},
		{Id: 50, TenantId: 1, Name: "Another tenant"},
	}).Error)
	const from, middle, to int64 = 1700000000, 1700003600, 1700007200
	for _, fixture := range []struct {
		departmentID int
		start, end   int64
		requests     int64
		quota        int64
		users        []int
	}{
		{1, from, middle, 1, 100, []int{10, 11}},
		{1, middle, to, 1, 100, []int{10}},
		{2, from, middle, 100, 50, []int{12}},
		{11, from, middle, 10, 150, []int{10}},
		{12, from, middle, 20, 150, []int{10}},
	} {
		snapshot := entmodel.UsageScopeSnapshot{
			TenantId: 0, ScopeType: entmodel.UsageScopeTypeDepartment,
			ScopeKey: "department:" + strconv.Itoa(fixture.departmentID), DepartmentId: &fixture.departmentID,
			WindowStart: fixture.start, WindowEnd: fixture.end, RequestCount: fixture.requests,
			PromptTokens: fixture.requests * 10, CompletionTokens: fixture.requests * 2, Quota: fixture.quota,
		}
		require.NoError(t, snapshot.SetModelDistribution(nil))
		require.NoError(t, snapshot.SetUserIds(fixture.users))
		require.NoError(t, db.Create(&snapshot).Error)
	}
	response := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet,
		"/api/enterprise/usage/department-ranking?from=1700000000&to=1700007200&summary_sort=requests", nil))
	require.True(t, response.Success, response.Message)
	var ranking dtoenterprise.DepartmentUsageRankingResponse
	require.NoError(t, common.Unmarshal(response.Data, &ranking))
	assert.Equal(t, 0, ranking.TenantId)
	assert.Nil(t, ranking.ParentId)
	assert.Equal(t, from, ranking.From)
	assert.Equal(t, to, ranking.To)
	assert.Equal(t, "subtree", ranking.MetricBasis)
	assert.Equal(t, "quota", ranking.SortField)
	assert.Equal(t, "desc", ranking.SortOrder)
	assert.Regexp(t, `^sha256:[0-9a-f]{64}$`, ranking.StructureVersion)
	assert.Equal(t, to, ranking.DataThrough)
	assert.False(t, ranking.IsPartial)
	require.Len(t, ranking.Items, 3)
	assert.Equal(t, []int{1, 2, 3}, []int{ranking.Items[0].DeptId, ranking.Items[1].DeptId, ranking.Items[2].DeptId})
	assert.Equal(t, int64(2), ranking.Items[0].RequestCount)
	assert.Equal(t, int64(20), ranking.Items[0].PromptTokens)
	assert.Equal(t, int64(4), ranking.Items[0].CompletionTokens)
	assert.Equal(t, int64(200), ranking.Items[0].Quota)
	assert.Equal(t, int64(2), ranking.Items[0].UserCount)
	assert.True(t, ranking.Items[0].HasChildren)
	assert.False(t, ranking.Items[2].HasChildren)
	assert.Equal(t, int64(0), ranking.Items[2].Quota)
	assert.Equal(t, 2, ranking.Items[2].Status)
	rootVersion := ranking.StructureVersion

	for _, fixture := range []struct {
		parent int
		ids    []int
	}{
		{1, []int{12, 11}},
		{11, []int{111}},
		{111, []int{1111}},
		{1111, []int{11111}},
		{11111, []int{}},
	} {
		t.Run(fmt.Sprintf("parent_%d", fixture.parent), func(t *testing.T) {
			result := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet,
				fmt.Sprintf("/api/enterprise/usage/department-ranking?parent_id=%d&from=%d&to=%d", fixture.parent, from, to), nil))
			require.True(t, result.Success, result.Message)
			var branch dtoenterprise.DepartmentUsageRankingResponse
			require.NoError(t, common.Unmarshal(result.Data, &branch))
			require.NotNil(t, branch.ParentId)
			assert.Equal(t, fixture.parent, *branch.ParentId)
			assert.Equal(t, rootVersion, branch.StructureVersion)
			require.NotNil(t, branch.Items)
			ids := make([]int, 0, len(branch.Items))
			for _, item := range branch.Items {
				ids = append(ids, item.DeptId)
				require.NotNil(t, item.ParentId)
				assert.Equal(t, fixture.parent, *item.ParentId)
			}
			assert.Equal(t, fixture.ids, ids)
			if fixture.parent == 1 {
				assert.True(t, branch.IsPartial)
				assert.Equal(t, middle, branch.DataThrough)
				assert.Equal(t, int64(300), branch.Items[0].Quota+branch.Items[1].Quota)
				assert.Equal(t, int64(1), branch.Items[0].UserCount)
			}
		})
	}
	empty := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet,
		"/api/enterprise/usage/department-ranking?tenant_id=99&from=1700000000&to=1700007200", nil))
	require.True(t, empty.Success, empty.Message)
	require.NoError(t, common.Unmarshal(empty.Data, &ranking))
	assert.Equal(t, 99, ranking.TenantId)
	assert.NotNil(t, ranking.Items)
	assert.Empty(t, ranking.Items)
}

func TestUsageRankingAPIRejectsInvalidQueriesAndForeignParents(t *testing.T) {
	router, db := setupUsageRankingTest(t)
	require.NoError(t, db.Create(&entmodel.Department{Id: 50, TenantId: 1, Name: "Another tenant"}).Error)
	for _, query := range []string{
		"", "from=0&to=2", "from=2&to=2", "from=3&to=2", "from=x&to=2",
		"from=1&to=2&parent_id=", "from=1&to=2&parent_id=0", "from=1&to=2&parent_id=-1",
		"from=1&to=2&parent_id=x", "from=1&to=2&parent_id=1.5", "from=1&to=2&parent_id=1&parent_id=2",
		"from=1&to=2&tenant_id=-1", "from=1&to=2&tenant_id=x", "from=1&to=2&parent_id=50",
		"from=1&to=2&include_cost=true&cost_read_mode=unknown",
		"from=1&to=2&cost_read_mode=hourly_facts_v1",
		"from=1&to=2&include_cost=false&cost_read_mode=hourly_facts_v1",
	} {
		t.Run(query, func(t *testing.T) {
			response := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet,
				"/api/enterprise/usage/department-ranking?"+query, nil))
			assert.False(t, response.Success)
			assert.NotEmpty(t, response.Message)
		})
	}
	denied := gin.New()
	denied.GET("/api/enterprise/usage/department-ranking", middleware.EnterpriseAdmin(), GetDepartmentUsageRanking)
	response := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, denied, http.MethodGet,
		"/api/enterprise/usage/department-ranking?from=1&to=2", nil))
	assert.False(t, response.Success)
}

func TestUsageFactsAPIKeepsQuotaAndNullableCostsWithoutReadingSourceLogs(t *testing.T) {
	router, db := setupUsageRankingTest(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &entmodel.UsageCostQueryContext{}, &entmodel.CostFactDataset{}, &entmodel.CostFactPlan{}, &entmodel.CostFactWindow{}, &entmodel.CostFactSourceEvent{}))
	oldLogDB := model.LOG_DB
	model.LOG_DB = db
	t.Cleanup(func() { model.LOG_DB = oldLogDB })
	// There is deliberately no logs table: a miss must remain a successful
	// snapshot read instead of falling back to the raw consumption source.
	from, err := model.ParseCostDate("2026-11-01")
	require.NoError(t, err)
	to := from + 86400
	require.NoError(t, db.Create(&model.Option{Key: entservice.UsageAggregationWatermarkOptionKey(0), Value: strconv.FormatInt(to, 10)}).Error)
	departmentID := 1
	require.NoError(t, db.Create(&entmodel.Department{Id: departmentID, Name: "Ready quota"}).Error)
	snapshot := entmodel.UsageScopeSnapshot{TenantId: 0, ScopeType: entmodel.UsageScopeTypeDepartment, ScopeKey: "department:1", DepartmentId: &departmentID, WindowStart: from, WindowEnd: to, RequestCount: 3, Quota: 12345}
	require.NoError(t, snapshot.SetUserIds([]int{10, 11}))
	require.NoError(t, db.Create(&snapshot).Error)
	router.GET("/api/enterprise/usage/cost-coverage", middleware.EnterpriseAdmin(), GetDepartmentUsageCostCoverage)
	query := fmt.Sprintf("from=%d&to=%d", from, to)
	response := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-ranking?"+query+"&include_cost=true&cost_read_mode=hourly_facts_v1", nil))
	require.True(t, response.Success, response.Message)
	var ranking dtoenterprise.DepartmentUsageRankingResponse
	require.NoError(t, common.Unmarshal(response.Data, &ranking))
	require.Len(t, ranking.Items, 1)
	assert.Equal(t, int64(12345), ranking.Items[0].Quota)
	assert.Equal(t, int64(3), ranking.Items[0].RequestCount)
	assert.Equal(t, int64(2), ranking.Items[0].UserCount)
	require.NotNil(t, ranking.CostCoverage)
	assert.Equal(t, "building", ranking.CostCoverage.State)
	assert.Equal(t, int64(24), ranking.CostCoverage.RequiredHours)
	assert.Nil(t, ranking.Items[0].CostUSD)
	assert.Nil(t, ranking.Items[0].KnownCostUSD)
	assert.Equal(t, "unavailable", ranking.Items[0].CostStatus)
	require.NotNil(t, ranking.CostContext)
	assert.Equal(t, "hourly_facts_v1", ranking.CostContext.CostReadMode)
	assert.Contains(t, string(response.Data), `"known_cost_usd":null`)
	coverageResponse := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/cost-coverage?"+query, nil))
	require.True(t, coverageResponse.Success, coverageResponse.Message)
	var coverage types.UsageCostCoverage
	require.NoError(t, common.Unmarshal(coverageResponse.Data, &coverage))
	assert.Equal(t, "building", coverage.State)
	assert.Equal(t, int64(24), coverage.PendingHours)
	assert.NotContains(t, string(coverageResponse.Data), "source_store_id")
	assert.NotContains(t, string(coverageResponse.Data), "user_id")
	var datasetCount int64
	require.NoError(t, db.Model(&entmodel.CostFactDataset{}).Count(&datasetCount).Error)
	assert.Zero(t, datasetCount, "reporting must not initialize a dataset or backfill")
	wrongMode := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-ranking?"+query+"&include_cost=true&cost_context_id="+ranking.CostContext.ID, nil))
	assert.False(t, wrongMode.Success)
	for _, suffix := range []string{
		fmt.Sprintf("from=%d&to=%d", from+3600, to),
		fmt.Sprintf("from=%d&to=%d&tenant_id=-1", from, to),
	} {
		invalid := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/cost-coverage?"+suffix, nil))
		assert.False(t, invalid.Success)
	}
}

func TestUsageSectionAPIsReturnIndependentSnapshotsWhileUserFactsArePending(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)
	for _, route := range []struct {
		path    string
		handler gin.HandlerFunc
	}{
		{"department-context", GetDepartmentUsageContext},
		{"department-trend", GetDepartmentUsageTrend},
		{"department-model-distribution", GetDepartmentUsageModels},
		{"department-user-ranking", GetDepartmentUsageUsers},
		{"department-children", GetDepartmentUsageChildren},
	} {
		router.GET("/api/enterprise/usage/"+route.path, middleware.EnterpriseAdmin(), route.handler)
	}
	from, err := model.ParseCostDate("2026-11-01")
	require.NoError(t, err)
	to := from + 86400
	parentID, childID := 1, 2
	require.NoError(t, db.Model(&entmodel.Department{}).Where("id = ?", childID).Update("parent_id", parentID).Error)
	for _, id := range []int{parentID, childID} {
		departmentID := id
		snapshot := entmodel.UsageScopeSnapshot{
			ScopeType: entmodel.UsageScopeTypeDepartment, ScopeKey: fmt.Sprintf("department:%d", id), DepartmentId: &departmentID,
			WindowStart: from, WindowEnd: from + 3600, RequestCount: 3, Quota: 12345, PromptTokens: 30, CompletionTokens: 6,
		}
		require.NoError(t, snapshot.SetUserIds([]int{100}))
		require.NoError(t, snapshot.SetModelDistribution([]entmodel.UsageSnapshotModelStat{{ModelName: "gpt-4o", RequestCount: 3, Quota: 12345}}))
		require.NoError(t, db.Create(&snapshot).Error)
	}
	forbidFacts := true
	const callback = "test:independent-usage-sections"
	guard := func(query *gorm.DB) {
		if query.Statement.Table == "logs" || forbidFacts && strings.HasPrefix(query.Statement.Table, "enterprise_cost_") {
			query.AddError(fmt.Errorf("independent section queried unavailable source %s", query.Statement.Table))
		}
	}
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callback, guard))
	require.NoError(t, db.Callback().Row().Before("gorm:row").Register(callback, guard))
	t.Cleanup(func() {
		require.NoError(t, db.Callback().Query().Remove(callback))
		require.NoError(t, db.Callback().Row().Remove(callback))
	})
	query := fmt.Sprintf("?dept_id=1&from=%d&to=%d&include_descendants=true", from, to)
	for _, section := range []struct {
		path string
		keys []string
	}{
		{"department-trend", []string{"trend", "scope"}},
		{"department-model-distribution", []string{"model_distribution"}},
		{"department-children", []string{"child_departments"}},
	} {
		t.Run(section.path, func(t *testing.T) {
			response := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/"+section.path+query, nil))
			require.True(t, response.Success, response.Message)
			var data map[string]any
			require.NoError(t, common.Unmarshal(response.Data, &data))
			require.Len(t, data, len(section.keys))
			for _, key := range section.keys {
				assert.Contains(t, data, key)
			}
			assert.Contains(t, string(response.Data), `"request_count":3`)
		})
	}
	contextResponse := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-context"+query, nil))
	require.True(t, contextResponse.Success, contextResponse.Message)
	contextData := decodeEnterpriseData[dtoenterprise.DepartmentUsageDetailResponse](t, contextResponse)
	assert.Equal(t, int64(3), contextData.RequestCount)
	assert.Equal(t, int64(12345), contextData.Quota)
	assert.Equal(t, []string{"alice"}, contextData.RecentLogsEntry.Filters.UsernameOptions)
	assert.Empty(t, contextData.Trend)
	assert.Empty(t, contextData.ModelDistribution)
	assert.Empty(t, contextData.UserRanking)
	assert.Empty(t, contextData.ChildDepartments)
	forbidFacts = false
	require.NoError(t, db.Create(&model.Option{Key: entservice.UsageAggregationWatermarkOptionKey(0), Value: strconv.FormatInt(to, 10)}).Error)
	usersResponse := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-user-ranking"+query+"&include_cost=true&cost_read_mode=hourly_facts_v1", nil))
	require.True(t, usersResponse.Success, usersResponse.Message)
	users := decodeEnterpriseData[dtoenterprise.DepartmentUsageUserRankingResponse](t, usersResponse)
	require.NotNil(t, users.UserRankingCoverage)
	assert.Equal(t, "building", users.UserRankingCoverage.State)
	assert.Empty(t, users.UserRanking)
	var userFields map[string]any
	require.NoError(t, common.Unmarshal(usersResponse.Data, &userFields))
	assert.Len(t, userFields, 2)
	assert.Contains(t, userFields, "user_ranking")
	assert.Contains(t, userFields, "user_ranking_coverage")
	exportResponse := performEnterpriseRequest(t, router, http.MethodGet, fmt.Sprintf("/api/enterprise/usage/export?department_id=1&from=%d&to=%d&include_descendants=true", from, to), nil)
	assert.Equal(t, http.StatusOK, exportResponse.Code)
	var exportFailure struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, common.Unmarshal(exportResponse.Body.Bytes(), &exportFailure))
	assert.False(t, exportFailure.Success)
	assert.Equal(t, "HOURLY_USAGE_NOT_READY", exportFailure.Code)
	childrenResponse := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-children"+query+"&include_cost=true&cost_read_mode=hourly_facts_v1", nil))
	require.True(t, childrenResponse.Success, childrenResponse.Message)
	children := decodeEnterpriseData[dtoenterprise.DepartmentUsageChildrenResponse](t, childrenResponse)
	require.Len(t, children.ChildDepartments, 1)
	assert.Equal(t, int64(3), children.ChildDepartments[0].RequestCount)
	require.NotNil(t, children.CostCoverage)
	assert.Equal(t, "building", children.CostCoverage.State)
	assert.Nil(t, children.ChildDepartments[0].KnownCostUSD)
}

func TestCostFactControlAPIKeepsReceiptsAndUnmaterializedPlanProgress(t *testing.T) {
	router, db := setupUsageRankingTest(t)
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &entmodel.CostFactDataset{}, &entmodel.CostFactPlan{}, &entmodel.CostFactWindow{}, &entmodel.CostFactSourceEvent{}))
	from, err := model.ParseCostDate("2026-11-01")
	require.NoError(t, err)
	to := from + 30*86400
	dataset := entmodel.CostFactDataset{SourceStoreID: entmodel.CostFactSourceStoreID(), FactVersion: entmodel.CostFactVersion, State: "active", BootstrapFrom: from, BootstrapTo: to, LiveStart: to, LivePlannedThrough: to}
	require.NoError(t, db.Create(&dataset).Error)
	require.NoError(t, db.Create(&entmodel.CostFactPlan{DatasetID: dataset.ID, Kind: "bootstrap", State: "pending", From: from, To: to, TotalHours: 720, MaterializedFrom: to}).Error)
	require.NoError(t, db.Create(&entmodel.CostFactWindow{DatasetID: dataset.ID, HourStart: from, HourEnd: from + 3600, State: "ready", ActiveGeneration: "controller-fixture"}).Error)
	router.POST("/api/system-task/cost-facts/requests", managementcontroller.RequestCostFactOperation)
	router.GET("/api/system-task/cost-facts/summary", managementcontroller.GetCostFactSummary)
	request := entservice.CostFactControlRequest{Operation: "pause_history", RequestKey: "CaseSensitiveReceipt", DatasetID: strconv.FormatInt(dataset.ID, 10)}
	var receipt entservice.CostFactRequestResult
	for range 2 {
		recorder := performEnterpriseRequest(t, router, http.MethodPost, "/api/system-task/cost-facts/requests", request)
		require.Equal(t, http.StatusAccepted, recorder.Code)
		var response enterpriseAPIResponse
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
		require.True(t, response.Success, response.Message)
		var actual entservice.CostFactRequestResult
		require.NoError(t, common.Unmarshal(response.Data, &actual))
		if receipt.RequestID != "" {
			assert.Equal(t, receipt.RequestID, actual.RequestID)
		}
		receipt = actual
	}
	request.RequestKey = "casesensitivereceipt"
	differentRecorder := performEnterpriseRequest(t, router, http.MethodPost, "/api/system-task/cost-facts/requests", request)
	require.Equal(t, http.StatusAccepted, differentRecorder.Code)
	var different enterpriseAPIResponse
	require.NoError(t, common.Unmarshal(differentRecorder.Body.Bytes(), &different))
	require.True(t, different.Success, different.Message)
	var second entservice.CostFactRequestResult
	require.NoError(t, common.Unmarshal(different.Data, &second))
	assert.NotEqual(t, receipt.RequestID, second.RequestID, "request keys retain case in every database collation")
	request.Operation = "resume_history"
	conflict := performEnterpriseRequest(t, router, http.MethodPost, "/api/system-task/cost-facts/requests", request)
	assert.Equal(t, http.StatusConflict, conflict.Code)
	summaryResponse := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet, "/api/system-task/cost-facts/summary", nil))
	require.True(t, summaryResponse.Success, summaryResponse.Message)
	var summary entservice.CostFactSummary
	require.NoError(t, common.Unmarshal(summaryResponse.Data, &summary))
	assert.Equal(t, int64(720), summary.TotalHours, "unmaterialized hours belong to the fixed plan denominator")
	assert.Equal(t, int64(1), summary.ReadyHours)
	require.NotNil(t, summary.Dataset)
	assert.True(t, summary.Dataset.PauseHistory)
	assert.False(t, summary.Dataset.Paused, "pausing history must keep the live lane enabled")
	request.Operation, request.RequestKey, request.From, request.To = "rebuild", "repair-published-hour", from, from+3600
	repair := performEnterpriseRequest(t, router, http.MethodPost, "/api/system-task/cost-facts/requests", request)
	require.Equal(t, http.StatusAccepted, repair.Code)
	summaryResponse = decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet, "/api/system-task/cost-facts/summary", nil))
	require.True(t, summaryResponse.Success, summaryResponse.Message)
	require.NoError(t, common.Unmarshal(summaryResponse.Data, &summary))
	assert.Equal(t, int64(720), summary.TotalHours)
	assert.Zero(t, summary.ReadyHours, "the durable repair intent fences readiness before the worker expands it")
}

func TestUsageRankingAPIRejectsInvalidDepartmentForests(t *testing.T) {
	for _, fixture := range []struct {
		name    string
		parents map[int]int
	}{
		{"self_parent", map[int]int{1: 1}},
		{"cycle", map[int]int{1: 2, 2: 1}},
		{"missing_parent", map[int]int{1: 9}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			router, db := setupUsageRankingTest(t)
			for id, parent := range fixture.parents {
				require.NoError(t, db.Create(&entmodel.Department{Id: id, Name: strconv.Itoa(id), ParentId: &parent}).Error)
			}
			response := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet,
				"/api/enterprise/usage/department-ranking?from=1&to=2", nil))
			assert.False(t, response.Success)
			assert.Equal(t, "Department hierarchy is invalid. Please check the organization data.", response.Message)
		})
	}
}

func TestUsageRankingStructureVersionChangesOnlyWithOrganization(t *testing.T) {
	router, db := setupUsageRankingTest(t)
	require.NoError(t, db.Create(&entmodel.Department{Id: 1, Name: "Root"}).Error)
	query := "/api/enterprise/usage/department-ranking?from=1700000000&to=1700007200"
	initial := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet, query, nil))
	require.True(t, initial.Success, initial.Message)
	var before dtoenterprise.DepartmentUsageRankingResponse
	require.NoError(t, common.Unmarshal(initial.Data, &before))
	departmentID := 1
	snapshot := entmodel.UsageScopeSnapshot{
		ScopeKey: "department:1", ScopeType: entmodel.UsageScopeTypeDepartment, DepartmentId: &departmentID,
		WindowStart: 1700000000, WindowEnd: 1700003600, RequestCount: 1, Quota: 10,
	}
	require.NoError(t, snapshot.SetModelDistribution(nil))
	require.NoError(t, snapshot.SetUserIds([]int{10}))
	require.NoError(t, db.Create(&snapshot).Error)
	updated := decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet, query, nil))
	require.True(t, updated.Success, updated.Message)
	var after dtoenterprise.DepartmentUsageRankingResponse
	require.NoError(t, common.Unmarshal(updated.Data, &after))
	assert.Equal(t, before.StructureVersion, after.StructureVersion)
	assert.Equal(t, int64(10), after.Items[0].Quota)
	for _, change := range []map[string]any{{"name": "Renamed"}, {"status": 2}} {
		before = after
		require.NoError(t, db.Model(&entmodel.Department{}).Where("id = ?", 1).Updates(change).Error)
		updated = decodeEnterpriseAPIResponse(t, performEnterpriseRequest(t, router, http.MethodGet, query, nil))
		require.True(t, updated.Success, updated.Message)
		require.NoError(t, common.Unmarshal(updated.Data, &after))
		assert.NotEqual(t, before.StructureVersion, after.StructureVersion)
	}
}

func TestUsageSummaryAPIValidatesTimeRangeAndNormalizesArrays(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)

	require.NoError(t, db.Create(&entmodel.UsageSnapshot{
		TenantId:          0,
		DeptId:            nil,
		DeptName:          "",
		WindowStart:       1700000000,
		WindowEnd:         1700003600,
		RequestCount:      1,
		PromptTokens:      10,
		CompletionTokens:  5,
		Quota:             20,
		UserCount:         1,
		ModelDistribution: "",
	}).Error)

	invalidRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-summary?from=bad&to=1700003600", nil)
	invalidResponse := decodeEnterpriseAPIResponse(t, invalidRecorder)
	require.False(t, invalidResponse.Success)
	require.Equal(t, "common.invalid_params", invalidResponse.Message)

	rangeRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-summary?from=1700003600&to=1700000000", nil)
	rangeResponse := decodeEnterpriseAPIResponse(t, rangeRecorder)
	require.False(t, rangeResponse.Success)
	require.Equal(t, "common.invalid_params", rangeResponse.Message)

	okRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-summary?from=1700000000&to=1700003600", nil)
	okResponse := decodeEnterpriseAPIResponse(t, okRecorder)
	require.True(t, okResponse.Success, okResponse.Message)
	require.Contains(t, okRecorder.Body.String(), `"dept_name":"未归属"`)
	require.Contains(t, okRecorder.Body.String(), `"model_distribution":[]`)

	var payload dtoenterprise.DepartmentUsageSummaryResponse
	require.NoError(t, common.Unmarshal(okResponse.Data, &payload))
	require.Len(t, payload.Items, 1)
	require.NotNil(t, payload.Items[0].ModelDistribution)
	require.Equal(t, int64(1700000000), payload.Items[0].WindowStart)
	require.Equal(t, int64(1700003600), payload.Items[0].WindowEnd)
}

func TestUsageSummaryAPIAppliesRequestedSummarySort(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)

	engineerID := 1
	securityID := 2
	engineer := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           &engineerID,
		DeptName:         "Engineering",
		WindowStart:      1714521600,
		WindowEnd:        1714608000,
		RequestCount:     9,
		PromptTokens:     90,
		CompletionTokens: 20,
		Quota:            300,
	}
	require.NoError(t, engineer.SetModelDistribution(nil))
	require.NoError(t, engineer.SetUserIds([]int{100, 101, 102}))

	security := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           &securityID,
		DeptName:         "Security",
		WindowStart:      1714521600,
		WindowEnd:        1714608000,
		RequestCount:     3,
		PromptTokens:     30,
		CompletionTokens: 10,
		Quota:            100,
	}
	require.NoError(t, security.SetModelDistribution(nil))
	require.NoError(t, security.SetUserIds([]int{103}))
	require.NoError(t, db.Create(&engineer).Error)
	require.NoError(t, db.Create(&security).Error)

	recorder := performEnterpriseRequest(
		t,
		router,
		http.MethodGet,
		"/api/enterprise/usage/department-summary?from=1714521600&to=1714608000&summary_sort=users&summary_order=asc",
		nil,
	)
	response := decodeEnterpriseAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	var payload dtoenterprise.DepartmentUsageSummaryResponse
	require.NoError(t, common.Unmarshal(response.Data, &payload))
	require.Len(t, payload.Items, 2)
	require.Equal(t, "Security", payload.Items[0].DeptName)
	require.Equal(t, "Engineering", payload.Items[1].DeptName)
}

func TestUsageDashboardAndPeersAPIReadScopeSnapshots(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)
	parentID := 1
	require.NoError(t, db.Model(&entmodel.Department{}).Where("id = ?", 2).Update("parent_id", parentID).Error)
	require.NoError(t, db.Create(&entmodel.Department{
		Id:       3,
		TenantId: 0,
		Name:     "Reliability",
		ParentId: &parentID,
		Status:   constant.EnterpriseDepartmentStatusActive,
	}).Error)
	securityID := 2
	require.NoError(t, db.Create(&entmodel.Department{
		Id:       4,
		TenantId: 0,
		Name:     "Authentication",
		ParentId: &securityID,
		Status:   constant.EnterpriseDepartmentStatusActive,
	}).Error)

	departmentID := 1
	tenantSnapshot := entmodel.UsageScopeSnapshot{
		TenantId:         0,
		ScopeType:        entmodel.UsageScopeTypeTenant,
		ScopeKey:         entmodel.UsageScopeTypeTenant,
		WindowStart:      1700000000,
		WindowEnd:        1700003600,
		RequestCount:     2,
		PromptTokens:     20,
		CompletionTokens: 10,
		Quota:            60,
	}
	require.NoError(t, tenantSnapshot.SetModelDistribution(nil))
	require.NoError(t, tenantSnapshot.SetUserIds([]int{100, 101}))
	departmentSnapshot := entmodel.UsageScopeSnapshot{
		TenantId:         0,
		ScopeType:        entmodel.UsageScopeTypeDepartment,
		ScopeKey:         "department:1",
		DepartmentId:     &departmentID,
		DepartmentName:   "Engineering",
		WindowStart:      1700000000,
		WindowEnd:        1700003600,
		RequestCount:     2,
		PromptTokens:     20,
		CompletionTokens: 10,
		Quota:            60,
	}
	require.NoError(t, departmentSnapshot.SetModelDistribution(nil))
	require.NoError(t, departmentSnapshot.SetUserIds([]int{100, 101}))
	require.NoError(t, db.Create(&tenantSnapshot).Error)
	require.NoError(t, db.Create(&departmentSnapshot).Error)

	for _, child := range []struct {
		id           int
		name         string
		requestCount int64
	}{
		{id: 2, name: "Security", requestCount: 2},
		{id: 3, name: "Reliability", requestCount: 1},
	} {
		childID := child.id
		snapshot := entmodel.UsageScopeSnapshot{
			TenantId:       0,
			ScopeType:      entmodel.UsageScopeTypeDepartment,
			ScopeKey:       "department:" + strconv.Itoa(child.id),
			DepartmentId:   &childID,
			DepartmentName: child.name,
			WindowStart:    1700000000,
			WindowEnd:      1700003600,
			RequestCount:   child.requestCount,
		}
		require.NoError(t, snapshot.SetModelDistribution(nil))
		require.NoError(t, snapshot.SetUserIds([]int{child.id + 98}))
		require.NoError(t, db.Create(&snapshot).Error)
	}
	grandchildID := 4
	grandchildSnapshot := entmodel.UsageScopeSnapshot{
		TenantId:       0,
		ScopeType:      entmodel.UsageScopeTypeDepartment,
		ScopeKey:       "department:4",
		DepartmentId:   &grandchildID,
		DepartmentName: "Authentication",
		WindowStart:    1700000000,
		WindowEnd:      1700003600,
		RequestCount:   1,
	}
	require.NoError(t, grandchildSnapshot.SetModelDistribution(nil))
	require.NoError(t, grandchildSnapshot.SetUserIds([]int{100}))
	require.NoError(t, db.Create(&grandchildSnapshot).Error)

	overviewRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-overview?from=1700000000&to=1700003600", nil)
	overviewResponse := decodeEnterpriseAPIResponse(t, overviewRecorder)
	require.True(t, overviewResponse.Success, overviewResponse.Message)
	var overview dtoenterprise.DepartmentUsageOverviewResponse
	require.NoError(t, common.Unmarshal(overviewResponse.Data, &overview))
	assert.Equal(t, int64(2), overview.Metrics.RequestCount)
	require.Len(t, overview.Items, 1)
	assert.Equal(t, "Engineering", overview.Items[0].DeptName)
	require.Len(t, overview.SecondLevelItems, 2)
	assert.Equal(t, []string{"Security", "Reliability"}, []string{overview.SecondLevelItems[0].DeptName, overview.SecondLevelItems[1].DeptName})
	assert.Equal(t, []int64{2, 1}, []int64{overview.SecondLevelItems[0].RequestCount, overview.SecondLevelItems[1].RequestCount})
	require.Len(t, overview.Trend, 1)

	peersRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-peers?department_id=2&from=1700000000&to=1700003600&include_descendants=true", nil)
	peersResponse := decodeEnterpriseAPIResponse(t, peersRecorder)
	require.True(t, peersResponse.Success, peersResponse.Message)
	var peers dtoenterprise.DepartmentUsagePeersResponse
	require.NoError(t, common.Unmarshal(peersResponse.Data, &peers))
	assert.Equal(t, "Engineering", peers.ParentDepartmentName)
	require.Len(t, peers.Items, 2)
	assert.Equal(t, []string{"Security", "Reliability"}, []string{peers.Items[0].DeptName, peers.Items[1].DeptName})
}

func TestUsageExportAPIStreamsCSVWithHeadersAndSorting(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	oldQuotaDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 100
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldQuotaDisplayType
	})

	parentID := 9
	require.NoError(t, db.Create(&entmodel.Department{
		Id:       parentID,
		TenantId: 0,
		Name:     "Platform",
		Status:   constant.EnterpriseDepartmentStatusActive,
	}).Error)

	deptID := 1
	require.NoError(t, db.Model(&entmodel.Department{}).Where("id = ?", deptID).Updates(map[string]any{
		"parent_id": &parentID,
	}).Error)

	snapshotA := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           &deptID,
		DeptName:         "Engineering",
		WindowStart:      1714521600,
		WindowEnd:        1714608000,
		RequestCount:     5,
		PromptTokens:     50,
		CompletionTokens: 10,
		Quota:            120,
	}
	require.NoError(t, snapshotA.SetModelDistribution(nil))
	require.NoError(t, snapshotA.SetUserIds([]int{100, 101}))
	snapshotB := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           nil,
		DeptName:         "",
		WindowStart:      1714521600,
		WindowEnd:        1714608000,
		RequestCount:     2,
		PromptTokens:     20,
		CompletionTokens: 4,
		Quota:            40,
	}
	require.NoError(t, snapshotB.SetModelDistribution(nil))
	require.NoError(t, snapshotB.SetUserIds([]int{999}))
	require.NoError(t, db.Create(&snapshotA).Error)
	require.NoError(t, db.Create(&snapshotB).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{
			UserId:           100,
			Username:         "alice-log",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o",
			Quota:            80,
			PromptTokens:     30,
			CompletionTokens: 10,
			CreatedAt:        1714521700,
		},
		{
			UserId:           100,
			Username:         "alice-log",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o",
			Quota:            40,
			PromptTokens:     10,
			CompletionTokens: 5,
			CreatedAt:        1714521800,
		},
		{
			UserId:           101,
			Username:         "bob-log",
			Type:             model.LogTypeConsume,
			ModelName:        "gpt-4o",
			Quota:            200,
			PromptTokens:     60,
			CompletionTokens: 20,
			CreatedAt:        1714521900,
		},
	}).Error)
	rootScope := entmodel.UsageScopeSnapshot{
		TenantId:         0,
		ScopeKey:         "department:9",
		ScopeType:        entmodel.UsageScopeTypeDepartment,
		DepartmentId:     &parentID,
		DepartmentName:   "Platform",
		WindowStart:      1714521600,
		WindowEnd:        1714608000,
		RequestCount:     5,
		PromptTokens:     50,
		CompletionTokens: 10,
		Quota:            120,
	}
	require.NoError(t, rootScope.SetModelDistribution(nil))
	require.NoError(t, rootScope.SetUserIds([]int{100, 101}))
	require.NoError(t, db.Create(&rootScope).Error)

	seedUsageControllerHourlyFacts(t, db, 1714521600, 1714608000, []entmodel.CostHourFact{
		{HourStart: 1714521600, UserID: 100, RawRequestCount: "2", RawQuota: "120", RawPromptTokens: "40", RawCompletionTokens: "15"},
		{HourStart: 1714521600, UserID: 101, RawRequestCount: "1", RawQuota: "200", RawPromptTokens: "60", RawCompletionTokens: "20"},
	})

	recorder := performEnterpriseRequest(
		t,
		router,
		http.MethodGet,
		"/api/enterprise/usage/export?from=1714521600&to=1714608000&sort=requests",
		nil,
	)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "text/csv; charset=utf-8", recorder.Header().Get("Content-Type"))
	contentDisposition := recorder.Header().Get("Content-Disposition")
	require.Contains(t, contentDisposition, `attachment; filename="department-usage.csv"`)
	require.Contains(t, contentDisposition, `filename*=UTF-8''%E9%83%A8%E9%97%A8%E7%94%A8%E9%87%8F-%E5%85%A8%E5%85%AC%E5%8F%B8-20240501-20240502.csv`)

	body := recorder.Body.String()
	require.True(t, strings.HasPrefix(body, "\ufeff"))
	body = strings.TrimPrefix(body, "\ufeff")
	require.NotContains(t, body, "# 注意")
	require.Contains(t, body, "部门 ID,部门名称,周期开始,周期结束,用户 ID,用户名,显示名称,请求数,输入 Tokens,输出 Tokens,总 Tokens,额度")
	startDate := time.Unix(1714521600, 0).Format("2006-01-02")
	endDate := time.Unix(1714608000-1, 0).Format("2006-01-02")
	require.Contains(t, body, ",全公司,"+startDate+","+endDate+",100,alice,Alice,2,40,15,55,$1.2")

	lines := strings.Split(strings.TrimSpace(body), "\n")
	require.GreaterOrEqual(t, len(lines), 2)
	require.Equal(t, "部门 ID,部门名称,周期开始,周期结束,用户 ID,用户名,显示名称,请求数,输入 Tokens,输出 Tokens,总 Tokens,额度", lines[0])
	require.NotContains(t, body, "null")
	require.NotContains(t, body, "<nil>")
}

func TestUsageExportAPIRejectsInvalidRange(t *testing.T) {
	router, _ := setupEnterpriseControllerTest(t)

	invalidFromRecorder := performEnterpriseRequest(
		t,
		router,
		http.MethodGet,
		"/api/enterprise/usage/export?from=bad&to=1714608000",
		nil,
	)
	invalidFromResponse := decodeEnterpriseAPIResponse(t, invalidFromRecorder)
	require.False(t, invalidFromResponse.Success)
	require.Equal(t, "common.invalid_params", invalidFromResponse.Message)

	invalidRangeRecorder := performEnterpriseRequest(
		t,
		router,
		http.MethodGet,
		"/api/enterprise/usage/export?from=1714608000&to=1714521600",
		nil,
	)
	invalidRangeResponse := decodeEnterpriseAPIResponse(t, invalidRangeRecorder)
	require.False(t, invalidRangeResponse.Success)
	require.Equal(t, "common.invalid_params", invalidRangeResponse.Message)
}

func TestUsageDetailAPIValidatesTimeRangeAndNormalizesArrays(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)

	deptID := 1
	require.NoError(t, db.Create(&entmodel.UsageSnapshot{
		TenantId:          0,
		DeptId:            &deptID,
		DeptName:          "Engineering",
		WindowStart:       1699999200,
		WindowEnd:         1700002800,
		RequestCount:      1,
		PromptTokens:      10,
		CompletionTokens:  5,
		Quota:             20,
		UserCount:         1,
		ModelDistribution: "",
		UserIds:           "[100]",
	}).Error)
	require.NoError(t, db.Create(&model.Log{
		Id:               1,
		UserId:           100,
		Username:         "alice",
		Type:             model.LogTypeConsume,
		ModelName:        "gpt-4o",
		Quota:            20,
		PromptTokens:     10,
		CompletionTokens: 5,
		CreatedAt:        1699999300,
	}).Error)
	require.NoError(t, db.Create(&entmodel.UserDepartment{
		TenantId:       0,
		UserId:         100,
		DepartmentId:   1,
		ExternalSource: constant.EnterpriseExternalSourceManual,
		Status:         constant.EnterpriseMembershipStatusActive,
		JoinedAt:       0,
		LeftAt:         0,
	}).Error)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 100).Updates(map[string]any{
		"username":     "alice_ops",
		"display_name": "Alice Zhang",
	}).Error)

	invalidRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-detail?dept_id=bad&from=1699999200&to=1700002800", nil)
	invalidResponse := decodeEnterpriseAPIResponse(t, invalidRecorder)
	require.False(t, invalidResponse.Success)
	require.Equal(t, "common.invalid_params", invalidResponse.Message)

	missingDeptRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-detail?from=1699999200&to=1700002800", nil)
	missingDeptResponse := decodeEnterpriseAPIResponse(t, missingDeptRecorder)
	require.False(t, missingDeptResponse.Success)
	require.Equal(t, "common.invalid_params", missingDeptResponse.Message)

	rangeRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-detail?dept_id=1&from=1700002800&to=1699999200", nil)
	rangeResponse := decodeEnterpriseAPIResponse(t, rangeRecorder)
	require.False(t, rangeResponse.Success)
	require.Equal(t, "common.invalid_params", rangeResponse.Message)

	seedUsageControllerHourlyFacts(t, db, 1699999200, 1700002800, []entmodel.CostHourFact{{HourStart: 1699999200, UserID: 100, DirectDepartmentIDs: "[1]", RawRequestCount: "1", RawQuota: "20", RawPromptTokens: "10", RawCompletionTokens: "5"}})

	okRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-detail?dept_id=1&from=1699999200&to=1700002800", nil)
	okResponse := decodeEnterpriseAPIResponse(t, okRecorder)
	require.True(t, okResponse.Success, okResponse.Message)
	require.Contains(t, okRecorder.Body.String(), `"dept_name":"Engineering"`)
	require.Contains(t, okRecorder.Body.String(), `"model_distribution":[]`)
	require.Contains(t, okRecorder.Body.String(), `"user_ranking":[`)
	require.Contains(t, okRecorder.Body.String(), `"recent_logs_entry":`)
	require.Contains(t, okRecorder.Body.String(), `"username_options":["alice_ops"]`)

	var payload dtoenterprise.DepartmentUsageDetailResponse
	require.NoError(t, common.Unmarshal(okResponse.Data, &payload))
	require.Equal(t, int64(1699999200), payload.WindowStart)
	require.Equal(t, int64(1700002800), payload.WindowEnd)
	require.NotNil(t, payload.ModelDistribution)
	require.Empty(t, payload.ModelDistribution)
	require.Len(t, payload.UserRanking, 1)
	require.Equal(t, "alice_ops", payload.UserRanking[0].Username)
	require.Equal(t, "Alice Zhang", payload.UserRanking[0].DisplayName)
	require.Equal(t, int64(15), payload.UserRanking[0].TokenCount)
	require.NotNil(t, payload.Trend)
	require.Len(t, payload.Trend, 1)
	require.Equal(t, "/usage-logs/common", payload.RecentLogsEntry.Path)
	require.Equal(t, "common", payload.RecentLogsEntry.Section)
	require.Equal(t, int64(1700002799), payload.RecentLogsEntry.Filters.EndTimestamp)
	require.Equal(t, "", payload.RecentLogsEntry.Filters.Username)
	require.Equal(t, []string{"alice_ops"}, payload.RecentLogsEntry.Filters.UsernameOptions)
	require.Len(t, payload.RecentLogsEntry.Filters.UserOptions, 1)
	require.Equal(t, 100, payload.RecentLogsEntry.Filters.UserOptions[0].UserId)
	require.Equal(t, "alice_ops", payload.RecentLogsEntry.Filters.UserOptions[0].Username)
	require.Equal(t, "Alice Zhang", payload.RecentLogsEntry.Filters.UserOptions[0].DisplayName)

	var historicalLog model.Log
	require.NoError(t, db.Where("id = ?", 1).First(&historicalLog).Error)
	require.Equal(t, "alice", historicalLog.Username)
}

func TestUsageDetailAPIKeepsUsernameAndUserIDWhenDisplayNameMissing(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)

	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update("display_name", "").Error)
	deptID := 1
	require.NoError(t, db.Create(&entmodel.UsageSnapshot{
		TenantId:          0,
		DeptId:            &deptID,
		DeptName:          "Engineering",
		WindowStart:       1699999200,
		WindowEnd:         1700002800,
		RequestCount:      1,
		PromptTokens:      10,
		CompletionTokens:  5,
		Quota:             20,
		UserCount:         1,
		ModelDistribution: "",
		UserIds:           "[101]",
	}).Error)
	require.NoError(t, db.Create(&model.Log{
		Id:               2,
		UserId:           101,
		Username:         "bob",
		Type:             model.LogTypeConsume,
		ModelName:        "gpt-4o",
		Quota:            20,
		PromptTokens:     10,
		CompletionTokens: 5,
		CreatedAt:        1699999300,
	}).Error)
	require.NoError(t, db.Create(&entmodel.UserDepartment{
		TenantId:       0,
		UserId:         101,
		DepartmentId:   1,
		ExternalSource: constant.EnterpriseExternalSourceManual,
		Status:         constant.EnterpriseMembershipStatusActive,
		JoinedAt:       0,
		LeftAt:         0,
	}).Error)

	seedUsageControllerHourlyFacts(t, db, 1699999200, 1700002800, []entmodel.CostHourFact{{HourStart: 1699999200, UserID: 101, DirectDepartmentIDs: "[1]", RawRequestCount: "1", RawQuota: "20", RawPromptTokens: "10", RawCompletionTokens: "5"}})

	okRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-detail?dept_id=1&from=1699999200&to=1700002800", nil)
	okResponse := decodeEnterpriseAPIResponse(t, okRecorder)
	require.True(t, okResponse.Success, okResponse.Message)

	var payload dtoenterprise.DepartmentUsageDetailResponse
	require.NoError(t, common.Unmarshal(okResponse.Data, &payload))
	require.Len(t, payload.UserRanking, 1)
	require.Equal(t, 101, payload.UserRanking[0].UserId)
	require.Equal(t, "bob", payload.UserRanking[0].Username)
	require.Equal(t, "", payload.UserRanking[0].DisplayName)
	require.Len(t, payload.RecentLogsEntry.Filters.UserOptions, 1)
	require.Equal(t, 101, payload.RecentLogsEntry.Filters.UserOptions[0].UserId)
	require.Equal(t, "bob", payload.RecentLogsEntry.Filters.UserOptions[0].Username)
	require.Equal(t, "", payload.RecentLogsEntry.Filters.UserOptions[0].DisplayName)
	require.Equal(t, []string{"bob"}, payload.RecentLogsEntry.Filters.UsernameOptions)
}

func TestUsageDetailAPIValidatesParamsAndNormalizesArrays(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)

	deptId := 1
	snapshot := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           &deptId,
		DeptName:         "Engineering",
		WindowStart:      1700000000,
		WindowEnd:        1700003600,
		RequestCount:     1,
		PromptTokens:     10,
		CompletionTokens: 5,
		Quota:            20,
	}
	require.NoError(t, snapshot.SetModelDistribution(nil))
	require.NoError(t, snapshot.SetUserIds(nil))
	require.NoError(t, db.Create(&snapshot).Error)

	invalidRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-detail?dept_id=1&from=bad&to=1700003600", nil)
	invalidResponse := decodeEnterpriseAPIResponse(t, invalidRecorder)
	require.False(t, invalidResponse.Success)
	require.Equal(t, "common.invalid_params", invalidResponse.Message)

	missingDeptRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-detail?from=1700000000&to=1700003600", nil)
	missingDeptResponse := decodeEnterpriseAPIResponse(t, missingDeptRecorder)
	require.False(t, missingDeptResponse.Success)
	require.Equal(t, "common.invalid_params", missingDeptResponse.Message)

	okRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-detail?dept_id=1&from=1700000000&to=1700003600", nil)
	okResponse := decodeEnterpriseAPIResponse(t, okRecorder)
	require.True(t, okResponse.Success, okResponse.Message)
	require.Contains(t, okRecorder.Body.String(), `"model_distribution":[]`)
	require.Contains(t, okRecorder.Body.String(), `"user_ranking":[]`)
	require.Contains(t, okRecorder.Body.String(), `"trend":[`)

	var payload dtoenterprise.DepartmentUsageDetailResponse
	require.NoError(t, common.Unmarshal(okResponse.Data, &payload))
	require.Equal(t, "Engineering", payload.DeptName)
	require.NotNil(t, payload.ModelDistribution)
	require.Empty(t, payload.ModelDistribution)
	require.NotNil(t, payload.UserRanking)
	require.Empty(t, payload.UserRanking)
	require.NotNil(t, payload.Trend)
	require.Len(t, payload.Trend, 1)
	require.Equal(t, "/usage-logs/common", payload.RecentLogsEntry.Path)
	require.NotNil(t, payload.RecentLogsEntry.Filters.UsernameOptions)
}

func TestUsageReportConfigAPIValidatesAndPersists(t *testing.T) {
	router, db := setupEnterpriseControllerTest(t)

	invalidRecorder := performEnterpriseRequest(t, router, http.MethodPut, "/api/enterprise/usage/reports", dtoenterprise.DepartmentUsageReportConfigRequest{
		Receivers: []string{"bad-email"},
		Frequency: strPtr("daily"),
		RangeType: strPtr("last7d"),
		Enabled:   boolPtr(true),
	})
	invalidResponse := decodeEnterpriseAPIResponse(t, invalidRecorder)
	require.False(t, invalidResponse.Success)
	require.Equal(t, "enterprise.usage.report_invalid_email", invalidResponse.Message)

	missingSendRecorder := performEnterpriseRequest(t, router, http.MethodPost, "/api/enterprise/usage/reports/send", dtoenterprise.DepartmentUsageReportSendRequest{})
	missingSendResponse := decodeEnterpriseAPIResponse(t, missingSendRecorder)
	require.False(t, missingSendResponse.Success)
	require.Equal(t, "enterprise.usage.report_not_configured", missingSendResponse.Message)

	saveRecorder := performEnterpriseRequest(t, router, http.MethodPut, "/api/enterprise/usage/reports", dtoenterprise.DepartmentUsageReportConfigRequest{
		Receivers: []string{"ops@example.com", "cto@example.com"},
		Frequency: strPtr("weekly"),
		RangeType: strPtr("last30d"),
		Enabled:   boolPtr(true),
	})
	saveResponse := decodeEnterpriseAPIResponse(t, saveRecorder)
	require.True(t, saveResponse.Success, saveResponse.Message)

	var payload dtoenterprise.DepartmentUsageReportConfigResponse
	require.NoError(t, common.Unmarshal(saveResponse.Data, &payload))
	require.Equal(t, []string{"ops@example.com", "cto@example.com"}, payload.Item.Receivers)
	require.Equal(t, "weekly", payload.Item.Frequency)
	require.Equal(t, "last30d", payload.Item.RangeType)
	require.True(t, payload.Item.Enabled)

	getRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/reports", nil)
	getResponse := decodeEnterpriseAPIResponse(t, getRecorder)
	require.True(t, getResponse.Success, getResponse.Message)
	require.Contains(t, getRecorder.Body.String(), `"receivers":["ops@example.com","cto@example.com"]`)

	departmentID := 1
	departmentRecorder := performEnterpriseRequest(t, router, http.MethodPut, "/api/enterprise/usage/reports", dtoenterprise.DepartmentUsageReportConfigRequest{
		DepartmentId:       &departmentID,
		IncludeDescendants: boolPtr(true),
		Receivers:          []string{"dept@example.com"},
		Frequency:          strPtr("daily"),
		RangeType:          strPtr("last7d"),
		Enabled:            boolPtr(true),
	})
	departmentResponse := decodeEnterpriseAPIResponse(t, departmentRecorder)
	require.True(t, departmentResponse.Success, departmentResponse.Message)
	require.NoError(t, common.Unmarshal(departmentResponse.Data, &payload))
	require.NotNil(t, payload.Item.DepartmentId)
	require.Equal(t, departmentID, *payload.Item.DepartmentId)
	require.True(t, payload.Item.IncludeDescendants)
	require.Equal(t, []string{"dept@example.com"}, payload.Item.Receivers)

	departmentGetRecorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/reports?department_id=1&include_descendants=true", nil)
	departmentGetResponse := decodeEnterpriseAPIResponse(t, departmentGetRecorder)
	require.True(t, departmentGetResponse.Success, departmentGetResponse.Message)
	require.Contains(t, departmentGetRecorder.Body.String(), `"receivers":["dept@example.com"]`)
	require.NotContains(t, departmentGetRecorder.Body.String(), "ops@example.com")

	var actions []entmodel.AdminAction
	require.NoError(t, db.Order("action_id ASC").Find(&actions).Error)
	require.GreaterOrEqual(t, len(actions), 2)
	require.Equal(t, entservice.AdminActionUsageReportSet, actions[len(actions)-2].ActionType)
	require.Equal(t, entservice.AdminObjectUsageReportJob, actions[len(actions)-2].ObjectType)
	require.Contains(t, actions[len(actions)-2].Payload, "ops@example.com")
	require.Equal(t, entservice.AdminActionUsageReportSet, actions[len(actions)-1].ActionType)
	require.Equal(t, entservice.AdminObjectUsageReportJob, actions[len(actions)-1].ObjectType)
	require.Contains(t, actions[len(actions)-1].Payload, "dept@example.com")
}

func TestUsageSummaryAPIAllowsScopedDepartmentOwnerAndReturnsScopeEnvelope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	db := setupEnterpriseBudgetPermissionDB(t)
	model.DB = db
	model.LOG_DB = db
	require.NoError(t, db.Create(&model.User{Id: 201, Username: "owner", Password: "password123", AffCode: "owner-aff"}).Error)
	require.NoError(t, db.Create(&entmodel.DepartmentRole{
		TenantId:     0,
		UserId:       201,
		DepartmentId: 1,
		Role:         constant.EnterpriseDepartmentRoleDeptAdmin,
		Source:       constant.EnterpriseDepartmentRoleSourceManualGrant,
		Effect:       constant.EnterpriseDepartmentRoleEffectAllow,
		Status:       constant.EnterpriseDepartmentRoleStatusActive,
	}).Error)
	deptID := 1
	snapshot := entmodel.UsageSnapshot{
		TenantId:         0,
		DeptId:           &deptID,
		DeptName:         "Engineering",
		WindowStart:      1700000000,
		WindowEnd:        1700003600,
		RequestCount:     2,
		PromptTokens:     20,
		CompletionTokens: 10,
		Quota:            40,
	}
	require.NoError(t, snapshot.SetModelDistribution(nil))
	require.NoError(t, snapshot.SetUserIds([]int{201}))
	require.NoError(t, db.Create(&snapshot).Error)

	router.Use(func(c *gin.Context) {
		c.Set("id", 201)
		c.Set("role", common.RoleCommonUser)
		c.Next()
	})
	router.GET("/api/enterprise/usage/department-summary", GetDepartmentUsageSummary)

	recorder := performEnterpriseRequest(t, router, http.MethodGet, "/api/enterprise/usage/department-summary?department_id=1&from=1700000000&to=1700003600&include_descendants=true", nil)
	response := decodeEnterpriseAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	var payload dtoenterprise.DepartmentUsageSummaryResponse
	require.NoError(t, common.Unmarshal(response.Data, &payload))
	require.Equal(t, "Engineering", payload.Scope.DepartmentName)
	require.True(t, payload.Scope.IncludeDescendants)
	require.Equal(t, []int{1}, payload.Scope.DepartmentIds)
}

func strPtr(value string) *string {
	return &value
}
