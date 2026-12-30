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
export interface DepartmentNameHistoryEntry {
  name: string
  changed_at: number
}

export interface DepartmentTreeNode {
  id: number
  tenant_id: number
  name: string
  parent_id: number | null
  status: number
  source_type: number
  external_id: string
  sync_status: number
  sync_error: string
  name_history: DepartmentNameHistoryEntry[]
  created_at: number
  updated_at: number
  deleted_at: number
  children: DepartmentTreeNode[]
}

export type ApiResponse<T = unknown> = {
  success: boolean
  message?: string
  data?: T
}

export type EnterpriseBudgetErrorData = {
  reason?: string
}

export type MembershipStatus = 1 | 2 | 3 | 4

export type UserDepartmentItem = {
  id: number
  tenant_id: number
  user_id: number
  department_id: number
  department_name: string
  external_user_id: string
  external_source: string
  status: MembershipStatus
  joined_at: number
  left_at: number
  created_at: number
  updated_at: number
}

export type DepartmentMemberItem = {
  id: number
  tenant_id: number
  user_id: number
  username: string
  display_name: string
  department_id: number
  external_user_id: string
  external_source: string
  status: MembershipStatus
  joined_at: number
  left_at: number
  created_at: number
  updated_at: number
}

export type RenameDepartmentMemberPayload = {
  tenant_id?: number
  new_username: string
}

export type UserDepartmentsResponse = {
  items: UserDepartmentItem[]
  total: number
  is_unassigned: boolean
}

export type DepartmentMembersResponse = {
  items: DepartmentMemberItem[]
  total: number
}

export type DepartmentOwnerFactItem = {
  id: number
  tenant_id: number
  user_id: number
  username: string
  display_name: string
  department_id: number
  role: number
  source: string
  effect: string
  external_source: string
  status: number
  inherited_from_department_id: number
  created_at: number
  updated_at: number
}

export type EffectiveDepartmentOwnerItem = {
  user_id: number
  username: string
  display_name: string
  department_id: number
  source: string
  effect: string
  inherited_from_department_id: number
  role_fact_id: number
}

export type DepartmentOwnersResponse = {
  facts: DepartmentOwnerFactItem[]
  effective_owners: EffectiveDepartmentOwnerItem[]
  owner_count: number
  fallback: string
}

export type DepartmentOwnerMutationPayload = {
  tenant_id?: number
  user_id: number
}

export type DepartmentBudgetType = 'balance' | 'subscription'
export type DepartmentBudgetStatus = 'active' | 'paused' | 'revoked' | 'expired'

export type DepartmentBudgetThresholdState = 'healthy' | 'warning' | 'critical'

export type DepartmentBudgetSortField =
  | 'usage_ratio'
  | 'remaining'
  | 'type'
  | 'status'

export type DepartmentBudgetThresholds = {
  warning: number
  critical: number
}

export type DepartmentBudgetItem = {
  id: number
  tenant_id: number
  department_id: number
  department_name: string
  scope_type?: 'department' | 'public' | string
  name?: string
  is_public?: boolean
  type: DepartmentBudgetType
  status: DepartmentBudgetStatus | string
  total_quota: number
  remaining: number
  allocated_total: number
  cycle_quota: number
  cycle_type: string
  cycle_started_at: number
  custom_seconds: number
  expires_at: number
  parent_status: string
  usage_ratio: number
  threshold_state: DepartmentBudgetThresholdState | string
  created_at: number
  updated_at: number
}

export type DepartmentBudgetResponse = {
  item: DepartmentBudgetItem | null
}

export type DepartmentBudgetListResponse = {
  items: DepartmentBudgetItem[]
  thresholds: DepartmentBudgetThresholds
  scope_department_id?: number | null
  scope_department_name: string
  include_descendants: boolean
  scope_department_ids: number[]
}

export type DepartmentBudgetWalletDetail = {
  allocation_id: number
  allocation_status: string
  target_user_id: number
  target_username: string
  target_display_name: string
  wallet_id: number
  wallet_status: string
  quota: number
  remain_quota: number
  cycle_type: string
  cycle_started_at: number
  next_reset_time: number
  expires_at: number
  source_allocation_id: number
  source_parent_budget_id: number
  source_parent_budget_type: string
  source_parent_budget_status: string
  committed_quota: number
  processed_at: number
  created_at: number
  updated_at: number
  reason: string
}

export type DepartmentBudgetDetailResponse = {
  budget: DepartmentBudgetItem | null
  wallets: DepartmentBudgetWalletDetail[]
  thresholds: DepartmentBudgetThresholds
}

