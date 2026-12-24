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
import i18next, { createInstance, type i18n as I18nInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'

import { EnterpriseDingTalkSyncPanel } from '../components/SyncPanel'
import type {
  DingTalkConfig,
  DingTalkSyncLog,
  DingTalkSyncTask,
} from '../types'

const config: DingTalkConfig = {
  id: 1,
  tenant_id: 0,
  corp_id: 'corp',
  app_key: 'app',
  callback_url: 'https://example.com/oauth/dingtalk',
  sync_scope: '',
  login_enabled: true,
  sync_enabled: true,
  auto_sync_on_login: false,
  has_app_secret: true,
  created_at: 0,
  updated_at: 0,
}
const task: DingTalkSyncTask = {
  id: 9,
  tenant_id: 0,
  mode: 'full',
  status: 'succeeded',
  progress: 100,
  departments_created: 2,
  departments_updated: 1,
  departments_disabled: 0,
  users_created: 1,
  users_updated: 0,
  memberships_created: 2,
  memberships_updated: 0,
  memberships_disabled: 0,
  skipped_count: 3,
  failed_count: 0,
  error_summary: '',
  created_by: 1,
  started_at: 1700000000,
  finished_at: 1700000002,
  created_at: 1700000000,
  updated_at: 1700000002,
  trigger_source: 'scheduled',
  object_summary: [
    {
      object_type: 'department',
      created: 2,
      updated: 1,
      disabled: 0,
      unchanged: 3,
      skipped: 0,
      failed: 0,
    },
  ],
}
const log: DingTalkSyncLog = {
  id: 1,
  task_id: 9,
  tenant_id: 0,
  object_type: 'department',
  object_external_id: '10',
  object_name: 'Research department',
  action: 'skipped',
  status: 'skipped',
  message: 'department_unchanged',
  created_at: 1700000001,
}
let client: QueryClient

function renderPanel(
  options: {
    task?: DingTalkSyncTask | null
    config?: DingTalkConfig
    latestError?: boolean
    logsError?: boolean
    logs?: DingTalkSyncLog[]
    total?: number
    i18n?: I18nInstance
  } = {}
) {
  const latestTask = options.task === undefined ? task : options.task
  const get = vi.spyOn(api, 'get').mockImplementation(async (url, request) => {
    if (url === '/api/enterprise/dingtalk/sync/tasks/latest') {
      if (options.latestError) throw new Error('Service unavailable')
      return { data: { success: true, data: latestTask } }
    }
    if (url === '/api/enterprise/dingtalk/sync/conflicts') {
      return { data: { success: true, data: { items: [], total: 0 } } }
    }
    if (url === '/api/enterprise/dingtalk/sync/logs') {
      if (options.logsError) throw new Error('Service unavailable')
      const params = request?.params as { page?: number; status?: string }
      const items = options.logs ?? [
        { ...log, object_name: `Page ${params.page ?? 1} department` },
      ]
      return {
        data: {
          success: true,
          data: {
            items,
            total: options.total ?? items.length,
            page: params.page ?? 1,
            page_size: 20,
          },
        },
      }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={options.i18n ?? i18next}>
        <EnterpriseDingTalkSyncPanel
          canEdit
          config={options.config ?? config}
        />
      </I18nextProvider>
    </QueryClientProvider>
  )
  return get
}

afterEach(() => {
  client?.clear()
  vi.useRealTimers()
})

describe('DingTalk sync results', () => {
  it('updates duration and counts when switching interface languages and handles invalid locale codes', async () => {
    const languages = [
      ['zhCN', 'zh-CN'],
      ['zhTW', 'zh-TW'],
      ['en', 'en'],
      ['fr', 'fr'],
      ['ru', 'ru'],
      ['ja', 'ja'],
      ['vi', 'vi'],
      ['invalid_locale!', undefined],
    ] as const
    const instance = createInstance()
    await instance.init({
      lng: 'en',
      fallbackLng: 'en',
      resources: Object.fromEntries(
        languages.map(([language]) => [
          language,
          { translation: { Duration: 'Duration' } },
        ])
      ),
    })
    renderPanel({
      task: {
        ...task,
        status: 'failed',
        failed_count: 12345,
        finished_at: task.started_at + 1,
      },
      logs: [],
      i18n: instance,
    })
    expect(await screen.findByText('1 second')).toBeVisible()

    for (const [language, locale] of languages) {
      await act(async () => {
        await instance.changeLanguage(language)
      })
      const duration = new Intl.NumberFormat(toIntlLocale(locale), {
        style: 'unit',
        unit: 'second',
        unitDisplay: 'long',
        maximumFractionDigits: 0,
      }).format(1)
      expect(
        screen.getByText((_, element) => element?.textContent === duration)
      ).toBeVisible()
      const failedCount = `Failed: ${new Intl.NumberFormat(toIntlLocale(locale)).format(12345)}`
      expect(
        screen.getByText((_, element) => element?.textContent === failedCount)
      ).toBeVisible()
    }
  })

  it('restores the latest task on entry and keeps detailed logs collapsed', async () => {
    const get = renderPanel()
    expect(await screen.findByText('Scheduled sync')).toBeVisible()
    expect(screen.getByText('Task #9')).toBeVisible()
    expect(screen.getByText('2 seconds')).toBeVisible()
    const summary = screen.getByRole('table', { name: 'Sync operations' })
    expect(
      within(summary).getByRole('columnheader', { name: 'Unchanged' })
    ).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Sync details' })
    ).toHaveAttribute('aria-expanded', 'false')
    expect(
      get.mock.calls.some(
        ([url]) => url === '/api/enterprise/dingtalk/sync/logs'
      )
    ).toBe(false)
  })

  it('scopes detail pages to the task and resets pagination when filtering failures', async () => {
    const get = renderPanel({ total: 42 })
    await screen.findByText('Task #9')
    const user = userEvent.setup()
    const trigger = screen.getByRole('button', { name: 'Sync details' })
    trigger.focus()
    await user.keyboard('{Enter}')
    expect(trigger).toHaveAttribute('aria-expanded', 'true')
    expect(await screen.findByText('Page 1 department')).toBeVisible()
    expect(screen.getAllByText('Unchanged').length).toBeGreaterThan(1)
    expect(screen.queryByText('department_unchanged')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    expect(await screen.findByText('Page 2 department')).toBeVisible()
    await user.click(screen.getByRole('switch', { name: 'Only failures' }))
    await waitFor(() =>
      expect(get).toHaveBeenCalledWith('/api/enterprise/dingtalk/sync/logs', {
        params: expect.objectContaining({
          task_id: 9,
          page: 1,
          status: 'failed',
        }),
      })
    )
    expect(
      screen.getByRole('button', { name: 'Go to previous page' })
    ).toBeDisabled()
  })

  it('shows failures and long object names before opening the details', async () => {
    const name = `Research ${'department '.repeat(30)}`.trim()
    renderPanel({
      task: {
        ...task,
        status: 'failed',
        failed_count: 1,
        error_summary: 'Upstream request failed',
      },
      logs: [
        {
          ...log,
          object_name: name,
          action: 'failed',
          status: 'failed',
          message: 'Department is unavailable',
        },
      ],
    })
    expect(await screen.findByText(name)).toBeVisible()
    expect(screen.getByRole('cell', { name: new RegExp(name) })).toHaveClass(
      'whitespace-normal',
      '[overflow-wrap:anywhere]'
    )
    const failures = screen.getByRole('region', { name: 'Sync failures' })
    expect(
      within(failures).getByRole('table').closest('[data-slot="table-container"]')
    ).toHaveClass('overflow-x-auto')
    expect(screen.getByText('Upstream request failed')).toBeVisible()
    expect(screen.getByText('Department is unavailable')).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Sync details' })
    ).toHaveAttribute('aria-expanded', 'false')
  })

  it('shows an empty task state and allows the first sync when configured', async () => {
    renderPanel({ task: null })
    expect(await screen.findByText('No sync task yet')).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Start full sync' })
    ).toBeEnabled()
    expect(
      screen.queryByRole('button', { name: 'Sync details' })
    ).not.toBeInTheDocument()
  })

  it('starts asynchronously and collapses the old task details when a new task is returned', async () => {
    const get = renderPanel()
    await screen.findByText('Task #9')
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Sync details' }))
    expect(await screen.findByText('Page 1 department')).toBeVisible()
    const nextTask = {
      ...task,
      id: 10,
      trigger_source: 'manual',
      status: 'running' as const,
      finished_at: 0,
    }
    get.mockImplementation(async (url) => {
      if (url === '/api/enterprise/dingtalk/sync/tasks/latest') {
        return { data: { success: true, data: nextTask } }
      }
      return { data: { success: true, data: { items: [], total: 0 } } }
    })
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValue({ data: { success: true, data: nextTask } })

    await user.click(screen.getByRole('button', { name: 'Start full sync' }))

    expect(await screen.findByText('Task #10')).toBeVisible()
    expect(post).toHaveBeenCalledWith('/api/enterprise/dingtalk/sync/full', {
      inline: false,
    })
    expect(
      screen.getByRole('button', { name: 'Sync details' })
    ).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByText('Page 1 department')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Syncing...' })).toBeDisabled()
  })

  it('disables manual sync when saved credentials are missing', async () => {
    renderPanel({ config: { ...config, has_app_secret: false }, task: null })
    expect(await screen.findByText('No sync task yet')).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Start full sync' })
    ).toBeDisabled()
  })

  it('shows a retryable error when the latest task request fails', async () => {
    renderPanel({ latestError: true })
    expect(await screen.findByText('Unable to load sync result')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
    expect(screen.queryByText('No sync task yet')).not.toBeInTheDocument()
  })

  it('shows a detail error instead of claiming there are no matching records', async () => {
    renderPanel({ logsError: true })
    await screen.findByText('Task #9')
    await userEvent.click(screen.getByRole('button', { name: 'Sync details' }))
    expect(await screen.findByText('Unable to load sync details')).toBeVisible()
    expect(
      screen.queryByText('No sync records match this filter')
    ).not.toBeInTheDocument()
  })

  it('refreshes an active task automatically and stops polling after completion', async () => {
    vi.useFakeTimers()
    const get = renderPanel({
      task: { ...task, status: 'running', finished_at: 0 },
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(screen.getByRole('button', { name: 'Syncing...' })).toBeDisabled()
    get.mockImplementation(async (url) => {
      if (url === '/api/enterprise/dingtalk/sync/tasks/latest') {
        return { data: { success: true, data: task } }
      }
      return { data: { success: true, data: { items: [], total: 0 } } }
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100)
    })
    expect(screen.getByText('Succeeded')).toBeVisible()
    const calls = get.mock.calls.length
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000)
    })
    expect(get.mock.calls.length).toBe(calls)
  })
})
