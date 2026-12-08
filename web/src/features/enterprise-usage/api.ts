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
import { api } from '@/lib/api'

import type {
  ApiResponse,
  CostCoverage,
  DepartmentUsageDetailResponse,
  DepartmentUsageOverviewResponse,
  DepartmentUsageRankingResponse,
  DepartmentUsagePeersResponse,
  DepartmentUsageReportConfigResponse,
  DepartmentUsageSections,
  DepartmentUsageSummaryResponse,
  DepartmentUsageSummarySort,
  DepartmentUsageUserRankSort,
  UsageSortOrder,
} from './types'

export const enterpriseUsageQueryKey = ['enterprise', 'usage'] as const

export type DepartmentUsageSectionParams = {
  deptId?: number
  from: number
  to: number
  tenantId?: number
  includeDescendants?: boolean
  includeCost?: boolean
}

export async function getDepartmentUsageSection<
  Section extends keyof DepartmentUsageSections,
>(
  section: Section,
  params: DepartmentUsageSectionParams,
  signal?: AbortSignal
): Promise<ApiResponse<DepartmentUsageSections[Section]>> {
  const response = await api.get(
    `/api/enterprise/usage/department-${section}`,
    {
      signal,
      disableDuplicate: true,
      params: {
        dept_id: params.deptId,
        from: params.from,
        to: params.to,
        ...(params.tenantId === undefined
          ? {}
          : { tenant_id: params.tenantId }),
        ...(params.includeDescendants === undefined
          ? {}
          : { include_descendants: params.includeDescendants }),
        ...(params.includeCost
          ? { include_cost: true, cost_read_mode: 'hourly_facts_v1' }
          : {}),
      },
    }
  )
  return response.data
}

export function departmentRankingQueryKey(params: {
  from: number
  to: number
  tenantId?: number
  parentId?: number
  structureVersion?: string
  includeCost?: boolean
  costContextId?: string
}) {
  const scope = [
    ...enterpriseUsageQueryKey,
    'department-ranking',
    params.tenantId ?? 0,
    params.from,
    params.to,
    'subtree',
    'quota',
    'desc',
    ...(params.includeCost ? ['cost', 'hourly_facts_v1'] : []),
  ] as const
  if (params.parentId === undefined) return [...scope, 'root'] as const
  return [
    ...scope,
    'branch',
    params.structureVersion,
    params.parentId,
    ...(params.costContextId ? [params.costContextId] : []),
  ] as const
}

export async function getDepartmentUsageRanking(params: {
  from: number
  to: number
  tenantId?: number
  parentId?: number
  signal?: AbortSignal
  includeCost?: boolean
  costContextId?: string
}): Promise<ApiResponse<DepartmentUsageRankingResponse>> {
  const response = await api.get('/api/enterprise/usage/department-ranking', {
    params: {
      tenant_id: params.tenantId ?? 0,
      from: params.from,
      to: params.to,
      ...(params.parentId === undefined ? {} : { parent_id: params.parentId }),
      ...(params.includeCost
        ? { include_cost: true, cost_read_mode: 'hourly_facts_v1' }
        : {}),
      ...(params.costContextId
        ? { cost_context_id: params.costContextId }
        : {}),
    },
    signal: params.signal,
    // Query keys and the branch queue deduplicate reads within their own
    // cancellation lifecycle; the shared GET cache can retain an aborted read.
    disableDuplicate: true,
  })
  return response.data
}

export async function getDepartmentCostCoverage(params: {
  from: number
  to: number
  tenantId?: number
  signal?: AbortSignal
}): Promise<ApiResponse<CostCoverage>> {
  const response = await api.get('/api/enterprise/usage/cost-coverage', {
    params: {
      tenant_id: params.tenantId ?? 0,
      from: params.from,
      to: params.to,
    },
    signal: params.signal,
    disableDuplicate: true,
  })
  return response.data
}

export function departmentSummaryQueryKey(
  from: number,
  to: number,
  tenantId?: number,
  departmentId?: number,
  includeDescendants?: boolean,
  summarySort?: DepartmentUsageSummarySort,
  summaryOrder?: UsageSortOrder
) {
  return [
    ...enterpriseUsageQueryKey,
    'department-summary',
    {
      from,
      to,
      tenantId,
      departmentId,
      includeDescendants,
      summarySort,
      summaryOrder,
    },
  ] as const
}

export function departmentDetailQueryKey(
  deptId: number,
  from: number,
  to: number,
  tenantId?: number,
  includeDescendants?: boolean,
  includeCost?: boolean
) {
  const key = [
    ...enterpriseUsageQueryKey,
    'department-detail',
    tenantId === undefined
      ? { deptId, from, to, includeDescendants }
      : { deptId, from, to, tenantId, includeDescendants },
  ] as const
  return includeCost ? ([...key, 'cost', 'hourly_facts_v1'] as const) : key
}

