package enterprise

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	dtoenterprise "github.com/QuantumNous/new-api/dto/enterprise"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	entservice "github.com/QuantumNous/new-api/service/enterprise"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func GetDepartmentUsageSummary(c *gin.Context) {
	var req dtoenterprise.DepartmentUsageSummaryQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	if req.From <= 0 || req.To <= 0 || req.From >= req.To {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if !authorizeScopedEnterpriseSummary(c, tenantId, req.DepartmentId) {
		return
	}

	sortConfig := entservice.NormalizeUsageSummarySort(readOptionalString(req.SummarySort), readOptionalString(req.SummaryOrder))
	result, err := entservice.NewUsageAggregationService(model.DB).GetDepartmentSummary(entservice.UsageSummaryQuery{
		TenantId:           tenantId,
		DeptId:             req.DepartmentId,
		From:               req.From,
		To:                 req.To,
		Sort:               sortConfig,
		IncludeDescendants: req.IncludeDescendants != nil && *req.IncludeDescendants,
	})
	if err != nil {
		writeUsageSummaryError(c, err)
		return
	}

	items := make([]dtoenterprise.DepartmentUsageSummaryItem, 0, len(result.Items))
	for _, item := range result.Items {
		modelDistribution := make([]dtoenterprise.UsageModelDistributionItem, 0, len(item.ModelDistribution))
		for _, stat := range item.ModelDistribution {
			modelDistribution = append(modelDistribution, dtoenterprise.UsageModelDistributionItem{
				ModelName:        stat.ModelName,
				RequestCount:     stat.RequestCount,
				PromptTokens:     stat.PromptTokens,
				CompletionTokens: stat.CompletionTokens,
				Quota:            stat.Quota,
			})
		}
		items = append(items, dtoenterprise.DepartmentUsageSummaryItem{
			DeptId:            item.DeptId,
			DeptName:          item.DeptName,
			WindowStart:       item.WindowStart,
			WindowEnd:         item.WindowEnd,
			RequestCount:      item.RequestCount,
			PromptTokens:      item.PromptTokens,
			CompletionTokens:  item.CompletionTokens,
			Quota:             item.Quota,
			UserCount:         item.UserCount,
			ModelDistribution: modelDistribution,
		})
	}
	if items == nil {
		items = []dtoenterprise.DepartmentUsageSummaryItem{}
	}

	common.ApiSuccess(c, dtoenterprise.DepartmentUsageSummaryResponse{
		Items: items,
		Scope: dtoenterprise.DepartmentUsageSummaryScope{
			DepartmentId:       result.Scope.DepartmentId,
			DepartmentName:     result.Scope.DepartmentName,
			IncludeDescendants: result.Scope.IncludeDescendants,
			DepartmentIds:      append([]int{}, result.Scope.DepartmentIds...),
			RequestCount:       result.Scope.RequestCount,
			PromptTokens:       result.Scope.PromptTokens,
			CompletionTokens:   result.Scope.CompletionTokens,
			Quota:              result.Scope.Quota,
			UserCount:          result.Scope.UserCount,
		},
	})
}

func GetDepartmentUsageOverview(c *gin.Context) {
	var req dtoenterprise.DepartmentUsageOverviewQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	if req.From <= 0 || req.To <= 0 || req.From >= req.To {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	sortConfig := entservice.NormalizeUsageSummarySort(readOptionalString(req.SummarySort), readOptionalString(req.SummaryOrder))
	result, err := entservice.NewUsageAggregationService(model.DB).GetUsageDashboardOverview(entservice.UsageDashboardOverviewQuery{
		TenantId: tenantId,
		From:     req.From,
		To:       req.To,
		Sort:     sortConfig,
	})
	if err != nil {
		writeUsageSummaryError(c, err)
		return
	}

	common.ApiSuccess(c, dtoenterprise.DepartmentUsageOverviewResponse{
		Metrics: dtoenterprise.DepartmentUsageOverviewMetrics{
			RequestCount:             result.Metrics.RequestCount,
			PromptTokens:             result.Metrics.PromptTokens,
			CompletionTokens:         result.Metrics.CompletionTokens,
			Quota:                    result.Metrics.Quota,
			UserCount:                result.Metrics.UserCount,
			DepartmentCount:          result.Metrics.DepartmentCount,
			ConsumingDepartmentCount: result.Metrics.ConsumingDepartmentCount,
			UnassignedRequestCount:   result.Metrics.UnassignedRequestCount,
			UnassignedQuota:          result.Metrics.UnassignedQuota,
			DataThrough:              result.Metrics.DataThrough,
		},
		Items:            mapDepartmentUsageSummaryItems(result.Items),
		SecondLevelItems: mapDepartmentUsageSummaryItems(result.SecondLevelItems),
		Trend:            mapDepartmentUsageTrendPoints(result.Trend),
		IsPartial:        result.IsPartial,
	})
}

func GetDepartmentUsageRanking(c *gin.Context) {
	var req dtoenterprise.DepartmentUsageRankingQuery
	if parents, exists := c.Request.URL.Query()["parent_id"]; exists && (len(parents) != 1 || parents[0] == "") {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := c.ShouldBindQuery(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if req.From <= 0 || req.To <= req.From || req.TenantId != nil && *req.TenantId < 0 || req.ParentId != nil && *req.ParentId <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	query := entservice.UsageDepartmentRankingQuery{
		TenantId: tenantId,
		ParentId: req.ParentId,
		From:     req.From,
		To:       req.To,
	}
	if len(req.CostContextID) > 64 || req.CostContextID != "" && !req.IncludeCost || req.CostReadMode != "" && (req.CostReadMode != "hourly_facts_v1" || !req.IncludeCost) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	service := entservice.NewUsageAggregationService(model.DB.WithContext(c.Request.Context()))
	var result entservice.UsageDepartmentRankingResult
	var err error
	if req.CostReadMode == "hourly_facts_v1" {
		result, err = service.GetDepartmentRankingWithCostFacts(query, c.GetInt("id"), c.GetInt("role") == common.RoleRootUser, req.CostContextID)
	} else if req.IncludeCost {
		result, err = service.GetDepartmentRankingWithCost(query, c.GetInt("id"), c.GetInt("role") == common.RoleRootUser, req.CostContextID)
	} else {
		result, err = service.GetDepartmentRanking(query)
	}
	if err != nil {
		var costQueryError *entservice.UsageCostQueryError
		switch {
		case errors.As(err, &costQueryError):
			common.ApiErrorStatus(c, http.StatusOK, costQueryError, gin.H{"code": costQueryError.Code})
		case errors.Is(err, entservice.ErrUsageCostContextExpired):
			common.ApiErrorStatus(c, http.StatusOK, common.NewMessage(err.Error()), gin.H{"code": "COST_CONTEXT_EXPIRED"})
		case errors.Is(err, entservice.ErrUsageCostContextStale):
			common.ApiErrorStatus(c, http.StatusOK, common.NewMessage(err.Error()), gin.H{"code": "COST_CONTEXT_STALE"})
		case errors.Is(err, entservice.ErrUsageCostQueryLimit), errors.Is(err, model.ErrCostConflict):
			common.ApiErrorT(c, err.Error())
		case errors.Is(err, entservice.ErrInvalidUsageSummaryQuery):
			common.ApiErrorT(c, "Invalid parameters")
		case errors.Is(err, entservice.ErrDepartmentNotFound):
			common.ApiErrorT(c, "Department does not exist")
		case errors.Is(err, entservice.ErrInvalidUsageDepartmentHierarchy):
			common.ApiErrorT(c, "Department hierarchy is invalid. Please check the organization data.")
		default:
			common.ApiErrorT(c, "Database error, please contact the administrator")
		}
		return
	}
	items := make([]dtoenterprise.DepartmentUsageRankingItem, 0, len(result.Items))
	for _, item := range result.Items {
		items = append(items, dtoenterprise.DepartmentUsageRankingItem{
			UsageCostAmounts: item.Cost,
			DeptId:           item.DeptId,
			DeptName:         item.DeptName,
			ParentId:         item.ParentId,
			HasChildren:      item.HasChildren,
			Status:           item.Status,
			RequestCount:     item.RequestCount,
			PromptTokens:     item.PromptTokens,
			CompletionTokens: item.CompletionTokens,
			Quota:            item.Quota,
			UserCount:        item.UserCount,
		})
	}
	common.ApiSuccess(c, dtoenterprise.DepartmentUsageRankingResponse{
		CostContext:      result.CostContext,
		CostCoverage:     result.CostCoverage,
		CostCalculation:  result.CostCalculation,
		TenantId:         tenantId,
		ParentId:         req.ParentId,
		From:             req.From,
		To:               req.To,
		MetricBasis:      "subtree",
		SortField:        "quota",
		SortOrder:        "desc",
		StructureVersion: result.StructureVersion,
		DataThrough:      result.DataThrough,
		IsPartial:        result.IsPartial,
		Items:            items,
	})
}

func GetDepartmentUsageCostCoverage(c *gin.Context) {
	var req dtoenterprise.DepartmentUsageOverviewQuery
	if err := c.ShouldBindQuery(&req); err != nil || req.From <= 0 || req.To <= req.From {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	tenantID, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	coverage, err := entservice.NewUsageAggregationService(model.DB.WithContext(c.Request.Context())).GetUsageCostCoverage(entservice.UsageDepartmentRankingQuery{
		TenantId: tenantID,
		From:     req.From,
		To:       req.To,
	})
	if errors.Is(err, entservice.ErrInvalidUsageSummaryQuery) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err != nil {
		common.ApiErrorT(c, "Database error, please contact the administrator")
		return
	}
	common.ApiSuccess(c, coverage)
}

func GetDepartmentUsagePeers(c *gin.Context) {
	var req dtoenterprise.DepartmentUsagePeersQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	if req.DepartmentId == nil || *req.DepartmentId <= 0 || req.From <= 0 || req.To <= 0 || req.From >= req.To {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if !validUsageCostOptions(req.IncludeCost, req.CostContextID, req.CostReadMode) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	sortConfig := entservice.NormalizeUsageSummarySort(readOptionalString(req.SummarySort), readOptionalString(req.SummaryOrder))
	result, err := entservice.NewUsageAggregationService(model.DB.WithContext(c.Request.Context())).GetDepartmentPeers(entservice.UsageDepartmentPeersQuery{
		TenantId:           tenantId,
		DepartmentId:       *req.DepartmentId,
		From:               req.From,
		To:                 req.To,
		IncludeDescendants: req.IncludeDescendants != nil && *req.IncludeDescendants,
		Sort:               sortConfig,
		IncludeCost:        req.IncludeCost,
		CostReadMode:       req.CostReadMode,
		CostContextID:      req.CostContextID,
		UserID:             c.GetInt("id"),
		IsRoot:             c.GetInt("role") == common.RoleRootUser,
	})
	if err != nil {
		writeUsageSummaryError(c, err)
		return
	}

	common.ApiSuccess(c, dtoenterprise.DepartmentUsagePeersResponse{
		CostContext:          result.CostContext,
		CostCoverage:         result.CostCoverage,
		CostCalculation:      result.CostCalculation,
		ParentDepartmentId:   result.ParentDepartmentId,
		ParentDepartmentName: result.ParentDepartmentName,
		Items:                mapDepartmentUsageSummaryItems(result.Items),
		DataThrough:          result.DataThrough,
		IsPartial:            result.IsPartial,
	})
}

func ExportDepartmentUsageCSV(c *gin.Context) {
	var req dtoenterprise.DepartmentUsageExportQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	if req.From <= 0 || req.To <= 0 || req.From >= req.To {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if !authorizeScopedEnterpriseSummary(c, tenantId, req.DepartmentId) {
		return
	}
	if !validUsageCostOptions(req.IncludeCost, req.CostContextID, req.CostReadMode) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	sortField := readOptionalString(req.Sort)
	if sortField == "" {
		sortField = readOptionalString(req.SummarySort)
	}
	sortConfig := entservice.NormalizeUsageUserRankSort(sortField)
	exportResult, err := entservice.NewUsageExportService(model.DB.WithContext(c.Request.Context())).ExportDepartmentUsageCSV(entservice.DepartmentUsageExportQuery{
		TenantId:           tenantId,
		DepartmentId:       req.DepartmentId,
		From:               req.From,
		To:                 req.To,
		Sort:               sortConfig,
		IncludeDescendants: req.IncludeDescendants != nil && *req.IncludeDescendants,
		IncludeCost:        req.IncludeCost,
		CostReadMode:       req.CostReadMode,
		CostContextID:      req.CostContextID,
		UserID:             c.GetInt("id"),
		IsRoot:             c.GetInt("role") == common.RoleRootUser,
	})
	if err != nil {
		writeUsageSummaryError(c, err)
		return
	}

	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"department-usage.csv\"; filename*=UTF-8''%s", url.PathEscape(exportResult.FileName)))
	c.Status(http.StatusOK)
	if err := entservice.NewUsageExportService(model.DB).WriteDepartmentUsageCSV(c.Writer, exportResult); err != nil {
		_ = c.Error(err)
	}
}

func GetDepartmentUsageDetail(c *gin.Context) {
	getDepartmentUsageView(c, "detail")
}

func GetDepartmentUsageContext(c *gin.Context) {
	getDepartmentUsageView(c, "context")
}

func GetDepartmentUsageTrend(c *gin.Context) {
	getDepartmentUsageView(c, "trend")
}

func GetDepartmentUsageModels(c *gin.Context) {
	getDepartmentUsageView(c, "models")
}

func GetDepartmentUsageUsers(c *gin.Context) {
	getDepartmentUsageView(c, "users")
}

func GetDepartmentUsageChildren(c *gin.Context) {
	getDepartmentUsageView(c, "children")
}

func getDepartmentUsageView(c *gin.Context, view string) {
	var req dtoenterprise.DepartmentUsageDetailQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	if req.DeptId == nil || req.From <= 0 || req.To <= 0 || req.From >= req.To {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if !validUsageCostOptions(req.IncludeCost, req.CostContextID, req.CostReadMode) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	query := entservice.UsageDetailQuery{
		TenantId:           tenantId,
		DeptId:             req.DeptId,
		From:               req.From,
		To:                 req.To,
		IncludeDescendants: req.IncludeDescendants != nil && *req.IncludeDescendants,
		IncludeCost:        req.IncludeCost,
		CostReadMode:       req.CostReadMode,
		CostContextID:      req.CostContextID,
		UserID:             c.GetInt("id"),
		IsRoot:             c.GetInt("role") == common.RoleRootUser,
	}
	service := entservice.NewUsageAggregationService(model.DB.WithContext(c.Request.Context()))
	var result entservice.UsageDepartmentDetailResult
	var err error
	switch view {
	case "context":
		result, err = service.GetDepartmentUsageContext(query)
	case "trend":
		result, err = service.GetDepartmentUsageTrend(query)
	case "models":
		result, err = service.GetDepartmentUsageModels(query)
	case "users":
		result, err = service.GetDepartmentUsageUsers(query)
	case "children":
		result, err = service.GetDepartmentUsageChildren(query)
	default:
		result, err = service.GetDepartmentDetail(query)
	}
	if err != nil {
		writeUsageSummaryError(c, err)
		return
	}

	userRanking := make([]dtoenterprise.DepartmentUsageUserRankItem, 0, len(result.UserRanking))
	for _, item := range result.UserRanking {
		userRanking = append(userRanking, dtoenterprise.DepartmentUsageUserRankItem{
			UsageCostAmounts: item.Cost,
			UserId:           item.UserId,
			Username:         item.Username,
			DisplayName:      item.DisplayName,
			RequestCount:     item.RequestCount,
			PromptTokens:     item.PromptTokens,
			CompletionTokens: item.CompletionTokens,
			TokenCount:       item.TokenCount,
			Quota:            item.Quota,
		})
	}

	modelDistribution := make([]dtoenterprise.UsageModelDistributionItem, 0, len(result.ModelDistribution))
	for _, stat := range result.ModelDistribution {
		modelDistribution = append(modelDistribution, dtoenterprise.UsageModelDistributionItem{
			ModelName:        stat.ModelName,
			RequestCount:     stat.RequestCount,
			PromptTokens:     stat.PromptTokens,
			CompletionTokens: stat.CompletionTokens,
			Quota:            stat.Quota,
		})
	}

	userOptions := make([]dtoenterprise.DepartmentUsageLogUserOption, 0, len(result.RecentLogsLink.UserOptions))
	for _, item := range result.RecentLogsLink.UserOptions {
		userOptions = append(userOptions, dtoenterprise.DepartmentUsageLogUserOption{
			UserId:      item.UserId,
			Username:    item.Username,
			DisplayName: item.DisplayName,
		})
	}

	response := dtoenterprise.DepartmentUsageDetailResponse{
		CostContext:         result.CostContext,
		CostCoverage:        result.CostCoverage,
		CostCalculation:     result.CostCalculation,
		UserRankingCoverage: result.UserRankingCoverage,
		DeptId:              result.DeptId,
		DeptName:            result.DeptName,
		WindowStart:         result.WindowStart,
		WindowEnd:           result.WindowEnd,
		RequestCount:        result.RequestCount,
		PromptTokens:        result.PromptTokens,
		CompletionTokens:    result.CompletionTokens,
		TokenCount:          result.TokenCount,
		Quota:               result.Quota,
		UserCount:           result.UserCount,
		UserRanking:         userRanking,
		ModelDistribution:   modelDistribution,
		Trend:               mapDepartmentUsageTrendPoints(result.Trend),
		ChildDepartments:    mapDepartmentUsageSummaryItems(result.ChildDepartments),
		RecentLogsEntry: dtoenterprise.DepartmentUsageLogEntryLink{
			Path:    result.RecentLogsLink.Path,
			Section: result.RecentLogsLink.Section,
			Filters: dtoenterprise.DepartmentUsageLogFilters{
				DepartmentId:    result.RecentLogsLink.DepartmentId,
				DepartmentName:  result.RecentLogsLink.DepartmentName,
				StartTimestamp:  result.RecentLogsLink.StartTimestamp,
				EndTimestamp:    result.RecentLogsLink.EndTimestamp,
				UsernameOptions: append([]string{}, result.RecentLogsLink.Usernames...),
				UserOptions:     userOptions,
			},
		},
		Scope: dtoenterprise.DepartmentUsageDetailScope{
			DepartmentIds:            append([]int{}, result.Scope.DepartmentIds...),
			IncludeDescendants:       result.Scope.IncludeDescendants,
			MetricBasis:              result.Scope.MetricBasis,
			DepartmentCount:          result.Scope.DepartmentCount,
			ConsumingDepartmentCount: result.Scope.ConsumingDepartmentCount,
			DataThrough:              result.Scope.DataThrough,
			IsPartial:                result.Scope.IsPartial,
		},
	}
	switch view {
	case "trend":
		common.ApiSuccess(c, dtoenterprise.DepartmentUsageTrendResponse{Trend: response.Trend, Scope: response.Scope})
	case "models":
		common.ApiSuccess(c, dtoenterprise.DepartmentUsageModelDistributionResponse{ModelDistribution: response.ModelDistribution})
	case "users":
		common.ApiSuccess(c, dtoenterprise.DepartmentUsageUserRankingResponse{
			UserRanking: response.UserRanking, UserRankingCoverage: response.UserRankingCoverage,
			CostContext: response.CostContext, CostCoverage: response.CostCoverage, CostCalculation: response.CostCalculation,
		})
	case "children":
		common.ApiSuccess(c, dtoenterprise.DepartmentUsageChildrenResponse{
			ChildDepartments: response.ChildDepartments,
			CostContext:      response.CostContext, CostCoverage: response.CostCoverage, CostCalculation: response.CostCalculation,
		})
	default:
		common.ApiSuccess(c, response)
	}
}

func GetDepartmentUsageReportConfig(c *gin.Context) {
	var req dtoenterprise.DepartmentUsageReportConfigQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	if req.DepartmentId != nil && *req.DepartmentId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if !authorizeScopedEnterpriseSummary(c, tenantId, req.DepartmentId) {
		return
	}
	result, err := entservice.NewUsageReportService(model.DB).GetConfig(tenantId, req.DepartmentId)
	if err != nil {
		writeUsageSummaryError(c, err)
		return
	}
	item, err := mapUsageReportJobDTO(result)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgDatabaseError)
		return
	}
	common.ApiSuccess(c, dtoenterprise.DepartmentUsageReportConfigResponse{
		Item: item,
	})
}

func SaveDepartmentUsageReportConfig(c *gin.Context) {
	var req dtoenterprise.DepartmentUsageReportConfigRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	if req.DepartmentId != nil && *req.DepartmentId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if !authorizeScopedEnterpriseSummary(c, tenantId, req.DepartmentId) {
		return
	}
	includeDescendants := req.IncludeDescendants != nil && *req.IncludeDescendants
	if req.DepartmentId != nil {
		includeDescendants = true
	}

	input := entservice.UsageReportConfigInput{
		TenantId:           tenantId,
		DepartmentId:       req.DepartmentId,
		IncludeDescendants: includeDescendants,
		Receivers:          req.Receivers,
		Frequency:          readOptionalString(req.Frequency),
		RangeType:          readOptionalString(req.RangeType),
		Enabled:            req.Enabled,
	}

	var result entservice.UsageReportJobResult
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		service := entservice.NewUsageReportService(tx)
		var err error
		result, err = service.SaveConfig(input)
		if err != nil {
			return err
		}
		return writeAdminAction(tx, c, entservice.AdminActionInput{
			TenantId:    tenantId,
			ActorId:     c.GetInt("id"),
			ActionType:  entservice.AdminActionUsageReportSet,
			ObjectType:  entservice.AdminObjectUsageReportJob,
			ObjectId:    strconv.Itoa(result.Id),
			DiffSummary: "Saved department usage report configuration",
			Payload: map[string]any{
				"tenant_id":           tenantId,
				"department_id":       result.DepartmentId,
				"scope_key":           result.ScopeKey,
				"include_descendants": result.IncludeDescendants,
				"receivers":           result.Receivers,
				"frequency":           result.Frequency,
				"range_type":          result.RangeType,
				"enabled":             result.Enabled,
				"next_run_at":         result.NextRunAt,
			},
		})
	})
	if err != nil {
		writeUsageSummaryError(c, err)
		return
	}

	item, err := mapUsageReportJobDTO(result)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgDatabaseError)
		return
	}
	common.ApiSuccess(c, dtoenterprise.DepartmentUsageReportConfigResponse{
		Item: item,
	})
}

