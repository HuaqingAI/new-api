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
import i18next, { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, expect, it, vi } from 'vitest'

import { toIntlLocale } from '@/i18n/languages'
import en from '@/i18n/locales/en.json'
import fr from '@/i18n/locales/fr.json'
import zhTW from '@/i18n/locales/zh-TW.json'
import zhCN from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { formatUSDCost } from '@/lib/currency'

import { DepartmentUsageRankingTreeTable } from '../components/DepartmentUsageRankingTreeTable'
import { BudgetConsumedQuotaCell } from '../components/usage-cost-cell'
import { useDepartmentUsageRanking } from '../hooks/use-department-usage-ranking'
import type {
  DepartmentUsageRankingItem,
  DepartmentUsageRankingResponse,
  DepartmentUsageRankingRow,
  DepartmentUsageRankingState,
} from '../types'

const clients: QueryClient[] = []

it('updates budget consumption formatting when the interface language changes', async () => {
  const instance = createInstance()
  await instance.init({
    lng: 'en',
    fallbackLng: 'en',
    resources: { en, fr },
    keySeparator: false,
    interpolation: { escapeValue: false },
  })
  const view = render(
    <I18nextProvider i18n={instance}>
      <BudgetConsumedQuotaCell item={{ budget_consumed_quota: '750000' }} />
    </I18nextProvider>
  )
  expect(view.container).toHaveTextContent('$1.5')
  await act(async () => {
    await instance.changeLanguage('fr')
  })
  expect(view.container.textContent).toMatch(/^1,5\s\$$/)
})

it.each(['en', 'zhCN', 'zhTW', 'fr', 'ru', 'ja', 'vi', 'invalid'])(
  'formats actual costs in USD for %s without converting missing values into zero',
  (language) => {
    const locale = toIntlLocale(language)
    expect(formatUSDCost('1234.560000', locale)).toMatch(
      /1[\s\u00a0\u202f,.]?234/
    )
    expect(formatUSDCost('0.000000', locale)).toMatch(/0[.,]00/)
    expect(formatUSDCost('0.000001', locale, 6)).toMatch(/0[.,]000001/)
    expect(formatUSDCost(null, locale)).toBe('—')
    expect(formatUSDCost('invalid', locale)).toBe('—')
  }
)

it.each([
  ['en', 'Incomplete'],
  ['zhCN', '不完整'],
  ['zhTW', '不完整'],
])(
  'shows incomplete cost data in %s without implying that calculation is running',
  async (language, label) => {
    const instance = createInstance()
    await instance.init({
      lng: language,
      fallbackLng: 'en',
      resources: { en, zhCN, zhTW },
      keySeparator: false,
      interpolation: { escapeValue: false },
    })
    render(
      <I18nextProvider i18n={instance}>
        <DepartmentUsageRankingTreeTable
          ranking={state({
            rows: [
              row({ cost_usd: '0.000000', cost_status: 'calculated' }),
              row({
                dept_id: 2,
                dept_name: 'Department 2',
                cost_usd: null,
                known_cost_usd: '1.000000',
                cost_status: 'partial',
              }),
              row({
                dept_id: 3,
                dept_name: 'Department 3',
                cost_usd: null,
                cost_status: 'unavailable',
              }),
              row({
                dept_id: 4,
                dept_name: 'Department 4',
                cost_usd: '1.000000',
                cost_status: 'estimated',
              }),
            ],
          })}
          onSelectDepartment={vi.fn()}
        />
      </I18nextProvider>
    )
    const rows = screen.getAllByRole('row')
    expect(within(rows[1]).getAllByRole('cell')[6]).toHaveTextContent('$0.00')
    expect(within(rows[2]).getAllByRole('cell')[6]).toHaveTextContent('—')
    expect(within(rows[2]).getAllByRole('cell')[6]).not.toHaveTextContent(
      '$0.00'
    )
    expect(within(rows[2]).getAllByRole('cell')[6]).toHaveTextContent(label)
    expect(within(rows[3]).getAllByRole('cell')[6]).toHaveTextContent('—')
    expect(within(rows[3]).getAllByRole('cell')[6]).toHaveTextContent(label)
    expect(within(rows[4]).getAllByRole('cell')[6]).toHaveTextContent(
      /^(?:US)?\$1\.00$/
    )
    expect(
      screen.queryByText('未完成', { exact: true })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText('Incomplete cost', { exact: true })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText('Estimate', { exact: true })
    ).not.toBeInTheDocument()
  }
)

