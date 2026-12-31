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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  cleanup,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { CostCoverageStatus } from '../components/cost-coverage-status'
import { UsageCostCell } from '../components/usage-cost-cell'
import { useDepartmentUsageRanking } from '../hooks/use-department-usage-ranking'
import {
  costCoveragePollInterval,
  needsCostCoverageRefresh,
} from '../lib/cost-coverage'
import type {
  CostCoverage,
  DepartmentUsageRankingItem,
  DepartmentUsageRankingResponse,
} from '../types'

const clients: QueryClient[] = []
afterEach(() => {
  cleanup()
  clients.forEach((client) => client.clear())
  clients.length = 0
  vi.restoreAllMocks()
})

function coverage(overrides: Partial<CostCoverage> = {}): CostCoverage {
  return {
    state: 'building',
    fact_version: 'hourly-facts-funding-v2',
    requested_from: 100,
    requested_to: 200,
    target_through: 200,
    required_hours: 720,
    ready_hours: 480,
    pending_hours: 240,
    building_hours: 0,
    dirty_hours: 0,
    skipped_hours: 0,
    failed_hours: 0,
    continuous_ready_through: 100,
    coverage_revision: '1',
    readiness_token: 'pending',
    scheduler_state: 'running',
    has_skipped: false,
    retry_after_seconds: 8,
    reason_codes: [],
    updated_at: 100,
    cost_revision: '1',
    ...overrides,
  }
}

const item: DepartmentUsageRankingItem = {
  dept_id: 1,
  dept_name: 'Department',
  parent_id: null,
  has_children: true,
  status: 1,
  request_count: 123,
  prompt_tokens: 456,
  completion_tokens: 789,
  quota: 999,
  user_count: 2,
  cost_usd: null,
  known_cost_usd: null,
  cost_status: 'unavailable',
}

it('shows preparation progress and unknown cost without a fabricated zero', () => {
  render(
    <>
      <CostCoverageStatus coverage={coverage()} onRetry={vi.fn()} />
      <UsageCostCell item={item} coverage={coverage()} />
    </>
  )
  expect(
    screen.getByRole('progressbar', { name: 'Cost data preparation progress' })
  ).toHaveAttribute('aria-valuenow', '66.66666666666666')
  expect(screen.getByText('Cost data ready: 480 of 720 hours')).toBeVisible()
  expect(screen.queryByText('$0.00')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Usage cost details' })
  ).not.toBeInTheDocument()
})

it('shows skipped history distinctly and stops polling a terminal range', () => {
  const skipped = coverage({
    state: 'skipped',
    skipped_hours: 240,
    pending_hours: 0,
    has_skipped: true,
    retry_after_seconds: null,
  })
  render(
    <>
      <CostCoverageStatus coverage={skipped} onRetry={vi.fn()} />
      <UsageCostCell item={item} coverage={skipped} />
    </>
  )
  expect(
    screen.getByText('Historical cost data is unavailable for 240 hours.')
  ).toBeVisible()
  expect(screen.getByText('Cost data unavailable')).toBeVisible()
  expect(costCoveragePollInterval(skipped)).toBe(false)
  expect(costCoveragePollInterval(coverage())).toBe(8000)
})

it('hides previously calculated amounts when source facts become dirty', () => {
  render(
    <UsageCostCell
      item={{
        ...item,
        known_cost_usd: '2.000000',
        cost_usd: '2.000000',
        cost_status: 'estimated',
      }}
      coverage={coverage({ state: 'rebuilding' })}
    />
  )
  expect(screen.getByText('Preparing cost data')).toBeVisible()
  expect(screen.queryByText('$2.00')).not.toBeInTheDocument()
})

