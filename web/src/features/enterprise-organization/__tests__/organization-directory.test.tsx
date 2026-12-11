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
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { OrganizationDirectory } from '../components/OrganizationDirectory'
import type { DepartmentBudgetItem, DepartmentTreeNode } from '../types'

const clients: QueryClient[] = []

afterEach(() => {
  for (const client of clients) client.clear()
  clients.length = 0
  useAuthStore.getState().auth.setUser(null)
})

function department(
  id: number,
  children: DepartmentTreeNode[] = []
): DepartmentTreeNode {
  return {
    id,
    tenant_id: id + 100,
    name: `Department ${id}`,
    parent_id: null,
    status: 1,
    source_type: 1,
    external_id: '',
    sync_status: 1,
    sync_error: '',
    name_history: [],
    created_at: 0,
    updated_at: 0,
    deleted_at: 0,
    children,
  }
}

function mockDirectory(
  options: {
    denied?: number[]
    failed?: number[]
    memberNames?: Record<number, string>
    emptyBudgetDepartments?: number[]
    budgetValues?: Record<number, Partial<DepartmentBudgetItem>>
  } = {}
) {
  return vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    const path = String(url)
    const id = Number(
      path === '/api/enterprise/quota-requests'
        ? (config?.params as { department_id?: number } | undefined)
            ?.department_id
        : path.match(/(?:departments|capability)\/(\d+)/)?.[1]
    )
    if (options.failed?.includes(id)) throw new Error('Directory unavailable')
    let data: unknown
    if (path === '/api/enterprise/quota-requests') {
      data = { items: [], total: id === 1 ? 4 : 0, page: 1, page_size: 1 }
    } else if (path.includes('/capability/')) {
      data = {
        can_govern: !options.denied?.includes(id),
        can_submit: true,
        budgets: [],
      }
    } else if (path.endsWith('/owners')) {
      data = {
        facts: [],
        owner_count: 1,
        fallback: '',
        effective_owners: [
          {
            user_id: id + 20,
            username: `owner-${id}`,
            display_name: `Owner ${id}`,
            department_id: id,
            source: 'manual',
            effect: 'allow',
            inherited_from_department_id: 0,
            role_fact_id: id,
          },
        ],
      }
    } else if (path.endsWith('/members')) {
      data = {
        total: 1,
        items: [
          {
            id,
            tenant_id: id + 100,
            department_id: id,
            user_id: id + 20,
            username: `owner-${id}`,
            display_name: options.memberNames?.[id] ?? `Owner ${id}`,
            status: 1,
            external_user_id: '',
            external_source: '',
            joined_at: 1,
            left_at: 0,
            created_at: 1,
            updated_at: 1,
          },
        ],
      }
    } else if (path.endsWith('/budgets')) {
      data = {
        items: options.emptyBudgetDepartments?.includes(id)
          ? []
          : [
              {
                id: id * 10,
                department_id: id,
                tenant_id: id + 100,
                department_name: `Department ${id}`,
                name: `Pool ${id}`,
                type: 'balance',
                status: 'active',
                remaining: 750,
                allocated_total: 250,
                total_quota: 1000,
                usage_ratio: 25,
                threshold_state: 'healthy',
                ...options.budgetValues?.[id],
              },
            ],
        thresholds: { warning: 0.8, critical: 0.95 },
      }
    } else {
      throw new Error(`Unexpected request ${path}`)
    }
    return { data: { success: true, data } }
  })
}

function setup(
  props: {
    departments?: DepartmentTreeNode[]
    isAdmin?: boolean
    mode?: 'overview' | 'members' | 'budgets'
  } = {}
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  useAuthStore.getState().auth.setUser({
    id: 50,
    username: 'viewer',
    role: props.isAdmin === false ? 1 : 10,
  })
  const open = vi.fn()
  const openRequests = vi.fn()
  render(
    <QueryClientProvider client={client}>
      <OrganizationDirectory
        departments={props.departments ?? [department(1)]}
        tenantId={0}
        isAdmin={props.isAdmin ?? true}
        mode={props.mode ?? 'overview'}
        onOpenDepartment={open}
        onOpenRequests={openRequests}
      />
    </QueryClientProvider>
  )
  return { open, openRequests, client }
}

