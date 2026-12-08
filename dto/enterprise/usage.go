package enterprise

import "github.com/QuantumNous/new-api/types"

type DepartmentUsageSummaryQuery struct {
	TenantId           *int    `form:"tenant_id"`
	DepartmentId       *int    `form:"department_id,omitempty"`
	From               int64   `form:"from"`
	To                 int64   `form:"to"`
	SummarySort        *string `form:"summary_sort,omitempty"`
	SummaryOrder       *string `form:"summary_order,omitempty"`
	IncludeDescendants *bool   `form:"include_descendants,omitempty"`
}

type DepartmentUsageExportQuery struct {
	TenantId           *int    `form:"tenant_id"`
	DepartmentId       *int    `form:"department_id,omitempty"`
	From               int64   `form:"from"`
	To                 int64   `form:"to"`
	Sort               *string `form:"sort,omitempty"`
	SummarySort        *string `form:"summary_sort,omitempty"`
	SummaryOrder       *string `form:"summary_order,omitempty"`
	IncludeDescendants *bool   `form:"include_descendants,omitempty"`
	IncludeCost        bool    `form:"include_cost"`
	CostReadMode       string  `form:"cost_read_mode"`
	CostContextID      string  `form:"cost_context_id"`
}

type DepartmentUsageDetailQuery struct {
	TenantId           *int   `form:"tenant_id"`
	DeptId             *int   `form:"dept_id"`
	From               int64  `form:"from"`
	To                 int64  `form:"to"`
	IncludeDescendants *bool  `form:"include_descendants,omitempty"`
	IncludeCost        bool   `form:"include_cost"`
	CostReadMode       string `form:"cost_read_mode"`
	CostContextID      string `form:"cost_context_id"`
}

type DepartmentUsageOverviewQuery struct {
	TenantId     *int    `form:"tenant_id"`
	From         int64   `form:"from"`
	To           int64   `form:"to"`
	SummarySort  *string `form:"summary_sort,omitempty"`
	SummaryOrder *string `form:"summary_order,omitempty"`
}

type DepartmentUsageRankingQuery struct {
	TenantId      *int   `form:"tenant_id"`
	ParentId      *int   `form:"parent_id"`
	From          int64  `form:"from"`
	To            int64  `form:"to"`
	IncludeCost   bool   `form:"include_cost"`
	CostContextID string `form:"cost_context_id"`
	CostReadMode  string `form:"cost_read_mode"`
}

