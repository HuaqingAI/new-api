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
import { z } from 'zod'

import { ROLE } from '@/lib/roles'

import type { DepartmentMemberItem, DepartmentTreeNode } from '../types'
import { resolveDepartmentSelection } from './tree-utils'

export const enterpriseOrganizationSearchSchema = z.object({
  dept_id: z.coerce.number().int().positive().optional().catch(undefined),
  budget_id: z.coerce.number().int().positive().optional().catch(undefined),
})

export const enterpriseOrganizationTaskSearchSchema =
  enterpriseOrganizationSearchSchema.extend({
    member_user_id: z.coerce
      .number()
      .int()
      .positive()
      .optional()
      .catch(undefined),
  })

export type EnterpriseOrganizationSearch = z.infer<
  typeof enterpriseOrganizationSearchSchema
>

export type EnterpriseOrganizationTaskSearch = z.infer<
  typeof enterpriseOrganizationTaskSearchSchema
>

export function canManageBudgetLifecycle(role: number | null | undefined) {
  return (role ?? 0) >= ROLE.ADMIN
}

export function normalizeMemberSelection(params: {
  members: DepartmentMemberItem[]
  selectedUserId: number | null | undefined
}) {
  if (
    params.selectedUserId != null &&
    params.members.some((item) => item.user_id === params.selectedUserId)
  ) {
    return params.selectedUserId
  }
  return null
}

export function normalizeEnterpriseOrganizationSearch(params: {
  departments: DepartmentTreeNode[]
  search: EnterpriseOrganizationSearch
  treeLoaded?: boolean
}) {
  if (!params.treeLoaded) {
    return params.search
  }

  if (params.departments.length === 0) {
    return {
      ...params.search,
      dept_id: undefined,
      budget_id: undefined,
    }
  }

  const resolved = resolveDepartmentSelection(
    params.departments,
    params.search.dept_id
  )
  const normalizedDepartmentId = resolved.normalizedDepartmentId ?? undefined
  const shouldResetBudget =
    params.search.dept_id !== normalizedDepartmentId ||
    normalizedDepartmentId == null

  return {
    ...params.search,
    dept_id: normalizedDepartmentId,
    budget_id: shouldResetBudget ? undefined : params.search.budget_id,
  }
}

export function resolveDepartmentMemberSelection(
  members: DepartmentMemberItem[],
  selectedMemberUserId: number | null | undefined
) {
  if (
    selectedMemberUserId != null &&
    members.some((item) => item.user_id === selectedMemberUserId)
  ) {
    return selectedMemberUserId
  }
  return null
}

export function syncAllocationFormDraft(params: {
  current: {
    tenant_id: number
    department_id: number
    department_budget_id: number
    target_user_id: number
    committed_quota: number
    reason: string
  }
  departmentId: number
  selectedBudgetId: number | null
  selectedMemberUserId: number | null
  resetMode: 'department-change' | 'budget-change' | 'member-change'
}) {
  if (params.resetMode === 'department-change') {
    return {
      tenant_id: params.current.tenant_id,
      department_id: params.departmentId,
      department_budget_id: 0,
      target_user_id: 0,
      committed_quota: 0,
      reason: '',
    }
  }

  return {
    tenant_id: params.current.tenant_id,
    department_id: params.departmentId,
    department_budget_id: params.selectedBudgetId ?? 0,
    target_user_id: params.selectedMemberUserId ?? 0,
    committed_quota: 0,
    reason: '',
  }
}

export function resolveEnterpriseOrganizationSelection(
  nodes: DepartmentTreeNode[],
  departmentId: number | null | undefined
) {
  return resolveDepartmentSelection(nodes, departmentId)
}

export function resolveBudgetSelection(
  availableBudgetIds: number[],
  selectedBudgetId: number | null | undefined,
  fallbackBudgetId: number | null | undefined
) {
  if (
    selectedBudgetId != null &&
    availableBudgetIds.includes(selectedBudgetId)
  ) {
    return selectedBudgetId
  }
  if (
    fallbackBudgetId != null &&
    availableBudgetIds.includes(fallbackBudgetId)
  ) {
    return fallbackBudgetId
  }
  return availableBudgetIds[0] ?? null
}
