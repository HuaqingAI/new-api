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
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterContextProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import type { ComponentProps, ReactNode } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { GovernanceNotificationSummary } from '../components/GovernanceNotificationSummary'
import type { GovernanceNotificationItem } from '../types'

beforeEach(async () => {
  await i18n.changeLanguage('en')
  useAuthStore.getState().auth.reset()
})

afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
})

function notification(
  overrides: Partial<GovernanceNotificationItem> = {}
): GovernanceNotificationItem {
  return {
    id: 1,
    tenant_id: 0,
    source_type: 'quota_request',
    source_id: 1,
    trace_id: 'quota_request:1',
    action_type: 'enterprise.organization.quota_request.submit',
    recipient_user_id: 20,
    recipient_kind: 'owner',
    channel_type: 'dingtalk_robot',
    status: 'unconfigured',
    attempt_count: 0,
    max_attempts: 4,
    next_retry_at: 0,
    last_attempt_at: 0,
    sent_at: 0,
    final_failed_at: 0,
    error_reason:
      'DingTalk application robot notifications are not configured.',
    dedupe_key: 'quota_request:1:owner:20',
    trigger_source: 'governance_action',
    trace_summary: '',
    created_at: 1700000000,
    updated_at: 1700000000,
    ...overrides,
  }
}

function renderSummary(
  props: ComponentProps<typeof GovernanceNotificationSummary>
) {
  const router = createRouter({
    routeTree: createRootRoute(),
    history: createMemoryHistory({
      initialEntries: ['/enterprise-organization'],
    }),
  })
  function Wrapper(wrapperProps: { children: ReactNode }) {
    return (
      <RouterContextProvider router={router}>
        {wrapperProps.children}
      </RouterContextProvider>
    )
  }
  return render(<GovernanceNotificationSummary {...props} />, {
    wrapper: Wrapper,
  })
}

it('shows one collapsed summary for an action and reveals recipients using Enter and Space', async () => {
  const user = userEvent.setup()
  renderSummary({
    items: [
      notification(),
      notification({
        id: 2,
        recipient_kind: 'requester',
        recipient_user_id: 21,
      }),
      notification({ id: 3, recipient_kind: 'admin', recipient_user_id: 0 }),
    ],
  })
  const trigger = screen.getByRole('button', {
    name: /Quota request submitted/,
  })

  expect(trigger).toHaveAttribute('aria-expanded', 'false')
  expect(within(trigger).getByText('Notifications: 3')).toBeVisible()
  expect(within(trigger).getByText('Not sent: 3')).toBeVisible()
  expect(
    screen.getByText('DingTalk notifications are not configured; not sent')
  ).toBeVisible()
  expect(screen.queryByText('Owner #20')).not.toBeInTheDocument()

  await user.tab()
  expect(trigger).toHaveFocus()
  await user.keyboard('{Enter}')

  expect(trigger).toHaveAttribute('aria-expanded', 'true')
  expect(screen.getByText('Owner #20')).toBeVisible()
  expect(screen.getByText('Requester #21')).toBeVisible()
  expect(screen.getByText('Admin')).toBeVisible()

  await user.keyboard(' ')

  expect(trigger).toHaveAttribute('aria-expanded', 'false')
  expect(screen.queryByText('Owner #20')).not.toBeInTheDocument()
})

it('links unconfigured notifications to the matching tenant integration and allows a manual resend after configuration', async () => {
  const user = userEvent.setup()
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const onResend = vi.fn()
  renderSummary({ items: [notification({ tenant_id: 7 })], onResend })

  expect(
    screen.getByText('DingTalk notifications are not configured; not sent')
  ).toBeVisible()
  expect(
    screen.getByRole('link', { name: 'Configure DingTalk notifications' })
  ).toHaveAttribute('href', '/enterprise-dingtalk?tenant_id=7')
  expect(
    screen.queryByText(
      'After configuring enterprise notifications, you can resend these records manually.'
    )
  ).not.toBeInTheDocument()
  await user.click(
    screen.getByRole('button', { name: /Quota request submitted/ })
  )

  expect(
    screen.getByText('DingTalk notifications are not configured; not sent')
  ).toBeVisible()
  expect(
    screen.getByText(
      'After configuring enterprise notifications, you can resend these records manually.'
    )
  ).toBeVisible()
  expect(screen.queryByText(/0\/4/)).not.toBeInTheDocument()
  expect(
    screen.getByText(
      'DingTalk application robot notifications are not configured.'
    )
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Diagnostic details' })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Resend' })).toBeEnabled()
  await user.click(screen.getByRole('button', { name: 'Resend' }))
  expect(onResend).toHaveBeenCalledExactlyOnceWith(1)
  expect(
    screen.getByRole('link', { name: 'Configure DingTalk notifications' })
  ).toHaveAttribute('href', '/enterprise-dingtalk?tenant_id=7')
})

it.each([ROLE.USER, ROLE.ADMIN])(
  'hides configuration links from role %s without root access',
  async (role) => {
    const user = userEvent.setup()
    useAuthStore.getState().auth.setUser({
      id: 20,
      username: 'owner',
      role,
      permissions: { enterprise_organization: true },
    })
    renderSummary({ items: [notification()] })

    await user.click(
      screen.getByRole('button', { name: /Quota request submitted/ })
    )

    expect(
      screen.getByText('DingTalk notifications are not configured; not sent')
    ).toBeVisible()
    expect(
      screen.queryByRole('link', { name: 'Configure DingTalk notifications' })
    ).not.toBeInTheDocument()
  }
)