export type QuotaAllocationItem = {
  id: number
  tenant_id: number
  department_budget_id: number
  department_id: number
  target_user_id: number
  target_username: string
  target_display_name: string
  wallet_id: number
  actor_id: number
  committed_quota: number
  budget_type_snapshot: string
  budget_scope_snapshot?: string
  budget_name_snapshot?: string
  cycle_type_snapshot: string
  cycle_started_at_snapshot: number
  custom_seconds_snapshot: number
  expires_at_snapshot: number
  reason: string
  status: string
  superseded_by_id: number
  supersedes_allocation_id: number
  revoke_reason: string
  reclaimed_quota: number
  processed_source: string
  processed_at: number
  created_at: number
  updated_at: number
}

export type QuotaAllocationResponse = {
  item: QuotaAllocationItem | null
}

export type QuotaAllocationListResponse = {
  items: QuotaAllocationItem[]
}

export type QuotaRequestItem = {
  id: number
  tenant_id: number
  department_id: number
  department_name: string
  department_budget_id: number
  budget_scope_type?: string
  budget_name?: string
  budget_type?: DepartmentBudgetType | string
  budget_department_id?: number
  budget_department_name?: string
  budget_mode: string
  requester_user_id: number
  requester_username: string
  requester_display_name: string
  requested_quota: number
  approved_quota: number
  status: string
  approver_user_id: number
  approver_username: string
  approver_display_name: string
  approval_reason: string
  request_reason: string
  allocation_id: number
  owner_count_snapshot: number
  fallback: string
  submitted_at: number
  approved_at: number
  rejected_at: number
  fulfilled_at: number
  processed_at: number
  expires_at: number
  created_at: number
  updated_at: number
  hose_link?: HoseQuotaRequestLink | null
}

export type HoseQuotaRequestLink = {
  flow_id: string
  code: string
  state: string
  mode: 'create' | 'existing'
  requested_amount_usd: string
  observed_at?: number
  verified_at?: number
}

export type HoseQuotaRequestContext = {
  enabled: boolean
  can_submit: boolean
  identity_status: string
  applicant_display_name: string
  wallet_scope: 'user_wallet_total'
  used_amount_usd: string
  remaining_amount_usd: string
  quota_per_unit: string
  snapshot_at: number
  reason_max_length: number
  blocking_code?: string
  message?: string
}

export type HoseFlowItem = {
  flow_id: string
  code: string
  title: string
  state: string
  requested_amount_usd: string
  currency: string
  request_reason: string
  created_at: number
  submitted_at: number
  selectable: boolean
  unavailable_code: string | null
  linked_request_id?: number
}

export type HoseFlowListResponse = {
  items: HoseFlowItem[]
  has_more: boolean
  next_cursor: string | null
}

export type QuotaRequestResponse = {
  item: QuotaRequestItem | null
  allocation?: QuotaAllocationItem | null
  hose_link?: HoseQuotaRequestLink | null
}

export type QuotaRequestDecisionDraft = {
  approvedQuota: string
  decisionReason: string
}

export type QuotaRequestListResponse = {
  items: QuotaRequestItem[]
  total?: number
  page?: number
  page_size?: number
  scope?: string
}

export type GovernanceTimelineTarget = {
  department_id: number
  department_name: string
  user_id: number
  username: string
  display_name: string
  object_type: string
  object_id: string
  object_name?: string
}

export type GovernanceTimelineItem = {
  trace_id: string
  source_type: string
  source_id: number
  action_type: string
  tenant_id: number
  actor_id: number
  actor_name: string
  actor_username?: string
  actor_display_name?: string
  target: GovernanceTimelineTarget
  quota_delta: number
  requested_quota?: number
  before_quota: number
  after_quota: number
  status: string
  occurred_at: number
  detail_route: string
  detail_api_path: string
  summary: string
  notification_delivery?: {
    total: number
    sent: number
  }
}

export type GovernanceTimelineResponse = {
  items: GovernanceTimelineItem[]
  total: number
  page: number
  page_size: number
}

export type GovernanceNotificationTraceItem = {
  trace_id: string
  source_type: string
  source_id: number
  action_type: string
  tenant_id: number
  department_id: number
  department_name: string
  budget_id: number
  allocation_id: number
  request_id: number
  actor_id: number
  actor_name: string
  target_user_id: number
  target_username: string
  target_display_name: string
  quota_delta: number
  committed_quota: number
  requested_quota: number
  approved_quota: number
  status: string
  fallback?: string
  occurred_at: number
  detail_route: string
  detail_api_path: string
  summary: string
  recipient_user_id: number
  recipient_kind: string
  notification_target?: string
  process_query_key?: string
}