func SendDepartmentUsageReportNow(c *gin.Context) {
	var req dtoenterprise.DepartmentUsageReportSendRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	tenantId, ok := requestTenantId(c, req.TenantId)
	if !ok {
		return
	}
	if req.DepartmentId != nil && *req.DepartmentId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if !authorizeScopedEnterpriseSummary(c, tenantId, req.DepartmentId) {
		return
	}

	result, err := entservice.NewUsageReportService(model.DB).SendNow(c.Request.Context(), tenantId, req.DepartmentId)
	if err != nil {
		writeUsageSummaryError(c, err)
		return
	}
	item, err := mapUsageReportJobDTO(result)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgDatabaseError)
		return
	}
	common.ApiSuccess(c, dtoenterprise.DepartmentUsageReportConfigResponse{
		Item: item,
	})
}

func writeUsageSummaryError(c *gin.Context, err error) {
	var costQueryError *entservice.UsageCostQueryError
	switch {
	case errors.As(err, &costQueryError):
		common.ApiErrorStatus(c, http.StatusOK, costQueryError, gin.H{"code": costQueryError.Code})
	case errors.Is(err, entservice.ErrUsageCostContextExpired):
		common.ApiErrorStatus(c, http.StatusOK, common.NewMessage(err.Error()), gin.H{"code": "COST_CONTEXT_EXPIRED"})
	case errors.Is(err, entservice.ErrUsageCostContextStale):
		common.ApiErrorStatus(c, http.StatusOK, common.NewMessage(err.Error()), gin.H{"code": "COST_CONTEXT_STALE"})
	case errors.Is(err, entservice.ErrHourlyUsageNotReady):
		common.ApiErrorStatus(c, http.StatusOK, common.NewMessage(err.Error()), gin.H{"code": "HOURLY_USAGE_NOT_READY"})
	case errors.Is(err, entservice.ErrInvalidUsageSummaryQuery), errors.Is(err, entservice.ErrInvalidUsageDetailQuery):
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
	case errors.Is(err, entservice.ErrDepartmentNotFound):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseDepartmentNotFound)
	case errors.Is(err, entservice.ErrUsageReportInvalidInput):
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
	case errors.Is(err, entservice.ErrUsageReportInvalidEmail):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseUsageReportInvalidEmail)
	case errors.Is(err, entservice.ErrUsageReportNotConfigured):
		common.ApiErrorI18n(c, i18n.MsgEnterpriseUsageReportNotConfigured)
	default:
		common.ApiErrorI18n(c, i18n.MsgDatabaseError)
	}
}

