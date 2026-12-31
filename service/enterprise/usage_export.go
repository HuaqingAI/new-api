package enterprise

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"gorm.io/gorm"
)

const (
	usageTenantUserExportDisclaimer     = "注意：导出内容为全公司成员用户排行"
	usageDepartmentUserExportDisclaimer = "注意：导出内容为当前组织范围内的成员用户排行"
)

type UsageSummarySortField string
type UsageSortOrder string

const (
	UsageSummarySortByRequests UsageSummarySortField = "requests"
	UsageSummarySortByQuota    UsageSummarySortField = "quota"
	UsageSummarySortByUsers    UsageSummarySortField = "users"
	UsageSummarySortByName     UsageSummarySortField = "dept_name"

	UsageSortOrderAsc  UsageSortOrder = "asc"
	UsageSortOrderDesc UsageSortOrder = "desc"
)

type UsageSummarySort struct {
	Field UsageSummarySortField
	Order UsageSortOrder
}

type UsageUserRankSortField string

const (
	UsageUserRankSortByQuota    UsageUserRankSortField = "quota"
	UsageUserRankSortByRequests UsageUserRankSortField = "requests"
	UsageUserRankSortByTokens   UsageUserRankSortField = "tokens"
)

type DepartmentUsageExportQuery struct {
	TenantId              int
	DepartmentId          *int
	From                  int64
	To                    int64
	Sort                  UsageUserRankSortField
	IncludeDescendants    bool
	RequireCompleteWindow bool
	IncludeCost           bool
	CostReadMode          string
	CostContextID         string
	UserID                int
	IsRoot                bool
}

type DepartmentUsageExportRow struct {
	MetricBasis      string
	DeptId           *int
	DeptName         string
	WindowStart      int64
	WindowEnd        int64
	UserId           int
	Username         string
	DisplayName      string
	RequestCount     int64
	PromptTokens     int64
	CompletionTokens int64
	TokenCount       int64
	Quota            int64
	Cost             *types.UsageCostAmounts
}

type DepartmentUsageExportResult struct {
	FileName    string
	Disclaimer  string
	ScopeName   string
	Rows        []DepartmentUsageExportRow
	IncludeCost bool
}

type UsageExportService struct {
	db          *gorm.DB
	aggregation *UsageAggregationService
}

func NewUsageExportService(db *gorm.DB) *UsageExportService {
	if db == nil {
		db = model.DB
	}
	return &UsageExportService{
		db:          db,
		aggregation: NewUsageAggregationService(db),
	}
}

func DefaultUsageSummarySort() UsageSummarySort {
	return UsageSummarySort{
		Field: UsageSummarySortByRequests,
		Order: UsageSortOrderDesc,
	}
}

func NormalizeUsageSummarySort(field string, order string) UsageSummarySort {
	result := DefaultUsageSummarySort()

	switch UsageSummarySortField(strings.TrimSpace(strings.ToLower(field))) {
	case UsageSummarySortByRequests, UsageSummarySortByQuota, UsageSummarySortByUsers, UsageSummarySortByName:
		result.Field = UsageSummarySortField(strings.TrimSpace(strings.ToLower(field)))
	}

	switch UsageSortOrder(strings.TrimSpace(strings.ToLower(order))) {
	case UsageSortOrderAsc, UsageSortOrderDesc:
		result.Order = UsageSortOrder(strings.TrimSpace(strings.ToLower(order)))
	}

	return result
}

func NormalizeUsageUserRankSort(field string) UsageUserRankSortField {
	switch UsageUserRankSortField(strings.TrimSpace(strings.ToLower(field))) {
	case UsageUserRankSortByRequests, UsageUserRankSortByTokens:
		return UsageUserRankSortField(strings.TrimSpace(strings.ToLower(field)))
	default:
		return UsageUserRankSortByQuota
	}
}

func SortUsageUserRankItems(items []UsageDepartmentUserRankItem, sortField UsageUserRankSortField) []UsageDepartmentUserRankItem {
	sorted := append([]UsageDepartmentUserRankItem{}, items...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return compareUsageUserRankItems(sorted[i], sorted[j], sortField) < 0
	})
	return sorted
}

