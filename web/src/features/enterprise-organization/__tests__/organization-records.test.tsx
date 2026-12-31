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
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import type { ReactNode } from 'react'
import { I18nextProvider } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { Toaster } from '@/components/ui/sonner'
import i18n, { resources } from '@/i18n/config'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import {
  OrganizationGovernance,
  OrganizationRequests,
} from '../components/OrganizationRecords'
import { createQuotaRequestDecisionSchema } from '../lib/form-schemas'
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
  toast.dismiss()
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
    approver_display_name: '',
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
    trace_id: `budget_delegation:${id}:create`,
    source_type: 'budget_delegation',
    source_id: id,
    action_type: 'enterprise.organization.budget_delegation.create',
    tenant_id: 0,
    actor_id: 7,
    actor_name: 'Owner',
    target: {
      department_id: 14,
      department_name: 'Engineering',
      user_id: 0,
      username: '',
      display_name: '',
      object_type: 'enterprise_budget_delegation',
      object_id: String(id),
      object_name: 'Engineering Pool',
    },
    quota_delta: 0,
    before_quota: 0,
    after_quota: 0,
    status: 'active',
    occurred_at: 1796918400,
    detail_route: '',
    detail_api_path: '',
    summary: '',
    notification_delivery: { total: 1, sent: 1 },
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
            ...((config?.params as { view?: string } | undefined)?.view ===
            'history'
              ? {
                  approver_user_id: 253,
                  approver_username: 'zhuchaoli',
                  approver_display_name: '朱超力',
                }
              : {}),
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
  expect(screen.getByText('朱超力', { exact: true })).toBeVisible()
  expect(screen.getByText('zhuchaoli · #253', { exact: true })).toBeVisible()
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
  expect(
    screen.getAllByRole('textbox', { name: 'Decision note' })
  ).toHaveLength(1)
  expect(
    screen.queryByRole('textbox', { name: 'Approval reason is required' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('textbox', {
      name: 'Rejected requests must include a reject reason',
    })
  ).not.toBeInTheDocument()
  await user.type(
    screen.getByRole('textbox', { name: 'Decision note' }),
    '  Within team budget  '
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

it.each([
  { name: 'an empty note', note: '' },
  { name: 'only spaces', note: '   ' },
])(
  'blocks rejection with $name and submits the shared note after correction',
  async ({ note }) => {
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
        data: { item: quotaRequest({ status: 'rejected' }) },
      },
    })
    render(
      <>
        <OrganizationRequests tenantId={0} />
        <Toaster />
      </>,
      { wrapper: Wrapper }
    )
    const decisionNote = await screen.findByRole('textbox', {
      name: 'Decision note',
    })
    expect(decisionNote).toHaveAccessibleDescription(
      'Optional for approval; required for rejection'
    )
    if (note) await user.type(decisionNote, note)
    await user.click(screen.getByRole('button', { name: 'Reject' }))

    expect(
      await screen.findByText('Rejected requests must include a reject reason')
    ).toBeVisible()
    expect(post).not.toHaveBeenCalled()

    await user.clear(decisionNote)
    await user.type(decisionNote, '  Budget is unavailable  ')
    await user.click(screen.getByRole('button', { name: 'Reject' }))
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/enterprise/quota-requests/42/decision',
        {
          tenant_id: 12,
          action: 'reject',
          rejected_reason: 'Budget is unavailable',
        },
        { skipBusinessError: true }
      )
    )
    expect(post).toHaveBeenCalledTimes(1)
  }
)

it('allows approval without a note while keeping the shared rejection guidance', async () => {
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
  const decisionNote = await screen.findByRole('textbox', {
    name: 'Decision note',
  })
  expect(decisionNote).toHaveValue('')
  expect(
    screen.getByText('Optional for approval; required for rejection')
  ).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Approve' }))

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/enterprise/quota-requests/42/decision',
      {
        tenant_id: 12,
        action: 'approve',
        approved_quota: 1000000,
        approval_reason: '',
      },
      { skipBusinessError: true }
    )
  )
})

