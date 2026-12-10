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
import { DepartmentBudgetListCard, DepartmentBudgetPanel } from '../index'
import type { DepartmentBudgetItem, DepartmentMemberItem } from '../types'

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
}) {
  vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    let data: unknown = { items: [] }
    const departmentId = url.includes('/17/') || url.endsWith('/17') ? 17 : 16
    const departmentPools = departmentId === 17 ? [otherDepartmentPool] : pools
    if (url.endsWith('/budget')) {
      data = { item: departmentPools[0] }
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
        items: includeDescendants
          ? [...departmentPools, subordinatePool]
          : departmentPools,
        thresholds,
        scope_department_name: departmentPools[0].department_name,
        scope_department_ids: [departmentId],
        include_descendants: includeDescendants,
      }
    } else if (/\/budgets\/\d+$/.test(url)) {
      const budgetId = Number(url.split('/').at(-1))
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
  mode: 'allocations' | 'requests'
  departmentId?: number
  initialBudgetId?: number
  onSelectedBudgetChange?: (id: number | null) => void
}) {
  const departmentId = props.departmentId ?? 16
  const [selectedBudgetId, setSelectedBudgetId] = useState<number | null>(
    props.initialBudgetId ?? 2
  )
  return (
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={queryClient}>
        <DepartmentBudgetPanel
          departmentId={departmentId}
          tenantId={0}
          departmentName={departmentId === 17 ? 'Operations' : 'AI Native'}
          selectedBudgetId={selectedBudgetId}
          onSelectedBudgetIdChange={(id) => {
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
  await user.click(poolSelector)
  await user.click(
    await screen.findByRole('option', { name: /Shared enterprise pool/ })
  )
  expect(poolSelector).toHaveTextContent('Shared enterprise pool')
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
  await user.clear(screen.getByRole('textbox', { name: 'Requested Quota' }))
  await user.type(screen.getByRole('textbox', { name: 'Requested Quota' }), '1')
  await user.click(screen.getByRole('button', { name: 'Submit quota request' }))

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/enterprise/quota-requests',
      expect.objectContaining({
        department_id: 16,
        department_budget_id: 40,
        budget_mode: 'public_budget',
      })
    )
  )
  await waitFor(() =>
    expect(poolSelector).toHaveTextContent('Shared enterprise pool')
  )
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
  await user.clear(screen.getByRole('textbox', { name: 'Requested Quota' }))
  await user.type(screen.getByRole('textbox', { name: 'Requested Quota' }), '1')
  await user.click(screen.getByRole('button', { name: 'Submit quota request' }))

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/enterprise/quota-requests',
      expect.objectContaining({
        department_id: 17,
        department_budget_id: 31,
        budget_mode: 'department_budget',
      })
    )
  )
})