func compareUsageUserRankItems(a UsageDepartmentUserRankItem, b UsageDepartmentUserRankItem, sortField UsageUserRankSortField) int {
	compareNumeric := func(left int64, right int64) int {
		if left < right {
			return -1
		}
		if left > right {
			return 1
		}
		return 0
	}
	compareText := func(left string, right string) int {
		return strings.Compare(strings.ToLower(left), strings.ToLower(right))
	}
	applyDesc := func(value int) int {
		return -value
	}

	var primary int
	switch sortField {
	case UsageUserRankSortByRequests:
		primary = compareNumeric(a.RequestCount, b.RequestCount)
	case UsageUserRankSortByTokens:
		primary = compareNumeric(a.TokenCount, b.TokenCount)
	default:
		primary = compareNumeric(a.Quota, b.Quota)
	}
	if primary != 0 {
		return applyDesc(primary)
	}

	if byQuota := compareNumeric(a.Quota, b.Quota); byQuota != 0 {
		return -byQuota
	}
	if byRequests := compareNumeric(a.RequestCount, b.RequestCount); byRequests != 0 {
		return -byRequests
	}
	if byTokens := compareNumeric(a.TokenCount, b.TokenCount); byTokens != 0 {
		return -byTokens
	}
	if byDisplayName := compareText(a.DisplayName, b.DisplayName); byDisplayName != 0 {
		return byDisplayName
	}
	if byUsername := compareText(a.Username, b.Username); byUsername != 0 {
		return byUsername
	}
	if a.UserId < b.UserId {
		return -1
	}
	if a.UserId > b.UserId {
		return 1
	}
	return 0
}

func SortUsageDepartmentSummaryItems(items []UsageDepartmentSummaryItem, sortConfig UsageSummarySort) []UsageDepartmentSummaryItem {
	sorted := append([]UsageDepartmentSummaryItem{}, items...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return compareUsageSummaryItems(sorted[i], sorted[j], sortConfig) < 0
	})
	return sorted
}

func compareUsageSummaryItems(a UsageDepartmentSummaryItem, b UsageDepartmentSummaryItem, sortConfig UsageSummarySort) int {
	compareNumeric := func(left int64, right int64) int {
		if left < right {
			return -1
		}
		if left > right {
			return 1
		}
		return 0
	}
	compareText := func(left string, right string) int {
		return strings.Compare(strings.ToLower(left), strings.ToLower(right))
	}
	applyOrder := func(value int) int {
		if sortConfig.Order == UsageSortOrderAsc {
			return value
		}
		return -value
	}

	var primary int
	switch sortConfig.Field {
	case UsageSummarySortByQuota:
		primary = compareNumeric(a.Quota, b.Quota)
	case UsageSummarySortByUsers:
		primary = compareNumeric(a.UserCount, b.UserCount)
	case UsageSummarySortByName:
		primary = compareText(usageSummarySortName(a), usageSummarySortName(b))
	default:
		primary = compareNumeric(a.RequestCount, b.RequestCount)
	}
	if primary != 0 {
		return applyOrder(primary)
	}

	if byRequests := compareNumeric(a.RequestCount, b.RequestCount); byRequests != 0 {
		return -byRequests
	}
	if byQuota := compareNumeric(a.Quota, b.Quota); byQuota != 0 {
		return -byQuota
	}
	if byUsers := compareNumeric(a.UserCount, b.UserCount); byUsers != 0 {
		return -byUsers
	}
	if byName := compareText(usageSummarySortName(a), usageSummarySortName(b)); byName != 0 {
		return byName
	}
	return compareOptionalInt(a.DeptId, b.DeptId)
}

func usageSummarySortName(item UsageDepartmentSummaryItem) string {
	if item.DeptName != "" {
		return item.DeptName
	}
	return "未归属"
}

func compareOptionalInt(left *int, right *int) int {
	if left == nil && right == nil {
		return 0
	}
	if left == nil {
		return 1
	}
	if right == nil {
		return -1
	}
	if *left < *right {
		return -1
	}
	if *left > *right {
		return 1
	}
	return 0
}

