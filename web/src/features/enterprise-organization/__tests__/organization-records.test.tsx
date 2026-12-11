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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import i18n from '@/i18n/config'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import {
  OrganizationGovernance,
  OrganizationRequests,
} from '../components/OrganizationRecords'
import type { GovernanceTimelineItem, QuotaRequestItem } from '../types'

let queryClient: QueryClient

beforeEach(async () => {
  await i18n.changeLanguage('en')
  queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  useAuthStore.getState().auth.setUser({ id: 7, role: 1, username: 'owner' })
})

afterEach(() => {
  cleanup()
  queryClient.clear()
  useAuthStore.getState().auth.setUser(null)
  vi.restoreAllMocks()
})

function Wrapper(props: { children: ReactNode }) {
  return (
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={queryClient}>
        {props.children}
      </QueryClientProvider>
    </I18nextProvider>
  )
}

function quotaRequest(
  overrides: Partial<QuotaRequestItem> = {}
): QuotaRequestItem {
  return {
    id: 42,
    tenant_id: 0,
    department_id: 14,
    department_name: 'Engineering',
    department_budget_id: 8,
    budget_name: 'Engineering Pool',
    budget_type: 'balance',
    budget_mode: 'department_budget',
    requester_user_id: 9,
    requester_username: 'employee',
    requester_display_name: 'Employee',
    requested_quota: 1000000,
    approved_quota: 0,
    status: 'submitted',
    approver_user_id: 0,
    approver_username: '',
    approval_reason: '',
    request_reason: 'Project review',
    allocation_id: 0,
    owner_count_snapshot: 1,
    fallback: '',
    submitted_at: 1796918400,
    approved_at: 0,
    rejected_at: 0,
    fulfilled_at: 0,
    processed_at: 0,
    expires_at: 0,
    created_at: 1796918400,
    updated_at: 1796918400,
    ...overrides,
  }
}

function governanceRecord(id = 42): GovernanceTimelineItem {
  return {
    trace_id: `admin_action:${id}`,
    source_type: 'admin_action',
    source_id: id,
    action_type: 'enterprise.organization.department_budget.resize',
    tenant_id: 0,
    actor_id: 7,
    actor_name: 'Owner',
    target: {
      department_id: 14,
      department_name: 'Engineering',
      user_id: 0,
      username: '',
      display_name: '',
      object_type: 'enterprise_department_budget',
      object_id: '8',
      object_name: 'Engineering Pool',
    },
    quota_delta: 0,
    before_quota: 0,
    after_quota: 0,
    status: 'recorded',
    occurred_at: 1796918400,
    detail_route: '',
    detail_api_path: '',
    summary: '',
  }
}

it('pages approval requests across departments and resets to the first page when the scope changes', async () => {
  const user = userEvent.setup()
  const get = vi.spyOn(api, 'get').mockImplementation(async (_url, config) => ({
    data: {
      success: true,
      data: {
        items: [
          quotaRequest({
            id: (config?.params as { page?: number } | undefined)?.page ?? 1,
          }),
        ],
        total: 21,
      },
    },
  }))
  const view = render(<OrganizationRequests tenantId={0} />, {
    wrapper: Wrapper,
  })

  await screen.findByText('Employee', { exact: true })
  expect(get).toHaveBeenLastCalledWith('/api/enterprise/quota-requests', {
    params: expect.objectContaining({
      tenant_id: 0,
      department_id: undefined,
      view: 'approval',
      status: 'submitted',
      page: 1,
      page_size: 20,
    }),
  })
  await user.click(screen.getByRole('button', { name: 'Go to next page' }))
  await screen.findByText('2 / 2')
  view.rerender(<OrganizationRequests tenantId={0} departmentId={14} />)
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith('/api/enterprise/quota-requests', {
      params: expect.objectContaining({ department_id: 14, page: 1 }),
    })
  )
  expect(await screen.findByText('1 / 2')).toBeVisible()
})

