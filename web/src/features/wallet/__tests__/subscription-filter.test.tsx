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

import { SubscriptionPlansCard } from '../components/subscription-plans-card'

function subscription(id: number, sortOrder: number): UserSubscriptionRecord {
  return {
    subscription: {
      id,
      user_id: 1,
      plan_id: 1,
      status: 'active',
      start_time: 1700000000,
      end_time: 4102444800,
      amount_total: 100,
      amount_used: 10,
      sort_order: sortOrder,
    },
  }
}

function renderWallet(records: UserSubscriptionRecord[]) {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/subscription/plans') {
      return { data: { success: true, data: [] } }
    }
    if (url === '/api/subscription/self') {
      return {
        data: {
          success: true,
          data: {
            billing_preference: 'subscription_first',
            subscriptions: records.filter(
              (record) => record.subscription.status === 'active'
            ),
            all_subscriptions: records,
          },
        },
      }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  return render(
    <TooltipProvider>
      <SubscriptionPlansCard />
    </TooltipProvider>
  )
}

it('shows available subscriptions initially and reveals unavailable records when all subscriptions is selected', async () => {
  const available: UserSubscriptionRecord = {
    subscription: {
      id: 101,
      user_id: 1,
      plan_id: 1,
      status: 'active',
      start_time: 1700000000,
      end_time: 4102444800,
      amount_total: 100,
      amount_used: 10,
    },
  }
  const expired: UserSubscriptionRecord = {
    subscription: {
      ...available.subscription,
      id: 102,
      status: 'expired',
      end_time: 1700000001,
    },
  }
  const exhausted: UserSubscriptionRecord = {
    subscription: {
      ...available.subscription,
      id: 103,
      amount_used: 100,
    },
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/subscription/plans') {
      return { data: { success: true, data: [] } }
    }
    if (url === '/api/subscription/self') {
      return {
        data: {
          success: true,
          data: {
            billing_preference: 'subscription_first',
            subscriptions: [available, exhausted],
            all_subscriptions: [available, expired, exhausted],
          },
        },
      }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  const user = userEvent.setup()
  render(
    <TooltipProvider>
      <SubscriptionPlansCard />
    </TooltipProvider>
  )

  expect(await screen.findByText('Subscription #101')).toBeVisible()
  const filter = screen.getAllByRole('combobox')[0]
  expect(filter).toHaveTextContent('Available subscriptions')
  expect(screen.queryByText('Subscription #102')).not.toBeInTheDocument()
  expect(screen.queryByText('Subscription #103')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Move Up' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Move Down' })).toBeDisabled()

  await user.click(filter)
  await user.click(
    await screen.findByRole('option', { name: 'All subscriptions' })
  )

  expect(filter).toHaveTextContent('All subscriptions')
  expect(screen.getByText('Subscription #101')).toBeVisible()
  expect(screen.getByText('Subscription #102')).toBeVisible()
  expect(screen.getByText('Subscription #103')).toBeVisible()
})

it.each([
  { name: 'widely spaced', firstOrder: -500, lastOrder: 900 },
  { name: 'equal', firstOrder: 100, lastOrder: 100 },
])(
  'moves across the visible neighbor with $name priorities and renders the returned order',
  async ({ firstOrder, lastOrder }) => {
    const first = subscription(101, firstOrder)
    const hidden = subscription(102, 100)
    hidden.subscription.status = 'expired'
    const last = subscription(103, lastOrder)
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValueOnce({
        data: { success: true, data: [hidden, last, first] },
      })
      .mockResolvedValueOnce({
        data: { success: true, data: [first, hidden, last] },
      })
    const user = userEvent.setup()
    renderWallet([first, hidden, last])

    await screen.findByText('Subscription #101')
    expect(screen.getAllByRole('button', { name: 'Move Up' })[0]).toBeDisabled()
    expect(
      screen.getAllByRole('button', { name: 'Move Down' })[1]
    ).toBeDisabled()
    await user.click(screen.getAllByRole('button', { name: 'Move Down' })[0])

    expect(post).toHaveBeenNthCalledWith(1, '/api/subscription/self/reorder', {
      user_subscription_id: 101,
      target_subscription_id: 103,
      direction: 'down',
    })
    await waitFor(() =>
      expect(
        screen
          .getAllByText(/^Subscription #/)
          .map((element) => element.textContent)
      ).toEqual(['Subscription #103', 'Subscription #101'])
    )
    await user.click(screen.getAllByRole('button', { name: 'Move Up' })[1])
    expect(post).toHaveBeenNthCalledWith(2, '/api/subscription/self/reorder', {
      user_subscription_id: 101,
      target_subscription_id: 103,
      direction: 'up',
    })
    await waitFor(() =>
      expect(
        screen
          .getAllByText(/^Subscription #/)
          .map((element) => element.textContent)
      ).toEqual(['Subscription #101', 'Subscription #103'])
    )
  }
)

it('targets an expired neighbor when all subscriptions are displayed', async () => {
  const first = subscription(101, -500)
  const expired = subscription(102, 100)
  expired.subscription.status = 'expired'
  const last = subscription(103, 900)
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: [expired, first, last] },
  })
  const user = userEvent.setup()
  renderWallet([first, expired, last])
  await screen.findByText('Subscription #101')
  await user.click(screen.getAllByRole('combobox')[0])
  await user.click(
    await screen.findByRole('option', { name: 'All subscriptions' })
  )
  await user.click(screen.getAllByRole('button', { name: 'Move Down' })[0])

  expect(post).toHaveBeenCalledWith('/api/subscription/self/reorder', {
    user_subscription_id: 101,
    target_subscription_id: 102,
    direction: 'down',
  })
  await waitFor(() =>
    expect(
      screen
        .getAllByText(/^Subscription #/)
        .map((element) => element.textContent)
    ).toEqual(['Subscription #102', 'Subscription #101', 'Subscription #103'])
  )
})

it('blocks duplicate moves while pending and restores controls without a success toast after a failure', async () => {
  const first = subscription(101, -500)
  const last = subscription(103, 900)
  const pending = Promise.withResolvers<{
    data: { success: boolean; message: string }
  }>()
  const post = vi
    .spyOn(api, 'post')
    .mockImplementationOnce(() => pending.promise)
  const success = vi.spyOn(toast, 'success')
  const error = vi.spyOn(toast, 'error')
  const user = userEvent.setup()
  renderWallet([first, last])
  await screen.findByText('Subscription #101')
  await user.click(screen.getAllByRole('button', { name: 'Move Down' })[0])

  for (const button of screen.getAllByRole('button', {
    name: /^Move (Up|Down)$/,
  })) {
    expect(button).toBeDisabled()
  }
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeDisabled()
  await user.click(screen.getAllByRole('button', { name: 'Move Down' })[0])
  expect(post).toHaveBeenCalledTimes(1)
  await act(async () =>
    pending.resolve({
      data: {
        success: false,
        message: 'Subscription order changed; reload and try again',
      },
    })
  )

  await waitFor(() =>
    expect(error).toHaveBeenCalledWith(
      'Subscription order changed; reload and try again'
    )
  )
  expect(success).not.toHaveBeenCalled()
  expect(
    screen.getAllByText(/^Subscription #/).map((element) => element.textContent)
  ).toEqual(['Subscription #101', 'Subscription #103'])
  expect(screen.getAllByRole('button', { name: 'Move Down' })[0]).toBeEnabled()
  expect(screen.getAllByRole('button', { name: 'Move Up' })[1]).toBeEnabled()
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeEnabled()
})