it('keeps estimated costs and their popover reasons without an estimate label in the table', async () => {
  render(
    <DepartmentUsageRankingTreeTable
      ranking={state({
        rows: [
          row({
            cost_usd: '1.000000',
            cost_status: 'estimated',
            cost_reason_codes: ['OPEN_DAY'],
          }),
          row({
            dept_id: 2,
            dept_name: 'Department 2',
            cost_usd: '2.000000',
            cost_status: 'estimated',
            cost_reason_codes: ['PLANNED_SUBSCRIPTION_PERIOD'],
          }),
        ],
      })}
      onSelectDepartment={vi.fn()}
    />
  )
  expect(
    screen.queryByText('Estimate', { exact: true })
  ).not.toBeInTheDocument()
  const headers = screen.getAllByRole('columnheader')
  const header = headers[6]
  expect(header).toHaveTextContent(/^Usage cost$/)
  expect(headers[4]).toHaveTextContent('Quota ↓')
  expect(headers[5]).toHaveTextContent('Budget consumed quota')
  expect(headers[7]).toHaveTextContent('Active Usage Users')
  const rows = screen.getAllByRole('row').slice(1)
  expect(rows).toHaveLength(2)
  expect(
    rows.map((element) => within(element).getAllByRole('cell')[6].textContent)
  ).toEqual(['$1.00', '$2.00'])
  const user = userEvent.setup()
  await user.click(
    within(rows[0]).getByRole('button', { name: 'Usage cost details' })
  )
  const popover = await screen.findByRole('dialog')
  expect(within(popover).getByText('Estimated cost')).toBeVisible()
  expect(
    within(popover).getByText('Current-day costs are estimates.')
  ).toBeVisible()
  expect(
    within(popover).getByText(
      'Subscription fees are shared by daily resource usage. Costs follow the department that granted enterprise quota; public-pool quota follows the requesting department.'
    )
  ).toBeVisible()
  expect(
    within(popover).getByText(
      'Department costs exclude wallet, personal-subscription and unknown-source usage. Quota still follows department membership.'
    )
  ).toBeVisible()
})

it('shows zero budget consumption and keeps unknown amounts distinct while cost is partial', () => {
  render(
    <DepartmentUsageRankingTreeTable
      ranking={state({
        rows: [
          row({ budget_consumed_quota: '0' }),
          row({
            dept_id: 2,
            dept_name: 'Unknown budget',
            budget_consumed_quota: null,
          }),
          row({
            dept_id: 3,
            dept_name: 'Known budget',
            budget_consumed_quota: '500000',
            cost_status: 'partial',
            cost_usd: null,
          }),
        ],
      })}
      onSelectDepartment={vi.fn()}
    />
  )
  expect(
    screen
      .getAllByRole('row')
      .slice(1)
      .map((element) => within(element).getAllByRole('cell')[5].textContent)
  ).toEqual(['$0', '—', '$1'])
})

function department(
  deptId: number,
  parentId: number | null,
  hasChildren = false
): DepartmentUsageRankingItem {
  return {
    dept_id: deptId,
    dept_name: `Department ${deptId}`,
    parent_id: parentId,
    has_children: hasChildren,
    status: 1,
    request_count: 123456,
    prompt_tokens: 250000,
    completion_tokens: 125000,
    quota: 500000,
    user_count: 8,
  }
}

