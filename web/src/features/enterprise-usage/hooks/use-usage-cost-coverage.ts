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
import { useEffect, useRef } from 'react'

import { requireServerSuccess } from '@/lib/server-error-message'

import { enterpriseUsageQueryKey, getDepartmentCostCoverage } from '../api'
import {
  costCoveragePollInterval,
  isCostCoverage,
  needsCostCoverageRefresh,
} from '../lib/cost-coverage'
import type { CostCoverage } from '../types'

export function useUsageCostCoverage(params: {
  tenantId?: number
  from: number
  to: number
  enabled: boolean
  scopeKey: string
  displayed?: CostCoverage | null
  dataUpdatedAt: number
  refresh: () => Promise<unknown>
}) {
  const tenantId = params.tenantId ?? 0
  const { enabled, displayed, dataUpdatedAt, scopeKey, from, to, refresh } =
    params
  const refreshed = useRef(new Set<string>())
  const coverage = useQuery({
    queryKey: [
      ...enterpriseUsageQueryKey,
      'cost-coverage',
      tenantId,
      params.from,
      params.to,
    ],
    enabled: params.enabled && !!params.displayed,
    queryFn: async ({ signal }) => {
      const result = requireServerSuccess(
        await getDepartmentCostCoverage({
          tenantId,
          from: params.from,
          to: params.to,
          signal,
        })
      ).data
      if (!isCostCoverage(result, params.from, params.to)) {
        throw new Error('Invalid cost coverage response')
      }
      return result
    },
    refetchInterval: (query) =>
      costCoveragePollInterval(
        query.state.dataUpdatedAt >= params.dataUpdatedAt
          ? (query.state.data ?? params.displayed)
          : params.displayed
      ),
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: true,
    retry: false,
    meta: { errorToast: false },
  })

  useEffect(() => {
    if (
      !enabled ||
      !displayed ||
      !coverage.data ||
      coverage.dataUpdatedAt < dataUpdatedAt ||
      !needsCostCoverageRefresh(displayed, coverage.data)
    ) {
      return
    }
    const key = `${scopeKey}/${tenantId}/${from}/${to}/${coverage.data.readiness_token}/${coverage.data.cost_revision}`
    if (refreshed.current.has(key)) return
    refreshed.current.add(key)
    void refresh()
  }, [
    enabled,
    displayed,
    dataUpdatedAt,
    scopeKey,
    from,
    to,
    refresh,
    tenantId,
    coverage.data,
    coverage.dataUpdatedAt,
  ])

  return coverage.dataUpdatedAt >= params.dataUpdatedAt
    ? (coverage.data ?? params.displayed)
    : params.displayed
}