func mapDepartmentUsageSummaryItems(items []entservice.UsageDepartmentSummaryItem) []dtoenterprise.DepartmentUsageSummaryItem {
	result := make([]dtoenterprise.DepartmentUsageSummaryItem, 0, len(items))
	for _, item := range items {
		modelDistribution := make([]dtoenterprise.UsageModelDistributionItem, 0, len(item.ModelDistribution))
		for _, stat := range item.ModelDistribution {
			modelDistribution = append(modelDistribution, dtoenterprise.UsageModelDistributionItem{
				ModelName:        stat.ModelName,
				RequestCount:     stat.RequestCount,
				PromptTokens:     stat.PromptTokens,
				CompletionTokens: stat.CompletionTokens,
				Quota:            stat.Quota,
			})
		}
		result = append(result, dtoenterprise.DepartmentUsageSummaryItem{
			UsageCostAmounts:  item.Cost,
			DeptId:            item.DeptId,
			DeptName:          item.DeptName,
			WindowStart:       item.WindowStart,
			WindowEnd:         item.WindowEnd,
			RequestCount:      item.RequestCount,
			PromptTokens:      item.PromptTokens,
			CompletionTokens:  item.CompletionTokens,
			Quota:             item.Quota,
			UserCount:         item.UserCount,
			ModelDistribution: modelDistribution,
		})
	}
	return result
}

