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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { useState, type ReactNode } from 'react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, it, vi } from 'vitest'

import { DatePicker } from '@/components/date-picker'
import { Button } from '@/components/ui/button'
import { channelsQueryKeys } from '@/features/channels/lib/channel-actions'
import {
  getCustomRangeState,
  resolveEnterpriseUsageRange,
} from '@/features/enterprise-usage/lib/enterprise-usage-state'
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  getCostBinding,
  type CostPeriod,
  type CostPolicy,
  type CostResource,
} from '../api'
import { ChannelCostPage } from '../binding-page'
import { ChannelCostDrawer } from '../channel-cost-drawer'
import { CostDateInput } from '../components/cost-date-input'
import { PeriodForm } from '../components/period-form'
import { ResourceForm } from '../components/resource-form'
import {
  bindingFormSchema,
  periodFormSchema,
  resourceCreateFormSchema,
} from '../lib/forms'
import { CostResourceDetailPage } from '../resource-detail-page'
import { CostResourceListPage } from '../resource-list-page'

const originalAuth = useAuthStore.getState().auth
const clients: QueryClient[] = []
const resource: CostResource = {
  id: 501,
  name: 'Shared OpenAI',
  provider_code: 'openai',
  identity_kind: 'managed',
  identity_key: 'account-1',
  status: 'active',
  revision: '3',
  monthly_amount_usd: '200.000000',
  recurrence_kind: 'calendar_month',
  anchor_date: '2026-12-01',
  recurrence_days: 30,
  auto_renew_planned: false,
  created_at: 1,
  updated_at: 1,
}
const period: CostPeriod = {
  id: 9,
  resource_id: 501,
  period_start_date: '2026-12-01',
  period_end_date: '2027-01-01',
  amount_usd: '200.000000',
  payment_status: 'planned',
  record_status: 'active',
  supersedes_id: null,
  note: '',
  created_at: 1,
}

function mount(content: ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const root = createRootRoute({ component: () => content })
  const router = createRouter({
    routeTree: root,
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { client, router }
}

function CostDrawerHost() {
  const [open, setOpen] = useState(false)
  return (
    <>
      <p>Channels list</p>
      <Button onClick={() => setOpen(true)}>Open cost configuration</Button>
      {open && (
        <ChannelCostDrawer
          channelId={45}
          channelName='DeepSeek official'
          open={open}
          onOpenChange={setOpen}
        />
      )}
    </>
  )
}

type CostSurface = 'resources' | 'periods' | 'binding'

function mountCostSurface(surface: CostSurface) {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
    },
  })
  if (surface === 'resources') {
    return mount(<CostResourceListPage />)
  }
  if (surface === 'periods') {
    return mount(<CostResourceDetailPage resourceId={501} />)
  }
  return mount(<ChannelCostPage channelId={45} embedded />)
}

function mockPaginatedCostData(
  total: number,
  bindings: CostPolicy[] = [],
  history: CostPolicy[] = []
) {
  return vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    const params = config?.params
    let page = 1
    if (params && typeof params === 'object' && 'page' in params) {
      page = Number(params.page)
    }
    if (url === '/api/channel/45/cost-policy') {
      return {
        data: {
          success: true,
          data: {
            channel_id: 45,
            channel_name: 'OpenAI subscription',
            revision: '3',
            cost_mode: 'subscription',
            subscription_resource_id: null,
            policy_source: 'explicit',
            can_manage: true,
            history,
          },
        },
      }
    }
    if (url === '/api/channel-cost-resources/501') {
      return { data: { success: true, data: { resource, bindings } } }
    }
    if (url === '/api/channel-cost-resources') {
      return {
        data: {
          success: true,
          data: {
            items:
              total === 0
                ? []
                : [
                    page === 1
                      ? resource
                      : { ...resource, id: 502, name: 'Second resource' },
                  ],
            total,
            page,
            page_size: 50,
          },
        },
      }
    }
    if (url === '/api/channel-cost-resources/501/periods') {
      return {
        data: {
          success: true,
          data: {
            items:
              total === 0
                ? []
                : [
                    page === 1
                      ? period
                      : { ...period, id: 10, amount_usd: '1200.500000' },
                  ],
            total,
            page,
            page_size: 50,
            resource_revision: '3',
          },
        },
      }
    }
    throw new Error(`Unexpected request: ${url}`)
  })
}

afterEach(() => {
  clients.forEach((client) => client.clear())
  clients.length = 0
  useAuthStore.setState({ auth: originalAuth })
  vi.restoreAllMocks()
  vi.unstubAllEnvs()
})