export function departmentOverviewQueryKey(
  from: number,
  to: number,
  tenantId?: number,
  summarySort?: DepartmentUsageSummarySort,
  summaryOrder?: UsageSortOrder
) {
  return [
    ...enterpriseUsageQueryKey,
    'department-overview',
    { from, to, tenantId, summarySort, summaryOrder },
  ] as const
}

export function departmentPeersQueryKey(
  departmentId: number,
  from: number,
  to: number,
  tenantId?: number,
  includeDescendants?: boolean,
  summarySort?: DepartmentUsageSummarySort,
  summaryOrder?: UsageSortOrder,
  includeCost?: boolean
) {
  const key = [
    ...enterpriseUsageQueryKey,
    'department-peers',
    {
      departmentId,
      from,
      to,
      tenantId,
      includeDescendants,
      summarySort,
      summaryOrder,
    },
  ] as const
  return includeCost ? ([...key, 'cost', 'hourly_facts_v1'] as const) : key
}

export async function getDepartmentUsageSummary(params: {
  from: number
  to: number
  tenantId?: number
  departmentId?: number
  includeDescendants?: boolean
  summarySort?: DepartmentUsageSummarySort
  summaryOrder?: UsageSortOrder
}): Promise<ApiResponse<DepartmentUsageSummaryResponse>> {
  const res = await api.get('/api/enterprise/usage/department-summary', {
    params: {
      from: params.from,
      to: params.to,
      ...(params.tenantId === undefined ? {} : { tenant_id: params.tenantId }),
      ...(params.departmentId === undefined
        ? {}
        : { department_id: params.departmentId }),
      ...(params.includeDescendants === undefined
        ? {}
        : { include_descendants: params.includeDescendants }),
      ...(params.summarySort === undefined
        ? {}
        : { summary_sort: params.summarySort }),
      ...(params.summaryOrder === undefined
        ? {}
        : { summary_order: params.summaryOrder }),
    },
  })
  return res.data
}

export async function getDepartmentUsageOverview(params: {
  from: number
  to: number
  tenantId?: number
  summarySort?: DepartmentUsageSummarySort
  summaryOrder?: UsageSortOrder
}): Promise<ApiResponse<DepartmentUsageOverviewResponse>> {
  const res = await api.get('/api/enterprise/usage/department-overview', {
    params: {
      from: params.from,
      to: params.to,
      ...(params.tenantId === undefined ? {} : { tenant_id: params.tenantId }),
      ...(params.summarySort === undefined
        ? {}
        : { summary_sort: params.summarySort }),
      ...(params.summaryOrder === undefined
        ? {}
        : { summary_order: params.summaryOrder }),
    },
  })
  return res.data
}

export async function getDepartmentUsagePeers(params: {
  departmentId: number
  from: number
  to: number
  tenantId?: number
  includeDescendants?: boolean
  summarySort?: DepartmentUsageSummarySort
  summaryOrder?: UsageSortOrder
  includeCost?: boolean
  signal?: AbortSignal
}): Promise<ApiResponse<DepartmentUsagePeersResponse>> {
  const res = await api.get('/api/enterprise/usage/department-peers', {
    signal: params.signal,
    disableDuplicate: !!params.includeCost,
    params: {
      department_id: params.departmentId,
      ...(params.includeCost
        ? { include_cost: true, cost_read_mode: 'hourly_facts_v1' }
        : {}),
      from: params.from,
      to: params.to,
      ...(params.tenantId === undefined ? {} : { tenant_id: params.tenantId }),
      ...(params.includeDescendants === undefined
        ? {}
        : { include_descendants: params.includeDescendants }),
      ...(params.summarySort === undefined
        ? {}
        : { summary_sort: params.summarySort }),
      ...(params.summaryOrder === undefined
        ? {}
        : { summary_order: params.summaryOrder }),
    },
  })
  return res.data
}

export async function exportDepartmentUsageCSV(params: {
  from: number
  to: number
  tenantId?: number
  departmentId?: number
  includeDescendants?: boolean
  sort?: DepartmentUsageUserRankSort
  includeCost?: boolean
}) {
  const res = await api.get('/api/enterprise/usage/export', {
    params: {
      ...(params.includeCost
        ? { include_cost: true, cost_read_mode: 'hourly_facts_v1' }
        : {}),
      from: params.from,
      to: params.to,
      ...(params.tenantId === undefined ? {} : { tenant_id: params.tenantId }),
      ...(params.departmentId === undefined
        ? {}
        : { department_id: params.departmentId }),
      ...(params.includeDescendants === undefined
        ? {}
        : { include_descendants: params.includeDescendants }),
      ...(params.sort === undefined ? {} : { sort: params.sort }),
    },
    responseType: 'blob',
    skipBusinessError: true,
  })

  const blob = res.data as Blob
  const contentType = String(
    res.headers['content-type'] ?? blob.type ?? ''
  ).toLowerCase()
  if (contentType.includes('application/json')) {
    const text = await blob.text()
    try {
      const payload = JSON.parse(text) as {
        success?: boolean
        message?: string
      }
      throw new Error(payload.message || 'Request failed')
    } catch (error) {
      if (error instanceof Error) {
        throw error
      }
      throw new Error('Request failed')
    }
  }

  const disposition = String(res.headers['content-disposition'] ?? '')
  return {
    blob,
    fileName: parseContentDispositionFileName(disposition) ?? '部门用量.csv',
  }
}