function row(
  overrides: Partial<DepartmentUsageRankingRow> = {}
): DepartmentUsageRankingRow {
  return {
    ...department(1, null, true),
    depth: 0,
    path: ['Department 1'],
    expanded: false,
    branchStatus: 'idle',
    ...overrides,
  }
}

function state(
  overrides: Partial<DepartmentUsageRankingState> = {}
): DepartmentUsageRankingState {
  return {
    rows: [row()],
    isLoading: false,
    error: null,
    notice: null,
    bulkStatus: 'idle',
    progress: { completed: 0, running: 0, failed: 0 },
    canExpandAll: true,
    canCollapseAll: false,
    toggle: vi.fn(),
    expandAll: vi.fn(),
    collapseAll: vi.fn(),
    retry: vi.fn(),
    refresh: vi.fn().mockResolvedValue(undefined),
    getExportRows: vi.fn().mockResolvedValue([row()]),
    ...overrides,
  }
}

function Fixture(props: {
  onSelect: (id: number | null) => void
  includeCost?: boolean
}) {
  const ranking = useDepartmentUsageRanking({
    from: 100,
    to: 200,
    includeCost: props.includeCost,
  })
  return (
    <DepartmentUsageRankingTreeTable
      ranking={ranking}
      onSelectDepartment={props.onSelect}
    />
  )
}

afterEach(() => {
  for (const client of clients) client.clear()
  clients.length = 0
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

it('exports collapsed descendants from the displayed ranking and disables duplicate downloads while loading', async () => {
  const parent = row({ cost_usd: '1.250000', cost_status: 'estimated' })
  const child = row({
    dept_id: 2,
    parent_id: 1,
    dept_name: 'Child',
    path: ['Department 1', 'Child'],
    depth: 1,
    has_children: false,
    cost_usd: '0.250000',
    cost_status: 'estimated',
  })
  let resolve!: (rows: DepartmentUsageRankingRow[]) => void
  const ranking = state({
    rows: [parent],
    getExportRows: vi.fn(
      () =>
        new Promise<DepartmentUsageRankingRow[]>((accept) => {
          resolve = accept
        })
    ),
  })
  const createObjectURL = vi.fn((_blob: Blob) => 'blob:department-ranking')
  const revokeObjectURL = vi.fn()
  vi.stubGlobal(
    'URL',
    class extends URL {
      static createObjectURL = createObjectURL
      static revokeObjectURL = revokeObjectURL
    }
  )
  const names: string[] = []
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
    this: HTMLAnchorElement
  ) {
    names.push(this.download)
  })
  render(
    <DepartmentUsageRankingTreeTable
      ranking={ranking}
      onSelectDepartment={vi.fn()}
    />
  )
  const button = screen.getByRole('button', { name: 'Export CSV' })
  await userEvent.setup().click(button)
  expect(button).toBeDisabled()
  expect(button).toHaveAttribute('aria-busy', 'true')
  await act(async () => resolve([parent, child]))
  await waitFor(() => expect(createObjectURL).toHaveBeenCalledOnce())
  const blob = createObjectURL.mock.calls[0][0] as Blob
  const csv = await new Promise<string>((accept, reject) => {
    const reader = new FileReader()
    reader.addEventListener('load', () => accept(String(reader.result)), {
      once: true,
    })
    reader.addEventListener('error', reject, { once: true })
    reader.readAsText(blob)
  })
  expect(csv).toContain('"Department 1 / Child"')
  expect(csv).toContain('"$1.25"')
  expect(csv).toContain('"$0.25"')
  expect(names[0]).toMatch(/^Department Usage Ranking-.*\.csv$/)
  expect(revokeObjectURL).toHaveBeenCalledWith('blob:department-ranking')
  expect(button).toBeEnabled()
  expect(screen.getAllByRole('row')).toHaveLength(2)
  expect(ranking.expandAll).not.toHaveBeenCalled()
})

