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
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { expect, it, vi } from 'vitest'

import { DepartmentBudgetListCard } from '../index'
import type { DepartmentBudgetItem } from '../types'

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
