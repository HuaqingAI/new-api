/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
export type ApiResponse<T = unknown> = {
  success: boolean
  message: string
  data: T
}

export type UsageModelDistributionItem = {
  model_name: string
  request_count: number
  prompt_tokens: number
  completion_tokens: number
  quota: number
}

export type UsageCostAmounts = {
  budget_consumed_quota?: string | null
  cost_usd?: string | null
  metered_cost_usd?: string | null
  subscription_cost_usd?: string | null
  known_cost_usd?: string | null
  cost_status?: 'calculated' | 'estimated' | 'partial' | 'unavailable'
  cost_reason_codes?: string[]
}

export type DepartmentUsageSummaryItem = UsageCostAmounts & {
  dept_id: number | null
  dept_name: string
  window_start: number
  window_end: number
  request_count: number
  prompt_tokens: number
  completion_tokens: number
  quota: number
  user_count: number
  model_distribution: UsageModelDistributionItem[]
}

export type DepartmentUsageSummaryScope = {
  department_id?: number | null
  department_name: string
  include_descendants: boolean
  department_ids: number[]
  request_count: number
  prompt_tokens: number
  completion_tokens: number
  quota: number
  user_count: number
}

export type DepartmentUsageSummaryResponse = {
  items: DepartmentUsageSummaryItem[]
  scope: DepartmentUsageSummaryScope
}

export type DepartmentUsageOverviewMetrics = {
  request_count: number
  prompt_tokens: number
  completion_tokens: number
  quota: number
  user_count: number
  department_count: number
  consuming_department_count: number
  unassigned_request_count: number
  unassigned_quota: number
  data_through: number
}

export type DepartmentUsageOverviewResponse = {
  metrics: DepartmentUsageOverviewMetrics
  items: DepartmentUsageSummaryItem[]
  second_level_items: DepartmentUsageSummaryItem[]
  trend: DepartmentUsageTrendPoint[]
  is_partial: boolean
}

export type DepartmentUsageRankingItem = UsageCostAmounts & {
  dept_id: number
  dept_name: string
  parent_id: number | null
  has_children: boolean
  status: number
  request_count: number
  prompt_tokens: number
  completion_tokens: number
  quota: number
  user_count: number
}

export type DepartmentCostContext = {
  id: string
  as_of: number
  expires_at: number
  timezone: string
  algorithm_version: string
  allocation_basis?: string
  department_attribution?: string
  cost_read_mode?: string
  coverage_status: string
  readiness_token?: string
  cost_revision?: string
  fact_version?: string
  idle_cost_usd?: string
  unassigned_cost_usd?: string
  accrued_subscription_cost_usd?: string
}

export type CostCoverage = {
  state: string
  fact_version: string
  requested_from: number
  requested_to: number
  target_through: number
  required_hours: number
  ready_hours: number
  pending_hours: number
  building_hours: number
  dirty_hours: number
  skipped_hours: number
  failed_hours: number
  continuous_ready_through: number
  coverage_revision: string
  readiness_token: string
  scheduler_state: string
  has_skipped: boolean
  retry_after_seconds: number | null
  reason_codes: string[]
  updated_at: number
  cost_revision: string
}

export type CostCalculation = {
  state: string
  retryable: boolean
  reason_codes: string[]
}

export type DepartmentUsageRankingResponse = {
  tenant_id: number
  parent_id: number | null
  from: number
  to: number
  metric_basis: 'subtree'
  sort_field: 'quota'
  sort_order: 'desc'
  structure_version: string
  items: DepartmentUsageRankingItem[]
  data_through: number
  is_partial: boolean
  cost_context?: DepartmentCostContext | null
  cost_coverage?: CostCoverage | null
  cost_calculation?: CostCalculation | null
}

export type DepartmentUsageRankingBranchStatus =
  | 'idle'
  | 'queued'
  | 'loading'
  | 'success'
  | 'error'
  | 'stopped'

export type DepartmentUsageRankingRow = DepartmentUsageRankingItem & {
  depth: number
  path: string[]
  expanded: boolean
  branchStatus: DepartmentUsageRankingBranchStatus
  branchError?: string
}

export type DepartmentUsageRankingState = {
  rows: DepartmentUsageRankingRow[]
  isLoading: boolean
  error: Error | null
  notice: string | null
  costContext?: DepartmentCostContext | null
  costCoverage?: CostCoverage | null
  costCalculation?: CostCalculation | null
  bulkStatus: 'idle' | 'running' | 'complete' | 'partial' | 'stopped'
  progress: { completed: number; running: number; failed: number }
  canExpandAll: boolean
  canCollapseAll: boolean
  toggle: (departmentId: number) => void
  expandAll: () => void
  collapseAll: () => void
  retry: (departmentId: number) => void
  refresh: () => Promise<void>
  getExportRows: () => Promise<DepartmentUsageRankingRow[]>
}

export type DepartmentUsagePeersResponse = {
  cost_coverage?: CostCoverage | null
  cost_calculation?: CostCalculation | null
  parent_department_id: number | null
  parent_department_name: string
  items: DepartmentUsageSummaryItem[]
  data_through: number
  is_partial: boolean
}

export type DepartmentUsageUserRankItem = UsageCostAmounts & {
  user_id: number
  username: string
  display_name: string
  request_count: number
  prompt_tokens: number
  completion_tokens: number
  token_count: number
  quota: number
}

