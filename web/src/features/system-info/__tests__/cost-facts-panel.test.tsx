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
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { CostFactsPanel } from '../components/cost-facts-panel'
import { parseCostFactHour } from '../cost-facts-api'

const clients: QueryClient[] = []
afterEach(() => {
  cleanup()
  clients.forEach((client) => client.clear())
  clients.length = 0
  vi.restoreAllMocks()
})

function renderPanel() {
  vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url.endsWith('/summary')) {
      return {
        data: {
          success: true,
          data: {
            dataset: { id: '9007199254740993', pause_history: false },
            total_hours: 720,
            ready_hours: 600,
            skipped_hours: 120,
          },
        },
      }
    }
    if (url.endsWith('/plans')) {
      return {
        data: {
          success: true,
          data: {
            items: [
              {
                id: '1',
                from: 1793462400,
                to: 1796054400,
                state: 'completed_with_skips',
                total_hours: 720,
                ready_hours: 600,
                skipped_hours: 120,
              },
            ],
            next_cursor: null,
          },
        },
      }
    }
    const nextPage = (config?.params as { cursor?: string } | undefined)?.cursor
    return {
      data: {
        success: true,
        data: {
          items: [
            {
              id: nextPage ? '2' : '1',
              hour_start: 1793462400,
              hour_end: 1793466000,
              attempt_count: 5,
              skip_reason_code: nextPage ? 'SECOND_HOUR' : 'SOURCE_MISSING',
              state: 'skipped',
              source_status: 'source_missing',
            },
          ],
          next_cursor: nextPage ? null : '1793462400',
        },
      },
    }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  clients.push(client)
  render(
    <QueryClientProvider client={client}>
      <CostFactsPanel />
    </QueryClientProvider>
  )
}

it('shows persistent plans and skipped windows and confirms a range rebuild', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: { request_id: '1' } } })
  renderPanel()
  await screen.findByText('Cost data ready: 600 of 720 hours')
  await userEvent.click(screen.getByRole('button', { name: 'Details' }))
  expect(await screen.findByText('SOURCE_MISSING')).toBeVisible()
  await userEvent.click(screen.getByRole('button', { name: 'Load more' }))
  expect(await screen.findByText('SECOND_HOUR')).toBeVisible()
  await userEvent.click(
    screen.getByRole('button', { name: 'Rebuild cost data' })
  )
  const confirmation = screen.getByRole('alertdialog', {
    name: 'Rebuild cost data',
  })
  expect(post).not.toHaveBeenCalled()
  await userEvent.click(
    within(confirmation).getByRole('button', { name: 'Continue' })
  )
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/system-task/cost-facts/requests',
      expect.objectContaining({
        operation: 'rebuild',
        dataset_id: '9007199254740993',
        request_key: expect.any(String),
        from: expect.any(Number),
        to: expect.any(Number),
      })
    )
  )
})

it('rejects an incomplete hour without crashing or sending a range request', async () => {
  const post = vi.spyOn(api, 'post')
  renderPanel()
  await userEvent.click(screen.getByRole('button', { name: 'Details' }))
  const input = await screen.findByLabelText('Range start (Shanghai time)')
  fireEvent.change(input, { target: { value: '' } })
  expect(screen.getByRole('alert')).toHaveTextContent(
    'Select a valid range of complete hours.'
  )
  expect(
    screen.getByRole('button', { name: 'Rebuild cost data' })
  ).toBeDisabled()
  expect(post).not.toHaveBeenCalled()
  expect(parseCostFactHour('2026-12-08T10:00')).toBe(1796695200)
  expect(parseCostFactHour('2026-12-08T10:01')).toBeNaN()
})