it('shows an unconfigured channel as metered to an ordinary admin without querying Root resources', async () => {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 2, username: 'admin', role: ROLE.ADMIN },
    },
  })
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        channel_id: 45,
        channel_name: 'DeepSeek official',
        revision: '0',
        cost_mode: 'metered',
        subscription_resource_id: null,
        policy_source: 'default',
        can_manage: false,
        history: [],
      },
    },
  })
  mount(<ChannelCostPage channelId={45} />)
  expect(await screen.findByText('Metered')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Save binding' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Create or manage paid resources' })
  ).not.toBeInTheDocument()
  expect(get).toHaveBeenCalledExactlyOnceWith('/api/channel/45/cost-policy')
})

it('rejects a business failure instead of treating an absent policy as a successful default', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: false, message: 'Cost configuration was not found.' },
  })
  await expect(getCostBinding(999)).rejects.toThrow(
    'Cost configuration was not found.'
  )
})

it('opens costs on the left, restores the channel list focus on close, and opens again without navigating', async () => {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 2, username: 'admin', role: ROLE.ADMIN },
    },
  })
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        channel_id: 45,
        channel_name: 'DeepSeek official',
        revision: '0',
        cost_mode: 'metered',
        subscription_resource_id: null,
        policy_source: 'default',
        can_manage: false,
        history: [],
      },
    },
  })
  const { router } = mount(<CostDrawerHost />)
  const user = userEvent.setup()
  const trigger = await screen.findByRole('button', {
    name: 'Open cost configuration',
  })
  await user.click(trigger)
  const drawer = await screen.findByRole('dialog', {
    name: 'Cost configuration',
  })
  expect(drawer).toHaveAttribute('data-side', 'left')
  expect(within(drawer).getByText('#45 DeepSeek official')).toBeVisible()
  expect(await within(drawer).findByText('Metered')).toBeVisible()
  expect(within(drawer).queryByText('Back to channels')).not.toBeInTheDocument()
  await user.click(within(drawer).getByRole('button', { name: 'Close' }))
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(screen.getByText('Channels list')).toBeVisible()
  await waitFor(() => expect(trigger).toHaveFocus())
  await user.click(trigger)
  expect(
    await screen.findByRole('dialog', { name: 'Cost configuration' })
  ).toHaveAttribute('data-side', 'left')
  expect(await screen.findByText('Metered')).toBeVisible()
  await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
  expect(router.state.location.pathname).toBe('/')
})