export type DepartmentUsageLogUserOption = {
  user_id?: number | null
  username: string
  display_name: string
}

export type DepartmentUsageTrendPoint = {
  window_start: number
  window_end: number
  request_count: number
  prompt_tokens: number
  completion_tokens: number
  token_count: number
  quota: number
  user_count: number
}

export type DepartmentUsageLogFilters = {
  department_id: number | null
  department_name: string
  start_timestamp: number
  end_timestamp: number
  username: string
  username_options: string[]
  user_options: DepartmentUsageLogUserOption[]
}

export type DepartmentUsageLogEntryLink = {
  path: string
  section: string
  filters: DepartmentUsageLogFilters
}

export type DepartmentUsageDetailResponse = {
  user_ranking_coverage?: CostCoverage | null
  cost_context?: DepartmentCostContext | null
  cost_coverage?: CostCoverage | null
  cost_calculation?: CostCalculation | null
  dept_id: number | null
  dept_name: string
  window_start: number
  window_end: number
  request_count: number
  prompt_tokens: number
  completion_tokens: number
  token_count: number
  quota: number
  user_count: number
  user_ranking: DepartmentUsageUserRankItem[]
  model_distribution: UsageModelDistributionItem[]
  trend: DepartmentUsageTrendPoint[]
  child_departments: DepartmentUsageSummaryItem[]
  recent_logs_entry: DepartmentUsageLogEntryLink
  scope: DepartmentUsageDetailScope
}

export type DepartmentUsageSections = {
  context: DepartmentUsageDetailResponse
  trend: Pick<DepartmentUsageDetailResponse, 'trend' | 'scope'>
  'model-distribution': Pick<
    DepartmentUsageDetailResponse,
    'model_distribution'
  >
  'user-ranking': Pick<
    DepartmentUsageDetailResponse,
    | 'user_ranking'
    | 'user_ranking_coverage'
    | 'cost_context'
    | 'cost_coverage'
    | 'cost_calculation'
  >
  children: Pick<
    DepartmentUsageDetailResponse,
    'child_departments' | 'cost_context' | 'cost_coverage' | 'cost_calculation'
  >
}

export type DepartmentUsageSectionState<
  Section extends keyof DepartmentUsageSections,
> = {
  data?: DepartmentUsageSections[Section]
  isLoading: boolean
  error: Error | null
  refetch: () => unknown
}

export type DepartmentUsageAnalysisSections = {
  trend: DepartmentUsageSectionState<'trend'>
  models: DepartmentUsageSectionState<'model-distribution'>
  users: DepartmentUsageSectionState<'user-ranking'>
  children: DepartmentUsageSectionState<'children'>
}

export type DepartmentUsageDetailScope = {
  department_ids: number[]
  include_descendants: boolean
  metric_basis: 'direct' | 'subtree' | string
  department_count: number
  consuming_department_count: number
  data_through: number
  is_partial: boolean
}

export type DepartmentUsageReportTopDepartment = {
  dept_id: number | null
  dept_name: string
  request_count: number
  quota: number
  user_count: number
}

export type DepartmentUsageReportGrowthDepartment = {
  dept_id: number | null
  dept_name: string
  request_count: number
  previous_request_count: number
  quota: number
  previous_quota: number
  request_growth_rate: number
  quota_growth_rate: number
}

export type DepartmentUsageReportSnapshot = {
  window_start: number
  window_end: number
  previous_window_start: number
  previous_window_end: number
  department_count: number
  request_count: number
  prompt_tokens: number
  completion_tokens: number
  quota: number
  user_count: number
  top_departments: DepartmentUsageReportTopDepartment[]
  growth_departments: DepartmentUsageReportGrowthDepartment[]
}

export type DepartmentUsageReportJobItem = {
  id: number
  tenant_id: number
  department_id?: number | null
  scope_key: string
  include_descendants: boolean
  receivers: string[]
  frequency: 'daily' | 'weekly' | 'monthly'
  range_type: 'today' | 'last7d' | 'last30d'
  enabled: boolean
  status: 'pending' | 'running' | 'success' | 'failed'
  last_run_at: number
  next_run_at: number
  last_success_at: number
  last_window_start: number
  last_window_end: number
  run_count: number
  failure_count: number
  error_reason: string
  last_snapshot?: DepartmentUsageReportSnapshot | null
  created_at: number
  updated_at: number
}

export type DepartmentUsageReportConfigResponse = {
  item: DepartmentUsageReportJobItem
}

export type EnterpriseUsagePreset =
  | 'today'
  | 'yesterday'
  | 'last7d'
  | 'last30d'
  | 'custom'

export type EnterpriseUsageSearch = {
  preset?: EnterpriseUsagePreset
  from?: number
  to?: number
  tenant_id?: number
  dept_id?: number
  include_descendants?: boolean
  sort?: DepartmentUsageUserRankSort
  summary_sort?: DepartmentUsageSummarySort
  summary_order?: UsageSortOrder
  log_user?: string
}

export type DepartmentUsageUserRankSort = 'quota' | 'requests' | 'tokens'
export type DepartmentUsageSummarySort =
  | 'requests'
  | 'quota'
  | 'users'
  | 'dept_name'
export type UsageSortOrder = 'asc' | 'desc'
