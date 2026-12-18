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
import userEvent from '@testing-library/user-event'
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
import { useDepartmentUsageSection } from '../hooks/use-department-usage-section'
import { EnterpriseUsageContent } from '../index'
import type {
  CostCoverage,
  DepartmentUsageAnalysisSections,
  DepartmentUsageDetailResponse,
} from '../types'

const clients: QueryClient[] = []
afterEach(() => {
  cleanup()
  clients.forEach((client) => client.clear())
  clients.length = 0
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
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
  budget_consumed_quota: '500000',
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

function readySections(): DepartmentUsageAnalysisSections {
  return {
    trend: { data: detail, isLoading: false, error: null, refetch: vi.fn() },
    models: {
      data: {
        model_distribution: [
          {
            model_name: 'example-model',
            request_count: 1,
            prompt_tokens: 10,
            completion_tokens: 5,
            quota: 100,
          },
        ],
      },
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    },
    users: { data: detail, isLoading: false, error: null, refetch: vi.fn() },
    children: { data: detail, isLoading: false, error: null, refetch: vi.fn() },
  }
}

it.each([
  ['trend', 'Usage Trend'],
  ['models', 'Model Distribution'],
  ['users', 'User Usage Ranking'],
  ['children', 'Child Department Usage Ranking'],
] as const)(
  'keeps %s loading local while context and other analysis queries resolve independently',
  (section, title) => {
    const sections = readySections()
    sections[section] = {
      ...sections[section],
      data: undefined,
      isLoading: true,
    }
    renderDetail({
      detail: null,
      detailLoading: true,
      isLoading: true,
      sections,
    })
    const card = screen
      .getByText(title, { selector: '[data-slot="card-title"]' })
      .closest('[data-slot="card"]') as HTMLElement
    expect(within(card).getByText('Loading...')).toBeVisible()
    expect(within(card).queryByRole('table')).not.toBeInTheDocument()
    if (section !== 'models') {
      expect(screen.getByText('example-model')).toBeVisible()
    }
    if (section !== 'users') {
      expect(screen.getByText('Alice')).toBeVisible()
    }
    if (section !== 'children') {
      expect(screen.getByText('Child')).toBeVisible()
    }
  }
)

it.each([
  { title: 'Child Department Usage Ranking', budget: '0', expected: '$0' },
  { title: 'Peer Department Usage Ranking', budget: null, expected: '—' },
])(
  'exports the displayed budget consumption from $title',
  async ({ title, budget, expected }) => {
    const item = {
      ...department,
      budget_consumed_quota: budget,
      cost_usd: null,
    }
    const createObjectURL = vi.fn((_blob: Blob) => 'blob:department-summary')
    vi.stubGlobal(
      'URL',
      class extends URL {
        static createObjectURL = createObjectURL
        static revokeObjectURL = vi.fn()
      }
    )
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    renderDetail({
      detail: { ...detail, child_departments: [item] },
      peerItems: [item],
    })
    const card = screen
      .getByText(title)
      .closest('[data-slot="card"]') as HTMLElement
    const headers = within(card).getAllByRole('columnheader')
    const budgetIndex = headers.findIndex(
      (header) => header.textContent === 'Budget consumed quota'
    )
    const dataRow = within(card).getAllByRole('row')[1]
    expect(within(dataRow).getAllByRole('cell')[budgetIndex]).toHaveTextContent(
      expected
    )
    await userEvent
      .setup()
      .click(within(card).getByRole('button', { name: 'Export CSV' }))
    expect(createObjectURL).toHaveBeenCalledOnce()
    const csv = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader()
      reader.addEventListener('load', () => resolve(String(reader.result)), {
        once: true,
      })
      reader.addEventListener('error', reject, { once: true })
      reader.readAsText(createObjectURL.mock.calls[0][0])
    })
    expect(csv).toContain('"Quota","Budget consumed quota","Usage cost"')
    expect(csv).toContain(`,"${expected}","—",`)
  }
)

it('retries only the failed analysis section while other results remain visible', () => {
  const sections = readySections()
  sections.trend = {
    data: undefined,
    isLoading: false,
    error: new Error('Trend request failed'),
    refetch: vi.fn(),
  }
  renderDetail({ sections })
  const trend = screen
    .getByText('Usage Trend')
    .closest('[data-slot="card"]') as HTMLElement
  expect(within(trend).getByText('Trend request failed')).toBeVisible()
  within(trend).getByRole('button', { name: 'Retry' }).click()
  expect(sections.trend.refetch).toHaveBeenCalledOnce()
  expect(sections.users.refetch).not.toHaveBeenCalled()
  expect(screen.getByText('example-model')).toBeVisible()
  expect(screen.getByText('Alice')).toBeVisible()
  expect(screen.getByText('Child')).toBeVisible()
})