function parseContentDispositionFileName(disposition: string): string | null {
  const encodedMatch = disposition.match(
    /(?:^|;)\s*filename\*\s*=\s*(?:"([^"]+)"|([^;]+))/i
  )
  const encodedValue = (encodedMatch?.[1] ?? encodedMatch?.[2])?.trim()
  if (encodedValue) {
    const rfc5987Match = encodedValue.match(/^[^']*'[^']*'(.*)$/)
    try {
      return decodeURIComponent(rfc5987Match?.[1] ?? encodedValue)
    } catch {
      // Fall through to the legacy filename parameter.
    }
  }

  const legacyMatch = disposition.match(
    /(?:^|;)\s*filename\s*=\s*(?:"([^"]*)"|([^;]+))/i
  )
  const legacyValue = (legacyMatch?.[1] ?? legacyMatch?.[2])?.trim()
  return legacyValue === '' || legacyValue === undefined ? null : legacyValue
}

export async function getDepartmentUsageDetail(params: {
  deptId: number
  from: number
  to: number
  tenantId?: number
  includeDescendants?: boolean
  includeCost?: boolean
  signal?: AbortSignal
}): Promise<ApiResponse<DepartmentUsageDetailResponse>> {
  const res = await api.get('/api/enterprise/usage/department-detail', {
    signal: params.signal,
    disableDuplicate: !!params.includeCost,
    params: {
      dept_id: params.deptId,
      ...(params.includeCost
        ? { include_cost: true, cost_read_mode: 'hourly_facts_v1' }
        : {}),
      from: params.from,
      to: params.to,
      ...(params.tenantId === undefined ? {} : { tenant_id: params.tenantId }),
      ...(params.includeDescendants === undefined
        ? {}
        : { include_descendants: params.includeDescendants }),
    },
  })
  return res.data
}

export const departmentUsageReportQueryKey = [
  ...enterpriseUsageQueryKey,
  'report-config',
] as const

export async function getDepartmentUsageReportConfig(params?: {
  tenantId?: number
  departmentId?: number
  includeDescendants?: boolean
}): Promise<ApiResponse<DepartmentUsageReportConfigResponse>> {
  const res = await api.get('/api/enterprise/usage/reports', {
    params: {
      ...(params?.tenantId === undefined ? {} : { tenant_id: params.tenantId }),
      ...(params?.departmentId === undefined
        ? {}
        : { department_id: params.departmentId }),
      ...(params?.includeDescendants === undefined
        ? {}
        : { include_descendants: params.includeDescendants }),
    },
  })
  return res.data
}

export async function saveDepartmentUsageReportConfig(params: {
  tenantId?: number
  departmentId?: number
  includeDescendants?: boolean
  receivers: string[]
  frequency: 'daily' | 'weekly' | 'monthly'
  rangeType: 'today' | 'last7d' | 'last30d'
  enabled: boolean
}): Promise<ApiResponse<DepartmentUsageReportConfigResponse>> {
  const res = await api.put('/api/enterprise/usage/reports', {
    ...(params.tenantId === undefined ? {} : { tenant_id: params.tenantId }),
    ...(params.departmentId === undefined
      ? {}
      : { department_id: params.departmentId }),
    ...(params.includeDescendants === undefined
      ? {}
      : { include_descendants: params.includeDescendants }),
    receivers: params.receivers,
    frequency: params.frequency,
    range_type: params.rangeType,
    enabled: params.enabled,
  })
  return res.data
}

export async function sendDepartmentUsageReportNow(params?: {
  tenantId?: number
  departmentId?: number
  includeDescendants?: boolean
}): Promise<ApiResponse<DepartmentUsageReportConfigResponse>> {
  const res = await api.post('/api/enterprise/usage/reports/send', {
    ...(params?.tenantId === undefined ? {} : { tenant_id: params.tenantId }),
    ...(params?.departmentId === undefined
      ? {}
      : { department_id: params.departmentId }),
    ...(params?.includeDescendants === undefined
      ? {}
      : { include_descendants: params.includeDescendants }),
  })
  return res.data
}
