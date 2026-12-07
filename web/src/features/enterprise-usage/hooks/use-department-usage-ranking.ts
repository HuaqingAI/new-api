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
import { useEffect, useMemo, useSyncExternalStore } from 'react'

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
    isLoading: root.isLoading,
    error: snapshot.error ?? root.error,
    toggle: controller.toggle,
    expandAll: controller.expandAll,
    collapseAll: controller.collapseAll,
    retry: controller.retry,
    refresh: controller.refresh,
  }
}