func (s *UsageExportService) ExportDepartmentUsageCSV(query DepartmentUsageExportQuery) (DepartmentUsageExportResult, error) {
	ranking := []UsageDepartmentUserRankItem{}
	var coverage *types.UsageCostCoverage
	metricBasis := "tenant"
	deptName := "全公司"
	scopeName := deptName
	disclaimer := usageTenantUserExportDisclaimer
	if query.DepartmentId == nil {
		tenantRanking, _, _, state, err := s.aggregation.buildHourlyUsageUserRanking(UsageDetailQuery{TenantId: query.TenantId, From: query.From, To: query.To}, nil)
		if err != nil {
			return DepartmentUsageExportResult{}, err
		}
		ranking = tenantRanking
		coverage = state
	} else {
		detail, err := s.aggregation.GetDepartmentUsageUsers(UsageDetailQuery{
			TenantId:           query.TenantId,
			DeptId:             query.DepartmentId,
			From:               query.From,
			To:                 query.To,
			IncludeDescendants: query.IncludeDescendants,
		})
		if err != nil {
			return DepartmentUsageExportResult{}, err
		}
		metricBasis = "direct"
		if query.IncludeDescendants {
			metricBasis = "subtree"
		}
		deptName = detail.DeptName
		scopeName = detail.DeptName
		if strings.TrimSpace(scopeName) == "" {
			scopeName = "当前组织"
		}
		disclaimer = usageDepartmentUserExportDisclaimer
		ranking = detail.UserRanking
		coverage = detail.UserRankingCoverage
	}
	if coverage == nil || coverage.State != "ready" || query.RequireCompleteWindow && coverage.TargetThrough < query.To {
		return DepartmentUsageExportResult{}, ErrHourlyUsageNotReady
	}

	if query.IncludeCost {
		var err error
		ranking, _, err = s.aggregation.EnrichUsageUserRankingCosts(UsageDetailQuery{
			TenantId:           query.TenantId,
			DeptId:             query.DepartmentId,
			From:               query.From,
			To:                 query.To,
			IncludeDescendants: query.IncludeDescendants,
		}, query.UserID, query.IsRoot, query.CostContextID, UsageCostReadModeHourlyFacts, ranking)
		if err != nil {
			return DepartmentUsageExportResult{}, err
		}
	}

	ranking = SortUsageUserRankItems(ranking, query.Sort)
	rows := make([]DepartmentUsageExportRow, 0, len(ranking))
	for _, item := range ranking {
		row := DepartmentUsageExportRow{
			MetricBasis:      metricBasis,
			DeptName:         deptName,
			WindowStart:      query.From + (3600-query.From%3600)%3600,
			WindowEnd:        coverage.TargetThrough,
			UserId:           item.UserId,
			Username:         item.Username,
			DisplayName:      item.DisplayName,
			RequestCount:     item.RequestCount,
			PromptTokens:     item.PromptTokens,
			CompletionTokens: item.CompletionTokens,
			TokenCount:       item.TokenCount,
			Quota:            item.Quota,
			Cost:             item.Cost,
		}
		if query.DepartmentId != nil {
			deptId := *query.DepartmentId
			row.DeptId = &deptId
		}
		rows = append(rows, row)
	}

	return DepartmentUsageExportResult{
		FileName:    buildDepartmentUsageExportFileName(scopeName, query.From, query.To),
		Disclaimer:  disclaimer,
		ScopeName:   scopeName,
		Rows:        rows,
		IncludeCost: query.IncludeCost,
	}, nil
}

func (s *UsageExportService) WriteDepartmentUsageCSV(writer io.Writer, result DepartmentUsageExportResult) error {
	if _, err := writer.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return err
	}
	csvWriter := csv.NewWriter(writer)

	headers := []string{
		"部门 ID",
		"部门名称",
		"周期开始",
		"周期结束",
		"用户 ID",
		"用户名",
		"显示名称",
		"请求数",
		"输入 Tokens",
		"输出 Tokens",
		"总 Tokens",
		"额度",
	}
	if result.IncludeCost {
		headers = append(headers, "预算消耗额度", "成本")
	}
	if err := csvWriter.Write(headers); err != nil {
		return err
	}

	for _, row := range result.Rows {
		values := []string{
			formatOptionalInt(row.DeptId),
			row.DeptName,
			formatUnixDate(row.WindowStart),
			formatUnixDate(row.WindowEnd - 1),
			formatInt(row.UserId),
			row.Username,
			row.DisplayName,
			formatInt64(row.RequestCount),
			formatInt64(row.PromptTokens),
			formatInt64(row.CompletionTokens),
			formatInt64(row.TokenCount),
			formatDisplayQuota(row.Quota),
		}
		if result.IncludeCost {
			budgetConsumed := ""
			total := ""
			if row.Cost != nil {
				budgetConsumed = formatBudgetConsumedQuota(row.Cost.BudgetConsumedQuota)
				if row.Cost.CostUSD != nil {
					total = "$" + *row.Cost.CostUSD
				}
			}
			values = append(values, budgetConsumed, total)
		}
		if err := csvWriter.Write(values); err != nil {
			return err
		}
	}

	csvWriter.Flush()
	return csvWriter.Error()
}

func buildDepartmentUsageExportFileName(scopeName string, from int64, to int64) string {
	scopeName = sanitizeUsageExportFileNamePart(scopeName)
	if scopeName == "" {
		scopeName = "全公司"
	}
	start := strings.ReplaceAll(model.FormatCostDate(from), "-", "")
	end := strings.ReplaceAll(model.FormatCostDate(to-1), "-", "")
	return fmt.Sprintf("部门用量-%s-%s-%s.csv", scopeName, start, end)
}

