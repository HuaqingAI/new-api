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
import {
  getCoreRowModel,
  getPaginationRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it } from 'vitest'

import { DataTablePagination } from '../pagination'

const rows = [{ id: 1 }, { id: 2 }, { id: 3 }]
const emptyRows: { id: number }[] = []

function Fixture(props: {
  empty?: boolean
  compact?: boolean
  showPageSize?: boolean
  data?: { id: number }[]
  pageSize?: number
}) {
  const table = useReactTable({
    data: props.empty ? emptyRows : (props.data ?? rows),
    columns: [{ accessorKey: 'id' }],
    getCoreRowModel: getCoreRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    initialState: {
      pagination: { pageIndex: 0, pageSize: props.pageSize ?? 2 },
    },
  })
  return (
    <>
      <ul aria-label='Current page rows'>
        {table.getRowModel().rows.map((row) => (
          <li key={row.id}>Row {row.original.id}</li>
        ))}
      </ul>
      <DataTablePagination
        table={table}
        compact={props.compact}
        showPageSize={props.showPageSize}
      />
    </>
  )
}
it('moves between pages in compact mode and disables the boundary actions', async () => {
  const user = userEvent.setup()
  render(<Fixture compact />)
  expect(screen.queryByRole('combobox')).not.toBeInTheDocument()
  expect(screen.getByText('1 / 2')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Go to previous page' })
  ).toBeDisabled()
  await user.click(screen.getByRole('button', { name: 'Go to next page' }))
  expect(screen.getByText('2 / 2')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Go to next page' })).toBeDisabled()
  await user.click(screen.getByRole('button', { name: 'Go to previous page' }))
  expect(screen.getByText('1 / 2')).toBeVisible()
})
it('shows a valid empty page with navigation disabled', () => {
  render(<Fixture empty compact showPageSize={false} />)
  expect(screen.queryByRole('combobox')).not.toBeInTheDocument()
  expect(screen.getByText('1 / 1')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Go to previous page' })
  ).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Go to next page' })).toBeDisabled()
})
it('keeps page size selection available in the default layout', () => {
  render(<Fixture />)
  expect(screen.getByRole('combobox')).toBeVisible()
})

it('changes compact page size when explicitly enabled and caps the choices at 100', async () => {
  const user = userEvent.setup()
  render(
    <Fixture
      compact
      showPageSize
      pageSize={10}
      data={Array.from({ length: 101 }, (_, index) => ({ id: index + 1 }))}
    />
  )
  const currentRows = within(
    screen.getByRole('list', { name: 'Current page rows' })
  )
  expect(currentRows.getAllByRole('listitem')).toHaveLength(10)
  const pageSize = screen.getByRole('combobox', { name: 'Rows per page' })
  expect(pageSize).toBeVisible()
  await user.click(pageSize)
  expect(
    Math.max(
      ...screen
        .getAllByRole('option')
        .map((option) => Number(option.textContent))
    )
  ).toBe(100)
  await user.click(screen.getByRole('option', { name: '20' }))
  expect(currentRows.getAllByRole('listitem')).toHaveLength(20)
  expect(currentRows.getByText('Row 20')).toBeVisible()
  expect(currentRows.queryByText('Row 21')).not.toBeInTheDocument()
  expect(screen.getByText('1 / 6')).toBeVisible()
  await user.click(pageSize)
  await user.click(screen.getByRole('option', { name: '100' }))
  expect(currentRows.getAllByRole('listitem')).toHaveLength(100)
  expect(currentRows.getByText('Row 100')).toBeVisible()
  expect(currentRows.queryByText('Row 101')).not.toBeInTheDocument()
  expect(screen.getByText('1 / 2')).toBeVisible()
})
