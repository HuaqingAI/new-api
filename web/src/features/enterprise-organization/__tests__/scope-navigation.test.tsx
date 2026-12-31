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
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { Route as LegacyGovernanceRoute } from '@/routes/_authenticated/enterprise-organization/governance'
import { useAuthStore } from '@/stores/auth-store'

import {
  EnterpriseOrganizationBudgetsPage,
  EnterpriseOrganizationAllocationsPage,
  EnterpriseOrganizationOverview,
  EnterpriseOrganizationRequestsPage,
} from '../index'
import { enterpriseOrganizationTaskSearchSchema } from '../lib/workspace-state'
import type { DepartmentBudgetItem, DepartmentTreeNode } from '../types'

const clients: QueryClient[] = []

function department(id: number, name: string): DepartmentTreeNode {
  return {
    id,
    name,
    tenant_id: 0,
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
    children: [],
  }
}

async function renderPage(
  path: string,
  role = 10,
  workflow?: {
    departments: DepartmentTreeNode[]
    budgets: DepartmentBudgetItem[]
  }
) {
  useAuthStore.getState().auth.setUser({ id: 2001, username: 'owner', role })
  const get = vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    let data: unknown = { items: [], total: 0 }
    const departmentId = Number(url.match(/\/departments\/(\d+)/)?.[1])
    const budgets = workflow?.budgets ?? []
    if (url === '/api/enterprise/departments/tree') {
      data = workflow?.departments ?? [
        department(1, 'Engineering'),
        department(2, 'Finance'),
      ]
    } else if (String(url).includes('/capability/')) {
      data = { can_govern: true, can_submit: false, budgets: [] }
    } else if (String(url).endsWith('/owners')) {
      data = {
        effective_owners: [],
        facts: [],
        owner_count: 0,
        fallback: 'admin',
      }
    } else if (String(url).endsWith('/budget')) {
      data = {
        item:
          budgets.find((item) => item.department_id === departmentId) ?? null,
      }
    } else if (String(url).endsWith('/budgets')) {
      const params = config?.params as
        | { include_descendants?: boolean }
        | undefined
      data = {
        items: budgets.filter(
          (item) =>
            item.department_id === departmentId ||
            (params?.include_descendants === true && departmentId === 1)
        ),
        thresholds: { warning: 80, critical: 95 },
      }
    } else if (/\/budgets\/\d+$/.test(url)) {
      const budgetId = Number(url.split('/').at(-1))
      data = {
        budget:
          budgets.find(
            (item) =>
              item.id === budgetId && item.department_id === departmentId
          ) ?? null,
        wallets: [],
        thresholds: { warning: 80, critical: 95 },
      }
    }
    return { data: { success: true, data } }
  })
  const root = createRootRoute()
  const authenticated = createRoute({
    getParentRoute: () => root,
    id: '_authenticated',
  })
  const organization = createRoute({
    getParentRoute: () => authenticated,
    path: 'enterprise-organization',
  })
  const children = [
    { path: '/', component: EnterpriseOrganizationOverview },
    { path: 'budgets', component: EnterpriseOrganizationBudgetsPage },
    { path: 'allocations', component: EnterpriseOrganizationAllocationsPage },
    { path: 'requests', component: EnterpriseOrganizationRequestsPage },
    {
      path: 'governance',
      component: LegacyGovernanceRoute.options.component,
    },
  ].map((route) =>
    createRoute({
      getParentRoute: () => organization,
      ...route,
      validateSearch: enterpriseOrganizationTaskSearchSchema,
    })
  )
  const router = createRouter({
    routeTree: root.addChildren([
      authenticated.addChildren([organization.addChildren(children)]),
    ]),
    history: createMemoryHistory({ initialEntries: [path] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  clients.push(client)
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { router, get }
}

afterEach(() => {
  cleanup()
  clients.forEach((client) => client.clear())
  clients.length = 0
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

it('opens all company departments for administrators without choosing one root', async () => {
  const { get } = await renderPage('/enterprise-organization')
  expect(
    await screen.findByRole('button', { name: 'All company', pressed: true })
  ).toBeVisible()
  await waitFor(() => {
    expect(get).toHaveBeenCalledWith(
      '/api/enterprise/departments/1/owners',
      expect.anything()
    )
    expect(get).toHaveBeenCalledWith(
      '/api/enterprise/departments/2/owners',
      expect.anything()
    )
  })
})

it('leaves space for workspace card outlines inside the scrolling content', async () => {
  await renderPage('/enterprise-organization')
  const navigation = await screen.findByRole('navigation', {
    name: 'Organization workspaces',
  })
  const scrollContainer = navigation.closest('.overflow-y-auto')
  expect(scrollContainer).toHaveClass('p-1')
})

it('keeps business workspaces and allocation records accessible after removing governance navigation and task cards', async () => {
  const user = userEvent.setup()
  const { router, get } = await renderPage('/enterprise-organization?dept_id=1')
  await screen.findByText('Department Task Workspaces')
  const navigation = screen.getByRole('navigation', {
    name: 'Organization workspaces',
  })

  expect(
    within(navigation).queryByRole('button', { name: 'Governance Records' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: /^Governance Records/ })
  ).not.toBeInTheDocument()
  expect(
    within(navigation).getByRole('button', { name: 'Quota Allocations' })
  ).toBeVisible()
  expect(
    within(navigation).getByRole('button', { name: 'Quota Requests' })
  ).toBeVisible()
  expect(
    screen.getAllByRole('button', { name: /^Quota Allocations/ })
  ).toHaveLength(2)
  expect(
    screen.getAllByRole('button', { name: /^Quota Requests/ })
  ).toHaveLength(2)

  await user.click(
    within(navigation).getByRole('button', { name: 'Quota Allocations' })
  )
  await waitFor(() => {
    expect(router.state.location.pathname).toBe(
      '/enterprise-organization/allocations'
    )
    expect(router.state.location.search.dept_id).toBe(1)
  })
  expect(
    await screen.findByRole('tab', {
      name: 'Current Member Wallet Allocation',
    })
  ).toBeVisible()
  expect(
    screen.getByRole('tab', {
      name: 'Allocate Budget To Subordinate Department',
    })
  ).toBeVisible()

  await user.click(screen.getByRole('button', { name: 'All company' }))
  await waitFor(() =>
    expect(router.state.location.search.dept_id).toBeUndefined()
  )
  expect(
    await screen.findByRole('tab', { name: 'Member wallet allocations' })
  ).toBeVisible()
  await user.click(
    screen.getByRole('tab', { name: 'Department budget delegations' })
  )
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith('/api/enterprise/governance/timeline', {
      params: expect.objectContaining({
        department_id: undefined,
        source_type: 'budget_delegation',
      }),
    })
  )
})

it('redirects the legacy governance URL to allocations while retaining validated department, budget and member context', async () => {
  const budget: DepartmentBudgetItem = {
    id: 12,
    tenant_id: 0,
    department_id: 1,
    department_name: 'Engineering',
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
  const { router } = await renderPage(
    '/enterprise-organization/governance?dept_id=1&budget_id=12&member_user_id=2001',
    10,
    { departments: [department(1, 'Engineering')], budgets: [budget] }
  )

  await waitFor(() =>
    expect(router.state.location.pathname).toBe(
      '/enterprise-organization/allocations'
    )
  )
  expect(router.state.location.search).toEqual({
    dept_id: 1,
    budget_id: 12,
    member_user_id: 2001,
  })
  expect(
    await screen.findByRole('tab', {
      name: 'Current Member Wallet Allocation',
    })
  ).toBeVisible()
})

it('lets a department owner open pending approvals without exposing company or budget administration', async () => {
  const { get } = await renderPage('/enterprise-organization', 1)
  expect(
    await screen.findByRole('button', {
      name: 'Managed departments',
      pressed: true,
    })
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'All company' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Organization Overview' })
  ).not.toBeInTheDocument()
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith(
      '/api/enterprise/quota-requests',
      expect.objectContaining({
        params: expect.objectContaining({
          view: 'approval',
          department_id: undefined,
        }),
      })
    )
  )
  expect(
    screen.queryByRole('button', { name: /Create.*[Bb]udget/ })
  ).not.toBeInTheDocument()
  expect(
    get.mock.calls.some(
      ([url]) => url === '/api/enterprise/public-budget-pools'
    )
  ).toBe(false)
})

it('switches departments and returns to the company scope while keeping the budget workspace', async () => {
  const user = userEvent.setup()
  const { router } = await renderPage(
    '/enterprise-organization/budgets?dept_id=1&budget_id=12'
  )
  const finance = await screen.findByRole('treeitem', { name: /Finance/ })
  await user.click(within(finance).getByRole('button', { name: /Finance/ }))
  await waitFor(() => {
    expect(router.state.location.pathname).toBe(
      '/enterprise-organization/budgets'
    )
    expect(router.state.location.search.dept_id).toBe(2)
    expect(router.state.location.search.budget_id).toBeUndefined()
  })
  await user.click(screen.getByRole('button', { name: 'All company' }))
  await waitFor(() => {
    expect(router.state.location.pathname).toBe(
      '/enterprise-organization/budgets'
    )
    expect(router.state.location.search.dept_id).toBeUndefined()
  })
  expect(
    screen.getByRole('button', { name: 'All company', pressed: true })
  ).toBeVisible()
})

it('synchronizes descendant budget navigation and refreshes its paused status when returning to the parent', async () => {
  const user = userEvent.setup()
  const parent = department(1, 'Engineering')
  const child = { ...department(3, 'Platform'), parent_id: 1 }
  parent.children = [child]
  const parentBudget: DepartmentBudgetItem = {
    id: 12,
    tenant_id: 0,
    department_id: 1,
    department_name: 'Engineering',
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
  const childBudget = {
    ...parentBudget,
    id: 9,
    department_id: 3,
    department_name: 'Platform',
  }
  const workflow = {
    departments: [parent, department(2, 'Finance')],
    budgets: [parentBudget, childBudget],
  }
  const post = vi.spyOn(api, 'post').mockImplementation(async () => {
    workflow.budgets = workflow.budgets.map((item) =>
      item.id === childBudget.id ? { ...item, status: 'paused' } : item
    )
    return {
      data: {
        success: true,
        data: { item: { ...childBudget, status: 'paused' } },
      },
    }
  })
  const { router, get } = await renderPage(
    '/enterprise-organization/budgets?dept_id=1&budget_id=12&member_user_id=2001',
    10,
    workflow
  )
  await screen.findByRole('row', { name: /Engineering.*#12/ })
  await user.click(screen.getByRole('switch'))
  await user.click(await screen.findByRole('row', { name: /Platform.*#9/ }))

  await waitFor(() => {
    expect(router.state.location.pathname).toBe(
      '/enterprise-organization/budgets'
    )
    expect(router.state.location.search.dept_id).toBe(3)
    expect(router.state.location.search.budget_id).toBe(9)
    expect(router.state.location.search.member_user_id).toBeUndefined()
  })
  expect(
    await screen.findByRole('treeitem', { name: /Platform/ })
  ).toHaveAttribute('aria-selected', 'true')
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith(
      '/api/enterprise/departments/3/budgets/9',
      expect.anything()
    )
  )
  expect(get).not.toHaveBeenCalledWith(
    '/api/enterprise/departments/1/budgets/9',
    expect.anything()
  )
  await user.click(
    await screen.findByRole('button', { name: 'Pause budget pool' })
  )
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/enterprise/departments/3/budgets/9/pause',
      expect.anything()
    )
  )
  await screen.findByRole('button', { name: 'Resume budget pool' })

  const engineering = screen.getByRole('treeitem', { name: /Engineering/ })
  await user.click(
    within(engineering).getByRole('button', { name: /Engineering/ })
  )
  await waitFor(() => expect(router.state.location.search.dept_id).toBe(1))
  if (screen.getByRole('switch').getAttribute('aria-checked') !== 'true') {
    await user.click(screen.getByRole('switch'))
  }
  expect(
    await screen.findByRole('row', { name: /Platform.*#9.*Paused/ })
  ).toBeVisible()
})
