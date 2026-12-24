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
import { useQuery } from '@tanstack/react-query'

import { departmentPeersQueryKey, getDepartmentUsagePeers } from '../api'
import { normalizeDepartmentUsageItems } from '../lib/usage-normalizers'
import type { DepartmentUsageSummarySort, UsageSortOrder } from '../types'
import { useUsageCostCoverage } from './use-usage-cost-coverage'

export function useDepartmentUsagePeers(params: {
  departmentId?: number
  from: number
  to: number
  tenantId?: number
  includeDescendants?: boolean
  summarySort?: DepartmentUsageSummarySort
  summaryOrder?: UsageSortOrder
  includeCost?: boolean
}) {
  const query = useQuery({
    enabled: typeof params.departmentId === 'number',
    queryKey:
      typeof params.departmentId === 'number'
        ? departmentPeersQueryKey(
            params.departmentId,
            params.from,
            params.to,
            params.tenantId,
            params.includeDescendants,
            params.summarySort,
            params.summaryOrder,
            params.includeCost
          )
        : ['enterprise', 'usage', 'department-peers', 'disabled'],
    queryFn: async ({ signal }) => {
      const response = await getDepartmentUsagePeers({
        departmentId: params.departmentId as number,
        from: params.from,
        to: params.to,
        tenantId: params.tenantId,
        includeDescendants: params.includeDescendants,
        summarySort: params.summarySort,
        summaryOrder: params.summaryOrder,
        includeCost: params.includeCost,
        signal,
      })
      if (!response.success) {
        throw new Error(response.message || 'Request failed')
      }
      return {
        ...response.data,
        items: normalizeDepartmentUsageItems(
          response.data?.items ?? [],
          params.summarySort,
          params.summaryOrder
        ),
      }
    },
  })
  const coverage = useUsageCostCoverage({
    ...params,
    enabled: !!params.includeCost && typeof params.departmentId === 'number',
    scopeKey: `peers/${params.departmentId}/${!!params.includeDescendants}`,
    displayed: query.data?.cost_coverage,
    dataUpdatedAt: query.dataUpdatedAt,
    refresh: query.refetch,
  })
  return {
    ...query,
    data: query.data ? { ...query.data, cost_coverage: coverage } : query.data,
  }
}