it('shows an export failure and avoids downloading a partial ranking when a descendant fails', async () => {
  const failure = new Error('Unable to load child departments')
  const error = vi.spyOn(toast, 'error')
  const download = vi
    .spyOn(HTMLAnchorElement.prototype, 'click')
    .mockImplementation(() => {})
  render(
    <DepartmentUsageRankingTreeTable
      ranking={state({ getExportRows: vi.fn().mockRejectedValue(failure) })}
      onSelectDepartment={vi.fn()}
    />
  )
  const button = screen.getByRole('button', { name: 'Export CSV' })
  await userEvent.setup().click(button)
  await waitFor(() =>
    expect(error).toHaveBeenCalledWith('Unable to load child departments')
  )
  expect(download).not.toHaveBeenCalled()
  expect(button).toBeEnabled()
})

it('exports the current preparing state if cost coverage changes while descendants are loading', async () => {
  let resolve!: (rows: DepartmentUsageRankingRow[]) => void
  const item = row({
    cost_usd: '1.250000',
    known_cost_usd: '1.250000',
    cost_status: 'estimated',
  })
  const ranking = state({
    rows: [item],
    getExportRows: () =>
      new Promise((accept) => {
        resolve = accept
      }),
  })
  const createObjectURL = vi.fn((_blob: Blob) => 'blob:department-ranking')
  vi.stubGlobal(
    'URL',
    class extends URL {
      static createObjectURL = createObjectURL
      static revokeObjectURL = vi.fn()
    }
  )
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
  const view = render(
    <DepartmentUsageRankingTreeTable
      ranking={ranking}
      onSelectDepartment={vi.fn()}
    />
  )
  await userEvent
    .setup()
    .click(screen.getByRole('button', { name: 'Export CSV' }))
  view.rerender(
    <DepartmentUsageRankingTreeTable
      ranking={{
        ...ranking,
        costCoverage: {
          state: 'building',
          skipped_hours: 0,
        } as DepartmentUsageRankingState['costCoverage'],
      }}
      onSelectDepartment={vi.fn()}
    />
  )
  expect(screen.getAllByText('Preparing cost data').length).toBeGreaterThan(0)
  await act(async () => resolve([item]))
  const csv = await new Promise<string>((accept, reject) => {
    const reader = new FileReader()
    reader.addEventListener('load', () => accept(String(reader.result)), {
      once: true,
    })
    reader.addEventListener('error', reject, { once: true })
    reader.readAsText(createObjectURL.mock.calls[0][0])
  })
  expect(csv).toContain('"Preparing cost data"')
  expect(csv).not.toContain('"$1.25"')
})

it.each([
  { rows: [] },
  { isLoading: true },
  { error: new Error('Ranking unavailable') },
])(
  'disables ranking export when ranking data is unavailable: %o',
  (unavailable) => {
    render(
      <DepartmentUsageRankingTreeTable
        ranking={state(unavailable)}
        onSelectDepartment={vi.fn()}
      />
    )
    expect(screen.getByRole('button', { name: 'Export CSV' })).toBeDisabled()
  }
)