it('manages paid resources in a dialog while preserving the unsaved channel binding and its focus', async () => {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
    },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/45/cost-policy') {
      return {
        data: {
          success: true,
          data: {
            channel_id: 45,
            channel_name: 'DeepSeek official',
            revision: '0',
            cost_mode: 'metered',
            subscription_resource_id: null,
            policy_source: 'default',
            can_manage: true,
            history: [],
          },
        },
      }
    }
    if (url === '/api/channel-cost-resources') {
      return {
        data: {
          success: true,
          data: { items: [resource], total: 1, page: 1, page_size: 50 },
        },
      }
    }
    if (url === '/api/channel-cost-resources/501') {
      return { data: { success: true, data: { resource, bindings: [] } } }
    }
    if (url === '/api/channel-cost-resources/501/periods') {
      return {
        data: {
          success: true,
          data: {
            items: [],
            total: 0,
            page: 1,
            page_size: 50,
            resource_revision: resource.revision,
          },
        },
      }
    }
    throw new Error(`Unexpected request: ${url}`)
  })
  const save = vi
    .spyOn(api, 'put')
    .mockRejectedValue(new Error('Unexpected save'))
  const { router } = mount(<CostDrawerHost />)
  const user = userEvent.setup()
  await user.click(
    await screen.findByRole('button', { name: 'Open cost configuration' })
  )
  const drawer = await screen.findByRole('dialog', {
    name: 'Cost configuration',
  })
  await user.click(
    await within(drawer).findByRole('combobox', { name: 'Cost mode' })
  )
  await user.click(await screen.findByRole('option', { name: 'Subscription' }))
  expect(
    within(drawer).getByRole('combobox', { name: 'Cost mode' })
  ).toHaveTextContent('Subscription')

  const year = new Date().getFullYear() + 1
  const effectiveDate = `${year}-01-15`
  await user.click(within(drawer).getByLabelText('Effective from'))
  await user.selectOptions(
    screen.getByRole('combobox', { name: /year/i }),
    String(year)
  )
  await user.selectOptions(
    screen.getByRole('combobox', { name: /month/i }),
    '0'
  )
  await user.click(
    screen.getByRole('button', { name: new RegExp(`January 15.*${year}`) })
  )
  expect(within(drawer).getByLabelText('Effective from')).toHaveTextContent(
    effectiveDate
  )

  const trigger = within(drawer).getByRole('button', {
    name: 'Create or manage paid resources',
  })
  expect(
    within(drawer).getAllByRole('button', {
      name: 'Create or manage paid resources',
    })
  ).toHaveLength(1)
  expect(trigger.closest('form')).toBeNull()
  const bindingForm = within(drawer)
    .getByRole('combobox', { name: 'Cost mode' })
    .closest('form')
  if (!bindingForm) throw new Error('The channel binding must have a form')
  expect(
    trigger.compareDocumentPosition(bindingForm) &
      Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
  await user.click(trigger)
  const resources = await screen.findByRole('dialog', {
    name: 'Paid resources',
  })
  expect(
    await within(resources).findByRole('button', { name: 'Shared OpenAI #501' })
  ).toBeVisible()
  expect(router.state.location.pathname).toBe('/')
  await user.click(
    within(resources).getByRole('button', { name: 'Shared OpenAI #501' })
  )
  expect(await within(resources).findByText('Resource details')).toBeVisible()
  expect(within(resources).getByLabelText('Name')).toHaveValue('Shared OpenAI')
  expect(
    await within(resources).findByText('No subscription periods yet')
  ).toBeVisible()
  expect(router.state.location.pathname).toBe('/')
  await user.click(
    within(resources).getByRole('button', { name: 'Paid resources' })
  )
  expect(await within(resources).findByText('Shared OpenAI #501')).toBeVisible()
  expect(
    within(resources).queryByText('Resource details')
  ).not.toBeInTheDocument()
  await user.click(within(resources).getByRole('button', { name: 'Close' }))
  await waitFor(() =>
    expect(
      screen.queryByRole('dialog', { name: 'Paid resources' })
    ).not.toBeInTheDocument()
  )
  expect(screen.getByRole('dialog', { name: 'Cost configuration' })).toBe(
    drawer
  )
  expect(
    within(drawer).getByRole('combobox', { name: 'Cost mode' })
  ).toHaveTextContent('Subscription')
  expect(within(drawer).getByLabelText('Effective from')).toHaveTextContent(
    effectiveDate
  )
  await waitFor(() => expect(trigger).toHaveFocus())
  const resourceSelect = within(drawer).getByRole('combobox', {
    name: 'Paid resource',
  })
  await user.click(resourceSelect)
  await user.click(
    await screen.findByRole('option', { name: 'Shared OpenAI #501' })
  )
  const details = within(drawer).getByRole('button', {
    name: 'Resource details',
  })
  const detailsRow = details.parentElement
  if (!detailsRow) {
    throw new Error('Resource details must share a row with its selector')
  }
  expect(detailsRow).toHaveClass('flex')
  expect(
    within(detailsRow).getByRole('combobox', { name: 'Paid resource' })
  ).toBe(resourceSelect)
  expect(
    resourceSelect.compareDocumentPosition(details) &
      Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
  await user.click(details)
  const detailsDialog = await screen.findByRole('dialog', {
    name: 'Paid resources',
  })
  expect(
    await within(detailsDialog).findByText('Resource details')
  ).toBeVisible()
  expect(within(detailsDialog).getByLabelText('Name')).toHaveValue(
    'Shared OpenAI'
  )
  expect(
    within(detailsDialog).queryByRole('columnheader', {
      name: 'Monthly cost (USD)',
    })
  ).not.toBeInTheDocument()
  await user.click(within(detailsDialog).getByRole('button', { name: 'Close' }))
  await waitFor(() => expect(details).toHaveFocus())
  expect(router.state.location.pathname).toBe('/')
  expect(save).not.toHaveBeenCalled()
})

it('right-aligns resource monthly amounts with their column header', async () => {
  mockPaginatedCostData(1)
  mount(<CostResourceListPage />)
  const header = await screen.findByRole('columnheader', {
    name: 'Monthly cost (USD)',
  })
  expect(header).toHaveClass('text-right')
  expect(screen.getByRole('cell', { name: '$200' })).toHaveClass('text-right')
})

it('keeps the resource list name before its ID in the detail link', async () => {
  mockPaginatedCostData(1)
  mount(<CostResourceListPage />)
  expect(
    await screen.findByRole('link', { name: 'Shared OpenAI #501' })
  ).toHaveAttribute('href', '/channels/cost-resources/501')
})

it('shows resource names before IDs in the binding history and selector', async () => {
  mockPaginatedCostData(
    1,
    [],
    [
      {
        id: 1,
        channel_id: 45,
        cost_mode: 'subscription',
        subscription_resource_id: 501,
        effective_from_date: '2026-12-01',
        effective_to_date: null,
        record_status: 'active',
      },
    ]
  )
  mountCostSurface('binding')
  const cell = await screen.findByRole('cell', { name: 'Shared OpenAI #501' })
  expect(cell).toBeVisible()
  expect(within(cell).queryByRole('link')).not.toBeInTheDocument()
  const user = userEvent.setup()
  const selector = screen.getByRole('combobox', { name: 'Paid resource' })
  await user.click(selector)
  await user.click(
    await screen.findByRole('option', { name: 'Shared OpenAI #501' })
  )
  expect(selector).toHaveTextContent('Shared OpenAI #501')
})

