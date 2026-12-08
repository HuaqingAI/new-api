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
  within,
} from '@testing-library/react'
import type { ComponentProps, ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import {
  exportDepartmentUsageCSV,
  getDepartmentUsageDetail,
  getDepartmentUsagePeers,
} from '../api'
import { useDepartmentUsageDetail } from '../hooks/use-department-usage-detail'
import { useDepartmentUsagePeers } from '../hooks/use-department-usage-peers'
import { EnterpriseUsageContent } from '../index'
import type { CostCoverage, DepartmentUsageDetailResponse } from '../types'

const clients: QueryClient[] = []
afterEach(() => {
  cleanup()
  clients.forEach((client) => client.clear())
  clients.length = 0
  vi.restoreAllMocks()
})

const coverage: CostCoverage = {
  state: 'building',
  fact_version: 'hourly-facts-funding-v2',
  requested_from: 100,
  requested_to: 200,
  target_through: 200,
  required_hours: 1,
  ready_hours: 0,
  pending_hours: 1,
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
}

const cost = {
  cost_usd: '1.250000',
  known_cost_usd: '1.250000',
  metered_cost_usd: '1.000000',
  subscription_cost_usd: '0.250000',
  cost_status: 'estimated' as const,
}
const department = {
  dept_id: 2,
  dept_name: 'Child',
  window_start: 100,
  window_end: 200,
  request_count: 1,
  prompt_tokens: 10,
  completion_tokens: 5,
  quota: 100,
  user_count: 1,
  model_distribution: [],
  ...cost,
}
const detail: DepartmentUsageDetailResponse = {
  ...department,
  dept_id: 1,
  dept_name: 'Engineering',
  token_count: 15,
  user_ranking: [
    {
      user_id: 1,
      username: 'alice',
      display_name: 'Alice',
      request_count: 1,
      prompt_tokens: 10,
      completion_tokens: 5,
      token_count: 15,
      quota: 100,
      ...cost,
    },
  ],
  child_departments: [department],
  trend: [],
  recent_logs_entry: {
    path: '/usage-logs/common',
    section: 'common',
    filters: {
      department_id: 1,
      department_name: 'Engineering',
      start_timestamp: 100,
      end_timestamp: 199,
      username: '',
      username_options: [],
      user_options: [],
    },
  },
  scope: {
    department_ids: [1, 2],
    include_descendants: true,
    metric_basis: 'subtree',
    department_count: 2,
    consuming_department_count: 1,
    data_through: 200,
    is_partial: false,
  },
}

function renderDetail(
  overrides: Partial<ComponentProps<typeof EnterpriseUsageContent>> = {}
) {
  render(
    <EnterpriseUsageContent
      items={[{ ...department, dept_id: 1, dept_name: 'Engineering' }]}
      peerItems={[{ ...department, dept_id: 3, dept_name: 'Peer' }]}
      selectedDepartmentId={1}
      currentDepartmentName='Engineering'
      detail={detail}
      detailLoading={false}
      detailErrorMessage={null}
      isLoading={false}
      errorMessage={null}
      rangeLabel='2026-12-08'
      customRange={{ from: '2026-12-08', to: '2026-12-08', isValid: true }}
      onCustomRangeChange={vi.fn()}
      onApplyCustomRange={vi.fn()}
      onPresetChange={vi.fn()}
      selectedPreset='today'
      onRetry={vi.fn()}
      onSelectDepartment={vi.fn()}
      onRetryDetail={vi.fn()}
      rankSort='quota'
      onSortChange={vi.fn()}
      summarySort='requests'
      summaryOrder='desc'
      onSummarySortChange={vi.fn()}
      onExport={vi.fn()}
      exportLoading={false}
      onOpenRecentLogs={vi.fn()}
      peers={{
        parent_department_id: null,
        parent_department_name: '',
        items: [{ ...department, dept_id: 3, dept_name: 'Peer' }],
        data_through: 200,
        is_partial: false,
      }}
      {...overrides}
    />
  )
}

it.each(['User Ranking', 'Child Department Usage', 'Peer Department Snapshot'])(
  'shows the shared calculated cost in %s when department detail opens',
  (title) => {
    renderDetail()
    const card = screen
      .getByText(title)
      .closest('[data-slot="card"]') as HTMLElement
    expect(
      within(card).getByRole('columnheader', { name: 'Usage cost' })
    ).toBeVisible()
    expect(
      within(card).getByRole('button', { name: 'Usage cost details' })
    ).toHaveTextContent('$1.25')
    if (title === 'Child Department Usage') {
      expect(
        within(card)
          .getAllByRole('columnheader')
          .map((header) => header.textContent)
      ).toEqual([
        'Department',
        'Requests',
        'Prompt Tokens',
        'Completion Tokens',
        'Quota',
        'Usage cost',
        'Users',
        'Actions',
      ])
      expect(
        within(card)
          .getAllByRole('cell')
          .slice(1, 4)
          .map((cell) => cell.textContent)
      ).toEqual(['1', '10', '5'])
    }
    if (title === 'Peer Department Snapshot') {
      expect(
        within(card).queryByRole('columnheader', { name: 'Model Distribution' })
      ).not.toBeInTheDocument()
    }
  }
)

it.each(['detail', 'peers', 'export'] as const)(
  'requests the hourly cost calculation for the %s API',
  async (operation) => {
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: new Blob(['cost']),
      headers: { 'content-type': 'text/csv' },
    })
    const params = { from: 100, to: 200, includeCost: true }
    if (operation === 'detail') {
      await getDepartmentUsageDetail({ ...params, deptId: 1 })
    } else if (operation === 'peers') {
      await getDepartmentUsagePeers({ ...params, departmentId: 1 })
    } else {
      await exportDepartmentUsageCSV(params)
    }
    expect(get).toHaveBeenCalledWith(
      expect.any(String),
      expect.objectContaining({
        params: expect.objectContaining({
          include_cost: true,
          cost_read_mode: 'hourly_facts_v1',
        }),
      })
    )
  }
)