it('shows why an unconfigured recipient cannot receive a notification', async () => {
  const user = userEvent.setup()
  renderSummary({
    items: [
      notification({
        error_reason:
          'DingTalk notification recipient has no active identity in this enterprise.',
      }),
    ],
  })
  await user.click(
    screen.getByRole('button', { name: /Quota request submitted/ })
  )

  expect(
    screen.getByText(
      'DingTalk notification recipient has no active identity in this enterprise.'
    )
  ).toBeVisible()
})

it('keeps different actions separate and counts mixed statuses within each action', async () => {
  const user = userEvent.setup()
  renderSummary({
    items: [
      notification({ id: 1, status: 'sent', error_reason: '' }),
      notification({ id: 2, status: 'sent', error_reason: '' }),
      notification({ id: 3, status: 'failed', error_reason: 'timeout' }),
      notification({ id: 4 }),
      notification({
        id: 5,
        action_type: 'enterprise.organization.quota_request.approve',
        status: 'sent',
        error_reason: '',
        recipient_user_id: 99,
      }),
      notification({
        id: 6,
        status: 'future_status',
        recipient_kind: 'future_kind',
        recipient_user_id: 303,
        error_reason: '',
      }),
    ],
  })
  const submit = screen.getByRole('button', { name: /Quota request submitted/ })
  const approve = screen.getByRole('button', { name: /Quota request approved/ })

  expect(within(submit).getByText('Notifications: 5')).toBeVisible()
  expect(within(submit).getByText('Sent: 2')).toBeVisible()
  expect(within(submit).getByText('Failed: 1')).toBeVisible()
  expect(within(submit).getByText('Not sent: 1')).toBeVisible()
  expect(within(submit).getByText('Unknown delivery status: 1')).toBeVisible()
  expect(within(approve).getByText('Notifications: 1')).toBeVisible()
  expect(within(approve).getByText('Sent: 1')).toBeVisible()

  await user.click(submit)

  expect(screen.getByText('Recipient #303')).toBeVisible()
  expect(
    screen.queryByText(/future_status|future_kind/)
  ).not.toBeInTheDocument()
  expect(screen.queryByText('Owner #99')).not.toBeInTheDocument()
  expect(approve).toHaveAttribute('aria-expanded', 'false')
})

it('keeps failure diagnostics collapsed and resends only the selected final failure', async () => {
  const user = userEvent.setup()
  const onResend = vi.fn()
  renderSummary({
    items: [
      notification({
        id: 7,
        status: 'failed',
        recipient_user_id: 71,
        attempt_count: 2,
        error_reason: 'upstream timeout',
      }),
      notification({
        id: 8,
        status: 'final_failed',
        recipient_user_id: 72,
        attempt_count: 4,
        error_reason: 'connection refused',
      }),
    ],
    onResend,
  })
  await user.click(
    screen.getByRole('button', { name: /Quota request submitted/ })
  )
  const [retrying, failed] = screen.getAllByRole('listitem')

  expect(screen.queryByText('upstream timeout')).not.toBeInTheDocument()
  expect(screen.queryByText('connection refused')).not.toBeInTheDocument()
  expect(
    within(retrying).queryByRole('button', { name: 'Resend' })
  ).not.toBeInTheDocument()
  await user.click(
    within(failed).getByRole('button', { name: 'Diagnostic details' })
  )

  expect(within(failed).getByText('connection refused')).toBeVisible()
  expect(within(failed).getByText('Attempt 4/4')).toBeVisible()
  await user.click(within(failed).getByRole('button', { name: 'Resend' }))
  expect(onResend).toHaveBeenCalledExactlyOnceWith(8)
})

it('keeps notifications for different traces separate when their action is the same', async () => {
  const user = userEvent.setup()
  renderSummary({
    items: [
      notification(),
      notification({
        id: 2,
        trace_id: 'quota_request:2',
        recipient_user_id: 99,
        status: 'sent',
        error_reason: '',
      }),
    ],
  })
  const triggers = screen.getAllByRole('button', {
    name: /Quota request submitted/,
  })

  expect(triggers).toHaveLength(2)
  expect(within(triggers[0]).getByText('quota_request:1')).toBeVisible()
  expect(within(triggers[1]).getByText('quota_request:2')).toBeVisible()
  expect(within(triggers[0]).getByText('Not sent: 1')).toBeVisible()
  expect(within(triggers[1]).getByText('Sent: 1')).toBeVisible()

  await user.click(triggers[0])

  expect(screen.getByText('Owner #20')).toBeVisible()
  expect(screen.queryByText('Owner #99')).not.toBeInTheDocument()
  expect(triggers[1]).toHaveAttribute('aria-expanded', 'false')
})

it.each(['pending', 'unavailable'] as const)(
  'disables resending when the handler is %s',
  async (state) => {
    const user = userEvent.setup()
    renderSummary({
      items: [
        notification({
          id: 8,
          status: 'final_failed',
          attempt_count: 4,
          error_reason: 'connection refused',
        }),
      ],
      resendPendingId: state === 'pending' ? 8 : null,
      onResend: state === 'pending' ? vi.fn() : undefined,
    })
    await user.click(
      screen.getByRole('button', { name: /Quota request submitted/ })
    )

    expect(screen.getByRole('button', { name: 'Resend' })).toBeDisabled()
  }
)

it('shows an empty placeholder without disclosure or resend buttons when there are no notifications', () => {
  renderSummary({ items: [] })

  expect(screen.getByText('-')).toBeVisible()
  expect(screen.queryByRole('button')).not.toBeInTheDocument()
})