func sanitizeUsageExportFileNamePart(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	value = strings.NewReplacer(
		"\\", "_",
		"/", "_",
		":", "_",
		"*", "_",
		"?", "_",
		"\"", "_",
		"<", "_",
		">", "_",
		"|", "_",
		"\r", "_",
		"\n", "_",
		"\t", "_",
	).Replace(value)
	return strings.Join(strings.Fields(value), " ")
}

func formatOptionalInt(value *int) string {
	if value == nil {
		return ""
	}
	return fmt.Sprintf("%d", *value)
}

func formatInt(value int) string {
	return fmt.Sprintf("%d", value)
}

func formatUnixDate(value int64) string {
	return model.FormatCostDate(value)
}

func formatInt64(value int64) string {
	return fmt.Sprintf("%d", value)
}

func formatDisplayQuota(quota int64) string {
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		return formatQuotaTokens(quota)
	}
	if common.QuotaPerUnit <= 0 || math.IsInf(common.QuotaPerUnit, 0) || math.IsNaN(common.QuotaPerUnit) {
		return formatInt64(quota)
	}

	usd := float64(quota) / common.QuotaPerUnit
	value := usd * operation_setting.GetUsdToCurrencyRate(operation_setting.USDExchangeRate)
	number := formatQuotaAmount(value)
	symbol := operation_setting.GetCurrencySymbol()
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeCustom {
		return strings.TrimSpace(symbol + " " + number)
	}
	return symbol + number
}

func formatBudgetConsumedQuota(text *string) string {
	if text == nil {
		return ""
	}
	quota, ok := new(big.Int).SetString(*text, 10)
	if !ok || quota.Sign() < 0 {
		return ""
	}
	if quota.IsInt64() && quota.Int64() <= common.MaxWalletQuota {
		return formatDisplayQuota(quota.Int64())
	}
	value := new(big.Rat).SetInt(quota)
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		value.Quo(value, big.NewRat(1000, 1))
		return strings.TrimRight(strings.TrimRight(value.FloatString(1), "0"), ".") + "k"
	}
	if common.QuotaPerUnit <= 0 || math.IsInf(common.QuotaPerUnit, 0) || math.IsNaN(common.QuotaPerUnit) {
		return quota.String()
	}
	quotaUnit, ok := new(big.Rat).SetString(strconv.FormatFloat(common.QuotaPerUnit, 'f', -1, 64))
	if !ok {
		return quota.String()
	}
	rate, ok := new(big.Rat).SetString(strconv.FormatFloat(operation_setting.GetUsdToCurrencyRate(operation_setting.USDExchangeRate), 'f', -1, 64))
	if !ok {
		return quota.String()
	}
	value.Quo(value, quotaUnit).Mul(value, rate)
	digits := 4
	threshold := big.NewRat(1, 10_000)
	if new(big.Rat).Abs(value).Cmp(big.NewRat(1, 1)) >= 0 {
		digits = 2
		threshold = big.NewRat(1, 100)
	}
	if value.Sign() != 0 && new(big.Rat).Abs(value).Cmp(threshold) < 0 {
		if value.Sign() < 0 {
			threshold.Neg(threshold)
		}
		value = threshold
	}
	number := strings.TrimRight(strings.TrimRight(value.FloatString(digits), "0"), ".")
	symbol := operation_setting.GetCurrencySymbol()
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeCustom {
		return strings.TrimSpace(symbol + " " + number)
	}
	return symbol + number
}

func formatQuotaTokens(quota int64) string {
	if quota == 0 {
		return "0"
	}

	value := float64(quota)
	if math.Abs(value) >= 1000 {
		return formatQuotaDecimal(value/1000, 1) + "k"
	}
	return strconv.FormatInt(quota, 10)
}

func formatQuotaAmount(value float64) string {
	digits := 4
	if math.Abs(value) >= 1 {
		digits = 2
	}
	threshold := math.Pow10(-digits)
	if value != 0 && math.Abs(value) < threshold {
		if value > 0 {
			value = threshold
		} else {
			value = -threshold
		}
	}
	return formatQuotaDecimal(value, digits)
}

func formatQuotaDecimal(value float64, digits int) string {
	formatted := strconv.FormatFloat(value, 'f', digits, 64)
	if strings.Contains(formatted, ".") {
		formatted = strings.TrimRight(formatted, "0")
		formatted = strings.TrimRight(formatted, ".")
	}
	return formatted
}