it('keeps the resource ID in binding history when its name cannot be loaded', async () => {
  const get = mockPaginatedCostData(
    1,
    [],
    [
      {
        id: 1,
        channel_id: 45,
        cost_mode: 'subscription',
        subscription_resource_id: 404,
        effective_from_date: '2026-12-01',
        effective_to_date: null,
        record_status: 'active',
      },
    ]
  )
  const { client } = mountCostSurface('binding')
  const cell = await screen.findByRole('cell', { name: '#404' })
  await waitFor(() => expect(client.isFetching()).toBe(0))
  expect(get).toHaveBeenCalledWith('/api/channel-cost-resources/404')
  expect(cell).toBeVisible()
  expect(within(cell).queryByRole('link')).not.toBeInTheDocument()
})

it.each([false, true])(
  'shows the bound channel name before its ID as plain text (embedded: %s)',
  async (embedded) => {
    const binding: CostPolicy = {
      id: 1,
      channel_id: 45,
      cost_mode: 'subscription',
      subscription_resource_id: 501,
      effective_from_date: '2026-12-01',
      effective_to_date: null,
      record_status: 'active',
    }
    mockPaginatedCostData(0, [
      binding,
      {
        ...binding,
        id: 2,
        effective_from_date: '2026-11-01',
        effective_to_date: '2026-12-01',
        record_status: 'superseded',
      },
    ])
    const { client } = mount(
      <CostResourceDetailPage resourceId={501} embedded={embedded} />
    )
    await waitFor(() => {
      const cells = screen.getAllByRole('cell', {
        name: 'OpenAI subscription #45',
      })
      expect(cells).toHaveLength(2)
      for (const cell of cells) {
        expect(cell).toBeVisible()
        expect(within(cell).queryByRole('link')).not.toBeInTheDocument()
      }
    })
    await waitFor(() => expect(client.isFetching()).toBe(0))
  }
)

it('keeps the bound channel ID as plain text when its name cannot be loaded', async () => {
  const get = mockPaginatedCostData(0, [
    {
      id: 1,
      channel_id: 404,
      cost_mode: 'subscription',
      subscription_resource_id: 501,
      effective_from_date: '2026-12-01',
      effective_to_date: null,
      record_status: 'active',
    },
  ])
  const { client } = mount(<CostResourceDetailPage resourceId={501} />)
  const cell = await screen.findByRole('cell', { name: '#404' })
  await waitFor(() => expect(client.isFetching()).toBe(0))
  expect(get).toHaveBeenCalledWith('/api/channel/404/cost-policy')
  expect(cell).toBeVisible()
  expect(within(cell).queryByRole('link')).not.toBeInTheDocument()
  expect(screen.getByLabelText('Name')).toHaveValue(resource.name)
})

