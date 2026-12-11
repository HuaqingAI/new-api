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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import type { UserSubscriptionRecord } from '@/features/subscriptions/types'
import { api } from '@/lib/api'

import { SubscriptionPlansCard } from '../components/subscription-plans-card'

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

  await user.click(filter)
  await user.click(
    await screen.findByRole('option', { name: 'All subscriptions' })
  )

  expect(filter).toHaveTextContent('All subscriptions')
  expect(screen.getByText('Subscription #101')).toBeVisible()
  expect(screen.getByText('Subscription #102')).toBeVisible()
  expect(screen.getByText('Subscription #103')).toBeVisible()
})