it('accepts empty approval notes in the shared decision schema', () => {
  const schema = createQuotaRequestDecisionSchema((key) => key)
  for (const approvalReason of ['', '   ', undefined]) {
    const result = schema.safeParse({
      action: 'approve',
      approved_quota: 500_000,
      approval_reason: approvalReason,
    })
    expect(result.success).toBe(true)
  }
})

it.each([
  {
    name: 'legacy budget reason',
    response: {
      success: false,
      message: 'enterprise.organization.enterprise_budget_insufficient',
      data: {
        reason: 'enterprise.organization.balance_remaining_insufficient',
      },
    },
    expected: '分配额度超过一次性预算池剩余额度',
  },
  {
    name: 'English message key before a legacy approval reason',
    response: {
      success: false,
      message:
        'Quota exceeds the available allocation for this subscription cycle',
      message_key:
        'Quota exceeds the available allocation for this subscription cycle',
      data: {
        reason: 'enterprise.organization.subscription_cycle_allocated_exceeded',
      },
    },
    expected: '额度超过订阅预算池本周期可分配额度',
  },
])(
  'shows a Chinese approval failure for $name without raw message codes',
  async ({ response, expected }) => {
    const user = userEvent.setup()
    const localized = createInstance()
    await localized.init({ lng: 'zhCN', fallbackLng: 'en', resources })
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: { items: [quotaRequest()], total: 1 } },
    })
    vi.spyOn(api, 'post').mockResolvedValue({ data: response })
    render(
      <I18nextProvider i18n={localized}>
        <OrganizationRequests tenantId={0} />
        <Toaster />
      </I18nextProvider>,
      { wrapper: Wrapper }
    )
    await user.click(
      await screen.findByRole('button', { name: localized.t('Approve') })
    )

    expect(await screen.findByText(expected)).toBeVisible()
    expect(
      screen.queryByText(
        'enterprise.organization.enterprise_budget_insufficient'
      )
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText(localized.t('Quota request processed'))
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: localized.t('Approve') })
    ).toBeEnabled()
  }
)

it.each([
  { language: 'en', approved: 'Approved', rejected: 'Rejected' },
  { language: 'zhCN', approved: '已批准', rejected: '已拒绝' },
  { language: 'zhTW', approved: '已核准', rejected: '已拒絕' },
])(
  'shows concise default approval opinions in $language and preserves real explanations',
  async ({ language, approved, rejected }) => {
    const user = userEvent.setup()
    const localizedI18n = createInstance()
    await localizedI18n.init({ lng: language, fallbackLng: 'en', resources })
    const fixtures = [
      { reason: '工作区内已批准', status: 'fulfilled', expected: approved },
      { reason: '工作区内已拒绝', status: 'rejected', expected: rejected },
      {
        reason: 'Approved in workspace',
        status: 'fulfilled',
        expected: approved,
      },
      {
        reason: 'Rejected in workspace',
        status: 'rejected',
        expected: rejected,
      },
      {
        reason: '工作区内已批准，按项目预算调整',
        status: 'fulfilled',
        expected: '工作区内已批准，按项目预算调整',
      },
    ]
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          items: fixtures.map((fixture, index) =>
            quotaRequest({
              id: index + 1,
              approval_reason: fixture.reason,
              status: fixture.status,
              requester_display_name: `Employee ${index + 1}`,
            })
          ),
          total: fixtures.length,
        },
      },
    })
    render(
      <I18nextProvider i18n={localizedI18n}>
        <QueryClientProvider client={queryClient}>
          <OrganizationRequests tenantId={0} />
        </QueryClientProvider>
      </I18nextProvider>
    )
    await screen.findByText('Employee 1', { exact: true })
    await user.click(
      screen.getByRole('tab', { name: localizedI18n.t('Request history') })
    )

    for (const [index, fixture] of fixtures.entries()) {
      const row = screen.getByRole('row', {
        name: new RegExp(`Employee ${index + 1}`),
      })
      const opinion = within(row).getAllByRole('cell').at(-1)
      expect(opinion?.textContent).toBe(fixture.expected)
    }
  }
)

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