export type GovernanceNotificationItem = {
  id: number
  tenant_id: number
  source_type: string
  source_id: number
  trace_id: string
  action_type: string
  recipient_user_id: number
  recipient_kind: string
  channel_type: string
  status: string
  attempt_count: number
  max_attempts: number
  next_retry_at: number
  last_attempt_at: number
  sent_at: number
  final_failed_at: number
  error_reason: string
  dedupe_key: string
  trigger_source: string
  manual_parent_id?: number
  trace_summary: string
  trace?: GovernanceNotificationTraceItem
  created_at: number
  updated_at: number
}

export type GovernanceNotificationResponse = {
  items: GovernanceNotificationItem[]
  total: number
  page: number
  page_size: number
}

export type GovernanceNotificationResendResponse = {
  item: GovernanceNotificationItem
  created: boolean
}

export type QuotaRequestCapabilityBudgetItem = DepartmentBudgetItem

export type QuotaRequestCapabilityResponse = {
  can_submit: boolean
  can_govern: boolean
  budgets: QuotaRequestCapabilityBudgetItem[]
}

export type BudgetDelegationItem = {
  id: number
  tenant_id: number
  source_department_id: number
  source_department_name: string
  source_budget_id: number
  target_department_id: number
  target_department_name: string
  target_budget_id: number
  actor_id: number
  committed_quota: number
  budget_type_snapshot: string
  cycle_type_snapshot: string
  before_source_budget_snapshot: string
  after_source_budget_snapshot: string
  before_target_budget_snapshot: string
  after_target_budget_snapshot: string
  status: string
  superseded_by_id: number
  processed_at: number
  reason: string
  created_at: number
  updated_at: number
}

export type BudgetDelegationResponse = {
  item: BudgetDelegationItem | null
}

export type BudgetDelegationListResponse = {
  items: BudgetDelegationItem[]
}

export type CreateDepartmentBudgetPayload = {
  tenant_id?: number
  type: DepartmentBudgetType
  total_quota?: number
  cycle_quota?: number
  cycle_type?: string
  cycle_started_at?: number
  custom_seconds?: number
  expires_at?: number
}

export type CreatePublicBudgetPoolPayload = CreateDepartmentBudgetPayload & {
  name: string
}

export type DepartmentBudgetLifecyclePayload = {
  tenant_id?: number
}

export type ResizeDepartmentBudgetPayload = {
  tenant_id?: number
  total_quota?: number
  cycle_quota?: number
}

export type CreateQuotaAllocationPayload = {
  tenant_id?: number
  department_budget_id: number
  department_id: number
  target_user_id: number
  committed_quota?: number
  reason?: string
}

export type CreateBudgetDelegationPayload = {
  tenant_id?: number
  source_department_id: number
  source_budget_id: number
  target_department_id: number
  target_budget_id: number
  committed_quota?: number
  reason?: string
}

export type SupersedeBudgetDelegationPayload = {
  tenant_id?: number
  source_department_id: number
  new_committed_quota?: number
  reason?: string
}

export type RevokeQuotaAllocationPayload = {
  tenant_id?: number
  department_id: number
  reason?: string
}

export type SupersedeQuotaAllocationPayload = {
  tenant_id?: number
  department_id: number
  new_committed_quota?: number
  reason?: string
}

export type CancelQuotaAllocationPayload = {
  tenant_id?: number
  department_id: number
  reason?: string
}

export type ReclaimQuotaAllocationPayload = {
  tenant_id?: number
  department_id: number
  reason?: string
}

export type SubmitQuotaRequestPayload = {
  tenant_id?: number
  department_id: number
  department_budget_id: number
  budget_mode: string
  requested_quota?: number
  requested_amount_usd?: string
  request_reason?: string
  idempotency_key?: string
  hose?: {
    mode: 'create' | 'existing'
    flow_id?: string
  }
}

export type DecideQuotaRequestPayload = {
  tenant_id?: number
  action: 'approve' | 'reject'
  approved_quota?: number
  approval_reason?: string
  rejected_reason?: string
}

export type ReplaceUserDepartmentsPayload = {
  tenant_id?: number
  department_ids: number[]
  external_user_id?: string
  external_source?: string
  deactivate_stale?: boolean
}

export type AddDepartmentMemberPayload = {
  tenant_id?: number
  user_id: number
  external_user_id?: string
  external_source?: string
}