it('keeps fulfilled approvals in history and applies real server status and requester filters', async () => {
  const user = userEvent.setup()
  const get = vi.spyOn(api, 'get').mockImplementation(async (_url, config) => ({
    data: {
      success: true,
      data: {
        items: [
          quotaRequest({
            status:
              (config?.params as { view?: string } | undefined)?.view ===
              'history'
                ? 'fulfilled'
                : 'submitted',
          }),
        ],
        total: 1,
      },
    },
  }))
  render(<OrganizationRequests tenantId={0} />, { wrapper: Wrapper })
  await screen.findByText('Employee', { exact: true })
  await user.click(screen.getByRole('tab', { name: 'Request history' }))
  expect(await screen.findByText('Fulfilled', { exact: true })).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Approve' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('combobox', { name: 'Request status' }))
  await user.click(
    screen.getByRole('option', { name: 'Approved and fulfilled' })
  )
  expect(
    screen.getByRole('combobox', { name: 'Request status' })
  ).toHaveTextContent('Approved and fulfilled')
  await user.type(
    screen.getByRole('textbox', { name: 'Requester' }),
    'employee'
  )
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith('/api/enterprise/quota-requests', {
      params: expect.objectContaining({
        view: 'history',
        status: 'fulfilled',
        requester_keyword: 'employee',
        page: 1,
      }),
    })
  )
})

it.each([
  { tab: 'Pending my approval', view: 'approval', keyword: '  陈晓  ' },
  { tab: 'Request history', view: 'history', keyword: '  chen_xiao  ' },
])(
  'filters $tab by requester text and clears the filter without changing the scope',
  async (fixture) => {
    const user = userEvent.setup()
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: { items: [], total: 41 } },
    })
    render(<OrganizationRequests tenantId={12} departmentId={14} />, {
      wrapper: Wrapper,
    })
    await user.click(screen.getByRole('tab', { name: fixture.tab }))
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Go to next page' })
      ).toBeEnabled()
    )
    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    expect(await screen.findByText('2 / 3')).toBeVisible()

    const requester = screen.getByRole('textbox', { name: 'Requester' })
    await user.type(requester, fixture.keyword)
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith('/api/enterprise/quota-requests', {
        params: expect.objectContaining({
          tenant_id: 12,
          department_id: 14,
          view: fixture.view,
          requester_keyword: fixture.keyword.trim(),
          page: 1,
          page_size: 20,
        }),
      })
    )
    expect(requester).not.toHaveAttribute('inputmode', 'numeric')
    expect(requester).not.toHaveAttribute('aria-invalid', 'true')

    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith('/api/enterprise/quota-requests', {
        params: expect.objectContaining({
          requester_keyword: fixture.keyword.trim(),
          page: 2,
        }),
      })
    )
    await user.clear(requester)
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith('/api/enterprise/quota-requests', {
        params: expect.objectContaining({
          tenant_id: 12,
          department_id: 14,
          view: fixture.view,
          requester_keyword: undefined,
          page: 1,
        }),
      })
    )
    expect(screen.getByText('1 / 3')).toBeVisible()
  }
)

it('lets a department owner act on the server approval scope without exposing administrator controls', async () => {
  const user = userEvent.setup()
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { items: [quotaRequest({ tenant_id: 12 })], total: 1 },
    },
  })
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: { item: quotaRequest({ status: 'fulfilled' }) },
    },
  })
  render(<OrganizationRequests tenantId={0} />, { wrapper: Wrapper })
  await screen.findByRole('button', { name: 'Approve' })
  await user.type(
    screen.getByRole('textbox', { name: 'Approval reason is required' }),
    'Within team budget'
  )
  await user.click(screen.getByRole('button', { name: 'Approve' }))
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/enterprise/quota-requests/42/decision',
      expect.objectContaining({
        tenant_id: 12,
        action: 'approve',
        approval_reason: 'Within team budget',
        approved_quota: 1000000,
      }),
      { skipBusinessError: true }
    )
  )
  expect(
    screen.queryByRole('button', { name: 'Manual Grant' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Create Budget Pool' })
  ).not.toBeInTheDocument()
})