it('opens five levels with the keyboard, preserves server sibling order and keeps context selection separate', async () => {
  const children = new Map<number | null, DepartmentUsageRankingItem[]>([
    [null, [department(1, null, true), department(9, null)]],
    [1, [department(2, 1, true), department(8, 1)]],
    [2, [department(3, 2, true)]],
    [3, [department(4, 3, true)]],
    [4, [department(5, 4)]],
  ])
  const get = vi.spyOn(api, 'get').mockImplementation(async (_url, config) => {
    const params = config?.params as { parent_id?: number }
    const parent = params.parent_id ?? null
    const response: DepartmentUsageRankingResponse = {
      tenant_id: 0,
      parent_id: parent,
      from: 100,
      to: 200,
      metric_basis: 'subtree',
      sort_field: 'quota',
      sort_order: 'desc',
      structure_version: 'v1',
      items: children.get(parent) ?? [],
      data_through: 200,
      is_partial: false,
    }
    return { data: { success: true, message: '', data: response } }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const select = vi.fn()
  const user = userEvent.setup()
  const instance = createInstance()
  await instance.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: 'en',
    resources: { en: { translation: {} } },
    interpolation: { escapeValue: false },
  })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={client}>
        <Fixture onSelect={select} />
      </QueryClientProvider>
    </I18nextProvider>
  )

  const first = await screen.findByRole('button', {
    name: 'Expand department Department 1',
  })
  expect(first).toHaveAttribute('aria-expanded', 'false')
  expect(
    screen.queryByText('Department 2', { exact: true })
  ).not.toBeInTheDocument()
  expect(get).toHaveBeenCalledTimes(1)
  for (let id = 1; id <= 4; id++) {
    const expand = screen.getByRole('button', {
      name: `Expand department Department ${id}`,
    })
    expand.focus()
    await user.keyboard('{Enter}')
    expect(
      await screen.findByText(`Department ${id + 1}`, { exact: true })
    ).toBeVisible()
    expect(
      screen.getByRole('button', {
        name: `Collapse department Department ${id}`,
      })
    ).toHaveAttribute('aria-expanded', 'true')
  }
  expect(
    screen.getByRole('cell', {
      name: 'Department 5 Department level 5: Department 1 / Department 2 / Department 3 / Department 4 / Department 5',
    })
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Expand department Department 5' })
  ).not.toBeInTheDocument()
  const dataRows = screen.getAllByRole('row').slice(1)
  expect(
    dataRows.map(
      (element) =>
        within(element)
          .getAllByRole('cell')[0]
          .textContent?.match(/^Department \d+/)?.[0]
    )
  ).toEqual([
    'Department 1',
    'Department 2',
    'Department 3',
    'Department 4',
    'Department 5',
    'Department 8',
    'Department 9',
  ])
  expect(screen.getAllByRole('columnheader')).toHaveLength(9)
  expect(
    screen
      .getAllByRole('columnheader')
      .slice(4, 8)
      .map((header) => header.textContent)
  ).toEqual([
    'Quota ↓',
    'Budget consumed quota',
    'Usage cost',
    'Active Usage Users',
  ])
  const leaf = screen.getByText('Department 5', { exact: true }).closest('tr')
  expect(leaf).not.toBeNull()
  await user.click(
    within(leaf as HTMLTableRowElement).getByRole('button', {
      name: 'Use as Current Context',
    })
  )
  expect(select).toHaveBeenCalledExactlyOnceWith(5)
  expect(get).toHaveBeenCalledTimes(5)

  await user.click(
    screen.getByRole('button', { name: 'Collapse department Department 1' })
  )
  expect(
    screen.queryByText('Department 5', { exact: true })
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Expand department Department 1' })
  ).toHaveFocus()
  await user.keyboard(' ')
  expect(await screen.findByText('Department 2', { exact: true })).toBeVisible()
  expect(
    screen.queryByText('Department 3', { exact: true })
  ).not.toBeInTheDocument()
})

it('keeps collapse all available while expanding and exposes completed and failed bulk results', async () => {
  const user = userEvent.setup()
  const ranking = state({
    bulkStatus: 'running',
    progress: { completed: 2, running: 1, failed: 0 },
    canCollapseAll: true,
  })
  const view = render(
    <DepartmentUsageRankingTreeTable
      ranking={ranking}
      onSelectDepartment={vi.fn()}
    />
  )
  expect(
    screen.getByRole('button', { name: 'Expand all departments' })
  ).toBeDisabled()
  const collapse = screen.getByRole('button', {
    name: 'Collapse all departments',
  })
  expect(collapse).toBeEnabled()
  expect(collapse).toHaveClass('rounded-full')
  expect(screen.getByRole('status')).toHaveTextContent(
    '2 loaded, 1 loading, 0 failed'
  )
  await user.click(collapse)
  expect(ranking.collapseAll).toHaveBeenCalledOnce()

  view.rerender(
    <DepartmentUsageRankingTreeTable
      ranking={state({ bulkStatus: 'partial' })}
      onSelectDepartment={vi.fn()}
    />
  )
  expect(screen.getByRole('status')).toHaveTextContent(
    'Some departments could not be expanded'
  )
  view.rerender(
    <DepartmentUsageRankingTreeTable
      ranking={state({ bulkStatus: 'complete', canExpandAll: false })}
      onSelectDepartment={vi.fn()}
    />
  )
  expect(screen.getByRole('status')).toHaveTextContent(
    'All departments expanded'
  )
})

