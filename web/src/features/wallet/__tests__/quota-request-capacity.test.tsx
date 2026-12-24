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
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, expect, it, vi } from 'vitest'

import { Toaster } from '@/components/ui/sonner'
import { quotaRequestQueryScopeKey } from '@/features/enterprise-organization/api'
import type { QuotaRequestCapabilityBudgetItem } from '@/features/enterprise-organization/types'
import { resources } from '@/i18n/config'
import { api } from '@/lib/api'

import { EmployeeQuotaRequestCard } from '../components/employee-quota-request-card'

let client: QueryClient

afterEach(() => {
  toast.dismiss()
  cleanup()
  client?.clear()
  vi.restoreAllMocks()
})

function budget(
  overrides: Partial<QuotaRequestCapabilityBudgetItem> = {}
): QuotaRequestCapabilityBudgetItem {
  return {
    id: 31,
    name: 'Team pool',
    tenant_id: 0,
    department_id: 11,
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
    ...overrides,
  }
}

async function renderRequest(
  budgets: QuotaRequestCapabilityBudgetItem[],
  language = 'en'
) {
  const localized = createInstance()
  await localized.init({ lng: language, fallbackLng: 'en', resources })
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url.includes('/capability/')
        ? { can_submit: true, can_govern: false, budgets }
        : {
            items: [
              {
                id: 1,
                tenant_id: 0,
                user_id: 2001,
                department_id: 11,
                department_name: 'Engineering',
                status: 1,
              },
            ],
          },
    },
  }))
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: { item: { id: 1 } } } })
  render(
    <I18nextProvider i18n={localized}>
      <QueryClientProvider client={client}>
        <EmployeeQuotaRequestCard
          user={{
            id: 2001,
            username: 'employee',
            quota: 0,
            used_quota: 0,
            request_count: 0,
            aff_quota: 0,
            aff_history_quota: 0,
            aff_count: 0,
            group: 'default',
          }}
        />
        <Toaster />
      </QueryClientProvider>
    </I18nextProvider>
  )
  await waitFor(() =>
    expect(
      screen.getByRole('combobox', { name: localized.t('Target Department') })
    ).toHaveTextContent('Engineering')
  )
  return { post, localized }
}

it.each([
  {
    type: 'balance' as const,
    remaining: 500_000,
    cycle: 0,
    message: 'Quota exceeds the remaining balance of the budget pool',
  },
  {
    type: 'subscription' as const,
    remaining: 9_000_000,
    cycle: 1_000_000,
    message:
      'Quota exceeds the available allocation for this subscription cycle',
  },
])(
  'blocks a $type request above capacity and allows its exact available quota',
  async ({ type, remaining, cycle, message }) => {
    const user = userEvent.setup()
    const { post } = await renderRequest([
      budget({ type, remaining, cycle_quota: cycle }),
    ])
    await user.click(
      screen.getByRole('combobox', { name: 'Target Budget Pool' })
    )
    await user.click(await screen.findByRole('option', { name: /Team pool/ }))
    const amount = screen.getByRole('textbox', { name: 'Requested Quota' })
    await user.clear(amount)
    await user.type(amount, '1.01')
    await user.click(
      screen.getByRole('button', { name: 'Submit quota request' })
    )

    expect(await screen.findByText(message)).toBeVisible()
    expect(post).not.toHaveBeenCalled()
    expect(screen.getAllByText('Remaining 500,000 quota')[0]).toBeVisible()

    await user.clear(amount)
    await user.type(amount, '1')
    await user.click(
      screen.getByRole('button', { name: 'Submit quota request' })
    )
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/enterprise/quota-requests',
        expect.objectContaining({
          department_budget_id: 31,
          requested_quota: 500_000,
        })
      )
    )
  }
)