it('keeps stale costs hidden in all detail tables while cost facts are rebuilt', () => {
  renderDetail({
    detail: { ...detail, cost_coverage: coverage },
    peers: {
      parent_department_id: null,
      parent_department_name: '',
      items: [department],
      data_through: 200,
      is_partial: false,
      cost_coverage: coverage,
    },
  })
  expect(
    screen.queryByRole('button', { name: 'Usage cost details' })
  ).not.toBeInTheDocument()
  expect(
    screen.getAllByText('Preparing cost data').length
  ).toBeGreaterThanOrEqual(3)
  expect(screen.queryByText('$0.00')).not.toBeInTheDocument()
  expect(screen.queryByText('$1.25')).not.toBeInTheDocument()
})

it.each(['detail', 'peers'] as const)(
  'reloads the %s cost once when shared coverage becomes ready',
  async (operation) => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    clients.push(client)
    let resolveCoverage!: (value: unknown) => void
    const coverageRequest = new Promise((resolve) => {
      resolveCoverage = resolve
    })
    const ready = {
      ...coverage,
      state: 'ready',
      readiness_token: 'ready',
      ready_hours: 1,
      pending_hours: 0,
      retry_after_seconds: null,
    }
    let requests = 0
    vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/enterprise/usage/cost-coverage') return coverageRequest
      requests++
      const data =
        operation === 'detail'
          ? detail
          : {
              parent_department_id: null,
              parent_department_name: '',
              items: [department],
              data_through: 200,
              is_partial: false,
            }
      return {
        data: {
          success: true,
          data: { ...data, cost_coverage: requests === 1 ? coverage : ready },
        },
      }
    })
    const wrapper = (props: { children: ReactNode }) => (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    )
    // Each operation uses its real query and the shared coverage reader.
    const hook = renderHook(
      () => {
        const params = { from: 100, to: 200, includeCost: true }
        const detailQuery = useDepartmentUsageDetail({
          ...params,
          deptId: operation === 'detail' ? 1 : undefined,
        })
        const peersQuery = useDepartmentUsagePeers({
          ...params,
          departmentId: operation === 'peers' ? 1 : undefined,
        })
        return operation === 'detail' ? detailQuery : peersQuery
      },
      { wrapper }
    )
    await waitFor(() =>
      expect(hook.result.current.data?.cost_coverage?.state).toBe('building')
    )
    await act(async () =>
      resolveCoverage({ data: { success: true, data: ready } })
    )
    await waitFor(() =>
      expect(hook.result.current.data?.cost_coverage?.state).toBe('ready')
    )
    await waitFor(() => expect(requests).toBe(2))
    await act(async () =>
      client.invalidateQueries({
        queryKey: ['enterprise', 'usage', 'cost-coverage'],
      })
    )
    expect(requests).toBe(2)
  }
)