it.each([
  ['resources', 0],
  ['resources', 1],
  ['periods', 0],
  ['periods', 1],
  ['binding', 0],
  ['binding', 1],
] as const)(
  'hides pagination in %s when the result count is %i',
  async (surface, total) => {
    mockPaginatedCostData(total)
    const { client } = mountCostSurface(surface)
    if (surface === 'binding') {
      await screen.findByRole('combobox', { name: 'Paid resource' })
    } else {
      await screen.findByRole('columnheader', {
        name:
          surface === 'resources' ? 'Monthly cost (USD)' : 'Period cost (USD)',
      })
    }
    await waitFor(() => expect(client.isFetching()).toBe(0))
    expect(
      screen.queryByRole('button', { name: 'Previous' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Next' })
    ).not.toBeInTheDocument()
  }
)

it.each(['resources', 'periods', 'binding'] as const)(
  'keeps next and previous pages working in %s for multiple pages',
  async (surface) => {
    const get = mockPaginatedCostData(51)
    const { client } = mountCostSurface(surface)
    if (surface === 'binding') {
      await screen.findByRole('combobox', { name: 'Paid resource' })
    } else {
      await screen.findByRole('columnheader', {
        name:
          surface === 'resources' ? 'Monthly cost (USD)' : 'Period cost (USD)',
      })
    }
    await waitFor(() => expect(client.isFetching()).toBe(0))
    expect(screen.getByRole('button', { name: 'Previous' })).toBeDisabled()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Next' }))
    await waitFor(() => expect(client.isFetching()).toBe(0))
    if (surface === 'binding') {
      await user.click(screen.getByRole('combobox', { name: 'Paid resource' }))
      expect(
        await screen.findByRole('option', { name: 'Second resource #502' })
      ).toBeVisible()
      await user.keyboard('{Escape}')
    } else if (surface === 'resources') {
      expect(await screen.findByText('Second resource #502')).toBeVisible()
    } else {
      expect(await screen.findByRole('cell', { name: '$1200.5' })).toBeVisible()
    }
    expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Previous' }))
    await waitFor(() => expect(client.isFetching()).toBe(0))
    expect(screen.getByRole('button', { name: 'Previous' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Next' })).toBeEnabled()
    const endpoint =
      surface === 'periods'
        ? '/api/channel-cost-resources/501/periods'
        : '/api/channel-cost-resources'
    expect(get).toHaveBeenCalledWith(endpoint, {
      params: { page: 2, page_size: 50 },
    })
  }
)

it('translates the selected cost mode in Chinese and keeps only the binding fee notice', async () => {
  const i18n = createInstance()
  await i18n.init({
    lng: 'zh',
    fallbackLng: 'en',
    resources: { en, zh },
    keySeparator: false,
    interpolation: { escapeValue: false },
  })
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
    },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        channel_id: 45,
        channel_name: 'DeepSeek official',
        revision: '0',
        cost_mode: 'metered',
        subscription_resource_id: null,
        policy_source: 'default',
        can_manage: true,
        history: [],
      },
    },
  })
  mount(
    <I18nextProvider i18n={i18n}>
      <ChannelCostPage channelId={45} />
    </I18nextProvider>
  )
  expect(
    await screen.findByRole('combobox', { name: i18n.t('Cost mode') })
  ).toHaveTextContent(i18n.t('Metered'))
  expect(
    screen.queryByText(
      i18n.t(
        'Dates use Shanghai time. Changing a binding does not cancel subscription fees.'
      )
    )
  ).not.toBeInTheDocument()
  expect(
    screen.getByText(
      i18n.t('Changing a binding does not cancel subscription fees.')
    )
  ).toBeVisible()
})

it('revises one period in place and refreshes the list to its latest dates and amount', async () => {
  let currentPeriod = period
  let resourceRevision = '3'
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel-cost-resources/501') {
      return {
        data: {
          success: true,
          data: {
            resource: { ...resource, revision: resourceRevision },
            bindings: [],
          },
        },
      }
    }
    if (url === '/api/channel-cost-resources/501/periods') {
      return {
        data: {
          success: true,
          data: {
            items: [currentPeriod],
            total: 1,
            page: 1,
            page_size: 50,
            resource_revision: resourceRevision,
          },
        },
      }
    }
    throw new Error(`Unexpected request: ${url}`)
  })
  const put = vi.spyOn(api, 'put').mockImplementation(async () => {
    currentPeriod = {
      ...period,
      period_start_date: '2026-12-02',
      period_end_date: '2027-01-02',
      amount_usd: '250',
      note: 'Invoice correction',
    }
    resourceRevision = '4'
    return {
      data: {
        success: true,
        data: { period: currentPeriod, resource_revision: resourceRevision },
      },
    }
  })
  const post = vi
    .spyOn(api, 'post')
    .mockRejectedValue(new Error('A revision must not create a period'))
  mount(<CostResourceDetailPage resourceId={501} />)
  expect(await screen.findByRole('cell', { name: '$200' })).toBeVisible()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Revise' }))
  await user.clear(screen.getByLabelText('Period cost (USD)'))
  await user.type(screen.getByLabelText('Period cost (USD)'), '250')
  await user.click(screen.getByLabelText('Period start'))
  await user.click(screen.getByRole('button', { name: /December 2nd, 2026/ }))
  await user.keyboard('{Escape}')
  await user.click(screen.getByLabelText('Period end (exclusive)'))
  await user.click(screen.getByRole('button', { name: /January 2nd, 2027/ }))
  await user.keyboard('{Escape}')
  await user.type(
    screen.getByLabelText('Revision reason'),
    'Invoice correction'
  )
  await user.click(screen.getByRole('button', { name: 'Save revision' }))
  const confirmation = await screen.findByRole('alertdialog', {
    name: 'Revise shared period',
  })
  expect(put).not.toHaveBeenCalled()
  await user.click(
    within(confirmation).getByRole('button', { name: 'Save revision' })
  )
  const latestAmount = await screen.findByRole('cell', { name: '$250' })
  const table = latestAmount.closest('table')
  if (!table) throw new Error('The revised period must remain in its table')
  const rows = within(table).getAllByRole('row')
  expect(rows).toHaveLength(2)
  expect(rows[1]).toHaveTextContent('2026-12-02')
  expect(rows[1]).toHaveTextContent('2027-01-02')
  expect(rows[1]).toHaveTextContent('Invoice correction')
  expect(
    within(table).queryByRole('cell', { name: '$200' })
  ).not.toBeInTheDocument()
  expect(within(table).queryByText('Superseded')).not.toBeInTheDocument()
  expect(within(table).getAllByRole('button', { name: 'Revise' })).toHaveLength(
    1
  )
  expect(put).toHaveBeenCalledExactlyOnceWith(
    '/api/channel-cost-resources/501/periods/9',
    {
      expected_resource_revision: '3',
      period_start_date: '2026-12-02',
      period_end_date: '2027-01-02',
      amount_usd: '250',
      payment_status: 'planned',
      note: 'Invoice correction',
    }
  )
  expect(post).not.toHaveBeenCalled()
  expect(
    screen.queryByRole('button', { name: 'Save revision' })
  ).not.toBeInTheDocument()
})

