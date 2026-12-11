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
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance, type i18n as I18n } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { describe, expect, it, vi } from 'vitest'

import i18n from '@/i18n/config'

import { getClientInstallations } from '../api'
import { ClientInstallations } from '../components/client-installations'

vi.mock('../api', () => ({
  getClientInstallations: vi.fn(),
}))

const clientInstallationsResponse = {
  success: true,
  data: {
    items: [
      {
        id: 1,
        client_version: '1.2.3',
        platform: 'windows_x64' as const,
        lan_ip: '192.168.1.20',
        user_id: 7,
        user_status: 'enabled' as const,
        username: 'alice',
        email: 'alice@example.com',
        display_name: 'Alice Example',
        departments: ['Engineering'],
        first_heartbeat_at: '2026-09-11T01:00:00Z',
        last_heartbeat_at: '2026-09-11T01:30:00Z',
        is_active: true,
      },
    ],
    total: 1,
    page: 1,
    page_size: 20,
    summary: {
      active_users: 30,
      today_active_users: 45,
      active_installations: 31,
      total_users: 106,
      total_installations: 137,
      active_since: '2026-09-11T00:00:00Z',
    },
  },
}

function renderClientInstallations(instance: I18n = i18n) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={instance}>
        <ClientInstallations />
      </I18nextProvider>
    </QueryClientProvider>
  )
}

describe('ClientInstallations', () => {
  it('shows current, today, and total users without installation counts', async () => {
    vi.mocked(getClientInstallations).mockResolvedValue(
      clientInstallationsResponse
    )
    renderClientInstallations()

    expect(await screen.findByText('Alice Example')).toBeInTheDocument()
    for (const [label, count] of [
      ['Current active users', '30'],
      ["Today's active users", '45'],
      ['Total users', '106'],
    ]) {
      expect(screen.getByText(label).parentElement).toHaveTextContent(count)
    }
    expect(screen.queryByText('Active users')).not.toBeInTheDocument()
    expect(screen.queryByText('Active installations')).not.toBeInTheDocument()
    expect(screen.queryByText('Total installations')).not.toBeInTheDocument()
    expect(
      screen.queryByText("Yesterday's active users")
    ).not.toBeInTheDocument()
    expect(screen.getByText('Client-reported LAN IP')).toBeInTheDocument()
    expect(screen.getByText('192.168.1.20')).toBeInTheDocument()
  })

  it('updates user-count labels and number formatting when the language changes', async () => {
    const instance = createInstance()
    await instance.init({
      lng: 'en',
      fallbackLng: 'en',
      resources: {
        en: { translation: { 'Current active users': 'Current active users' } },
        vi: {
          translation: { 'Current active users': 'Người dùng đang hoạt động' },
        },
      },
    })
    vi.mocked(getClientInstallations).mockResolvedValue({
      ...clientInstallationsResponse,
      data: {
        ...clientInstallationsResponse.data,
        summary: {
          ...clientInstallationsResponse.data.summary,
          active_users: 1234,
        },
      },
    })
    renderClientInstallations(instance)
    await screen.findByText('Alice Example')
    expect(
      screen.getByText('Current active users').parentElement
    ).toHaveTextContent('1,234')

    await act(() => instance.changeLanguage('vi'))

    expect(
      screen.getByText('Người dùng đang hoạt động').parentElement
    ).toHaveTextContent('1.234')
  })

  it.each([
    ['enabled', null],
    ['disabled', 'Disabled'],
    ['deleted', 'Deleted'],
  ] as const)(
    'shows only the applicable account badge for a %s user',
    async (userStatus, badge) => {
      vi.mocked(getClientInstallations).mockResolvedValue({
        ...clientInstallationsResponse,
        data: {
          ...clientInstallationsResponse.data,
          items: [
            {
              ...clientInstallationsResponse.data.items[0],
              user_status: userStatus,
            },
          ],
        },
      })
      renderClientInstallations()

      const row = await screen.findByRole('row', { name: /Alice Example/ })
      expect(within(row).getByText('alice@example.com')).toBeInTheDocument()
      expect(within(row).queryByText('Enabled')).not.toBeInTheDocument()
      if (badge) {
        expect(within(row).getByText(badge)).toBeInTheDocument()
      }
      if (badge !== 'Disabled') {
        expect(within(row).queryByText('Disabled')).not.toBeInTheDocument()
      }
      if (badge !== 'Deleted') {
        expect(within(row).queryByText('Deleted')).not.toBeInTheDocument()
      }
    }
  )

  it('uses user, platform, and version filters in the installation query', async () => {
    vi.mocked(getClientInstallations).mockResolvedValue(
      clientInstallationsResponse
    )
    const user = userEvent.setup()
    renderClientInstallations()
    await screen.findByText('Alice Example')

    await user.type(
      screen.getByRole('textbox', { name: 'Search by user' }),
      'alice'
    )
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Platform' }),
      'mac_arm64'
    )
    await user.type(screen.getByRole('textbox', { name: 'Version' }), '1.2.3')
    await user.click(screen.getByRole('button', { name: 'Search' }))

    await waitFor(() => {
      expect(getClientInstallations).toHaveBeenLastCalledWith({
        page: 1,
        pageSize: 20,
        keyword: 'alice',
        platform: 'mac_arm64',
        version: '1.2.3',
      })
    })
  })

  it('offers the existing error state when the query fails', async () => {
    vi.mocked(getClientInstallations).mockRejectedValue(new Error('failed'))
    renderClientInstallations()

    expect(
      await screen.findByText('Oops! Something went wrong')
    ).toBeInTheDocument()
  })
})