it('shows parallel root departments and nested departments with their own tenant scope', async () => {
  const get = mockDirectory()
  const longName = 'A long department name '.repeat(12)
  const root = { ...department(1, [department(2)]), name: longName }
  const { open } = setup({ departments: [root, department(3)] })
  await screen.findByText('Owner 3')
  expect(screen.getByText('Owner 2')).toBeVisible()
  expect(screen.getByRole('button', { name: longName.trim() })).toBeVisible()
  expect(get).toHaveBeenCalledWith('/api/enterprise/departments/3/owners', {
    params: { tenant_id: 103 },
  })
  expect(get).not.toHaveBeenCalledWith(
    expect.stringContaining('/capability/'),
    expect.anything()
  )
  await userEvent.click(screen.getByRole('button', { name: 'Department 3' }))
  expect(open).toHaveBeenCalledWith(3)
})

it('loads governed departments for a common-role owner and excludes denied department data', async () => {
  const get = mockDirectory({ denied: [2] })
  setup({ departments: [department(1), department(2)], isAdmin: false })
  await screen.findByText('Owner 1')
  expect(
    await screen.findByText('No governance access to this department')
  ).toBeVisible()
  expect(get).toHaveBeenCalledWith(
    '/api/enterprise/quota-requests/capability/1',
    { params: { tenant_id: 101 } }
  )
  expect(
    get.mock.calls.filter(([url]) => String(url).includes('/departments/2/'))
  ).toHaveLength(0)
  expect(get).not.toHaveBeenCalledWith('/api/enterprise/quota-requests', {
    params: expect.objectContaining({ department_id: 2 }),
  })
  expect(screen.queryByText('Owner 2')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Department 2' })
  ).not.toBeInTheDocument()
})

it('requests details only for the current department page', async () => {
  const get = mockDirectory()
  setup({
    departments: Array.from({ length: 11 }, (_, index) =>
      department(index + 1)
    ),
  })
  await screen.findByText('Owner 10')
  expect(
    get.mock.calls.some(([url]) => String(url).includes('/departments/11/'))
  ).toBe(false)
  expect(get).not.toHaveBeenCalledWith('/api/enterprise/quota-requests', {
    params: expect.objectContaining({ department_id: 11 }),
  })
  expect(screen.getByText('Pagination is by department.')).toBeVisible()
  await userEvent.click(screen.getByRole('button', { name: 'Go to next page' }))
  expect(await screen.findByText('Owner 11')).toBeVisible()
  expect(get).toHaveBeenCalledWith('/api/enterprise/quota-requests', {
    params: expect.objectContaining({ department_id: 11, tenant_id: 111 }),
  })
  expect(screen.queryByText('Owner 1')).not.toBeInTheDocument()
})

it('shows pending totals from the approval list and opens that department requests', async () => {
  const get = mockDirectory()
  const { openRequests } = setup({
    departments: [department(1), department(2)],
  })
  await screen.findByText('Owner 2')
  expect(
    screen.getByRole('columnheader', { name: 'Pending approvals' })
  ).toBeVisible()
  const firstRow = screen.getByRole('row', { name: /Department 1 Owner 1/ })
  const secondRow = screen.getByRole('row', { name: /Department 2 Owner 2/ })
  expect(within(firstRow).getByRole('button', { name: '4' })).toBeVisible()
  expect(within(secondRow).getByText('0')).toBeVisible()
  expect(
    within(secondRow).queryByRole('button', { name: '0' })
  ).not.toBeInTheDocument()
  expect(get).toHaveBeenCalledWith('/api/enterprise/quota-requests', {
    params: {
      department_id: 1,
      tenant_id: 101,
      view: 'approval',
      status: 'submitted',
      page: 1,
      page_size: 1,
    },
  })
  await userEvent.click(within(firstRow).getByRole('button', { name: '4' }))
  expect(openRequests).toHaveBeenCalledWith(1)
})

it('shows member and effective owner information without management actions', async () => {
  const get = mockDirectory()
  setup({ mode: 'members', isAdmin: false })
  await screen.findByText('Owner 1')
  const row = screen.getByRole('row', { name: /Owner 1/ })
  expect(within(row).getByText('Department Owner')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: /Grant|Revoke|Add member/ })
  ).not.toBeInTheDocument()
  expect(get).not.toHaveBeenCalledWith(
    '/api/enterprise/quota-requests',
    expect.anything()
  )
})

it('keeps member role and status columns aligned across departments with different name lengths', async () => {
  const longName = 'A very long member name '.repeat(10).trim()
  mockDirectory({ memberNames: { 1: 'Li', 2: longName, 3: 'Alexandra Smith' } })
  setup({
    mode: 'members',
    departments: [department(1), department(2), department(3)],
  })
  expect(await screen.findByText(longName)).toBeVisible()
  const tables = screen.getAllByRole('table')
  expect(tables).toHaveLength(3)
  for (const table of tables) {
    expect(table).toHaveClass('table-fixed', 'min-w-[40rem]')
    expect(
      within(table).getByRole('columnheader', { name: 'Member' })
    ).toHaveClass('w-[60%]')
    expect(
      within(table).getByRole('columnheader', { name: 'Role' })
    ).toHaveClass('w-[25%]')
    expect(
      within(table).getByRole('columnheader', { name: 'Status' })
    ).toHaveClass('w-[15%]')
    const scrollContainer = table.closest('[data-slot="table-container"]')
    expect(scrollContainer).toHaveClass('overflow-x-auto')
  }
  expect(screen.getByText(longName).closest('td')).toHaveClass(
    'whitespace-normal',
    '[overflow-wrap:anywhere]'
  )
})

