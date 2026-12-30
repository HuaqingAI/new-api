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
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { useState } from 'react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { departmentBudgetListQueryKey, quotaRequestQueryScopeKey } from '../api'
import {
  BudgetDelegationTable,
  DepartmentBudgetListCard,
  DepartmentBudgetPanel,
  QuotaAllocationTable,
} from '../index'
import type {
  BudgetDelegationItem,
  DepartmentBudgetItem,
  DepartmentMemberItem,
  GovernanceTimelineItem,
  QuotaAllocationItem,
  QuotaRequestItem,
} from '../types'

let queryClient: QueryClient

beforeEach(async () => {
  await i18n.changeLanguage('en')
  queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  useAuthStore.getState().auth.setUser({
    id: 2001,
    username: 'alice',
    display_name: 'Alice',
    role: 10,
  })
})

function walletAllocation(id: number): QuotaAllocationItem {
  return {
    id,
    tenant_id: 0,
    department_budget_id: 1,
    department_id: 16,
    target_user_id: id,
    target_username: `wallet-${id}`,
    target_display_name: `Wallet user ${id}`,
    wallet_id: id,
    actor_id: 2001,
    committed_quota: 1000,
    budget_type_snapshot: 'balance',
    cycle_type_snapshot: '',
    cycle_started_at_snapshot: 0,
    custom_seconds_snapshot: 0,
    expires_at_snapshot: 0,
    reason: '',
    status: 'active',
    superseded_by_id: 0,
    supersedes_allocation_id: 0,
    revoke_reason: '',
    reclaimed_quota: 0,
    processed_source: '',
    processed_at: 0,
    created_at: 0,
    updated_at: 0,
  }
}

function departmentDelegation(id: number): BudgetDelegationItem {
  return {
    id,
    tenant_id: 0,
    source_department_id: 16,
    source_department_name: 'AI Native',
    source_budget_id: 1,
    target_department_id: id,
    target_department_name: `Department ${id}`,
    target_budget_id: id,
    actor_id: 2001,
    committed_quota: 1000,
    budget_type_snapshot: 'balance',
    cycle_type_snapshot: '',
    before_source_budget_snapshot: '',
    after_source_budget_snapshot: '',
    before_target_budget_snapshot: '',
    after_target_budget_snapshot: '',
    status: 'active',
    superseded_by_id: 0,
    processed_at: 0,
    reason: '',
    created_at: 0,
    updated_at: 0,
  }
}

it.each(['wallet allocations', 'department delegations'] as const)(
  'paginates %s from 20 rows through 100 rows and preserves the selected record action',
  async (kind) => {
    const user = userEvent.setup()
    const onSupersede = vi.fn()
    const ids = Array.from({ length: 101 }, (_, index) => index + 1)
    const items =
      kind === 'wallet allocations'
        ? ids.map(walletAllocation)
        : ids.map(departmentDelegation)
    if (kind === 'wallet allocations') {
      render(
        <QuotaAllocationTable
          items={ids.map(walletAllocation)}
          loading={false}
          onSupersede={onSupersede}
        />
      )
    } else {
      render(
        <BudgetDelegationTable
          items={ids.map(departmentDelegation)}
          loading={false}
          onSupersede={onSupersede}
        />
      )
    }
    const records = within(screen.getByRole('table'))
    expect(records.getAllByRole('row')).toHaveLength(21)
    expect(screen.getByText('1 / 6')).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    const twentyFirst =
      kind === 'wallet allocations'
        ? 'Wallet user 21'
        : 'AI Native -> Department 21 -> Budget #21'
    expect(records.getByText(twentyFirst)).toBeVisible()
    const pageSize = screen.getByRole('combobox', { name: 'Rows per page' })
    await user.click(pageSize)
    expect(
      Math.max(
        ...screen
          .getAllByRole('option')
          .map((option) => Number(option.textContent))
      )
    ).toBe(100)
    await user.click(screen.getByRole('option', { name: '100' }))
    expect(records.getAllByRole('row')).toHaveLength(101)
    expect(screen.getByText('1 / 2')).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    expect(records.getAllByRole('row')).toHaveLength(2)
    const finalRecord =
      kind === 'wallet allocations'
        ? 'Wallet user 101'
        : 'AI Native -> Department 101 -> Budget #101'
    expect(records.getByText(finalRecord)).toBeVisible()
    await user.click(
      records.getByRole('button', {
        name:
          kind === 'wallet allocations'
            ? 'Close old allocation and create a new one'
            : 'Close old delegation and create a new one',
      })
    )
    expect(onSupersede).toHaveBeenCalledExactlyOnceWith(items[100])
  }
)