func validUsageCostOptions(includeCost bool, contextID, readMode string) bool {
	return len(contextID) <= 64 && (contextID == "" || includeCost) && (readMode == "" || includeCost && readMode == entservice.UsageCostReadModeHourlyFacts)
}

func mapDepartmentUsageTrendPoints(points []entservice.UsageDepartmentTrendPoint) []dtoenterprise.DepartmentUsageTrendPoint {
	result := make([]dtoenterprise.DepartmentUsageTrendPoint, 0, len(points))
	for _, point := range points {
		result = append(result, dtoenterprise.DepartmentUsageTrendPoint{
			WindowStart:      point.WindowStart,
			WindowEnd:        point.WindowEnd,
			RequestCount:     point.RequestCount,
			PromptTokens:     point.PromptTokens,
			CompletionTokens: point.CompletionTokens,
			TokenCount:       point.TokenCount,
			Quota:            point.Quota,
			UserCount:        point.UserCount,
		})
	}
	return result
}

func readOptionalString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func authorizeScopedEnterpriseSummary(c *gin.Context, tenantId int, departmentId *int) bool {
	if c.GetInt("role") >= common.RoleAdminUser {
		return true
	}
	if departmentId == nil || *departmentId <= 0 {
		common.ApiErrorI18n(c, i18n.MsgEnterprisePermissionAdminRequired)
		return false
	}
	allowed, err := entservice.NewPermissionService(model.DB).CanGovernDepartment(c.GetInt("id"), tenantId, *departmentId)
	if err != nil {
		switch {
		case errors.Is(err, entservice.ErrDepartmentOwnerDeniedByLocalRule):
			common.ApiErrorI18n(c, i18n.MsgEnterpriseDepartmentOwnerDeniedByLocalRule)
		case errors.Is(err, entservice.ErrDepartmentNotFound):
			common.ApiErrorI18n(c, i18n.MsgEnterprisePermissionDeptAdminRequired)
		default:
			common.ApiErrorI18n(c, i18n.MsgDatabaseError)
		}
		return false
	}
	if !allowed {
		common.ApiErrorI18n(c, i18n.MsgEnterprisePermissionDeptAdminRequired)
		return false
	}
	return true
}