type DepartmentUsageRankingItem struct {
	*types.UsageCostAmounts
	DeptId           int    `json:"dept_id"`
	DeptName         string `json:"dept_name"`
	ParentId         *int   `json:"parent_id"`
	HasChildren      bool   `json:"has_children"`
	Status           int    `json:"status"`
	RequestCount     int64  `json:"request_count"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	Quota            int64  `json:"quota"`
	UserCount        int64  `json:"user_count"`
}

type DepartmentUsageRankingResponse struct {
	CostContext      *types.UsageCostContext      `json:"cost_context,omitempty"`
	CostCoverage     *types.UsageCostCoverage     `json:"cost_coverage,omitempty"`
	CostCalculation  *types.UsageCostCalculation  `json:"cost_calculation,omitempty"`
	TenantId         int                          `json:"tenant_id"`
	ParentId         *int                         `json:"parent_id"`
	From             int64                        `json:"from"`
	To               int64                        `json:"to"`
	MetricBasis      string                       `json:"metric_basis"`
	SortField        string                       `json:"sort_field"`
	SortOrder        string                       `json:"sort_order"`
	StructureVersion string                       `json:"structure_version"`
	DataThrough      int64                        `json:"data_through"`
	IsPartial        bool                         `json:"is_partial"`
	Items            []DepartmentUsageRankingItem `json:"items"`
}

type DepartmentUsagePeersQuery struct {
	TenantId           *int    `form:"tenant_id"`
	DepartmentId       *int    `form:"department_id"`
	From               int64   `form:"from"`
	To                 int64   `form:"to"`
	IncludeDescendants *bool   `form:"include_descendants,omitempty"`
	SummarySort        *string `form:"summary_sort,omitempty"`
	SummaryOrder       *string `form:"summary_order,omitempty"`
	IncludeCost        bool    `form:"include_cost"`
	CostReadMode       string  `form:"cost_read_mode"`
	CostContextID      string  `form:"cost_context_id"`
}

type DepartmentUsageReportConfigRequest struct {
	TenantId           *int     `json:"tenant_id,omitempty"`
	DepartmentId       *int     `json:"department_id,omitempty"`
	IncludeDescendants *bool    `json:"include_descendants,omitempty"`
	Receivers          []string `json:"receivers"`
	Frequency          *string  `json:"frequency,omitempty"`
	RangeType          *string  `json:"range_type,omitempty"`
	Enabled            *bool    `json:"enabled,omitempty"`
}

type DepartmentUsageReportConfigQuery struct {
	TenantId           *int  `form:"tenant_id"`
	DepartmentId       *int  `form:"department_id,omitempty"`
	IncludeDescendants *bool `form:"include_descendants,omitempty"`
}

type DepartmentUsageReportSendRequest struct {
	TenantId           *int  `json:"tenant_id,omitempty"`
	DepartmentId       *int  `json:"department_id,omitempty"`
	IncludeDescendants *bool `json:"include_descendants,omitempty"`
}

type DepartmentUsageReportSummary struct {
	WindowStart      int64 `json:"window_start"`
	WindowEnd        int64 `json:"window_end"`
	DepartmentCount  int64 `json:"department_count"`
	RequestCount     int64 `json:"request_count"`
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	Quota            int64 `json:"quota"`
	UserCount        int64 `json:"user_count"`
}

type DepartmentUsageReportTopDepartment struct {
	DeptId       *int   `json:"dept_id"`
	DeptName     string `json:"dept_name"`
	RequestCount int64  `json:"request_count"`
	Quota        int64  `json:"quota"`
	UserCount    int64  `json:"user_count"`
}

type DepartmentUsageReportGrowthDepartment struct {
	DeptId               *int    `json:"dept_id"`
	DeptName             string  `json:"dept_name"`
	RequestCount         int64   `json:"request_count"`
	PreviousRequestCount int64   `json:"previous_request_count"`
	Quota                int64   `json:"quota"`
	PreviousQuota        int64   `json:"previous_quota"`
	RequestGrowthRate    float64 `json:"request_growth_rate"`
	QuotaGrowthRate      float64 `json:"quota_growth_rate"`
}

type DepartmentUsageReportSnapshot struct {
	WindowStart         int64                                   `json:"window_start"`
	WindowEnd           int64                                   `json:"window_end"`
	PreviousWindowStart int64                                   `json:"previous_window_start"`
	PreviousWindowEnd   int64                                   `json:"previous_window_end"`
	DepartmentCount     int64                                   `json:"department_count"`
	RequestCount        int64                                   `json:"request_count"`
	PromptTokens        int64                                   `json:"prompt_tokens"`
	CompletionTokens    int64                                   `json:"completion_tokens"`
	Quota               int64                                   `json:"quota"`
	UserCount           int64                                   `json:"user_count"`
	TopDepartments      []DepartmentUsageReportTopDepartment    `json:"top_departments"`
	GrowthDepartments   []DepartmentUsageReportGrowthDepartment `json:"growth_departments"`
}

type DepartmentUsageReportJobItem struct {
	Id                 int                            `json:"id"`
	TenantId           int                            `json:"tenant_id"`
	DepartmentId       *int                           `json:"department_id,omitempty"`
	ScopeKey           string                         `json:"scope_key"`
	IncludeDescendants bool                           `json:"include_descendants"`
	Receivers          []string                       `json:"receivers"`
	Frequency          string                         `json:"frequency"`
	RangeType          string                         `json:"range_type"`
	Enabled            bool                           `json:"enabled"`
	Status             string                         `json:"status"`
	LastRunAt          int64                          `json:"last_run_at"`
	NextRunAt          int64                          `json:"next_run_at"`
	LastSuccessAt      int64                          `json:"last_success_at"`
	LastWindowStart    int64                          `json:"last_window_start"`
	LastWindowEnd      int64                          `json:"last_window_end"`
	RunCount           int64                          `json:"run_count"`
	FailureCount       int64                          `json:"failure_count"`
	ErrorReason        string                         `json:"error_reason"`
	LastSnapshot       *DepartmentUsageReportSnapshot `json:"last_snapshot,omitempty"`
	CreatedAt          int64                          `json:"created_at"`
	UpdatedAt          int64                          `json:"updated_at"`
}

type DepartmentUsageReportConfigResponse struct {
	Item DepartmentUsageReportJobItem `json:"item"`
}

type UsageModelDistributionItem struct {
	ModelName        string `json:"model_name"`
	RequestCount     int64  `json:"request_count"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	Quota            int64  `json:"quota"`
}

