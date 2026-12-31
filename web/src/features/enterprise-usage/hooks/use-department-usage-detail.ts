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

import { departmentDetailQueryKey, getDepartmentUsageDetail } from '../api'
import { normalizeDepartmentUsageDetail } from '../lib/usage-normalizers'
import { useUsageCostCoverage } from './use-usage-cost-coverage'

export function useDepartmentUsageDetail(params: {
  deptId?: number
  from: number
  to: number
  tenantId?: number
  includeDescendants?: boolean
  includeCost?: boolean
}) {
  const query = useQuery({
    enabled: typeof params.deptId === 'number',
    queryKey:
      typeof params.deptId === 'number'
        ? departmentDetailQueryKey(
            params.deptId,
            params.from,
            params.to,
            params.tenantId,
            params.includeDescendants,
            params.includeCost
          )
        : ['enterprise', 'usage', 'department-detail', 'disabled'],
    queryFn: async ({ signal }) => {
      const response = await getDepartmentUsageDetail({
        deptId: params.deptId as number,
        from: params.from,
        to: params.to,
        tenantId: params.tenantId,
        includeDescendants: params.includeDescendants,
        includeCost: params.includeCost,
        signal,
      })
      if (!response.success) {
        throw new Error(response.message || 'Request failed')
      }
      return normalizeDepartmentUsageDetail(response.data)
    },
  })
  const coverage = useUsageCostCoverage({
    ...params,
    enabled:
      typeof params.deptId === 'number' &&
      (!!params.includeCost || !!query.data?.user_ranking_coverage),
    scopeKey: `detail/${params.deptId}/${!!params.includeDescendants}`,
    displayed: query.data?.user_ranking_coverage ?? query.data?.cost_coverage,
    dataUpdatedAt: query.dataUpdatedAt,
    refresh: query.refetch,
  })
  return {
    ...query,
    data: query.data?.cost_coverage
      ? { ...query.data, cost_coverage: coverage }
      : query.data,
  }
}