it('starts all analysis requests before the department context returns', async () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/enterprise/usage/department-context') {
      return new Promise(() => {})
    }
    return { data: { success: true, data: detail } }
  })
  const wrapper = (props: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{props.children}</QueryClientProvider>
  )
  const hook = renderHook(
    () => {
      const params = { deptId: 1, from: 100, to: 200, includeDescendants: true }
      return {
        context: useDepartmentUsageSection('context', params),
        trend: useDepartmentUsageSection('trend', params),
        models: useDepartmentUsageSection('model-distribution', params),
        users: useDepartmentUsageSection('user-ranking', {
          ...params,
          includeCost: true,
        }),
        children: useDepartmentUsageSection('children', {
          ...params,
          includeCost: true,
        }),
      }
    },
    { wrapper }
  )
  await waitFor(() =>
    expect(hook.result.current.users.data?.user_ranking).toHaveLength(1)
  )
  expect(hook.result.current.context.isLoading).toBe(true)
  expect(hook.result.current.models.data?.model_distribution).toBeDefined()
  expect(get.mock.calls.map(([url]) => url)).toEqual(
    expect.arrayContaining([
      '/api/enterprise/usage/department-context',
      '/api/enterprise/usage/department-trend',
      '/api/enterprise/usage/department-model-distribution',
      '/api/enterprise/usage/department-user-ranking',
      '/api/enterprise/usage/department-children',
    ])
  )
  const costRequests = get.mock.calls.filter(([, options]) => {
    const params = options?.params as Record<string, unknown> | undefined
    return params?.include_cost
  })
  expect(costRequests.map(([url]) => url)).toEqual([
    '/api/enterprise/usage/department-user-ranking',
    '/api/enterprise/usage/department-children',
  ])
})

it('cancels the previous department request and ignores its late result after selection changes', async () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  let resolvePrevious!: (value: unknown) => void
  const previousRequest = new Promise((resolve) => {
    resolvePrevious = resolve
  })
  let previousSignal: AbortSignal | undefined
  vi.spyOn(api, 'get').mockImplementation(async (_url, options) => {
    const params = options?.params as Record<string, unknown> | undefined
    if (params?.dept_id === 1) {
      previousSignal = options?.signal as AbortSignal
      return previousRequest
    }
    return {
      data: {
        success: true,
        data: {
          model_distribution: [
            {
              model_name: 'current-department-model',
              request_count: 1,
              prompt_tokens: 10,
              completion_tokens: 5,
              quota: 100,
            },
          ],
        },
      },
    }
  })
  const wrapper = (props: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{props.children}</QueryClientProvider>
  )
  const hook = renderHook(
    ({ deptId }) =>
      useDepartmentUsageSection('model-distribution', {
        deptId,
        from: 100,
        to: 200,
      }),
    { wrapper, initialProps: { deptId: 1 } }
  )
  await waitFor(() => expect(previousSignal).toBeDefined())
  hook.rerender({ deptId: 2 })
  expect(previousSignal?.aborted).toBe(true)
  await waitFor(() =>
    expect(hook.result.current.data?.model_distribution[0]?.model_name).toBe(
      'current-department-model'
    )
  )
  await act(async () =>
    resolvePrevious({
      data: {
        success: true,
        data: {
          model_distribution: [
            {
              model_name: 'previous-department-model',
              request_count: 2,
              prompt_tokens: 20,
              completion_tokens: 10,
              quota: 200,
            },
          ],
        },
      },
    })
  )
  expect(hook.result.current.data?.model_distribution[0]?.model_name).toBe(
    'current-department-model'
  )
})