it('right-aligns subscription period amounts with their column header', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel-cost-resources/501') {
      return { data: { success: true, data: { resource, bindings: [] } } }
    }
    if (url === '/api/channel-cost-resources/501/periods') {
      return {
        data: {
          success: true,
          data: {
            items: [period, { ...period, id: 10, amount_usd: '1200.500000' }],
            total: 2,
            page: 1,
            page_size: 50,
            resource_revision: '3',
          },
        },
      }
    }
    throw new Error(`Unexpected request: ${url}`)
  })
  mount(<CostResourceDetailPage resourceId={501} />)
  const header = await screen.findByRole('columnheader', {
    name: 'Period cost (USD)',
  })
  expect(header).toHaveClass('text-right')
  const table = header.closest('table')
  if (!table) throw new Error('The period cost header must belong to a table')
  const rows = within(table).getAllByRole('row').slice(1)
  expect(rows).toHaveLength(2)
  const amounts = rows.map((row) => within(row).getAllByRole('cell')[2])
  expect(amounts.map((cell) => cell.textContent)).toEqual(['$200', '$1200.5'])
  for (const amount of amounts) {
    expect(amount).toHaveClass('text-right')
  }
})

it.each([
  ['confirmed', 'Confirmed'],
  ['void', 'Void'],
] as const)(
  'translates the planned and %s payment status while submitting the original enum',
  async (status, label) => {
    const i18n = createInstance()
    await i18n.init({
      lng: 'zh',
      fallbackLng: 'en',
      resources: { en, zh },
      keySeparator: false,
      interpolation: { escapeValue: false },
    })
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          period: { ...period, payment_status: status },
          resource_revision: '4',
        },
      },
    })
    const onSaved = vi.fn()
    mount(
      <I18nextProvider i18n={i18n}>
        <PeriodForm resourceId={501} revision='3' onSaved={onSaved} />
      </I18nextProvider>
    )
    const user = userEvent.setup()
    const payment = await screen.findByRole('combobox', {
      name: i18n.t('Payment status'),
    })
    expect(payment).toHaveTextContent('计划中')
    await user.click(payment)
    await user.click(await screen.findByRole('option', { name: i18n.t(label) }))
    expect(payment).toHaveTextContent(i18n.t(label))

    const end = new Date()
    end.setDate(end.getDate() + 30)
    const month = end.toLocaleDateString('en-US', { month: 'long' })
    await user.click(screen.getByLabelText(i18n.t('Period end (exclusive)')))
    await user.selectOptions(
      screen.getByRole('combobox', { name: /year/i }),
      String(end.getFullYear())
    )
    await user.selectOptions(
      screen.getByRole('combobox', { name: /month/i }),
      String(end.getMonth())
    )
    await user.click(
      screen.getByRole('button', {
        name: new RegExp(
          `${month} ${end.getDate()}(?:st|nd|rd|th)?, ${end.getFullYear()}`
        ),
      })
    )
    await user.clear(screen.getByLabelText(i18n.t('Period cost (USD)')))
    await user.type(screen.getByLabelText(i18n.t('Period cost (USD)')), '200')
    await user.click(screen.getByRole('button', { name: i18n.t('Add period') }))
    await waitFor(() => expect(onSaved).toHaveBeenCalledExactlyOnceWith('4'))
    expect(post).toHaveBeenCalledExactlyOnceWith(
      '/api/channel-cost-resources/501/periods',
      expect.objectContaining({ payment_status: status, amount_usd: '200' })
    )
  }
)

it('requires a resource for subscriptions while both cost modes accept no acknowledgement field', () => {
  const input = {
    cost_mode: 'metered',
    subscription_resource_id: '',
    effective_from_date: '2026-12-15',
  }
  expect(bindingFormSchema.safeParse(input).success).toBe(true)
  const missingResource = bindingFormSchema.safeParse({
    ...input,
    cost_mode: 'subscription',
  })
  expect(missingResource.success).toBe(false)
  if (!missingResource.success) {
    expect(missingResource.error.issues).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          path: ['subscription_resource_id'],
          message: 'Select a paid resource',
        }),
      ])
    )
  }
  expect(
    bindingFormSchema.safeParse({
      ...input,
      cost_mode: 'subscription',
      subscription_resource_id: '501',
    }).success
  ).toBe(true)
})