func mapUsageReportJobDTO(item entservice.UsageReportJobResult) (dtoenterprise.DepartmentUsageReportJobItem, error) {
	dto := dtoenterprise.DepartmentUsageReportJobItem{
		Id:                 item.Id,
		TenantId:           item.TenantId,
		DepartmentId:       item.DepartmentId,
		ScopeKey:           item.ScopeKey,
		IncludeDescendants: item.IncludeDescendants,
		Receivers:          append([]string{}, item.Receivers...),
		Frequency:          item.Frequency,
		RangeType:          item.RangeType,
		Enabled:            item.Enabled,
		Status:             item.Status,
		LastRunAt:          item.LastRunAt,
		NextRunAt:          item.NextRunAt,
		LastSuccessAt:      item.LastSuccessAt,
		LastWindowStart:    item.LastWindowStart,
		LastWindowEnd:      item.LastWindowEnd,
		RunCount:           item.RunCount,
		FailureCount:       item.FailureCount,
		ErrorReason:        item.ErrorReason,
		CreatedAt:          item.CreatedAt,
		UpdatedAt:          item.UpdatedAt,
	}
	if item.LastSnapshot != nil {
		dto.LastSnapshot = &dtoenterprise.DepartmentUsageReportSnapshot{
			WindowStart:         item.LastSnapshot.WindowStart,
			WindowEnd:           item.LastSnapshot.WindowEnd,
			PreviousWindowStart: item.LastSnapshot.PreviousWindowStart,
			PreviousWindowEnd:   item.LastSnapshot.PreviousWindowEnd,
			DepartmentCount:     item.LastSnapshot.DepartmentCount,
			RequestCount:        item.LastSnapshot.RequestCount,
			PromptTokens:        item.LastSnapshot.PromptTokens,
			CompletionTokens:    item.LastSnapshot.CompletionTokens,
			Quota:               item.LastSnapshot.Quota,
			UserCount:           item.LastSnapshot.UserCount,
			TopDepartments:      []dtoenterprise.DepartmentUsageReportTopDepartment{},
			GrowthDepartments:   []dtoenterprise.DepartmentUsageReportGrowthDepartment{},
		}
		for _, top := range item.LastSnapshot.TopDepartments {
			dto.LastSnapshot.TopDepartments = append(dto.LastSnapshot.TopDepartments, dtoenterprise.DepartmentUsageReportTopDepartment{
				DeptId:       top.DeptId,
				DeptName:     top.DeptName,
				RequestCount: top.RequestCount,
				Quota:        top.Quota,
				UserCount:    top.UserCount,
			})
		}
		for _, growth := range item.LastSnapshot.GrowthDepartments {
			dto.LastSnapshot.GrowthDepartments = append(dto.LastSnapshot.GrowthDepartments, dtoenterprise.DepartmentUsageReportGrowthDepartment{
				DeptId:               growth.DeptId,
				DeptName:             growth.DeptName,
				RequestCount:         growth.RequestCount,
				PreviousRequestCount: growth.PreviousRequestCount,
				Quota:                growth.Quota,
				PreviousQuota:        growth.PreviousQuota,
				RequestGrowthRate:    growth.RequestGrowthRate,
				QuotaGrowthRate:      growth.QuotaGrowthRate,
			})
		}
	}
	if dto.Receivers == nil {
		dto.Receivers = []string{}
	}
	dto.Frequency = strings.TrimSpace(dto.Frequency)
	dto.RangeType = strings.TrimSpace(dto.RangeType)
	return dto, nil
}
