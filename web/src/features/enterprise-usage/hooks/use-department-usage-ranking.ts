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
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useMemo, useRef, useSyncExternalStore } from 'react'

import { requireServerSuccess } from '@/lib/server-error-message'

import { enterpriseUsageQueryKey, getDepartmentCostCoverage } from '../api'
import {
  costCoveragePollInterval,
  isCostCoverage,
  needsCostCoverageRefresh,
} from '../lib/cost-coverage'
import {
  DepartmentUsageRankingController,
  departmentRankingOptions,
} from '../lib/department-usage-ranking'
import type { DepartmentUsageRankingState } from '../types'

export function useDepartmentUsageRanking(params: {
  tenantId?: number
  from: number
  to: number
  enabled?: boolean
  includeCost?: boolean
}): DepartmentUsageRankingState {
  const client = useQueryClient()
  const tenantId = params.tenantId ?? 0
  const controller = useMemo(
    () =>
      new DepartmentUsageRankingController(client, {
        tenantId,
        from: params.from,
        to: params.to,
        includeCost: params.includeCost,
      }),
    [client, tenantId, params.from, params.to, params.includeCost]
  )
  const root = useQuery({
    ...departmentRankingOptions({
      tenantId,
      from: params.from,
      to: params.to,
      includeCost: params.includeCost,
    }),
    enabled: params.enabled !== false,
  })
  const snapshot = useSyncExternalStore(
    controller.subscribe,
    controller.getSnapshot,
    controller.getSnapshot
  )
  const refreshedCoverage = useRef(new Set<string>())
  const coverage = useQuery({
    queryKey: [
      ...enterpriseUsageQueryKey,
      'cost-coverage',
      tenantId,
      params.from,
      params.to,
    ],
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
    enabled:
      params.enabled !== false &&
      !!params.includeCost &&
      !!root.data?.cost_coverage,
    refetchInterval: (query) =>
      costCoveragePollInterval(
        query.state.dataUpdatedAt >= root.dataUpdatedAt
          ? (query.state.data ?? root.data?.cost_coverage)
          : root.data?.cost_coverage
      ),
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: true,
    retry: false,
    meta: { errorToast: false },
  })

  useEffect(() => {
    const displayed = root.data?.cost_coverage
    const current = coverage.data
    if (
      params.enabled === false ||
      !displayed ||
      !current ||
      coverage.dataUpdatedAt < root.dataUpdatedAt ||
      !needsCostCoverageRefresh(displayed, current)
    ) {
      return
    }
    const key = `${tenantId}/${params.from}/${params.to}/${current.readiness_token}/${current.cost_revision}`
    if (refreshedCoverage.current.has(key)) return
    refreshedCoverage.current.add(key)
    void controller.refresh()
  }, [
    controller,
    coverage.data,
    coverage.dataUpdatedAt,
    root.dataUpdatedAt,
    root.data?.cost_coverage,
    params.enabled,
    tenantId,
    params.from,
    params.to,
  ])
  // Keep visible branches observed without bypassing the bounded request queue.
  useQueries({
    queries: snapshot.rows
      .filter((row) => row.expanded)
      .map((row) => ({
        ...departmentRankingOptions(
          {
            tenantId,
            from: params.from,
            to: params.to,
            includeCost: params.includeCost,
          },
          row.dept_id,
          root.data?.structure_version,
          root.data?.cost_context?.id
        ),
        enabled: false,
        notifyOnChangeProps: [] as const,
      })),
  })

  useEffect(() => {
    controller.acceptRoot()
  }, [controller, root.data])

  useEffect(() => {
    controller.setEnabled(params.enabled !== false)
    return controller.dispose
  }, [controller, params.enabled])

  return {
    ...snapshot,
    costCoverage:
      coverage.dataUpdatedAt >= root.dataUpdatedAt
        ? (coverage.data ?? snapshot.costCoverage)
        : snapshot.costCoverage,
    isLoading: root.isLoading,
    error: snapshot.error ?? root.error,
    toggle: controller.toggle,
    expandAll: controller.expandAll,
    collapseAll: controller.collapseAll,
    retry: controller.retry,
    refresh: controller.refresh,
    getExportRows: controller.getExportRows,
  }
}