it('shows distinct root loading, empty, retry and stale-result states', async () => {
  const user = userEvent.setup()
  const ranking = state({ rows: [], isLoading: true, canExpandAll: false })
  const view = render(
    <DepartmentUsageRankingTreeTable
      ranking={ranking}
      onSelectDepartment={vi.fn()}
    />
  )
  expect(screen.getByText('Loading...')).toBeVisible()
  expect(screen.queryByText('No departments yet')).not.toBeInTheDocument()
  view.rerender(
    <DepartmentUsageRankingTreeTable
      ranking={state({ rows: [] })}
      onSelectDepartment={vi.fn()}
    />
  )
  expect(screen.getByText('No departments yet')).toBeVisible()
  const failed = state({ error: new Error('Network unavailable') })
  view.rerender(
    <DepartmentUsageRankingTreeTable
      ranking={failed}
      onSelectDepartment={vi.fn()}
    />
  )
  expect(screen.getByText('Network unavailable')).toBeVisible()
  expect(
    screen.getByText('Showing previously loaded department usage.')
  ).toBeVisible()
  expect(screen.getByRole('table')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  expect(failed.refresh).toHaveBeenCalledOnce()
})

it.each([
  {
    code: 'COST_QUERY_TIMEOUT',
    key: 'Cost calculation timed out (maximum wait: {{minutes}} minutes). Select a shorter date range and try again.',
    params: { minutes: 2 },
    english:
      'Cost calculation timed out (maximum wait: 2 minutes). Select a shorter date range and try again.',
    chinese: '成本计算超时（最长等待 2 分钟）。请缩小日期范围后重试。',
  },
  {
    code: 'COST_LOG_ROW_LIMIT',
    key: 'The cost query exceeds the limit of {{limit}} consumption records. Select a shorter date range.',
    params: { limit: 1000000 },
    english:
      'The cost query exceeds the limit of 1000000 consumption records. Select a shorter date range.',
    chinese: '成本查询超过 1000000 条消费明细的上限。请缩小日期范围。',
  },
])(
  'shows the specific $code reason and retranslates its parameters without refetching',
  async (failure) => {
    const previousLanguage = i18next.language
    const previousBundles = new Map<string, unknown>()
    for (const [language, resources] of Object.entries({ en, zhCN })) {
      previousBundles.set(
        language,
        structuredClone(i18next.getResourceBundle(language, 'translation'))
      )
      i18next.removeResourceBundle(language, 'translation')
      i18next.addResourceBundle(language, 'translation', resources.translation)
    }
    await i18next.changeLanguage('en')
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: false,
        message: failure.english,
        message_key: failure.key,
        message_params: failure.params,
        code: failure.code,
      },
    })
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    clients.push(client)
    const view = render(
      <I18nextProvider i18n={i18next}>
        <QueryClientProvider client={client}>
          <Fixture onSelect={vi.fn()} includeCost />
        </QueryClientProvider>
      </I18nextProvider>
    )
    try {
      expect(await screen.findByText(failure.english)).toBeVisible()
      await act(() => i18next.changeLanguage('zhCN'))
      expect(await screen.findByText(failure.chinese)).toBeVisible()
      expect(screen.queryByText(failure.english)).not.toBeInTheDocument()
      expect(
        screen.queryByText(/\{\{(?:minutes|limit)\}\}/)
      ).not.toBeInTheDocument()
      expect(get).toHaveBeenCalledTimes(1)
    } finally {
      view.unmount()
      for (const [language, bundle] of previousBundles) {
        i18next.removeResourceBundle(language, 'translation')
        if (bundle) i18next.addResourceBundle(language, 'translation', bundle)
      }
      await i18next.changeLanguage(previousLanguage)
    }
  }
)

