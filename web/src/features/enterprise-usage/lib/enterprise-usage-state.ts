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
import z from 'zod'

import { findDepartmentNode } from '@/features/enterprise-organization/lib/tree-utils'
import type { DepartmentTreeNode } from '@/features/enterprise-organization/types'
import dayjs from '@/lib/dayjs'
import { formatNumber, formatQuota } from '@/lib/format'

import type {
  DepartmentUsageLogEntryLink,
  DepartmentUsageLogUserOption,
  DepartmentUsageUserRankItem,
  DepartmentUsageUserRankSort,
  EnterpriseUsagePreset,
  EnterpriseUsageSearch,
  UsageModelDistributionItem,
} from '../types'

const ENTERPRISE_USAGE_PRESETS = [
  'today',
  'yesterday',
  'last7d',
  'last30d',
  'custom',
] as const satisfies readonly EnterpriseUsagePreset[]

export function shouldResetReportForm(params: {
  hasReportData: boolean
  isDirty: boolean
  scopeChanged: boolean
}) {
  if (!params.hasReportData) {
    return params.scopeChanged || !params.isDirty
  }
  return params.scopeChanged || !params.isDirty
}

export const enterpriseUsageSearchSchema = z.object({
  preset: z.enum(ENTERPRISE_USAGE_PRESETS).optional().catch('today'),
  from: z.coerce.number().int().optional().catch(undefined),
  to: z.coerce.number().int().optional().catch(undefined),
  tenant_id: z.coerce.number().int().nonnegative().optional().catch(undefined),
  dept_id: z.coerce.number().int().positive().optional().catch(undefined),
  include_descendants: z.coerce.boolean().optional().catch(false),
  sort: z.enum(['quota', 'requests', 'tokens']).optional().catch('quota'),
  summary_sort: z
    .enum(['requests', 'quota', 'users', 'dept_name'])
    .optional()
    .catch('requests'),
  summary_order: z.enum(['asc', 'desc']).optional().catch('desc'),
  log_user: z.string().optional().catch(undefined),
})

export function mergeEnterpriseUsageSearch(
  current: unknown,
  updates: Partial<EnterpriseUsageSearch>
): EnterpriseUsageSearch {
  return {
    ...enterpriseUsageSearchSchema.parse(current),
    ...updates,
  }
}

type ResolvedEnterpriseUsageRange = {
  preset: EnterpriseUsagePreset
  from: number
  to: number
  rangeLabel: string
  isCustom: boolean
  isRangeValid: boolean
  customFromDate: string
  customToDate: string
}

export function resolveDepartmentUsageExportParams(
  search: EnterpriseUsageSearch,
  range: Pick<ResolvedEnterpriseUsageRange, 'from' | 'to'>
) {
  return {
    from: range.from,
    to: range.to,
    tenantId: search.tenant_id,
    departmentId: search.dept_id,
    includeDescendants: search.include_descendants,
    sort: search.sort,
  }
}

export function normalizeEnterpriseUsageSearch(params: {
  departments: DepartmentTreeNode[]
  search: EnterpriseUsageSearch
  treeResolved?: boolean
}) {
  if (params.departments.length === 0) {
    if (params.treeResolved === false) {
      return {
        ...params.search,
        include_descendants: params.search.include_descendants ?? false,
      }
    }

    return {
      ...params.search,
      dept_id: undefined,
      include_descendants: false,
      log_user: undefined,
    }
  }

  if (params.search.dept_id === undefined) {
    return {
      ...params.search,
      include_descendants: false,
      log_user: undefined,
    }
  }

  const selectedDepartment = findDepartmentNode(
    params.departments,
    params.search.dept_id
  )
  const normalizedDepartmentId = selectedDepartment?.id
  const shouldResetChildState = params.search.dept_id !== normalizedDepartmentId

  return {
    ...params.search,
    dept_id: normalizedDepartmentId,
    include_descendants: params.search.include_descendants ?? false,
    log_user: shouldResetChildState ? undefined : params.search.log_user,
  }
}

export function shouldSyncEnterpriseUsageSearch(
  current: EnterpriseUsageSearch,
  normalized: EnterpriseUsageSearch
) {
  return (
    current.dept_id !== normalized.dept_id ||
    (current.include_descendants ?? false) !==
      (normalized.include_descendants ?? false) ||
    current.log_user !== normalized.log_user
  )
}

export function resolveEnterpriseUsageSyncedSearch(
  current: EnterpriseUsageSearch,
  normalized: EnterpriseUsageSearch
): EnterpriseUsageSearch {
  let includeDescendants = normalized.include_descendants
  if (
    normalized.dept_id === undefined ||
    (current.include_descendants === undefined &&
      !normalized.include_descendants)
  ) {
    includeDescendants = undefined
  }
  return {
    ...current,
    dept_id: normalized.dept_id,
    include_descendants: includeDescendants,
    log_user: normalized.log_user,
  }
}