it('shows request failures as a retryable error instead of an empty result', async () => {
  const user = userEvent.setup()
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValueOnce({
      data: { success: false, message: 'Scope unavailable' },
    })
    .mockResolvedValue({
      data: { success: true, data: { items: [], total: 0 } },
    })
  render(<OrganizationRequests tenantId={0} />, { wrapper: Wrapper })
  expect(await screen.findByText('Scope unavailable')).toBeVisible()
  expect(screen.queryByText('No quota requests yet')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('No quota requests yet')).toBeVisible()
  expect(get).toHaveBeenCalledTimes(2)
  expect(screen.getByRole('button', { name: 'Go to next page' })).toBeDisabled()
})

it('pages governance actions without a department filter and exposes notification records separately', async () => {
  const user = userEvent.setup()
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: {
        items: url.endsWith('/timeline') ? [governanceRecord()] : [],
        total: url.endsWith('/timeline') ? 21 : 0,
        page: 1,
        page_size: 20,
      },
    },
  }))
  render(<OrganizationGovernance tenantId={0} />, { wrapper: Wrapper })
  await screen.findByText('admin_action:42')
  await user.click(screen.getByRole('button', { name: 'Go to next page' }))
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/enterprise/governance/timeline',
      {
        params: expect.objectContaining({
          department_id: undefined,
          page: 2,
          page_size: 20,
        }),
      }
    )
  )
  await user.click(screen.getByRole('tab', { name: 'Notification delivery' }))
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/enterprise/governance/notifications',
      {
        params: expect.objectContaining({
          department_id: undefined,
          page: 1,
          page_size: 20,
        }),
      }
    )
  )
  expect(await screen.findByText('No governance activity yet')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Resend' })
  ).not.toBeInTheDocument()
})

it('offers only supported notification sources while retaining all timeline sources', async () => {
  const user = userEvent.setup()
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { items: [], total: 0 } },
  })
  render(<OrganizationGovernance tenantId={0} />, { wrapper: Wrapper })
  await user.click(screen.getByRole('tab', { name: 'Notification delivery' }))
  await user.click(screen.getByRole('combobox', { name: 'Record type' }))
  expect(
    screen.getAllByRole('option').map((option) => option.textContent)
  ).toEqual(['All record types', 'Quota requests', 'Member wallet allocations'])
  await user.keyboard('{Escape}')
  await user.click(screen.getByRole('tab', { name: 'Governance timeline' }))
  await user.click(screen.getByRole('combobox', { name: 'Record type' }))
  expect(
    screen.getAllByRole('option').map((option) => option.textContent)
  ).toEqual([
    'All record types',
    'Administrative actions',
    'Quota requests',
    'Member wallet allocations',
    'Department budget delegations',
  ])
})

it.each([
  {
    label: 'Administrative actions',
    source: 'admin_action',
    expected: undefined,
  },
  {
    label: 'Department budget delegations',
    source: 'budget_delegation',
    expected: undefined,
  },
  {
    label: 'Quota requests',
    source: 'quota_request',
    expected: 'quota_request',
  },
  {
    label: 'Member wallet allocations',
    source: 'quota_allocation',
    expected: 'quota_allocation',
  },
])(
  'uses a supported source when switching from $label to notification delivery',
  async (fixture) => {
    const user = userEvent.setup()
    const get = vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
      const source = (config?.params as { source_type?: string } | undefined)
        ?.source_type
      if (
        url.endsWith('/notifications') &&
        source &&
        !['quota_request', 'quota_allocation'].includes(source)
      ) {
        return {
          data: { success: false, message: 'Invalid notification source' },
        }
      }
      return { data: { success: true, data: { items: [], total: 201 } } }
    })
    render(<OrganizationGovernance tenantId={12} departmentId={14} />, {
      wrapper: Wrapper,
    })
    await user.click(screen.getByRole('combobox', { name: 'Record type' }))
    await user.click(screen.getByRole('option', { name: fixture.label }))
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith(
        '/api/enterprise/governance/timeline',
        {
          params: expect.objectContaining({ source_type: fixture.source }),
        }
      )
    )
    await user.click(screen.getByRole('combobox', { name: 'Rows per page' }))
    await user.click(screen.getByRole('option', { name: /^100$/ }))
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Go to next page' })
      ).toBeEnabled()
    )
    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    expect(await screen.findByText('2 / 3')).toBeVisible()
    get.mockClear()

    await user.click(screen.getByRole('tab', { name: 'Notification delivery' }))
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith(
        '/api/enterprise/governance/notifications',
        {
          params: expect.objectContaining({
            tenant_id: 12,
            department_id: 14,
            source_type: fixture.expected,
            page: 1,
            page_size: 100,
          }),
        }
      )
    )
    expect(
      screen.getByRole('combobox', { name: 'Record type' })
    ).toHaveTextContent(fixture.expected ? fixture.label : 'All record types')
    expect(screen.getByText('1 / 3')).toBeVisible()
    expect(
      screen.queryByText('Invalid notification source')
    ).not.toBeInTheDocument()
    expect(get).not.toHaveBeenCalledWith(
      '/api/enterprise/governance/notifications',
      { params: expect.objectContaining({ source_type: 'admin_action' }) }
    )
    expect(get).not.toHaveBeenCalledWith(
      '/api/enterprise/governance/notifications',
      { params: expect.objectContaining({ source_type: 'budget_delegation' }) }
    )
  }
)

