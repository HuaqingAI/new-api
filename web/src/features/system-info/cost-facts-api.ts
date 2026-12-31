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
import dayjs from '@/lib/dayjs'
import { requireServerSuccess } from '@/lib/server-error-message'

type CostFactResponse<T> = { success: boolean; message: string; data: T }

export type CostFactDataset = {
  id: string
  fact_version: string
  state: string
  bootstrap_from: number
  bootstrap_to: number
  pause_history: boolean
  paused: boolean
}

export type CostFactSummary = {
  dataset: CostFactDataset | null
  window_counts: Record<string, number>
  total_hours: number
  ready_hours: number
  skipped_hours: number
  failed_hours: number
  live_ready_through: number
  updated_at: number
}

export type CostFactPlan = {
  id: string
  kind: string
  state: string
  from: number
  to: number
  total_hours: number
  ready_hours: number
  skipped_hours: number
  processed_hours: number
}

export type CostFactWindow = {
  id: string
  hour_start: number
  hour_end: number
  state: string
  source_status: string
  skip_reason_code: string
  attempt_count: number
}

export type CostFactOperation =
  | 'pause_history'
  | 'resume_history'
  | 'retry_skipped'
  | 'rebuild'
  | 'extend_history'
export const costFactsQueryKey = ['system-info', 'cost-facts'] as const

export function parseCostFactHour(value: string): number {
  if (!/^\d{4}-\d{2}-\d{2}T\d{2}:00$/.test(value)) return Number.NaN
  try {
    const date = dayjs.tz(value, 'Asia/Shanghai')
    if (!date.isValid() || date.format('YYYY-MM-DDTHH:mm') !== value) {
      return Number.NaN
    }
    return date.unix()
  } catch {
    return Number.NaN
  }
}

export async function getCostFactSummary(signal?: AbortSignal) {
  const response = await api.get<CostFactResponse<CostFactSummary>>(
    '/api/system-task/cost-facts/summary',
    { signal }
  )
  return requireServerSuccess(response.data).data
}

export async function getCostFactPlans(cursor?: string, signal?: AbortSignal) {
  const response = await api.get<
    CostFactResponse<{ items: CostFactPlan[]; next_cursor: string | null }>
  >('/api/system-task/cost-facts/plans', {
    params: { limit: 20, cursor },
    signal,
  })
  return requireServerSuccess(response.data).data
}

export async function getCostFactWindows(
  from: number,
  to: number,
  cursor?: string,
  signal?: AbortSignal
) {
  const response = await api.get<
    CostFactResponse<{ items: CostFactWindow[]; next_cursor: string | null }>
  >('/api/system-task/cost-facts/windows', {
    params: { from, to, state: 'skipped', limit: 100, cursor },
    signal,
  })
  return requireServerSuccess(response.data).data
}

export async function requestCostFactOperation(request: {
  operation: CostFactOperation
  request_key: string
  dataset_id: string
  from?: number
  to?: number
}) {
  const response = await api.post<CostFactResponse<{ request_id: string }>>(
    '/api/system-task/cost-facts/requests',
    request
  )
  return requireServerSuccess(response.data).data
}