afterEach(() => {
  cleanup()
  queryClient.clear()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

const budget: DepartmentBudgetItem = {
  id: 1,
  tenant_id: 0,
  department_id: 16,
  department_name: 'AI Native',
  type: 'balance',
  status: 'active',
  total_quota: 1_000_000,
  remaining: 500_000,
  allocated_total: 500_000,
  cycle_quota: 0,
  cycle_type: '',
  cycle_started_at: 0,
  custom_seconds: 0,
  expires_at: 0,
  parent_status: 'active',
  usage_ratio: 50,
  threshold_state: 'healthy',
  created_at: 0,
  updated_at: 0,
}

function BudgetSelectionFixture(props: {
  onSelect: (id: number | null) => void
}) {
  const [selectedBudgetId, setSelectedBudgetId] = useState<number | null>(2)
  return (
    <DepartmentBudgetListCard
      items={[budget, { ...budget, id: 2 }]}
      loading={false}
      selectedBudgetId={selectedBudgetId}
      sortBy='usage_ratio'
      sortOrder='desc'
      onSelectBudget={(id) => {
        setSelectedBudgetId(id)
        props.onSelect(id)
      }}
      onSortByChange={() => {}}
      onSortOrderChange={() => {}}
    />
  )
}

it('highlights only the selected budget with a persistent theme background and leading marker', () => {
  render(<BudgetSelectionFixture onSelect={vi.fn()} />)
  const selectedRow = screen.getByRole('row', { name: /#2/ })
  const otherRow = screen.getByRole('row', { name: /#1/ })

  expect(selectedRow).toHaveAttribute('data-state', 'selected')
  expect(selectedRow).toHaveClass(
    'data-[state=selected]:bg-primary/15',
    'data-[state=selected]:hover:bg-primary/20',
    'dark:data-[state=selected]:bg-primary/25'
  )
  expect(within(selectedRow).getAllByRole('cell')[0]).toHaveClass(
    'shadow-[inset_4px_0_0_var(--primary)]'
  )
  expect(
    within(selectedRow).getByRole('button', { pressed: true })
  ).toHaveAccessibleName(/Balance Budget.*AI Native.*#2/)
  expect(otherRow).not.toHaveAttribute('data-state', 'selected')
  expect(within(otherRow).getByRole('button')).toHaveAttribute(
    'aria-pressed',
    'false'
  )
})

it('moves the highlight when clicking another budget row and selects it once', async () => {
  const user = userEvent.setup()
  const onSelect = vi.fn()
  render(<BudgetSelectionFixture onSelect={onSelect} />)

  await user.click(screen.getByRole('row', { name: /#1/ }))

  expect(screen.getByRole('row', { name: /#1/ })).toHaveAttribute(
    'data-state',
    'selected'
  )
  expect(screen.getByRole('row', { name: /#2/ })).not.toHaveAttribute(
    'data-state',
    'selected'
  )
  expect(screen.getAllByRole('button', { pressed: true })).toHaveLength(1)
  expect(onSelect).toHaveBeenCalledExactlyOnceWith(1)
})

it('supports choosing budget pools with Space and Enter without duplicate selection callbacks', async () => {
  const user = userEvent.setup()
  const onSelect = vi.fn()
  render(<BudgetSelectionFixture onSelect={onSelect} />)

  await user.click(screen.getByRole('button', { name: /#1/ }))
  expect(onSelect).toHaveBeenCalledExactlyOnceWith(1)

  await user.tab()
  expect(screen.getByRole('button', { name: /#2/ })).toHaveFocus()
  await user.keyboard(' ')

  expect(screen.getByRole('button', { name: /#2/ })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  expect(onSelect).toHaveBeenNthCalledWith(2, 2)

  await user.tab({ shift: true })
  await user.keyboard('{Enter}')

  expect(screen.getByRole('button', { name: /#1/ })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  expect(onSelect).toHaveBeenNthCalledWith(3, 1)
  expect(onSelect).toHaveBeenCalledTimes(3)
})

const member: DepartmentMemberItem = {
  id: 1,
  tenant_id: 0,
  user_id: 2001,
  username: 'alice',
  display_name: 'Alice',
  department_id: 16,
  external_user_id: '',
  external_source: '',
  status: 1,
  joined_at: 0,
  left_at: 0,
  created_at: 0,
  updated_at: 0,
}

const thresholds = { warning: 80, critical: 95 }
const pools = [budget, { ...budget, id: 2 }]
const subordinatePool = {
  ...budget,
  id: 21,
  department_id: 18,
  department_name: 'Research',
}
const otherDepartmentPool = {
  ...budget,
  id: 31,
  department_id: 17,
  department_name: 'Operations',
}
const publicPool = {
  ...budget,
  id: 40,
  department_id: 0,
  department_name: '',
  name: 'Shared enterprise pool',
  scope_type: 'public',
  is_public: true,
}

function mockBudgetWorkflowApi(options?: {
  budgetListReady?: Promise<void>
  capabilityBudgets?: DepartmentBudgetItem[]
  requests?: QuotaRequestItem[]
  governanceRecords?: GovernanceTimelineItem[]
  tenantId?: number
  subordinateStatus?: DepartmentBudgetItem['status']
  failedDetailBudgetId?: number
  parentHasBudget?: boolean
}) {
  vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    let data: unknown = { items: [] }
    const departmentId = Number(
      url.match(/\/departments\/(\d+)/)?.[1] ??
        url.match(/\/capability\/(\d+)$/)?.[1] ??
        16
    )
    const descendantBudget = {
      ...subordinatePool,
      tenant_id: options?.tenantId ?? subordinatePool.tenant_id,
      status: options?.subordinateStatus ?? subordinatePool.status,
    }
    let departmentPools = pools
    if (departmentId === 16 && options?.parentHasBudget === false) {
      departmentPools = []
    }
    if (departmentId === 17) departmentPools = [otherDepartmentPool]
    if (departmentId === 18) departmentPools = [descendantBudget]
    departmentPools = departmentPools.map((item) => ({
      ...item,
      tenant_id: options?.tenantId ?? item.tenant_id,
    }))
    if (url.endsWith('/budget')) {
      data = { item: departmentPools[0] ?? null }
    } else if (url.endsWith('/budgets')) {
      const params = config?.params
      const includeDescendants =
        typeof params === 'object' &&
        params !== null &&
        'include_descendants' in params &&
        params.include_descendants === true
      if (!includeDescendants) {
        await options?.budgetListReady
      }
      data = {
        items:
          includeDescendants && departmentId !== 18
            ? [...departmentPools, descendantBudget]
            : departmentPools,
        thresholds,
        scope_department_name:
          departmentPools[0]?.department_name ?? 'AI Native',
        scope_department_ids: [departmentId],
        include_descendants: includeDescendants,
      }
    } else if (/\/budgets\/\d+$/.test(url)) {
      const budgetId = Number(url.split('/').at(-1))
      if (budgetId === options?.failedDetailBudgetId) {
        return {
          data: { success: false, message: 'Budget detail unavailable' },
        } as Awaited<ReturnType<typeof api.get>>
      }
      data = {
        budget: departmentPools.find((item) => item.id === budgetId) ?? null,
        wallets: [],
        thresholds,
      }
    } else if (url.includes('/quota-requests/capability/')) {
      data = {
        can_submit: true,
        can_govern: true,
        budgets: options?.capabilityBudgets ?? [...departmentPools, publicPool],
      }
    } else if (url.endsWith('/quota-requests')) {
      data = {
        items: [...(options?.requests ?? [])],
        total: options?.requests?.length ?? 0,
      }
    } else if (url.endsWith('/governance/timeline')) {
      data = {
        items: [...(options?.governanceRecords ?? [])],
        total: options?.governanceRecords?.length ?? 0,
      }
    }
    return {
      data: { success: true, message: '', data },
    } as Awaited<ReturnType<typeof api.get>>
  })
  return vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, message: '', data: {} },
  } as Awaited<ReturnType<typeof api.post>>)
}

function BudgetWorkflowFixture(props: {
  mode: 'allocations' | 'requests' | 'governance' | 'budgets'
  departmentId?: number
  tenantId?: number
  initialBudgetId?: number
  onSelectedBudgetChange?: (id: number | null) => void
}) {
  const [navigatedDepartmentId, setNavigatedDepartmentId] = useState<
    number | null
  >(null)
  const departmentId = navigatedDepartmentId ?? props.departmentId ?? 16
  let departmentName = 'AI Native'
  if (departmentId === 17) departmentName = 'Operations'
  if (departmentId === 18) departmentName = 'Research'
  const [selectedBudgetId, setSelectedBudgetId] = useState<number | null>(
    props.initialBudgetId ?? 2
  )
  return (
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={queryClient}>
        <output aria-label='Current department'>{departmentId}</output>
        <DepartmentBudgetPanel
          departmentId={departmentId}
          tenantId={props.tenantId ?? 0}
          departmentName={departmentName}
          selectedBudgetId={selectedBudgetId}
          onSelectedBudgetIdChange={(id, owningDepartmentId?: number) => {
            if (owningDepartmentId !== undefined) {
              setNavigatedDepartmentId(owningDepartmentId)
            }
            setSelectedBudgetId(id)
            props.onSelectedBudgetChange?.(id)
          }}
          selectedMember={member}
          mode={props.mode}
        />
      </QueryClientProvider>
    </I18nextProvider>
  )
}

it('uses the changed allocation pool when delegating to a subordinate department', async () => {
  const user = userEvent.setup()
  const post = mockBudgetWorkflowApi()
  render(<BudgetWorkflowFixture mode='allocations' />)

  const poolSelector = await screen.findByRole('combobox', {
    name: 'Target Budget Pool',
  })
  await waitFor(() => expect(poolSelector).toHaveTextContent('Budget #2'))
  await user.click(poolSelector)
  await user.click(await screen.findByRole('option', { name: /Budget #1/ }))
  expect(poolSelector).toHaveTextContent('Budget #1')

  await user.click(
    screen.getByRole('combobox', { name: 'Target Subordinate Budget Pool' })
  )
  await user.click(await screen.findByRole('option', { name: /Budget #21/ }))
  await user.clear(screen.getByRole('textbox', { name: 'Delegation Quota' }))
  await user.type(
    screen.getByRole('textbox', { name: 'Delegation Quota' }),
    '1'
  )
  await user.click(
    screen.getByRole('button', {
      name: 'Allocate budget to subordinate department',
    })
  )

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/enterprise/budget-delegations',
      expect.objectContaining({
        source_department_id: 16,
        source_budget_id: 1,
        target_department_id: 18,
        target_budget_id: 21,
      })
    )
  )
})

it('uses the changed allocation pool when creating an employee wallet', async () => {
  const user = userEvent.setup()
  const post = mockBudgetWorkflowApi()
  render(<BudgetWorkflowFixture mode='allocations' />)

  const poolSelector = await screen.findByRole('combobox', {
    name: 'Target Budget Pool',
  })
  await waitFor(() => expect(poolSelector).toHaveTextContent('Budget #2'))
  await user.click(poolSelector)
  await user.click(await screen.findByRole('option', { name: /Budget #1/ }))
  await user.click(
    screen.getByRole('tab', { name: 'Current Member Wallet Allocation' })
  )
  await user.clear(screen.getByRole('textbox', { name: 'Allocation Quota' }))
  await user.type(
    screen.getByRole('textbox', { name: 'Allocation Quota' }),
    '1'
  )
  await user.click(
    screen.getByRole('button', { name: 'Create wallet allocation' })
  )

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/enterprise/quota-allocations',
      expect.objectContaining({
        department_id: 16,
        department_budget_id: 1,
        target_user_id: 2001,
      })
    )
  )
})

it.each(['cached', 'delayed'] as const)(
  'keeps the inherited allocation pool and submits it when the budget list is %s',
  async (loading) => {
    const user = userEvent.setup()
    let releaseBudgetList: () => void = () => {}
    const budgetListReady = new Promise<void>((resolve) => {
      releaseBudgetList = resolve
    })
    const post = mockBudgetWorkflowApi({
      budgetListReady: loading === 'delayed' ? budgetListReady : undefined,
    })
    if (loading === 'cached') {
      queryClient.setQueryData(
        departmentBudgetListQueryKey(16, 0, false, 'usage_ratio', 'desc'),
        {
          items: pools,
          thresholds,
          scope_department_name: 'AI Native',
          scope_department_ids: [16],
          include_descendants: false,
        }
      )
    }
    const onSelectedBudgetChange = vi.fn()
    render(
      <BudgetWorkflowFixture
        mode='allocations'
        onSelectedBudgetChange={onSelectedBudgetChange}
      />
    )
    await act(async () => releaseBudgetList())

    const poolSelector = await screen.findByRole('combobox', {
      name: 'Target Budget Pool',
    })
    await waitFor(() => expect(poolSelector).toHaveTextContent('Budget #2'))
    expect(onSelectedBudgetChange).not.toHaveBeenCalledWith(null)
    expect(onSelectedBudgetChange).not.toHaveBeenCalledWith(1)
    await user.click(
      screen.getByRole('tab', { name: 'Current Member Wallet Allocation' })
    )
    await user.clear(screen.getByRole('textbox', { name: 'Allocation Quota' }))
    await user.type(
      screen.getByRole('textbox', { name: 'Allocation Quota' }),
      '1'
    )
    await user.click(
      screen.getByRole('button', { name: 'Create wallet allocation' })
    )

    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/enterprise/quota-allocations',
        expect.objectContaining({
          department_budget_id: 2,
          target_user_id: 2001,
        })
      )
    )
  }
)

it('defaults requests to the inherited pool and submits a manually selected public pool', async () => {
  const user = userEvent.setup()
  const workflowData = { capabilityBudgets: [...pools, publicPool] }
  const post = mockBudgetWorkflowApi(workflowData)
  render(<BudgetWorkflowFixture mode='requests' />)

  const poolSelector = screen.getByRole('combobox', {
    name: 'Target Budget Pool',
  })
  await waitFor(() => expect(poolSelector).toHaveTextContent('Budget #2'))
  expect(
    vi
      .mocked(api.get)
      .mock.calls.some(([url]) => String(url).endsWith('/hose/context'))
  ).toBe(false)
  await user.click(poolSelector)
  await user.click(
    await screen.findByRole('option', { name: /Shared enterprise pool/ })
  )
  expect(poolSelector).toHaveTextContent('Shared enterprise pool')
  expect(
    vi
      .mocked(api.get)
      .mock.calls.some(([url]) => String(url).endsWith('/hose/context'))
  ).toBe(false)
  workflowData.capabilityBudgets = [
    ...pools,
    { ...publicPool, remaining: 400_000 },
  ]
  await act(async () => {
    await queryClient.refetchQueries({
      queryKey: [...quotaRequestQueryScopeKey(16, 0), 'capability'],
    })
  })
  expect(poolSelector).toHaveTextContent('Shared enterprise pool')
  expect(
    vi
      .mocked(api.get)
      .mock.calls.some(([url]) => String(url).endsWith('/hose/context'))
  ).toBe(false)
  await waitFor(() =>
    expect(
      screen.getByRole('radio', { name: 'No, create a Hose application' })
    ).not.toHaveAttribute('aria-disabled', 'true')
  )
  await user.click(
    screen.getByRole('radio', { name: 'No, create a Hose application' })
  )
  await user.clear(
    screen.getByRole('textbox', { name: 'Requested amount (USD)' })
  )
  await user.type(
    screen.getByRole('textbox', { name: 'Requested amount (USD)' }),
    '1'
  )
  await user.type(
    screen.getByRole('textbox', { name: /Request Reason/ }),
    'Development usage'
  )
  await user.click(screen.getByRole('button', { name: 'Submit quota request' }))

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/enterprise/quota-requests',
      expect.objectContaining({
        department_id: 16,
        department_budget_id: 40,
        budget_mode: 'public_budget',
        requested_amount_usd: '1',
        hose: { mode: 'create' },
      }),
      expect.objectContaining({ singleUseAuthorization: true })
    )
  )
  await waitFor(() =>
    expect(poolSelector).toHaveTextContent('Shared enterprise pool')
  )
  expect(
    vi
      .mocked(api.get)
      .mock.calls.some(([url]) => String(url).endsWith('/hose/context'))
  ).toBe(false)
})

it('replaces the request pool when changing departments', async () => {
  const user = userEvent.setup()
  const post = mockBudgetWorkflowApi()
  const view = render(<BudgetWorkflowFixture mode='requests' />)
  const poolSelector = screen.getByRole('combobox', {
    name: 'Target Budget Pool',
  })
  await waitFor(() => expect(poolSelector).toHaveTextContent('Budget #2'))

  view.rerender(<BudgetWorkflowFixture mode='requests' departmentId={17} />)
  await waitFor(() => expect(poolSelector).toHaveTextContent('Budget #31'))
  await waitFor(() =>
    expect(
      screen.getByRole('radio', { name: 'No, create a Hose application' })
    ).not.toHaveAttribute('aria-disabled', 'true')
  )
  await user.click(
    screen.getByRole('radio', { name: 'No, create a Hose application' })
  )
  await user.clear(
    screen.getByRole('textbox', { name: 'Requested amount (USD)' })
  )
  await user.type(
    screen.getByRole('textbox', { name: 'Requested amount (USD)' }),
    '1'
  )
  await user.type(
    screen.getByRole('textbox', { name: /Request Reason/ }),
    'Development usage'
  )
  await user.click(screen.getByRole('button', { name: 'Submit quota request' }))

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/enterprise/quota-requests',
      expect.objectContaining({
        department_id: 17,
        department_budget_id: 31,
        budget_mode: 'department_budget',
        hose: { mode: 'create' },
      }),
      expect.objectContaining({ singleUseAuthorization: true })
    )
  )
})

it('shows a newly submitted request in the open department history without a manual refresh', async () => {
  const user = userEvent.setup()
  useAuthStore.getState().auth.setUser({
    id: member.user_id,
    role: 1,
    username: member.username,
    display_name: member.display_name,
  })
  const workflowData = { requests: [] as QuotaRequestItem[] }
  const post = mockBudgetWorkflowApi(workflowData)
  const request: QuotaRequestItem = {
    id: 51,
    tenant_id: 0,
    department_id: budget.department_id,
    department_name: budget.department_name,
    department_budget_id: 2,
    budget_mode: 'department_budget',
    requester_user_id: member.user_id,
    requester_username: member.username,
    requester_display_name: member.display_name,
    requested_quota: 500_000,
    approved_quota: 0,
    status: 'submitted',
    approver_user_id: 0,
    approver_username: '',
    approver_display_name: '',
    approval_reason: '',
    request_reason: 'Just submitted request',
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
  }
  post.mockImplementation(async () => {
    workflowData.requests = [request]
    return {
      data: {
        success: true,
        data: {
          item: request,
          hose_link: {
            flow_id: 'flow-1',
            code: 'S001',
            state: 'approving',
            mode: 'create',
            requested_amount_usd: '1.00',
          },
        },
      },
    } as Awaited<ReturnType<typeof api.post>>
  })
  render(<BudgetWorkflowFixture mode='requests' />)
  await waitFor(() =>
    expect(
      screen.getByRole('combobox', { name: 'Target Budget Pool' })
    ).toHaveTextContent('Budget #2')
  )
  await user.click(screen.getByRole('tab', { name: 'Request history' }))
  await screen.findByText('No quota requests yet')
  await waitFor(() =>
    expect(
      screen.getByRole('radio', { name: 'No, create a Hose application' })
    ).not.toHaveAttribute('aria-disabled', 'true')
  )
  await user.click(
    screen.getByRole('radio', { name: 'No, create a Hose application' })
  )
  await user.clear(
    screen.getByRole('textbox', { name: 'Requested amount (USD)' })
  )
  await user.type(
    screen.getByRole('textbox', { name: 'Requested amount (USD)' }),
    '1'
  )
  await user.type(
    screen.getByRole('textbox', { name: /Request Reason/ }),
    request.request_reason
  )
  await user.click(screen.getByRole('button', { name: 'Submit quota request' }))

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/enterprise/quota-requests',
      expect.objectContaining({
        department_budget_id: 2,
        request_reason: request.request_reason,
        hose: { mode: 'create' },
      }),
      expect.objectContaining({ singleUseAuthorization: true })
    )
  )
  expect(
    await screen.findByRole('row', { name: /Just submitted request/ })
  ).toBeVisible()
})

it('updates delivery status from department timeline summaries when filtering without loading a separate notification list', async () => {
  const user = userEvent.setup()
  const record: GovernanceTimelineItem = {
    tenant_id: 0,
    source_type: 'quota_request',
    source_id: 51,
    trace_id: 'quota_request:51',
    action_type: 'enterprise.organization.quota_request.submit',
    actor_id: member.user_id,
    actor_name: member.display_name,
    target: {
      department_id: 16,
      department_name: 'AI Native',
      user_id: member.user_id,
      username: member.username,
      display_name: member.display_name,
      object_type: 'enterprise_quota_request',
      object_id: '51',
      object_name: 'Approval review',
    },
    quota_delta: 0,
    before_quota: 0,
    after_quota: 0,
    status: 'submitted',
    occurred_at: 1796918400,
    detail_route: '',
    detail_api_path: '',
    summary: '',
    notification_delivery: { total: 1, sent: 0 },
  }
  const workflowData = { governanceRecords: [record] }
  const post = mockBudgetWorkflowApi(workflowData)
  render(<BudgetWorkflowFixture mode='governance' />)
  const row = await screen.findByRole('row', { name: /Approval review/ })
  expect(within(row).getByText('Not sent', { exact: true })).toBeVisible()
  expect(
    screen.queryByRole('tab', { name: 'Notification delivery' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Resend' })
  ).not.toBeInTheDocument()

  workflowData.governanceRecords = [
    { ...record, notification_delivery: { total: 1, sent: 1 } },
  ]
  await user.click(screen.getByRole('combobox', { name: 'Record type' }))
  await user.click(screen.getByRole('option', { name: 'Quota requests' }))
  await waitFor(() =>
    expect(api.get).toHaveBeenCalledWith(
      '/api/enterprise/governance/timeline',
      {
        params: expect.objectContaining({
          department_id: 16,
          tenant_id: 0,
          source_type: 'quota_request',
        }),
      }
    )
  )
  await waitFor(() =>
    expect(
      within(screen.getByRole('row', { name: /Approval review/ })).getByText(
        'Sent',
        { exact: true }
      )
    ).toBeVisible()
  )
  expect(api.get).not.toHaveBeenCalledWith(
    '/api/enterprise/governance/notifications',
    expect.anything()
  )
  expect(post).not.toHaveBeenCalled()
})

it('switches the workspace to the owning department before loading or pausing a selected descendant budget', async () => {
  const user = userEvent.setup()
  const post = mockBudgetWorkflowApi({ tenantId: 5 })
  const get = vi.mocked(api.get)
  render(<BudgetWorkflowFixture mode='budgets' tenantId={5} />)

  await screen.findByRole('row', { name: /AI Native.*#2/ })
  await user.click(screen.getByRole('switch'))
  await user.click(await screen.findByRole('row', { name: /Research.*#21/ }))

  await waitFor(() =>
    expect(get).toHaveBeenCalledWith(
      '/api/enterprise/departments/18/budgets/21',
      {
        params: { tenant_id: 5 },
      }
    )
  )
  expect(get).toHaveBeenCalledWith('/api/enterprise/quota-allocations', {
    params: { department_budget_id: 21, department_id: 18, tenant_id: 5 },
  })
  expect(get).not.toHaveBeenCalledWith(
    '/api/enterprise/departments/16/budgets/21',
    expect.anything()
  )
  expect(get).not.toHaveBeenCalledWith('/api/enterprise/quota-allocations', {
    params: expect.objectContaining({
      department_budget_id: 21,
      department_id: 16,
    }),
  })
  expect(screen.getByLabelText('Current department')).toHaveTextContent('18')
  expect(screen.getByRole('row', { name: /Research.*#21/ })).toHaveAttribute(
    'data-state',
    'selected'
  )

  await user.click(
    await screen.findByRole('button', { name: 'Pause budget pool' })
  )
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/enterprise/departments/18/budgets/21/pause',
      { tenant_id: 5 }
    )
  )
  expect(post).not.toHaveBeenCalledWith(
    '/api/enterprise/departments/16/budgets/21/pause',
    expect.anything()
  )
})

it('keeps budget lifecycle controls unavailable to a department owner for active and paused pools', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: member.user_id, role: 1, username: member.username })
  const post = mockBudgetWorkflowApi({ subordinateStatus: 'paused' })
  const view = render(<BudgetWorkflowFixture mode='budgets' />)
  await screen.findByRole('row', { name: /AI Native.*#2/ })
  expect(
    screen.queryByRole('button', { name: 'Create Budget Pool' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Resize budget pool' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Pause budget pool' })
  ).not.toBeInTheDocument()

  view.rerender(
    <BudgetWorkflowFixture
      mode='budgets'
      departmentId={18}
      initialBudgetId={21}
    />
  )
  await screen.findByRole('row', { name: /Research.*#21.*Paused/ })
  expect(
    screen.queryByRole('button', { name: 'Resume budget pool' })
  ).not.toBeInTheDocument()
  expect(post).not.toHaveBeenCalled()
})

it('hides lifecycle actions instead of falling back to the parent pool when descendant details fail', async () => {
  const user = userEvent.setup()
  const post = mockBudgetWorkflowApi({
    failedDetailBudgetId: subordinatePool.id,
  })
  render(<BudgetWorkflowFixture mode='budgets' />)
  await screen.findByRole('row', { name: /AI Native.*#2/ })
  await user.click(screen.getByRole('switch'))
  await user.click(await screen.findByRole('row', { name: /Research.*#21/ }))
  await waitFor(() =>
    expect(api.get).toHaveBeenCalledWith(
      expect.stringMatching(/\/budgets\/21$/),
      expect.anything()
    )
  )
  await waitFor(() => {
    expect(
      screen.queryByRole('button', { name: 'Pause budget pool' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Resume budget pool' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Resize budget pool' })
    ).not.toBeInTheDocument()
  })
  expect(post).not.toHaveBeenCalled()
})

it('automatically opens the descendant owning department when the parent has no budget pool', async () => {
  const user = userEvent.setup()
  mockBudgetWorkflowApi({ parentHasBudget: false, tenantId: 5 })
  const get = vi.mocked(api.get)
  render(<BudgetWorkflowFixture mode='budgets' tenantId={5} />)
  await screen.findByText('No budget pools yet')
  await user.click(screen.getByRole('switch'))

  await waitFor(() =>
    expect(get).toHaveBeenCalledWith(
      '/api/enterprise/departments/18/budgets/21',
      { params: { tenant_id: 5 } }
    )
  )
  expect(screen.getByLabelText('Current department')).toHaveTextContent('18')
  expect(get).toHaveBeenCalledWith('/api/enterprise/quota-allocations', {
    params: { department_budget_id: 21, department_id: 18, tenant_id: 5 },
  })
  expect(get).not.toHaveBeenCalledWith(
    '/api/enterprise/departments/16/budgets/21',
    expect.anything()
  )
  expect(get).not.toHaveBeenCalledWith('/api/enterprise/quota-allocations', {
    params: expect.objectContaining({
      department_budget_id: 21,
      department_id: 16,
    }),
  })
})