it('pages governance actions using timeline delivery summaries without a separate notification view or request', async () => {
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
  await screen.findByText(/Engineering Pool/)
  expect(
    screen.queryByRole('tab', { name: 'Notification delivery' })
  ).not.toBeInTheDocument()
  const row = screen.getByRole('row', { name: /Engineering Pool/ })
  expect(within(row).getByText('Sent', { exact: true })).toBeVisible()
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
  expect(get).not.toHaveBeenCalledWith(
    '/api/enterprise/governance/notifications',
    expect.anything()
  )
  expect(
    screen.queryByRole('button', { name: 'Resend' })
  ).not.toBeInTheDocument()
})

it('offers only business record types without administrative audit or notification-specific filters', async () => {
  const user = userEvent.setup()
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { items: [], total: 0 } },
  })
  render(<OrganizationGovernance tenantId={0} />, { wrapper: Wrapper })
  await user.click(screen.getByRole('combobox', { name: 'Record type' }))
  expect(
    screen.getAllByRole('option').map((option) => option.textContent)
  ).toEqual([
    'All record types',
    'Quota requests',
    'Member wallet allocations',
    'Department budget delegations',
  ])
})

it('clears prior governance rows and resets pagination when the tenant and department scope changes', async () => {
  const user = userEvent.setup()
  const get = vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
    const params = config?.params as {
      tenant_id: number
      department_id: number
    }
    const item = governanceRecord(params.tenant_id)
    item.tenant_id = params.tenant_id
    item.target = {
      ...item.target,
      department_id: params.department_id,
      object_name: `Pool ${params.tenant_id}`,
    }
    return { data: { success: true, data: { items: [item], total: 21 } } }
  })
  const view = render(
    <OrganizationGovernance tenantId={12} departmentId={14} />,
    {
      wrapper: Wrapper,
    }
  )
  await screen.findByText(/Pool 12/)
  await user.click(screen.getByRole('button', { name: 'Go to next page' }))
  await screen.findByText('2 / 2')

  view.rerender(<OrganizationGovernance tenantId={13} departmentId={15} />)
  expect(await screen.findByText(/Pool 13/)).toBeVisible()
  expect(screen.queryByText(/Pool 12/)).not.toBeInTheDocument()
  expect(screen.getByText('1 / 2')).toBeVisible()
  expect(get).toHaveBeenLastCalledWith('/api/enterprise/governance/timeline', {
    params: expect.objectContaining({
      tenant_id: 13,
      department_id: 15,
      page: 1,
    }),
  })
})

it.each([
  {
    label: 'Department budget delegations',
    source: 'budget_delegation',
  },
  {
    label: 'Quota requests',
    source: 'quota_request',
  },
  {
    label: 'Member wallet allocations',
    source: 'quota_allocation',
  },
])(
  'filters $label on the server and resets pagination while retaining page size when clearing the type',
  async (fixture) => {
    const user = userEvent.setup()
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: { items: [], total: 201 } },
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

    await user.click(screen.getByRole('combobox', { name: 'Record type' }))
    await user.click(screen.getByRole('option', { name: 'All record types' }))
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith(
        '/api/enterprise/governance/timeline',
        {
          params: expect.objectContaining({
            tenant_id: 12,
            department_id: 14,
            source_type: undefined,
            page: 1,
            page_size: 100,
          }),
        }
      )
    )
    expect(
      screen.getByRole('combobox', { name: 'Record type' })
    ).toHaveTextContent('All record types')
    expect(screen.getByText('1 / 3')).toBeVisible()
    expect(get).not.toHaveBeenCalledWith(
      '/api/enterprise/governance/notifications',
      expect.anything()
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
  await screen.findByText(/Engineering Pool/)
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

it.each(['governance', 'allocations'] as const)(
  'shows timeline failures in %s mode as errors rather than empty governance activity',
  async (mode) => {
    vi.spyOn(api, 'get').mockImplementation(async (url) => ({
      data: url.endsWith('/timeline')
        ? { success: false, message: 'Governance scope unavailable' }
        : { success: true, data: { items: [], total: 0 } },
    }))
    render(<OrganizationGovernance tenantId={0} mode={mode} />, {
      wrapper: Wrapper,
    })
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
        <OrganizationGovernance tenantId={0} mode='allocations' />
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
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith(fixture.endpoint, {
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
              ? 'Quota requests'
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
    else if (filter === 'record type') params = { source_type: 'quota_request' }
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