type DepartmentUsageSummaryItem struct {
	*types.UsageCostAmounts
	DeptId            *int                         `json:"dept_id"`
	DeptName          string                       `json:"dept_name"`
	WindowStart       int64                        `json:"window_start"`
	WindowEnd         int64                        `json:"window_end"`
	RequestCount      int64                        `json:"request_count"`
	PromptTokens      int64                        `json:"prompt_tokens"`
	CompletionTokens  int64                        `json:"completion_tokens"`
	Quota             int64                        `json:"quota"`
	UserCount         int64                        `json:"user_count"`
	ModelDistribution []UsageModelDistributionItem `json:"model_distribution"`
}

type DepartmentUsageSummaryScope struct {
	DepartmentId       *int   `json:"department_id,omitempty"`
	DepartmentName     string `json:"department_name"`
	IncludeDescendants bool   `json:"include_descendants"`
	DepartmentIds      []int  `json:"department_ids"`
	RequestCount       int64  `json:"request_count"`
	PromptTokens       int64  `json:"prompt_tokens"`
	CompletionTokens   int64  `json:"completion_tokens"`
	Quota              int64  `json:"quota"`
	UserCount          int64  `json:"user_count"`
}

type DepartmentUsageSummaryResponse struct {
	Items []DepartmentUsageSummaryItem `json:"items"`
	Scope DepartmentUsageSummaryScope  `json:"scope"`
}

type DepartmentUsageOverviewMetrics struct {
	RequestCount             int64 `json:"request_count"`
	PromptTokens             int64 `json:"prompt_tokens"`
	CompletionTokens         int64 `json:"completion_tokens"`
	Quota                    int64 `json:"quota"`
	UserCount                int64 `json:"user_count"`
	DepartmentCount          int64 `json:"department_count"`
	ConsumingDepartmentCount int64 `json:"consuming_department_count"`
	UnassignedRequestCount   int64 `json:"unassigned_request_count"`
	UnassignedQuota          int64 `json:"unassigned_quota"`
	DataThrough              int64 `json:"data_through"`
}

type DepartmentUsageOverviewResponse struct {
	Metrics          DepartmentUsageOverviewMetrics `json:"metrics"`
	Items            []DepartmentUsageSummaryItem   `json:"items"`
	SecondLevelItems []DepartmentUsageSummaryItem   `json:"second_level_items"`
	Trend            []DepartmentUsageTrendPoint    `json:"trend"`
	IsPartial        bool                           `json:"is_partial"`
}

type DepartmentUsagePeersResponse struct {
	CostContext          *types.UsageCostContext      `json:"cost_context,omitempty"`
	CostCoverage         *types.UsageCostCoverage     `json:"cost_coverage,omitempty"`
	CostCalculation      *types.UsageCostCalculation  `json:"cost_calculation,omitempty"`
	ParentDepartmentId   *int                         `json:"parent_department_id"`
	ParentDepartmentName string                       `json:"parent_department_name"`
	Items                []DepartmentUsageSummaryItem `json:"items"`
	DataThrough          int64                        `json:"data_through"`
	IsPartial            bool                         `json:"is_partial"`
}