it.each([
  'User Usage Ranking',
  'Child Department Usage Ranking',
  'Peer Department Usage Ranking',
])(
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
    expect(
      within(card).getByRole('columnheader', { name: 'Budget consumed quota' })
    ).toBeVisible()
    expect(within(card).getByRole('cell', { name: '$1' })).toBeVisible()
    if (title === 'Child Department Usage Ranking') {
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
        'Budget consumed quota',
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
    if (title === 'Peer Department Usage Ranking') {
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

it.each(['building', 'skipped', 'failed'])(
  'keeps other department analysis available while user ranking hours are %s',
  (state) => {
    renderDetail({
      detail: {
        ...detail,
        user_ranking: [],
        user_ranking_coverage: { ...coverage, state },
      },
    })
    const ranking = screen
      .getByText('User Usage Ranking')
      .closest('[data-slot="card"]') as HTMLElement
    expect(
      within(ranking).getByText(
        'Hourly usage data is not ready. Please try again after aggregation completes.'
      )
    ).toBeVisible()
    expect(
      within(ranking).getByRole('progressbar', {
        name: 'Hourly usage data preparation progress',
      })
    ).toBeVisible()
    expect(within(ranking).queryByRole('table')).not.toBeInTheDocument()
    expect(
      within(ranking).queryByText(
        'No department members consumed within this time range'
      )
    ).not.toBeInTheDocument()
    expect(screen.getByText('Usage Trend')).toBeVisible()
    expect(
      screen.getByText('Model Distribution', {
        selector: '[data-slot="card-title"]',
      })
    ).toBeVisible()
    expect(screen.getByText('Child Department Usage Ranking')).toBeVisible()
  }
)

it('shows user ranking when hourly usage data is ready', () => {
  renderDetail({
    detail: {
      ...detail,
      user_ranking_coverage: {
        ...coverage,
        state: 'ready',
        ready_hours: 1,
        pending_hours: 0,
      },
    },
  })
  const ranking = screen
    .getByText('User Usage Ranking')
    .closest('[data-slot="card"]') as HTMLElement
  expect(within(ranking).getByRole('table')).toBeVisible()
  expect(within(ranking).getByText('Alice')).toBeVisible()
  expect(
    within(ranking).queryByText(
      'Hourly usage data is not ready. Please try again after aggregation completes.'
    )
  ).not.toBeInTheDocument()
})

it('rejects a CSV export error while hourly usage data is incomplete', async () => {
  const message =
    'Hourly usage data is not ready. Please try again after aggregation completes.'
  const errorBlob = new Blob(
    [
      JSON.stringify({
        success: false,
        message,
        code: 'HOURLY_USAGE_NOT_READY',
      }),
    ],
    { type: 'application/json' }
  )
  vi.spyOn(errorBlob, 'text').mockResolvedValue(
    JSON.stringify({ success: false, message, code: 'HOURLY_USAGE_NOT_READY' })
  )
  vi.spyOn(api, 'get').mockResolvedValue({
    data: errorBlob,
    headers: { 'content-type': 'application/json; charset=utf-8' },
  })
  await expect(
    exportDepartmentUsageCSV({ from: 100, to: 200, departmentId: 1 })
  ).rejects.toThrow(message)
})

it('reloads user ranking when hourly usage data becomes ready without requesting cost', async () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  let resolveCoverage!: (value: unknown) => void
  const coverageRequest = new Promise((resolve) => {
    resolveCoverage = resolve
  })
  let resolveRanking!: (value: unknown) => void
  const rankingRequest = new Promise((resolve) => {
    resolveRanking = resolve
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
    if (requests > 1) return rankingRequest
    return {
      data: {
        success: true,
        data: {
          ...detail,
          user_ranking: requests === 1 ? [] : detail.user_ranking,
          user_ranking_coverage: requests === 1 ? coverage : ready,
        },
      },
    }
  })
  const wrapper = (props: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{props.children}</QueryClientProvider>
  )
  const hook = renderHook(
    () =>
      useDepartmentUsageSection('user-ranking', {
        deptId: 1,
        from: 100,
        to: 200,
      }),
    { wrapper }
  )
  await waitFor(() =>
    expect(hook.result.current.data?.user_ranking_coverage?.state).toBe(
      'building'
    )
  )
  await act(async () =>
    resolveCoverage({ data: { success: true, data: ready } })
  )
  await waitFor(() => expect(requests).toBe(2))
  expect(hook.result.current.data?.user_ranking_coverage?.state).toBe(
    'building'
  )
  expect(hook.result.current.data?.user_ranking).toEqual([])
  await act(async () =>
    resolveRanking({
      data: {
        success: true,
        data: { ...detail, user_ranking_coverage: ready },
      },
    })
  )
  await waitFor(() =>
    expect(hook.result.current.data?.user_ranking[0]?.username).toBe('alice')
  )
  expect(hook.result.current.data?.user_ranking_coverage?.state).toBe('ready')
  expect(requests).toBe(2)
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
