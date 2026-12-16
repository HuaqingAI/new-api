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
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { enterpriseDingTalkQueryKey } from '../api'
import { EnterpriseDingTalk } from '../index'
import type { DingTalkConfig } from '../types'

let client: QueryClient

async function renderSettings(
  overrides: Partial<DingTalkConfig> = {},
  tenantId?: number
) {
  const config: DingTalkConfig = {
    id: 1,
    tenant_id: 0,
    corp_id: 'test-corp',
    app_key: 'test-app',
    callback_url: 'https://gateway.example.com/oauth/dingtalk',
    sync_scope: '',
    login_enabled: false,
    sync_enabled: false,
    auto_sync_on_login: false,
    has_app_secret: true,
    created_at: 0,
    updated_at: 0,
    ...overrides,
  }
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/enterprise/dingtalk/config') {
      return { data: { success: true, data: config } }
    }
    if (url === '/api/enterprise/dingtalk/sync/tasks/latest') {
      return { data: { success: true, data: null } }
    }
    if (
      url === '/api/enterprise/dingtalk/sync/logs' ||
      url === '/api/enterprise/dingtalk/sync/conflicts'
    ) {
      return { data: { success: true, data: { items: [], total: 0 } } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  const put = vi.spyOn(api, 'put').mockResolvedValue({
    data: { success: true, data: config },
  })
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'root',
    role: ROLE.SUPER_ADMIN,
  })
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const route = createRootRoute({
    component: EnterpriseDingTalk,
    validateSearch: (search: Record<string, unknown>) => ({
      tenant_id:
        search.tenant_id === undefined ? undefined : Number(search.tenant_id),
    }),
  })
  const router = createRouter({
    routeTree: route,
    history: createMemoryHistory({
      initialEntries: [
        tenantId === undefined ? '/' : `/?tenant_id=${tenantId}`,
      ],
    }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  const callback = await screen.findByRole('textbox', { name: 'Callback URL' })
  await waitFor(() => expect(callback).toHaveValue(config.callback_url))
  return { callback, put, get, config }
}

afterEach(() => {
  client?.clear()
  useAuthStore.getState().auth.reset()
})

describe('DingTalk configuration layout', () => {
  it('groups RobotCode and cron with enterprise app credentials and tabs from App Secret to RobotCode', async () => {
    await renderSettings()
    const user = userEvent.setup()
    const app = within(screen.getByRole('region', { name: 'Enterprise App' }))
    const credentials = app.getByRole('group', {
      name: 'App Secret / RobotCode',
    })
    expect(credentials).toHaveClass('grid', 'md:grid-cols-2')
    const secret = within(credentials).getByLabelText('App Secret')
    const robot = within(credentials).getByRole('textbox', {
      name: 'RobotCode',
    })
    const scope = app.getByRole('textbox', { name: 'Sync Scope' })
    expect(scope).toHaveAttribute('rows', '3')
    expect(scope).toHaveClass('field-sizing-fixed', 'min-h-0')
    expect(scope).not.toHaveClass('field-sizing-content')

    expect(app.getByRole('textbox', { name: 'Cron expression' })).toBeVisible()
    secret.focus()
    await user.tab()

    expect(robot).toHaveFocus()
  })

  it('groups all five feature switches in Enablement and requires address book sync for scheduled sync', async () => {
    await renderSettings()
    const user = userEvent.setup()
    const enablement = within(
      screen.getByRole('region', { name: 'Enablement' })
    )
    for (const name of [
      'Enable DingTalk login',
      'Enable address book sync',
      'Auto-sync new employees on login',
      'Enable enterprise notifications',
      'Enable scheduled full sync',
    ]) {
      expect(enablement.getByRole('switch', { name })).toBeVisible()
    }
    const schedule = enablement.getByRole('switch', {
      name: 'Enable scheduled full sync',
    })
    expect(schedule).toHaveAttribute('aria-disabled', 'true')
    await user.click(schedule)
    expect(schedule).not.toBeChecked()

    await user.click(
      enablement.getByRole('switch', {
        name: 'Enable address book sync',
      })
    )

    expect(schedule).not.toHaveAttribute('aria-disabled', 'true')
    await user.click(schedule)
    expect(schedule).toBeChecked()
  })

  it('does not offer a configurable timezone or an organization shortcut', async () => {
    await renderSettings()

    expect(
      screen.queryByRole('link', { name: 'Enterprise Organization' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('textbox', { name: 'Timezone' })
    ).not.toBeInTheDocument()
  })

  it('saves an existing schedule with Shanghai time while preserving its enablement and edited cron', async () => {
    const { put } = await renderSettings({
      sync_enabled: true,
      scheduled_full_sync_enabled: true,
      scheduled_full_sync_cron: '15 3 * * *',
      scheduled_full_sync_timezone: 'America/New_York',
    })
    const user = userEvent.setup()
    const cron = screen.getByRole('textbox', { name: 'Cron expression' })
    expect(cron).toHaveValue('15 3 * * *')
    expect(
      screen.getByRole('switch', {
        name: 'Enable scheduled full sync',
      })
    ).toBeChecked()
    await user.clear(cron)
    await user.type(cron, '30 8 * * *')
    await user.click(screen.getByRole('button', { name: /^Save$/ }))

    await waitFor(() =>
      expect(put).toHaveBeenCalledWith(
        '/api/enterprise/dingtalk/config',
        expect.objectContaining({
          sync_enabled: true,
          scheduled_full_sync_enabled: true,
          scheduled_full_sync_cron: '30 8 * * *',
          scheduled_full_sync_timezone: 'Asia/Shanghai',
        })
      )
    )
  })

  it.each(['CRON_TZ=UTC', 'TZ=UTC'])(
    'rejects a %s cron while scheduled sync is enabled and permits disabling the schedule',
    async (prefix) => {
      const { put } = await renderSettings({
        sync_enabled: true,
        scheduled_full_sync_enabled: true,
        scheduled_full_sync_cron: `${prefix} 0 11 * * *`,
      })
      const user = userEvent.setup()
      await user.click(screen.getByRole('button', { name: /^Save$/ }))

      expect(
        await screen.findByText(
          'Use a five-field cron expression without a timezone prefix.'
        )
      ).toBeVisible()
      expect(
        screen.getByRole('textbox', { name: 'Cron expression' })
      ).toHaveAttribute('aria-invalid', 'true')
      expect(put).not.toHaveBeenCalled()

      await user.click(
        screen.getByRole('switch', { name: 'Enable scheduled full sync' })
      )
      await user.click(screen.getByRole('button', { name: /^Save$/ }))

      await waitFor(() =>
        expect(put).toHaveBeenCalledWith(
          '/api/enterprise/dingtalk/config',
          expect.objectContaining({
            scheduled_full_sync_enabled: false,
            scheduled_full_sync_cron: `${prefix} 0 11 * * *`,
            scheduled_full_sync_timezone: 'Asia/Shanghai',
          })
        )
      )
    }
  )

  it('shows the next run in Shanghai time regardless of the browser timezone', async () => {
    await renderSettings({
      sync_enabled: true,
      scheduled_full_sync_enabled: true,
      scheduled_full_sync_next_run_at: 1797476400,
      scheduled_full_sync_last_status: 'succeeded',
    })

    const schedule = within(
      screen.getByRole('group', { name: 'Scheduled full sync' })
    )
    const help = schedule.getByText(
      /Five fields: minute hour day month weekday\./
    )
    const nextRun = schedule.getByText(/Next run:/)
    expect(
      schedule.getByRole('textbox', { name: 'Cron expression' })
    ).toBeVisible()
    expect(nextRun).toHaveTextContent('11:00:00')
    expect(nextRun).toHaveTextContent('Last status: Succeeded')
    expect(
      help.compareDocumentPosition(nextRun) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
    const enablement = within(
      screen.getByRole('region', { name: 'Enablement' })
    )
    expect(enablement.queryByText(/Next run:/)).not.toBeInTheDocument()
    expect(enablement.queryByText(/Last status:/)).not.toBeInTheDocument()
  })
})

describe('DingTalk callback URL validation', () => {
  it('tests notification-only credentials without claiming robot permissions or address book access', async () => {
    await renderSettings(
      {
        callback_url: '',
        notification_enabled: true,
        robot_code: 'saved-robot',
      },
      7
    )
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          tenant_id: 7,
          code: 'auth_success',
          stage: 'robot_access_token',
          summary: 'application_token_ok',
          checked_at: 0,
        },
      },
    })
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Test connection' }))

    expect(
      await screen.findByText(
        'Application credentials are valid. Robot message permissions and recipient availability still need to be verified.'
      )
    ).toBeVisible()
    expect(
      screen.queryByText(
        'Credentials and address book permission are ready for login and sync.'
      )
    ).not.toBeInTheDocument()
    expect(post).toHaveBeenCalledWith(
      '/api/enterprise/dingtalk/connectivity-test',
      null,
      { params: { tenant_id: 7 } }
    )
  })

  it('keeps the selected tenant when loading and saving enterprise notification settings', async () => {
    const { get, put } = await renderSettings({ tenant_id: 7 }, 7)
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: /^Save$/ }))

    await waitFor(() =>
      expect(put).toHaveBeenCalledWith(
        '/api/enterprise/dingtalk/config',
        expect.objectContaining({ tenant_id: 7 })
      )
    )
    expect(get).toHaveBeenCalledWith('/api/enterprise/dingtalk/config', {
      params: { tenant_id: 7 },
    })
    expect(get).toHaveBeenCalledWith(
      '/api/enterprise/dingtalk/sync/tasks/latest',
      {
        params: { tenant_id: 7 },
      }
    )
  })

  it('saves application notifications without enabling login or requiring an OAuth callback and keeps the saved secret', async () => {
    const { put } = await renderSettings({ callback_url: '' })
    const user = userEvent.setup()
    await user.click(
      screen.getByRole('switch', { name: 'Enable enterprise notifications' })
    )
    await user.type(
      screen.getByRole('textbox', { name: 'RobotCode' }),
      'robot-app'
    )
    await user.click(screen.getByRole('button', { name: /^Save$/ }))

    await waitFor(() =>
      expect(put).toHaveBeenCalledWith(
        '/api/enterprise/dingtalk/config',
        expect.objectContaining({
          notification_enabled: true,
          robot_code: 'robot-app',
          login_enabled: false,
          sync_enabled: false,
          callback_url: '',
        })
      )
    )
    expect(put.mock.calls[0][1]).not.toHaveProperty('app_secret')
  })

  it('rejects enabled enterprise notifications without a RobotCode', async () => {
    const { put } = await renderSettings({ callback_url: '' })
    const user = userEvent.setup()
    await user.click(
      screen.getByRole('switch', { name: 'Enable enterprise notifications' })
    )
    await user.click(screen.getByRole('button', { name: /^Save$/ }))

    expect(
      await screen.findByText(
        'DingTalk RobotCode is required when notifications are enabled'
      )
    ).toBeVisible()
    expect(screen.getByRole('textbox', { name: 'RobotCode' })).toHaveAttribute(
      'aria-invalid',
      'true'
    )
    expect(put).not.toHaveBeenCalled()
  })

  it('loads saved notification settings and preserves an unsaved RobotCode during refresh', async () => {
    const { get, config } = await renderSettings({
      notification_enabled: true,
      robot_code: 'saved-robot',
    })
    const user = userEvent.setup()
    const robot = screen.getByRole('textbox', { name: 'RobotCode' })
    expect(robot).toHaveValue('saved-robot')
    expect(
      screen.getByRole('switch', { name: 'Enable enterprise notifications' })
    ).toBeChecked()
    await user.clear(robot)
    await user.type(robot, 'draft-robot')
    get.mockResolvedValueOnce({
      data: { success: true, data: { ...config, robot_code: 'server-robot' } },
    })

    await act(async () => {
      await client.invalidateQueries({ queryKey: enterpriseDingTalkQueryKey })
    })

    expect(robot).toHaveValue('draft-robot')
  })

  it('preserves unsaved callback edits when a background sync refreshes saved configuration', async () => {
    const { callback, get, config } = await renderSettings()
    const user = userEvent.setup()
    const draftUrl = 'https://draft.example.com/oauth/dingtalk'
    await user.clear(callback)
    await user.type(callback, draftUrl)
    get.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          ...config,
          scheduled_full_sync_last_status: 'succeeded',
          app_key: 'updated-app',
        },
      },
    })

    await act(async () => {
      await client.invalidateQueries({ queryKey: enterpriseDingTalkQueryKey })
    })

    await waitFor(() =>
      expect(screen.getByRole('textbox', { name: 'App Key' })).toHaveValue(
        'updated-app'
      )
    )
    expect(callback).toHaveValue(draftUrl)
  })

  it.each([
    'http://127.0.0.1:3001/oauth/dingtalk',
    'http://gateway.example.com/oauth/dingtalk',
    'https://gateway.example.com/oauth/dingtalk',
  ])('saves callback %s when enabling DingTalk login', async (callbackUrl) => {
    const { callback, put } = await renderSettings()
    const user = userEvent.setup()
    await user.clear(callback)
    await user.type(callback, callbackUrl)
    await user.click(
      screen.getByRole('switch', { name: 'Enable DingTalk login' })
    )
    await user.click(screen.getByRole('button', { name: /^Save$/ }))

    await waitFor(() =>
      expect(put).toHaveBeenCalledWith(
        '/api/enterprise/dingtalk/config',
        expect.objectContaining({
          callback_url: callbackUrl,
          login_enabled: true,
        })
      )
    )
    expect(callback).not.toHaveAttribute('aria-invalid', 'true')
  })

  it.each([
    ['invalid URL', 'not a URL'],
    ['unsupported protocol', 'ftp://gateway.example.com/oauth/dingtalk'],
    ['relative URL', '/oauth/dingtalk'],
    ['empty URL', ''],
  ])('rejects an %s when enabling DingTalk login', async (_, callbackUrl) => {
    const { callback, put } = await renderSettings()
    const user = userEvent.setup()
    await user.clear(callback)
    if (callbackUrl) await user.type(callback, callbackUrl)
    await user.click(
      screen.getByRole('switch', { name: 'Enable DingTalk login' })
    )
    await user.click(screen.getByRole('button', { name: /^Save$/ }))

    const message = callbackUrl
      ? 'Enter a valid callback URL'
      : 'Callback URL is required when enabling DingTalk'
    expect(await screen.findByText(message)).toBeVisible()
    expect(callback).toHaveAttribute('aria-invalid', 'true')
    expect(put).not.toHaveBeenCalled()
  })
})