it('renders a failed branch across all nine columns and retries only its parent', async () => {
  const user = userEvent.setup()
  const ranking = state({
    rows: [
      row({
        expanded: true,
        branchStatus: 'error',
        branchError: 'Branch unavailable',
      }),
    ],
  })
  render(
    <DepartmentUsageRankingTreeTable
      ranking={ranking}
      onSelectDepartment={vi.fn()}
    />
  )
  const error = screen.getByText('Branch unavailable')
  expect(error.closest('td')).toHaveAttribute('colspan', '9')
  expect(error.closest('[aria-live]')).toBeNull()
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  expect(ranking.retry).toHaveBeenCalledExactlyOnceWith(1)
  expect(ranking.refresh).not.toHaveBeenCalled()
})

it('keeps more than twenty zero-usage roots visible and confines a wide table to its scroll container', () => {
  const longName =
    'A department name long enough to need truncation in the name column'
  const rows = Array.from({ length: 25 }, (_, index) =>
    row({
      dept_id: index + 1,
      dept_name: index === 0 ? longName : `Zero usage ${index + 1}`,
      path: [index === 0 ? longName : `Zero usage ${index + 1}`],
      has_children: false,
      request_count: 0,
      prompt_tokens: 0,
      completion_tokens: 0,
      quota: 0,
      user_count: 0,
    })
  )
  render(
    <DepartmentUsageRankingTreeTable
      ranking={state({ rows, canExpandAll: false })}
      onSelectDepartment={vi.fn()}
    />
  )
  expect(screen.getAllByRole('row')).toHaveLength(26)
  expect(screen.getByText(longName, { exact: true })).toBeVisible()
  const table = screen.getByRole('table')
  expect(table).toHaveClass('min-w-[1150px]')
  expect(table.parentElement).toHaveClass('overflow-x-auto')
  const firstRow = screen.getAllByRole('row')[1]
  expect(within(firstRow).getAllByRole('cell')).toHaveLength(9)
  expect(within(firstRow).getAllByRole('cell', { name: '0' })).toHaveLength(4)
})

it.each([
  ['en', '123,456'],
  ['zhCN', '123,456'],
  ['zhTW', '123,456'],
  ['fr', '123\u202f456'],
  ['ru', '123\u00a0456'],
  ['ja', '123,456'],
  ['vi', '123.456'],
  ['bad_locale!', '123,456'],
])(
  'formats usage in %s without invalid Intl locale errors',
  async (language, expected) => {
    const instance = createInstance()
    await instance.use(initReactI18next).init({
      lng: language,
      fallbackLng: 'en',
      resources: { en: { translation: {} } },
    })
    render(
      <I18nextProvider i18n={instance}>
        <DepartmentUsageRankingTreeTable
          ranking={state()}
          onSelectDepartment={vi.fn()}
        />
      </I18nextProvider>
    )
    expect(screen.getByRole('cell', { name: expected })).toBeVisible()
  }
)

it('updates number display when the interface language changes', async () => {
  const instance = createInstance()
  await instance.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: 'en',
    resources: { en: { translation: {} }, vi: { translation: {} } },
  })
  render(
    <I18nextProvider i18n={instance}>
      <DepartmentUsageRankingTreeTable
        ranking={state()}
        onSelectDepartment={vi.fn()}
      />
    </I18nextProvider>
  )
  expect(screen.getByRole('cell', { name: '123,456' })).toBeVisible()
  await act(() => instance.changeLanguage('vi'))
  expect(screen.getByRole('cell', { name: '123.456' })).toBeVisible()
})