it('shows each budget pool balance and allocation without summing department budgets', async () => {
  const get = mockDirectory()
  const { open } = setup({
    mode: 'budgets',
    departments: [department(1), department(2)],
  })
  await screen.findByRole('button', { name: 'Pool 2' })
  const row = screen.getByRole('row', { name: /Pool 1/ })
  expect(within(row).getByText('750 quota')).toBeVisible()
  expect(within(row).getByText('250 quota')).toBeVisible()
  expect(within(row).getByText('25%')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: /Create|Pause|Resize|Resume/ })
  ).not.toBeInTheDocument()
  expect(get).not.toHaveBeenCalledWith(
    '/api/enterprise/quota-requests',
    expect.anything()
  )
  await userEvent.click(screen.getByRole('button', { name: 'Pool 1' }))
  expect(open).toHaveBeenCalledWith(1, 10)
})

it('keeps all budget columns aligned for empty departments, long names and different quota sizes', async () => {
  const longName = 'Annual research budget '.repeat(10).trim()
  mockDirectory({
    emptyBudgetDepartments: [2],
    budgetValues: {
      3: {
        name: longName,
        type: 'subscription',
        cycle_quota: 499_999_500_000,
        remaining: 499_999_500_000,
        allocated_total: 0,
      },
    },
  })
  setup({
    mode: 'budgets',
    departments: [department(1), department(2), department(3)],
  })
  expect(await screen.findByRole('button', { name: longName })).toBeVisible()
  const tables = screen.getAllByRole('table')
  expect(tables).toHaveLength(3)
  const columnWidths = [
    ['Budget Pool', 'w-[22%]'],
    ['Budget Type', 'w-[14%]'],
    ['Total Quota', 'w-[14%]'],
    ['Remaining Quota', 'w-[14%]'],
    ['Allocated Total', 'w-[14%]'],
    ['Usage Ratio', 'w-[10%]'],
    ['Budget Status', 'w-[12%]'],
  ]
  for (const table of tables) {
    expect(table).toHaveClass('table-fixed', 'min-w-[72rem]')
    for (const [name, width] of columnWidths) {
      expect(within(table).getByRole('columnheader', { name })).toHaveClass(
        width
      )
    }
    expect(table.closest('[data-slot="table-container"]')).toHaveClass(
      'overflow-x-auto'
    )
  }
  expect(
    within(tables[1]).getByRole('cell', { name: 'No budget pools yet' })
  ).toHaveAttribute('colspan', '7')
  expect(within(tables[2]).getAllByText('499,999,500,000 quota')).toHaveLength(
    2
  )
})

it('shows empty state without issuing requests when no departments are visible', () => {
  const get = mockDirectory()
  setup({ departments: [] })
  expect(screen.getByText('No departments yet')).toBeVisible()
  expect(get).not.toHaveBeenCalled()
})

it('keeps successful departments visible when another department fails and allows retry', async () => {
  const options = { failed: [1] }
  mockDirectory(options)
  setup({ departments: [department(1), department(2)] })
  expect(await screen.findByText('Owner 2')).toBeVisible()
  expect(await screen.findByText('Directory unavailable')).toBeVisible()
  options.failed = []
  await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(screen.getByText('Owner 1')).toBeVisible())
})

it('hides previously loaded details when department access fails on refresh', async () => {
  const options = { failed: [] as number[] }
  mockDirectory(options)
  const { client } = setup()
  expect(await screen.findByText('Owner 1')).toBeVisible()
  options.failed = [1]
  await act(async () => {
    await client.refetchQueries()
  })
  expect(await screen.findByText('Directory unavailable')).toBeVisible()
  expect(screen.queryByText('Owner 1')).not.toBeInTheDocument()
})