it('keeps allocation records within the existing allocation or delegation source and resets pagination on a source change', async () => {
  const user = userEvent.setup()
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        items: [governanceRecord()],
        total: 21,
        page: 1,
        page_size: 20,
      },
    },
  })
  render(<OrganizationGovernance tenantId={0} mode='allocations' />, {
    wrapper: Wrapper,
  })
  await screen.findByText('admin_action:42')
  expect(get).toHaveBeenLastCalledWith('/api/enterprise/governance/timeline', {
    params: expect.objectContaining({ source_type: 'quota_allocation' }),
  })
  await user.click(screen.getByRole('button', { name: 'Go to next page' }))
  await screen.findByText('2 / 2')
  await user.click(
    screen.getByRole('tab', { name: 'Department budget delegations' })
  )
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/enterprise/governance/timeline',
      {
        params: expect.objectContaining({
          source_type: 'budget_delegation',
          page: 1,
        }),
      }
    )
  )
})

it.each(['timeline', 'notifications'])(
  'shows %s failures as errors rather than empty governance activity',
  async (endpoint) => {
    const user = userEvent.setup()
    vi.spyOn(api, 'get').mockImplementation(async (url) => ({
      data: url.endsWith(`/${endpoint}`)
        ? { success: false, message: 'Governance scope unavailable' }
        : { success: true, data: { items: [], total: 0 } },
    }))
    render(<OrganizationGovernance tenantId={0} />, { wrapper: Wrapper })
    if (endpoint === 'notifications') {
      await user.click(
        screen.getByRole('tab', { name: 'Notification delivery' })
      )
    }
    expect(
      await screen.findByText('Governance scope unavailable')
    ).toBeVisible()
    expect(
      screen.queryByText('No governance activity yet')
    ).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
  }
)

