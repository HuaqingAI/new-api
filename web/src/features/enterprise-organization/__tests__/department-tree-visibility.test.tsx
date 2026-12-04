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

import { DepartmentTree } from '../components/DepartmentTree'
import { DEPARTMENT_STATUS } from '../constants'
import { useDepartmentTree } from '../hooks/use-department-tree'
import {
  getExpandableDepartmentIds,
  resolveDepartmentSelection,
} from '../lib/tree-utils'
import type { DepartmentTreeNode } from '../types'

const clients: QueryClient[] = []

function department(
  id: number,
  name: string,
  children: DepartmentTreeNode[] = [],
  status: number = DEPARTMENT_STATUS.ENABLED
): DepartmentTreeNode {
  return {
    id,
    tenant_id: 0,
    name,
    parent_id: null,
    status,
    source_type: 2,
    external_id: String(id),
    sync_status: 1,
    sync_error: '',
    name_history: [],
    created_at: 0,
    updated_at: 0,
    deleted_at: 0,
    children: children.map((child) => ({ ...child, parent_id: id })),
  }
}

function setupDepartmentTree(nodes: DepartmentTreeNode[]) {
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: nodes },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const wrapper = (props: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{props.children}</QueryClientProvider>
  )
  return { ...renderHook(() => useDepartmentTree(), { wrapper }), get }
}

afterEach(() => {
  cleanup()
  for (const client of clients) client.clear()
  clients.length = 0
  vi.restoreAllMocks()
})

it('hides disabled roots and deep branches, including enabled descendants of disabled parents', async () => {
  const nodes = [
    department(1, 'Company', [
      department(2, 'Engineering', [
        department(
          3,
          'Retired platform',
          [department(4, 'Legacy team')],
          DEPARTMENT_STATUS.DISABLED
        ),
        department(5, 'Current platform'),
      ]),
    ]),
    department(
      90,
      'Former organization',
      [department(91, 'Former team')],
      DEPARTMENT_STATUS.DISABLED
    ),
  ]
  const hook = setupDepartmentTree(nodes)
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true))
  render(
    <DepartmentTree
      nodes={hook.result.current.data ?? []}
      expandedIds={[1, 2, 3, 90]}
    />
  )

  expect(screen.getByText('Company', { exact: true })).toBeVisible()
  expect(screen.getByText('Engineering', { exact: true })).toBeVisible()
  expect(screen.getByText('Current platform', { exact: true })).toBeVisible()
  for (const name of [
    'Retired platform',
    'Legacy team',
    'Former organization',
    'Former team',
  ]) {
    expect(screen.queryByText(name, { exact: true })).not.toBeInTheDocument()
  }
  expect(screen.getAllByRole('treeitem')).toHaveLength(3)
  expect(nodes[0].children[0].children.map((node) => node.id)).toEqual([3, 5])
  expect(nodes[1].children.map((node) => node.id)).toEqual([91])
})

it('removes expansion controls when a parent has only disabled children', async () => {
  const hook = setupDepartmentTree([
    department(1, 'Company', [
      department(2, 'Closed team', [], DEPARTMENT_STATUS.DISABLED),
    ]),
  ])
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true))
  render(
    <DepartmentTree nodes={hook.result.current.data ?? []} expandedIds={[1]} />
  )

  expect(screen.getByRole('treeitem')).not.toHaveAttribute('aria-expanded')
  expect(
    screen.queryByRole('button', { name: /^(Expand|Collapse) department$/ })
  ).not.toBeInTheDocument()
  expect(getExpandableDepartmentIds(hook.result.current.data ?? [])).toEqual([])
})

it.each([2, 3])(
  'clears a URL selection for hidden department %s',
  async (departmentId) => {
    const hook = setupDepartmentTree([
      department(1, 'Company', [
        department(
          2,
          'Closed division',
          [department(3, 'Child team')],
          DEPARTMENT_STATUS.DISABLED
        ),
      ]),
    ])
    await waitFor(() => expect(hook.result.current.isSuccess).toBe(true))

    expect(
      resolveDepartmentSelection(hook.result.current.data ?? [], departmentId)
    ).toEqual({
      selectedDepartmentId: null,
      normalizedDepartmentId: null,
      requiredExpandedIds: [],
    })
  }
)

it('returns an empty tree when every root is disabled', async () => {
  const hook = setupDepartmentTree([
    department(
      1,
      'Closed division',
      [department(2, 'Child team')],
      DEPARTMENT_STATUS.DISABLED
    ),
  ])
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true))
  render(
    <DepartmentTree nodes={hook.result.current.data ?? []} expandedIds={[1]} />
  )

  expect(hook.result.current.data).toEqual([])
  expect(screen.queryByRole('treeitem')).not.toBeInTheDocument()
  expect(
    resolveDepartmentSelection(hook.result.current.data ?? [], 2)
      .normalizedDepartmentId
  ).toBeNull()
})

it('clears selection after a refresh disables its ancestor and restores the branch when reenabled', async () => {
  const enabled = [
    department(1, 'Company', [
      department(2, 'Division', [department(3, 'Team')]),
    ]),
  ]
  const hook = setupDepartmentTree(enabled)
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true))
  expect(
    resolveDepartmentSelection(hook.result.current.data ?? [], 3)
      .selectedDepartmentId
  ).toBe(3)

  const disabled = [
    department(1, 'Company', [
      department(
        2,
        'Division',
        [department(3, 'Team')],
        DEPARTMENT_STATUS.DISABLED
      ),
    ]),
  ]
  hook.get.mockResolvedValue({ data: { success: true, data: disabled } })
  await act(async () => {
    await hook.result.current.refetch()
  })
  await waitFor(() =>
    expect(
      resolveDepartmentSelection(hook.result.current.data ?? [], 3)
        .normalizedDepartmentId
    ).toBeNull()
  )
  expect(disabled[0].children[0].children.map((node) => node.id)).toEqual([3])

  hook.get.mockResolvedValue({ data: { success: true, data: enabled } })
  await act(async () => {
    await hook.result.current.refetch()
  })
  await waitFor(() =>
    expect(
      resolveDepartmentSelection(hook.result.current.data ?? [], 3)
    ).toEqual({
      selectedDepartmentId: 3,
      normalizedDepartmentId: 3,
      requiredExpandedIds: [1, 2],
    })
  )
})
