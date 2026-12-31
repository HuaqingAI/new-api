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
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useMemo } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { Button } from '@/components/ui/button'
import { Table, TableBody, TableCell, TableRow } from '@/components/ui/table'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { aggregateChannelsByTag } from '../../lib/channel-utils'
import { channelSchema, type Channel } from '../../types'
import { ChannelCard } from '../channel-card'
import { useChannelsColumns } from '../channels-columns'
import { ChannelsProvider, useChannels } from '../channels-provider'

const originalAuth = useAuthStore.getState().auth
const clients: QueryClient[] = []
const longName =
  'Shared subscription for the research, engineering, product, operations, and customer support departments'

function channel(costMode?: 'metered' | 'subscription'): Channel {
  return channelSchema.parse({
    id: 45,
    name: longName,
    type: 1,
    key: '',
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    cost_mode: costMode,
    tag: 'Shared subscription',
  })
}

function NameCell(props: { channel: Channel; layout: 'table' | 'card' }) {
  const definitions = useChannelsColumns({ enableSelection: false })
  const columns = useMemo(
    () =>
      definitions.filter(
        (column) => 'accessorKey' in column && column.accessorKey === 'name'
      ),
    [definitions]
  )
  const table = useReactTable({
    data: [props.channel],
    columns,
    getCoreRowModel: getCoreRowModel(),
  })
  const row = table.getRowModel().rows[0]
  if (!row) return null
  if (props.layout === 'card') {
    return <ChannelCard row={row} isSelected={false} />
  }
  return (
    <Table>
      <TableBody>
        <TableRow>
          {row.getAllCells().map((cell) => (
            <TableCell key={cell.id}>
              {flexRender(cell.column.columnDef.cell, cell.getContext())}
            </TableCell>
          ))}
        </TableRow>
      </TableBody>
    </Table>
  )
}

function DrawerSelection() {
  const channels = useChannels()
  if (channels.open !== 'cost-config') return null
  return (
    <>
      <output aria-label='Cost drawer channel'>
        {channels.currentRow?.id}
      </output>
      <Button onClick={() => channels.setOpen(null)}>Close test drawer</Button>
    </>
  )
}

function mount(
  channelItem: Channel,
  layout: 'table' | 'card',
  onRowClick = vi.fn()
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <div onClick={onRowClick}>
          <NameCell channel={channelItem} layout={layout} />
        </div>
        <DrawerSelection />
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

beforeEach(() => {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 2, username: 'admin', role: ROLE.ADMIN },
    },
  })
  vi.spyOn(api, 'get').mockRejectedValue(
    new Error('Channel labels must not fetch individual cost policies')
  )
})

afterEach(() => {
  for (const client of clients) client.clear()
  clients.length = 0
  useAuthStore.setState({ auth: originalAuth })
  vi.restoreAllMocks()
})

test.each([
  ['table', ROLE.ADMIN],
  ['card', ROLE.ADMIN],
  ['table', ROLE.SUPER_ADMIN],
  ['card', ROLE.SUPER_ADMIN],
] as const)(
  'the %s subscription label opens its channel by pointer and keyboard for role %i',
  async (layout, role) => {
    useAuthStore.setState({
      auth: { ...originalAuth, user: { id: 1, username: 'viewer', role } },
    })
    const onRowClick = vi.fn()
    mount(channel('subscription'), layout, onRowClick)
    expect(screen.getByText(longName)).toBeVisible()
    const badge = screen.getByRole('button', { name: 'Cost configuration' })
    expect(within(badge).getByText('Subscription')).toBeVisible()
    expect(badge).toHaveAttribute('aria-haspopup', 'dialog')
    expect(badge).toHaveClass('shrink-0')
    expect(api.get).not.toHaveBeenCalled()
    const user = userEvent.setup()
    await user.click(badge)
    expect(screen.getByLabelText('Cost drawer channel')).toHaveTextContent('45')
    await user.click(screen.getByRole('button', { name: 'Close test drawer' }))
    expect(
      screen.queryByLabelText('Cost drawer channel')
    ).not.toBeInTheDocument()
    badge.focus()
    await user.keyboard('{Enter}')
    expect(screen.getByLabelText('Cost drawer channel')).toHaveTextContent('45')
    expect(onRowClick).not.toHaveBeenCalled()
  }
)

test.each([
  ['table', 'metered'],
  ['table', 'missing'],
  ['table', 'aggregate'],
  ['card', 'metered'],
  ['card', 'missing'],
  ['card', 'aggregate'],
] as const)(
  'the %s view omits the subscription label for %s rows',
  (layout, kind) => {
    let item = channel(kind === 'metered' ? 'metered' : undefined)
    if (kind === 'aggregate') {
      const aggregate = aggregateChannelsByTag([channel('subscription')])[0]
      if (!aggregate) throw new Error('Expected a tag aggregate fixture')
      item = aggregate
    }
    mount(item, layout)
    expect(
      screen.queryByRole('button', { name: 'Cost configuration' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText('Subscription', { exact: true })
    ).not.toBeInTheDocument()
    expect(api.get).not.toHaveBeenCalled()
  }
)
