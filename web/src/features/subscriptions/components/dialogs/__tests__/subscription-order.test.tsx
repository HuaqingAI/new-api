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
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import type { UserSubscriptionRecord } from '@/features/subscriptions/types'
import { api } from '@/lib/api'

import { UserSubscriptionsDialog } from '../user-subscriptions-dialog'

function renderSubscriptions() {
  const first: UserSubscriptionRecord = {
    subscription: {
      id: 101,
      user_id: 1,
      plan_id: 1,
      status: 'active',
      start_time: 1700000000,
      end_time: 4102444800,
      amount_total: 100,
      amount_used: 10,
      sort_order: 100,
    },
  }
  const last: UserSubscriptionRecord = {
    subscription: { ...first.subscription, id: 102 },
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/subscription/admin/plans') {
      return { data: { success: true, data: [] } }
    }
    if (url === '/api/subscription/admin/users/1/subscriptions') {
      return { data: { success: true, data: [first, last] } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  render(
    <TooltipProvider>
      <UserSubscriptionsDialog
        open
        onOpenChange={() => undefined}
        user={{ id: 1 }}
      />
    </TooltipProvider>
  )
  return { first, last }
}

it('moves the selected admin subscription past its equal-priority neighbor and updates boundary actions', async () => {
  const user = userEvent.setup()
  const { first, last } = renderSubscriptions()
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: [last, first] },
  })
  await screen.findByText('101')
  await user.click(screen.getAllByRole('button', { name: 'Actions' })[0])
  expect(
    await screen.findByRole('menuitem', { name: 'Move Up' })
  ).toHaveAttribute('aria-disabled', 'true')
  await user.click(screen.getByRole('menuitem', { name: 'Move Down' }))

  expect(post).toHaveBeenCalledWith(
    '/api/subscription/admin/user_subscriptions/reorder',
    {
      user_subscription_id: 101,
      target_subscription_id: 102,
      direction: 'down',
    }
  )
  await waitFor(() =>
    expect(screen.getAllByRole('row')[1]).toHaveTextContent('102')
  )
  await user.click(screen.getAllByRole('button', { name: 'Actions' })[1])
  expect(
    await screen.findByRole('menuitem', { name: 'Move Down' })
  ).toHaveAttribute('aria-disabled', 'true')
  expect(screen.getByRole('menuitem', { name: 'Move Up' })).not.toHaveAttribute(
    'aria-disabled',
    'true'
  )
})

it('disables admin moves while a request is pending and enables retry after a network failure', async () => {
  const user = userEvent.setup()
  renderSubscriptions()
  const pending = Promise.withResolvers<never>()
  const post = vi
    .spyOn(api, 'post')
    .mockImplementationOnce(() => pending.promise)
  const success = vi.spyOn(toast, 'success')
  const error = vi.spyOn(toast, 'error')
  await screen.findByText('101')
  await user.click(screen.getAllByRole('button', { name: 'Actions' })[0])
  await user.click(await screen.findByRole('menuitem', { name: 'Move Down' }))
  await user.click(screen.getAllByRole('button', { name: 'Actions' })[1])
  expect(
    await screen.findByRole('menuitem', { name: 'Move Up' })
  ).toHaveAttribute('aria-disabled', 'true')
  expect(screen.getByRole('menuitem', { name: 'Move Down' })).toHaveAttribute(
    'aria-disabled',
    'true'
  )
  await act(async () =>
    pending.reject(new Error('Unable to save subscription order'))
  )

  await waitFor(() =>
    expect(error).toHaveBeenCalledWith('Unable to save subscription order')
  )
  expect(success).not.toHaveBeenCalled()
  expect(post).toHaveBeenCalledTimes(1)
  expect(screen.getByRole('menuitem', { name: 'Move Up' })).not.toHaveAttribute(
    'aria-disabled',
    'true'
  )
  expect(screen.getAllByRole('row')[1]).toHaveTextContent('101')
})