it.each(['overview', 'members', 'budgets'] as const)(
  'shows complete visible department paths and opens the leaf department in %s mode',
  async (mode) => {
    const user = userEvent.setup()
    const get = mockDirectory()
    const firstLeaf = { ...department(3), name: 'Team', parent_id: 2 }
    const firstCenter = {
      ...department(2, [firstLeaf]),
      name: 'Services',
      parent_id: 1,
    }
    const firstRoot = { ...department(1, [firstCenter]), name: 'Headquarters' }
    const secondLeaf = { ...department(6), name: 'Team', parent_id: 5 }
    const secondCenter = {
      ...department(5, [secondLeaf]),
      name: 'Services',
      parent_id: 4,
    }
    const secondRoot = { ...department(4, [secondCenter]), name: 'Regional' }
    const visibleBranch = {
      ...department(7),
      name: 'Visible branch',
      parent_id: 999,
    }
    const { open } = setup({
      mode,
      departments: [firstRoot, secondRoot, visibleBranch],
    })

    expect(
      await screen.findByRole('button', {
        name: 'Headquarters / Services / Team',
      })
    ).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Regional / Services / Team' })
    ).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Headquarters / Services' })
    ).toBeVisible()
    expect(screen.getByRole('button', { name: 'Headquarters' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Regional' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Visible branch' })).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Team' })
    ).not.toBeInTheDocument()
    expect(
      get.mock.calls.some(([url]) => String(url).includes('/departments/999'))
    ).toBe(false)
    await user.click(
      screen.getByRole('button', { name: 'Regional / Services / Team' })
    )
    expect(open).toHaveBeenCalledExactlyOnceWith(secondLeaf.id)
  }
)

it.each(['overview', 'members', 'budgets'] as const)(
  'limits page sizes to 100 and loads only the current department page in %s mode',
  async (mode) => {
    const user = userEvent.setup()
    const get = mockDirectory()
    const departmentCount = mode === 'overview' ? 101 : 21
    setup({
      mode,
      departments: Array.from({ length: departmentCount }, (_, index) =>
        department(index + 1)
      ),
    })
    const lastVisibleLabel = mode === 'budgets' ? 'Pool 10' : 'Owner 10'
    await screen.findByText(lastVisibleLabel)
    expect(
      get.mock.calls.some(([url]) =>
        /\/departments\/(?:11|101)\//.test(String(url))
      )
    ).toBe(false)

    const pageSize = screen.getByRole('combobox', { name: 'Rows per page' })
    expect(pageSize).toHaveTextContent('10')
    await user.click(pageSize)
    const choices = screen
      .getAllByRole('option')
      .map((option) => Number(option.textContent))
    expect(choices).toEqual(expect.arrayContaining([10, 20, 50, 100]))
    expect(choices.every((size) => size <= 100)).toBe(true)
    await user.click(screen.getByRole('option', { name: '20' }))
    await screen.findByText(mode === 'budgets' ? 'Pool 20' : 'Owner 20')
    expect(
      get.mock.calls.some(([url]) => String(url).includes('/departments/21/'))
    ).toBe(false)
    expect(get).not.toHaveBeenCalledWith('/api/enterprise/quota-requests', {
      params: expect.objectContaining({ department_id: 21 }),
    })

    if (mode === 'overview') {
      await user.click(pageSize)
      await user.click(screen.getByRole('option', { name: '100' }))
      await screen.findByText('Owner 100')
      expect(screen.getByRole('button', { name: 'Department 1' })).toBeVisible()
      expect(screen.queryByText('Owner 101')).not.toBeInTheDocument()
      expect(
        get.mock.calls.some(([url]) =>
          String(url).includes('/departments/101/')
        )
      ).toBe(false)
      expect(get).not.toHaveBeenCalledWith('/api/enterprise/quota-requests', {
        params: expect.objectContaining({ department_id: 101 }),
      })
      await user.click(screen.getByRole('button', { name: 'Go to next page' }))
      expect(await screen.findByText('Owner 101')).toBeVisible()
      expect(
        screen.queryByText('Owner 1', { exact: true })
      ).not.toBeInTheDocument()
      await user.click(pageSize)
      await user.click(screen.getByRole('option', { name: '20' }))
      expect(await screen.findByText('Owner 101')).toBeVisible()
      expect(
        screen.getByRole('button', { name: 'Go to previous page' })
      ).toBeEnabled()
      expect(
        screen.getByRole('button', { name: 'Go to next page' })
      ).toBeDisabled()
    } else {
      await user.click(screen.getByRole('button', { name: 'Go to next page' }))
      expect(
        await screen.findByText(mode === 'budgets' ? 'Pool 21' : 'Owner 21')
      ).toBeVisible()
      expect(screen.queryByText(lastVisibleLabel)).not.toBeInTheDocument()
      expect(
        screen.getByRole('button', { name: 'Go to next page' })
      ).toBeDisabled()
    }
  }
)