it.each(['subscription', 'metered'] as const)(
  'saves a %s binding without a pricing acknowledgement checkbox or request field',
  async (mode) => {
    mockPaginatedCostData(1)
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: {
        success: true,
        data: {
          channel_id: 45,
          channel_name: 'OpenAI subscription',
          revision: '4',
          cost_mode: mode,
          subscription_resource_id: mode === 'subscription' ? 501 : null,
          policy_source: 'explicit',
          can_manage: true,
          history: [],
        },
      },
    })
    const { client } = mountCostSurface('binding')
    const listKey = channelsQueryKeys.list({
      keyword: 'subscription',
      p: 2,
      tag_mode: true,
    })
    client.setQueryData(listKey, { success: true, data: { items: [] } })
    expect(client.getQueryState(listKey)?.isInvalidated).toBe(false)
    const user = userEvent.setup()
    const resourceSelect = await screen.findByRole('combobox', {
      name: 'Paid resource',
    })
    if (mode === 'subscription') {
      await user.click(resourceSelect)
      await user.click(
        await screen.findByRole('option', { name: 'Shared OpenAI #501' })
      )
      expect(
        screen.getByText(
          'Subscription costs are allocated by recorded daily quota.'
        )
      ).toBeVisible()
    } else {
      await user.click(screen.getByRole('combobox', { name: 'Cost mode' }))
      await user.click(await screen.findByRole('option', { name: 'Metered' }))
      expect(
        screen.queryByRole('combobox', { name: 'Paid resource' })
      ).not.toBeInTheDocument()
    }
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    const effectiveDate = screen.getByLabelText('Effective from').textContent
    const save = screen.getByRole('button', { name: 'Save binding' })
    await waitFor(() => expect(save).toBeEnabled())
    await user.click(save)
    await waitFor(() =>
      expect(put).toHaveBeenCalledExactlyOnceWith(
        '/api/channel/45/cost-policy',
        {
          cost_mode: mode,
          subscription_resource_id: mode === 'subscription' ? 501 : null,
          expected_channel_revision: '3',
          expected_resource_revision: mode === 'subscription' ? '3' : undefined,
          effective_from_date: effectiveDate,
        }
      )
    )
    await waitFor(() =>
      expect(client.getQueryState(listKey)?.isInvalidated).toBe(true)
    )
  }
)

it('invalidates channel lists when a binding save may have succeeded before the connection failed', async () => {
  mockPaginatedCostData(1)
  const put = vi
    .spyOn(api, 'put')
    .mockRejectedValue(new Error('Connection lost after saving the binding'))
  const { client } = mountCostSurface('binding')
  const listKey = channelsQueryKeys.list({ p: 1 })
  client.setQueryData(listKey, { success: true, data: { items: [] } })
  expect(client.getQueryState(listKey)?.isInvalidated).toBe(false)
  await screen.findByRole('combobox', { name: 'Paid resource' })
  const user = userEvent.setup()
  await user.click(screen.getByRole('combobox', { name: 'Cost mode' }))
  await user.click(await screen.findByRole('option', { name: 'Metered' }))
  await user.click(screen.getByRole('button', { name: 'Save binding' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
  await waitFor(() =>
    expect(client.getQueryState(listKey)?.isInvalidated).toBe(true)
  )
})

it('validates actual period boundaries and USD precision before submitting', () => {
  const input = {
    period_start_date: '2026-12-15',
    period_end_date: '2027-01-15',
    amount_usd: '200.000001',
    payment_status: 'confirmed',
    note: '',
  }
  expect(periodFormSchema.safeParse(input).success).toBe(true)
  expect(
    periodFormSchema.safeParse({ ...input, period_end_date: '2026-12-15' })
      .success
  ).toBe(false)
  expect(
    periodFormSchema.safeParse({ ...input, period_start_date: '2026-02-30' })
      .success
  ).toBe(false)
  expect(
    periodFormSchema.safeParse({ ...input, amount_usd: '200.0000001' }).success
  ).toBe(false)
})

it('creates one resource with its renewal rule and does not create a channel binding or a paid period', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: resource } })
  const onCreated = vi.fn()
  mount(<ResourceForm onCreated={onCreated} />)
  const user = userEvent.setup()
  await user.type(await screen.findByLabelText('Name'), 'Shared OpenAI')
  expect(screen.queryByLabelText('Renewal rule')).not.toBeInTheDocument()
  expect(screen.queryByLabelText('Days per period')).not.toBeInTheDocument()
  expect(screen.getByLabelText('Renewal anchor date')).toBeVisible()
  expect(
    screen.getByRole('switch', { name: 'Plan automatic renewal' })
  ).toBeEnabled()
  await user.type(screen.getByLabelText('Provider'), 'openai')
  await user.type(screen.getByLabelText('Resource identity'), 'account-1')
  await user.clear(screen.getByLabelText('Monthly cost (USD)'))
  await user.type(screen.getByLabelText('Monthly cost (USD)'), '200')
  await user.click(screen.getByRole('button', { name: 'Create resource' }))
  await waitFor(() => expect(onCreated).toHaveBeenCalledWith(resource))
  expect(post).toHaveBeenCalledTimes(1)
  expect(post).toHaveBeenCalledWith(
    '/api/channel-cost-resources',
    expect.objectContaining({
      name: 'Shared OpenAI',
      identity_key: 'account-1',
      initial_policy: expect.objectContaining({
        monthly_amount_usd: '200',
        recurrence_kind: 'calendar_month',
        auto_renew_planned: false,
      }),
    })
  )
})