it('uses the newly selected pool capacity and clears a pool that becomes inactive', async () => {
  const user = userEvent.setup()
  const budgets = [
    budget(),
    budget({ id: 32, name: 'Larger pool', remaining: 1_000_000 }),
  ]
  const { post } = await renderRequest(budgets)
  await user.click(screen.getByRole('combobox', { name: 'Target Budget Pool' }))
  await user.click(await screen.findByRole('option', { name: /Team pool/ }))
  const amount = screen.getByRole('textbox', { name: 'Requested Quota' })
  await user.clear(amount)
  await user.type(amount, '1.5')
  await user.click(screen.getByRole('button', { name: 'Submit quota request' }))
  expect(
    await screen.findByText(
      'Quota exceeds the remaining balance of the budget pool'
    )
  ).toBeVisible()
  expect(post).not.toHaveBeenCalled()

  await user.click(screen.getByRole('combobox', { name: 'Target Budget Pool' }))
  await user.click(screen.getByRole('option', { name: /Larger pool/ }))
  await user.click(screen.getByRole('button', { name: 'Submit quota request' }))
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/enterprise/quota-requests',
      expect.objectContaining({
        department_budget_id: 32,
        requested_quota: 750_000,
      })
    )
  )
  await waitFor(() => expect(amount).toHaveValue('0'))
  await user.clear(amount)
  await user.type(amount, '1.5')
  await act(async () => {
    client.setQueryData(
      [...quotaRequestQueryScopeKey(11, 0), 'capability', 'wallet-entry'],
      {
        can_submit: true,
        can_govern: false,
        budgets: [budgets[0], { ...budgets[1], status: 'paused' }],
      }
    )
  })
  await waitFor(() =>
    expect(
      screen.getByRole('combobox', { name: 'Target Budget Pool' })
    ).not.toHaveTextContent('Larger pool')
  )
  await user.click(screen.getByRole('button', { name: 'Submit quota request' }))
  await waitFor(() =>
    expect(
      screen.getByRole('combobox', { name: 'Target Budget Pool' })
    ).toHaveAccessibleDescription('Choose a target budget pool')
  )
  expect(post).toHaveBeenCalledTimes(1)
})

it('blocks a subscription request when its allocation counter is negative', async () => {
  const user = userEvent.setup()
  const { post } = await renderRequest([
    budget({ type: 'subscription', cycle_quota: 500_000, allocated_total: -1 }),
  ])
  await user.click(screen.getByRole('combobox', { name: 'Target Budget Pool' }))
  await user.click(await screen.findByRole('option', { name: /Team pool/ }))
  const amount = screen.getByRole('textbox', { name: 'Requested Quota' })
  await user.clear(amount)
  await user.type(amount, '1')
  await user.click(screen.getByRole('button', { name: 'Submit quota request' }))

  expect(
    await screen.findByText(
      'Quota exceeds the available allocation for this subscription cycle'
    )
  ).toBeVisible()
  expect(post).not.toHaveBeenCalled()
})

it('shows the Chinese server capacity message if availability changes after the local precheck', async () => {
  const user = userEvent.setup()
  const { post, localized } = await renderRequest([budget()], 'zhCN')
  post.mockResolvedValue({
    data: {
      success: false,
      message: 'Quota exceeds the remaining balance of the budget pool',
      message_key: 'Quota exceeds the remaining balance of the budget pool',
      data: {
        reason: 'enterprise.organization.balance_remaining_insufficient',
      },
    },
  })
  await user.click(
    screen.getByRole('combobox', { name: localized.t('Target Budget Pool') })
  )
  await user.click(await screen.findByRole('option', { name: /Team pool/ }))
  const amount = screen.getByRole('textbox', {
    name: localized.t('Requested Quota'),
  })
  await user.clear(amount)
  await user.type(amount, '1')
  await user.click(
    screen.getByRole('button', { name: localized.t('Submit quota request') })
  )

  expect(await screen.findByText('额度超过预算池剩余额度')).toBeVisible()
  expect(
    screen.queryByText('Quota exceeds the remaining balance of the budget pool')
  ).not.toBeInTheDocument()
  expect(amount).toHaveValue('1')
})
