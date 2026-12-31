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

import { requireServerSuccess } from '@/lib/server-error-message'

import {
  enterpriseUsageQueryKey,
  getDepartmentUsageSection,
  type DepartmentUsageSectionParams,
} from '../api'
import type { DepartmentUsageSections } from '../types'
import { useUsageCostCoverage } from './use-usage-cost-coverage'

export function useDepartmentUsageSection<
  Section extends keyof DepartmentUsageSections,
>(section: Section, params: DepartmentUsageSectionParams) {
  const query = useQuery({
    enabled: typeof params.deptId === 'number',
    queryKey: [...enterpriseUsageQueryKey, `department-${section}`, params],
    queryFn: async ({ signal }) =>
      requireServerSuccess(
        await getDepartmentUsageSection(section, params, signal)
      ).data,
  })
  const data = query.data
  const userCoverage =
    data && 'user_ranking_coverage' in data
      ? data.user_ranking_coverage
      : undefined
  const costCoverage =
    data && 'cost_coverage' in data ? data.cost_coverage : undefined
  const coverage = useUsageCostCoverage({
    ...params,
    enabled:
      typeof params.deptId === 'number' &&
      (!!params.includeCost || !!userCoverage),
    scopeKey: `${section}/${params.deptId}/${!!params.includeDescendants}`,
    displayed: userCoverage ?? costCoverage,
    dataUpdatedAt: query.dataUpdatedAt,
    refresh: query.refetch,
  })
  return {
    ...query,
    data: data && costCoverage ? { ...data, cost_coverage: coverage } : data,
  }
}