it.each(['manual', 'fixed_days'] as const)(
  'saves an existing %s resource as a calendar-month renewal',
  async (recurrenceKind) => {
    const existing = {
      ...resource,
      recurrence_kind: recurrenceKind,
      recurrence_days: 45,
      auto_renew_planned: true,
    }
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: {
        success: true,
        data: { ...existing, recurrence_kind: 'calendar_month' },
      },
    })
    const onSaved = vi.fn()
    mount(<ResourceForm resource={existing} onCreated={onSaved} />)
    expect(await screen.findByLabelText('Monthly cost (USD)')).toHaveValue(
      '200'
    )
    expect(
      screen.getByRole('switch', { name: 'Plan automatic renewal' })
    ).toBeEnabled()
    await userEvent
      .setup()
      .click(screen.getByRole('button', { name: 'Save renewal rule' }))
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1))
    expect(put).toHaveBeenCalledExactlyOnceWith(
      '/api/channel-cost-resources/501/policy',
      {
        monthly_amount_usd: '200.000000',
        recurrence_kind: 'calendar_month',
        anchor_date: '2026-12-01',
        recurrence_days: 30,
        auto_renew_planned: true,
        expected_resource_revision: '3',
      }
    )
  }
)

it('validates stable resource identity and bounded monthly amounts', () => {
  const input = { ...resource, auto_renew_planned: true }
  expect(resourceCreateFormSchema.safeParse(input).success).toBe(true)
  expect(
    resourceCreateFormSchema.safeParse({ ...input, identity_key: '' }).success
  ).toBe(false)
  expect(
    resourceCreateFormSchema.safeParse({
      ...input,
      monthly_amount_usd: '1000001',
    }).success
  ).toBe(false)
})

it.each(['UTC', 'America/Los_Angeles', 'Asia/Shanghai'])(
  'uses Shanghai day boundaries when the browser timezone is %s',
  (timezone) => {
    vi.stubEnv('TZ', timezone)
    const range = resolveEnterpriseUsageRange(
      {},
      new Date('2026-12-06T17:30:00Z')
    )
    expect(range.from).toBe(Date.parse('2026-12-06T16:00:00Z') / 1000)
    expect(range.to).toBe(Date.parse('2026-12-07T16:00:00Z') / 1000)
    expect(range.customFromDate).toBe('2026-12-07')
    expect(getCustomRangeState('2026-12-07', '2026-12-07')).toMatchObject({
      from: range.from,
      to: range.to,
      isValid: true,
    })
  }
)

it('selects a subscription end date in the next calendar year', async () => {
  const year = new Date().getFullYear()
  const onChange = vi.fn()
  render(<CostDateInput value={`${year}-12-15`} onChange={onChange} />)
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: `${year}-12-15` }))
  await user.selectOptions(
    screen.getByRole('combobox', { name: /year/i }),
    String(year + 1)
  )
  await user.selectOptions(
    screen.getByRole('combobox', { name: /month/i }),
    '0'
  )
  await user.click(
    screen.getByRole('button', { name: new RegExp(`January 15.*${year + 1}`) })
  )
  expect(onChange).toHaveBeenCalledWith(`${year + 1}-01-15`)
})

it('keeps the existing date picker restricted to the current year unless future dates are enabled', async () => {
  const today = new Date()
  render(
    <>
      <label htmlFor='legacy-date'>Legacy date</label>
      <DatePicker id='legacy-date' selected={today} onSelect={vi.fn()} />
    </>
  )
  await userEvent
    .setup()
    .click(screen.getByRole('button', { name: 'Legacy date' }))
  expect(
    screen.queryByRole('option', { name: String(today.getFullYear() + 1) })
  ).not.toBeInTheDocument()
})