export function resolveEnterpriseUsageRange(
  search: EnterpriseUsageSearch,
  now: Date = new Date()
): ResolvedEnterpriseUsageRange {
  const current = dayjs(now).tz('Asia/Shanghai')

  const today = {
    preset: 'today' as const,
    from: current.startOf('day').unix(),
    to: current.add(1, 'day').startOf('day').unix(),
  }
  const presets: Record<
    Exclude<EnterpriseUsagePreset, 'custom'>,
    { from: number; to: number }
  > = {
    today,
    yesterday: {
      from: current.subtract(1, 'day').startOf('day').unix(),
      to: current.startOf('day').unix(),
    },
    last7d: {
      from: current.subtract(6, 'day').startOf('day').unix(),
      to: current.add(1, 'day').startOf('day').unix(),
    },
    last30d: {
      from: current.subtract(29, 'day').startOf('day').unix(),
      to: current.add(1, 'day').startOf('day').unix(),
    },
  }

  const preset = search.preset ?? 'today'
  if (preset === 'custom') {
    const from = search.from
    const to = search.to
    if (
      typeof from === 'number' &&
      Number.isFinite(from) &&
      typeof to === 'number' &&
      Number.isFinite(to) &&
      from < to
    ) {
      return {
        preset,
        from,
        to,
        rangeLabel: buildRangeLabel(from, to),
        isCustom: true,
        isRangeValid: true,
        customFromDate: formatDateInputValue(from),
        customToDate: formatRangeEndInputValue(to),
      }
    }
  }

  const effectivePreset = preset === 'custom' ? 'today' : preset
  const selected = presets[effectivePreset]
  return {
    preset: effectivePreset,
    from: selected.from,
    to: selected.to,
    rangeLabel: buildRangeLabel(selected.from, selected.to),
    isCustom: false,
    isRangeValid: true,
    customFromDate:
      preset === 'custom' && search.from
        ? formatDateInputValue(search.from)
        : formatDateInputValue(selected.from),
    customToDate:
      preset === 'custom' && search.to
        ? formatRangeEndInputValue(search.to)
        : formatRangeEndInputValue(selected.to),
  }
}

export function formatModelDistributionSummary(
  items: UsageModelDistributionItem[],
  t: (key: string, options?: Record<string, unknown>) => string
): string {
  if (items.length === 0) return '-'

  const topItems = [...items]
    .sort((a, b) => {
      if (b.request_count !== a.request_count) {
        return b.request_count - a.request_count
      }
      return b.quota - a.quota
    })
    .slice(0, 3)
    .map(
      (item) =>
        `${item.model_name} (${formatNumber(item.request_count)} / ${formatQuota(
          item.quota
        )})`
    )

  const remaining = items.length - topItems.length
  if (remaining > 0) {
    topItems.push(t('enterprise.usage.more_models', { count: remaining }))
  }
  return topItems.join(', ')
}

export function sortDepartmentUserRanking(
  items: DepartmentUsageUserRankItem[],
  sort: DepartmentUsageUserRankSort
): DepartmentUsageUserRankItem[] {
  return [...items].sort((a, b) => {
    let primary = b.quota - a.quota
    if (sort === 'requests') primary = b.request_count - a.request_count
    if (sort === 'tokens') primary = b.token_count - a.token_count
    if (primary !== 0) return primary
    if (b.quota !== a.quota) return b.quota - a.quota
    if (b.request_count !== a.request_count) {
      return b.request_count - a.request_count
    }
    if (b.token_count !== a.token_count) return b.token_count - a.token_count
    return a.username.localeCompare(b.username)
  })
}

export function resolveRecentLogsSearch(
  entry: DepartmentUsageLogEntryLink,
  selectedLogUser?: string
) {
  const selectedUsername =
    selectedLogUser && entry.filters.username_options.includes(selectedLogUser)
      ? selectedLogUser
      : entry.filters.username_options[0]

  return {
    departmentId: entry.filters.department_id ?? undefined,
    departmentName: entry.filters.department_name || undefined,
    startTime: entry.filters.start_timestamp * 1000,
    endTime: (entry.filters.end_timestamp + 1) * 1000,
    username: selectedUsername || undefined,
  }
}

export function resolveRecentLogsUserOptions(
  entry: DepartmentUsageLogEntryLink
): DepartmentUsageLogUserOption[] {
  const unique = new Map<string, DepartmentUsageLogUserOption>()
  for (const item of entry.filters.user_options ?? []) {
    if (!item.username) continue
    unique.set(item.username, item)
  }
  if (unique.size > 0) {
    return [...unique.values()]
  }
  return (entry.filters.username_options ?? []).map((username) => ({
    username,
    display_name: '',
  }))
}

export function getCustomRangeState(fromDate: string, toDate: string) {
  const from = parseDateInputToUnix(fromDate, false)
  const to = parseDateInputToUnix(toDate, false, 1)

  return {
    from,
    to,
    isValid:
      typeof from === 'number' &&
      typeof to === 'number' &&
      Number.isFinite(from) &&
      Number.isFinite(to) &&
      from < to,
  }
}

function parseDateInputToUnix(
  value: string,
  endOfDay: boolean,
  dayOffset = 0
): number | null {
  if (!value) return null
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return null
  const parsed = dayjs.tz(value, 'Asia/Shanghai')
  if (!parsed.isValid() || parsed.format('YYYY-MM-DD') !== value) return null
  const boundary = endOfDay ? parsed.endOf('day') : parsed.startOf('day')
  return boundary.add(dayOffset, 'day').unix()
}

export function formatDateInputValue(unixSeconds: number): string {
  return dayjs(unixSeconds * 1000)
    .tz('Asia/Shanghai')
    .format('YYYY-MM-DD')
}

function formatRangeEndInputValue(unixSeconds: number): string {
  return dayjs(unixSeconds * 1000)
    .tz('Asia/Shanghai')
    .subtract(1, 'day')
    .format('YYYY-MM-DD')
}

function buildRangeLabel(from: number, to: number): string {
  return `${dayjs.unix(from).tz('Asia/Shanghai').format('YYYY-MM-DD')} ~ ${dayjs
    .unix(to - 1)
    .tz('Asia/Shanghai')
    .format('YYYY-MM-DD')}`
}