type DepartmentUsageUserRankItem struct {
	*types.UsageCostAmounts
	UserId           int    `json:"user_id"`
	Username         string `json:"username"`
	DisplayName      string `json:"display_name"`
	RequestCount     int64  `json:"request_count"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TokenCount       int64  `json:"token_count"`
	Quota            int64  `json:"quota"`
}

type DepartmentUsageLogUserOption struct {
	UserId      int    `json:"user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}

type DepartmentUsageTrendPoint struct {
	WindowStart      int64 `json:"window_start"`
	WindowEnd        int64 `json:"window_end"`
	RequestCount     int64 `json:"request_count"`
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TokenCount       int64 `json:"token_count"`
	Quota            int64 `json:"quota"`
	UserCount        int64 `json:"user_count"`
}

type DepartmentUsageLogFilters struct {
	DepartmentId    *int                           `json:"department_id"`
	DepartmentName  string                         `json:"department_name"`
	StartTimestamp  int64                          `json:"start_timestamp"`
	EndTimestamp    int64                          `json:"end_timestamp"`
	Username        string                         `json:"username"`
	UsernameOptions []string                       `json:"username_options"`
	UserOptions     []DepartmentUsageLogUserOption `json:"user_options"`
}

type DepartmentUsageLogEntryLink struct {
	Path    string                    `json:"path"`
	Section string                    `json:"section"`
	Filters DepartmentUsageLogFilters `json:"filters"`
}

type DepartmentUsageDetailResponse struct {
	CostContext         *types.UsageCostContext       `json:"cost_context,omitempty"`
	CostCoverage        *types.UsageCostCoverage      `json:"cost_coverage,omitempty"`
	CostCalculation     *types.UsageCostCalculation   `json:"cost_calculation,omitempty"`
	UserRankingCoverage *types.UsageCostCoverage      `json:"user_ranking_coverage,omitempty"`
	DeptId              *int                          `json:"dept_id"`
	DeptName            string                        `json:"dept_name"`
	WindowStart         int64                         `json:"window_start"`
	WindowEnd           int64                         `json:"window_end"`
	RequestCount        int64                         `json:"request_count"`
	PromptTokens        int64                         `json:"prompt_tokens"`
	CompletionTokens    int64                         `json:"completion_tokens"`
	TokenCount          int64                         `json:"token_count"`
	Quota               int64                         `json:"quota"`
	UserCount           int64                         `json:"user_count"`
	UserRanking         []DepartmentUsageUserRankItem `json:"user_ranking"`
	ModelDistribution   []UsageModelDistributionItem  `json:"model_distribution"`
	Trend               []DepartmentUsageTrendPoint   `json:"trend"`
	ChildDepartments    []DepartmentUsageSummaryItem  `json:"child_departments"`
	RecentLogsEntry     DepartmentUsageLogEntryLink   `json:"recent_logs_entry"`
	Scope               DepartmentUsageDetailScope    `json:"scope"`
}

type DepartmentUsageTrendResponse struct {
	Trend []DepartmentUsageTrendPoint `json:"trend"`
	Scope DepartmentUsageDetailScope  `json:"scope"`
}

type DepartmentUsageModelDistributionResponse struct {
	ModelDistribution []UsageModelDistributionItem `json:"model_distribution"`
}

type DepartmentUsageUserRankingResponse struct {
	UserRanking         []DepartmentUsageUserRankItem `json:"user_ranking"`
	UserRankingCoverage *types.UsageCostCoverage      `json:"user_ranking_coverage,omitempty"`
	CostContext         *types.UsageCostContext       `json:"cost_context,omitempty"`
	CostCoverage        *types.UsageCostCoverage      `json:"cost_coverage,omitempty"`
	CostCalculation     *types.UsageCostCalculation   `json:"cost_calculation,omitempty"`
}

type DepartmentUsageChildrenResponse struct {
	ChildDepartments []DepartmentUsageSummaryItem `json:"child_departments"`
	CostContext      *types.UsageCostContext      `json:"cost_context,omitempty"`
	CostCoverage     *types.UsageCostCoverage     `json:"cost_coverage,omitempty"`
	CostCalculation  *types.UsageCostCalculation  `json:"cost_calculation,omitempty"`
}

type DepartmentUsageDetailScope struct {
	DepartmentIds            []int  `json:"department_ids"`
	IncludeDescendants       bool   `json:"include_descendants"`
	MetricBasis              string `json:"metric_basis"`
	DepartmentCount          int64  `json:"department_count"`
	ConsumingDepartmentCount int64  `json:"consuming_department_count"`
	DataThrough              int64  `json:"data_through"`
	IsPartial                bool   `json:"is_partial"`
}