it('keeps a calculation failure separate from ready facts and offers manual retry', () => {
  const ready = coverage({
    state: 'ready',
    readiness_token: 'ready',
    ready_hours: 720,
    pending_hours: 0,
    retry_after_seconds: null,
  })
  render(
    <CostCoverageStatus
      coverage={ready}
      calculation={{ state: 'failed', retryable: true, reason_codes: [] }}
      onRetry={vi.fn()}
    />
  )
  expect(
    screen.getByText('Cost calculation failed. Usage remains available.')
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
  expect(needsCostCoverageRefresh(ready, { ...ready })).toBe(false)
})

it('refreshes a completed range once and reloads expanded branches with the new context', async () => {
  let resolveCoverage!: (value: unknown) => void
  const coverageRequest = new Promise((resolve) => {
    resolveCoverage = resolve
  })
  const ready = coverage({
    state: 'ready',
    readiness_token: 'ready',
    ready_hours: 720,
    pending_hours: 0,
    retry_after_seconds: null,
  })
  let rootRequests = 0
  const branchContexts: string[] = []
  const get = vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url === '/api/enterprise/usage/cost-coverage') return coverageRequest
    const params = config?.params as
      | { parent_id?: number; cost_context_id?: string }
      | undefined
    const parent = params?.parent_id
    if (parent === undefined) rootRequests++
    else branchContexts.push(params?.cost_context_id ?? '')
    const complete = rootRequests > 1
    const response: DepartmentUsageRankingResponse = {
      tenant_id: 0,
      parent_id: parent ?? null,
      from: 100,
      to: 200,
      metric_basis: 'subtree',
      sort_field: 'quota',
      sort_order: 'desc',
      structure_version: 'v1',
      items: [
        {
          ...item,
          dept_id: parent ? 2 : 1,
          parent_id: parent ?? null,
          has_children: !parent,
        },
      ],
      data_through: 200,
      is_partial: false,
      cost_context: {
        id: complete ? 'new' : 'old',
        as_of: 200,
        expires_at: 9999999999,
        timezone: 'Asia/Shanghai',
        algorithm_version: 'daily-resource-quota-v3',
        allocation_basis: 'daily_resource_quota',
        department_attribution: 'funding_allocation_department_v1',
        cost_read_mode: 'hourly_facts_v1',
        coverage_status: 'unverified',
      },
      cost_coverage: complete ? ready : coverage(),
      cost_calculation: {
        state: complete ? 'succeeded' : 'not_started',
        retryable: false,
        reason_codes: [],
      },
    }
    return { data: { success: true, data: response } }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const wrapper = (props: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{props.children}</QueryClientProvider>
  )
  const hook = renderHook(
    () => useDepartmentUsageRanking({ from: 100, to: 200, includeCost: true }),
    { wrapper }
  )
  await waitFor(() => expect(hook.result.current.rows[0]?.quota).toBe(999))
  act(() => hook.result.current.toggle(1))
  await waitFor(() => expect(hook.result.current.rows).toHaveLength(2))
  await act(async () =>
    resolveCoverage({ data: { success: true, data: ready } })
  )
  await waitFor(() => expect(hook.result.current.costContext?.id).toBe('new'))
  expect(hook.result.current.costContext).toMatchObject({
    algorithm_version: 'daily-resource-quota-v3',
    department_attribution: 'funding_allocation_department_v1',
    cost_read_mode: 'hourly_facts_v1',
  })
  expect(hook.result.current.costCoverage?.fact_version).toBe(
    'hourly-facts-funding-v2'
  )
  await waitFor(() => expect(branchContexts).toContain('new'))
  expect(branchContexts[0]).toBe('old')
  await act(async () => {
    await client.invalidateQueries({
      queryKey: ['enterprise', 'usage', 'cost-coverage'],
    })
  })
  expect(rootRequests).toBe(2)
  expect(get).toHaveBeenCalledWith(
    '/api/enterprise/usage/department-ranking',
    expect.objectContaining({
      params: expect.objectContaining({ cost_read_mode: 'hourly_facts_v1' }),
    })
  )
})