it.each([
  {
    name: 'pending approvals',
    kind: 'requests',
    initialTab: undefined,
    endpoint: '/api/enterprise/quota-requests',
    params: { view: 'approval', status: 'submitted' },
    nextTab: 'Request history',
    nextParams: { view: 'history' },
  },
  {
    name: 'request history',
    kind: 'requests',
    initialTab: 'Request history',
    endpoint: '/api/enterprise/quota-requests',
    params: { view: 'history' },
    nextTab: 'Pending my approval',
    nextParams: { view: 'approval', status: 'submitted' },
  },
  {
    name: 'wallet allocations',
    kind: 'allocations',
    initialTab: undefined,
    endpoint: '/api/enterprise/governance/timeline',
    params: { source_type: 'quota_allocation' },
    nextTab: 'Department budget delegations',
    nextParams: { source_type: 'budget_delegation' },
  },
  {
    name: 'department delegations',
    kind: 'allocations',
    initialTab: 'Department budget delegations',
    endpoint: '/api/enterprise/governance/timeline',
    params: { source_type: 'budget_delegation' },
    nextTab: 'Member wallet allocations',
    nextParams: { source_type: 'quota_allocation' },
  },
  {
    name: 'governance timeline',
    kind: 'governance',
    initialTab: undefined,
    endpoint: '/api/enterprise/governance/timeline',
    params: {},
    nextTab: 'Notification delivery',
    nextParams: {},
  },
  {
    name: 'notification delivery',
    kind: 'governance',
    initialTab: 'Notification delivery',
    endpoint: '/api/enterprise/governance/notifications',
    params: {},
    nextTab: 'Governance timeline',
    nextParams: {},
  },
])(
  'lets $name request 100 rows, resets the page on size changes and retains the size across tabs',
  async (fixture) => {
    const user = userEvent.setup()
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: { items: [], total: 201 } },
    })
    render(
      fixture.kind === 'requests' ? (
        <OrganizationRequests tenantId={0} />
      ) : (
        <OrganizationGovernance
          tenantId={0}
          mode={fixture.kind === 'allocations' ? 'allocations' : 'governance'}
        />
      ),
      { wrapper: Wrapper }
    )
    if (fixture.initialTab) {
      await user.click(screen.getByRole('tab', { name: fixture.initialTab }))
    }
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Go to next page' })
      ).toBeEnabled()
    )
    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith(fixture.endpoint, {
        params: expect.objectContaining({
          ...fixture.params,
          page: 2,
          page_size: 20,
        }),
      })
    )
    await user.click(screen.getByRole('combobox', { name: 'Rows per page' }))
    await user.click(screen.getByRole('option', { name: /^100$/ }))
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith(fixture.endpoint, {
        params: expect.objectContaining({
          ...fixture.params,
          page: 1,
          page_size: 100,
        }),
      })
    )
    expect(
      screen.getByRole('combobox', { name: 'Rows per page' })
    ).toHaveTextContent('100')
    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith(fixture.endpoint, {
        params: expect.objectContaining({
          ...fixture.params,
          page: 2,
          page_size: 100,
        }),
      })
    )
    expect(await screen.findByText('2 / 3')).toBeVisible()
    await user.click(screen.getByRole('tab', { name: fixture.nextTab }))
    const nextEndpoint =
      fixture.kind === 'governance'
        ? `/api/enterprise/governance/${fixture.nextTab === 'Notification delivery' ? 'notifications' : 'timeline'}`
        : fixture.endpoint
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith(nextEndpoint, {
        params: expect.objectContaining({
          ...fixture.nextParams,
          page: 1,
          page_size: 100,
        }),
      })
    )
    expect(
      screen.getByRole('combobox', { name: 'Rows per page' })
    ).toHaveTextContent('100')
  }
)

it.each(['requester', 'request status', 'record type'])(
  'retains 100 rows and resets to the first page when the %s filter changes',
  async (filter) => {
    const user = userEvent.setup()
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: { items: [], total: 201 } },
    })
    render(
      filter === 'record type' ? (
        <OrganizationGovernance tenantId={0} />
      ) : (
        <OrganizationRequests tenantId={0} />
      ),
      { wrapper: Wrapper }
    )
    if (filter === 'request status') {
      await user.click(screen.getByRole('tab', { name: 'Request history' }))
    }
    await user.click(
      await screen.findByRole('combobox', { name: 'Rows per page' })
    )
    await user.click(screen.getByRole('option', { name: /^100$/ }))
    await waitFor(() => expect(screen.getByText('1 / 3')).toBeVisible())
    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    expect(await screen.findByText('2 / 3')).toBeVisible()
    if (filter === 'requester') {
      await user.type(
        screen.getByRole('textbox', { name: 'Requester' }),
        'employee'
      )
    } else {
      await user.click(
        screen.getByRole('combobox', {
          name: filter === 'record type' ? 'Record type' : 'Request status',
        })
      )
      await user.click(
        screen.getByRole('option', {
          name:
            filter === 'record type'
              ? 'Administrative actions'
              : 'Approved and fulfilled',
        })
      )
    }
    const endpoint =
      filter === 'record type'
        ? '/api/enterprise/governance/timeline'
        : '/api/enterprise/quota-requests'
    let params: Record<string, string | number>
    if (filter === 'requester') params = { requester_keyword: 'employee' }
    else if (filter === 'record type') params = { source_type: 'admin_action' }
    else params = { status: 'fulfilled' }
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith(endpoint, {
        params: expect.objectContaining({ ...params, page: 1, page_size: 100 }),
      })
    )
    expect(
      screen.getByRole('combobox', { name: 'Rows per page' })
    ).toHaveTextContent('100')
  }
)
