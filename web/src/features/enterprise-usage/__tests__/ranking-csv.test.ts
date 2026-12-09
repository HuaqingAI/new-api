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
import { createInstance } from 'i18next'
import { afterEach, beforeEach, expect, it } from 'vitest'

import { toIntlLocale } from '@/i18n/languages'
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { formatUSDCost } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { formatBudgetConsumedQuota } from '../lib/budget-consumed-quota'
import { buildDepartmentRankingCSV } from '../lib/department-ranking-csv'
import type {
  CostCalculation,
  CostCoverage,
  DepartmentUsageRankingRow,
} from '../types'

const originalConfig = useSystemConfigStore.getState().config

beforeEach(() => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG },
  })
})

afterEach(() => {
  useSystemConfigStore.getState().setConfig(originalConfig)
  localStorage.clear()
})

function row(
  overrides: Partial<DepartmentUsageRankingRow> = {}
): DepartmentUsageRankingRow {
  return {
    dept_id: 1,
    dept_name: 'Company',
    parent_id: null,
    has_children: false,
    status: 1,
    request_count: 1234,
    prompt_tokens: 5678,
    completion_tokens: 90,
    quota: 750000,
    user_count: 12,
    budget_consumed_quota: '500000',
    cost_usd: '12.345678',
    known_cost_usd: '12.345678',
    cost_status: 'estimated',
    path: ['Company'],
    depth: 0,
    expanded: false,
    branchStatus: 'idle',
    ...overrides,
  }
}

function coverage(overrides: Partial<CostCoverage> = {}): CostCoverage {
  return {
    state: 'ready',
    fact_version: 'hourly-facts-funding-v2',
    requested_from: 100,
    requested_to: 200,
    target_through: 200,
    required_hours: 1,
    ready_hours: 1,
    pending_hours: 0,
    building_hours: 0,
    dirty_hours: 0,
    skipped_hours: 0,
    failed_hours: 0,
    continuous_ready_through: 200,
    coverage_revision: '1',
    readiness_token: 'ready',
    scheduler_state: 'running',
    has_skipped: false,
    retry_after_seconds: null,
    reason_codes: [],
    updated_at: 200,
    cost_revision: '1',
    ...overrides,
  }
}

async function translator(language = 'en') {
  const instance = createInstance()
  await instance.init({
    lng: language,
    fallbackLng: 'en',
    resources: { en, zh },
    keySeparator: false,
    interpolation: { escapeValue: false },
  })
  return instance.t
}

it('exports the eight visible ranking columns in order with displayed numbers and two-decimal USD cost', async () => {
  const csv = buildDepartmentRankingCSV([row()], {
    t: await translator(),
    locale: 'en-US',
  })

  expect(csv).toBe(
    '"Department","Requests","Prompt Tokens","Completion Tokens","Quota","Budget consumed quota","Usage cost","Active Usage Users"\r\n' +
      '"Company","1,234","5,678","90","$1.5","$1","$12.35","12"\r\n'
  )
  expect(csv.startsWith('\uFEFF')).toBe(false)
})

it('keeps every provided hierarchy row in order and escapes commas, quotes and line breaks in full department paths', async () => {
  const csv = buildDepartmentRankingCSV(
    [
      row(),
      row({
        dept_id: 2,
        dept_name: 'Team, "A"\nNorth',
        parent_id: 1,
        depth: 1,
        path: ['Company', 'Team, "A"\nNorth'],
      }),
    ],
    { t: await translator(), locale: 'en-US' }
  )

  expect(csv).toContain('"Company","1,234"')
  expect(csv).toContain('"Company / Team, ""A""\nNorth","1,234"')
  expect(csv.indexOf('"Company","1,234"')).toBeLessThan(
    csv.indexOf('"Company / Team')
  )
})

it('exports zero usage and zero cost as displayed values and keeps an empty export header-only', async () => {
  const options = { t: await translator(), locale: 'en-US' }
  const csv = buildDepartmentRankingCSV(
    [
      row({
        path: [],
        request_count: 0,
        prompt_tokens: 0,
        completion_tokens: 0,
        quota: 0,
        budget_consumed_quota: '0',
        user_count: 0,
        cost_usd: '0.000000',
      }),
    ],
    options
  )

  expect(csv).toContain('"Company","0","0","0","$0","$0","$0.00","0"\r\n')
  expect(buildDepartmentRankingCSV([], options)).toBe(
    csv.slice(0, csv.indexOf('\r\n') + 2)
  )
})

it.each([
  { name: 'missing cost', item: { cost_status: undefined }, expected: '—' },
  { name: 'invalid amount', item: { cost_usd: 'invalid' }, expected: '—' },
  {
    name: 'partial cost',
    item: { cost_usd: null, cost_status: 'partial' as const },
    expected: '— Incomplete',
  },
  {
    name: 'unavailable cost',
    item: { cost_usd: null, cost_status: 'unavailable' as const },
    expected: '— Incomplete',
  },
  {
    name: 'preparing facts',
    readiness: coverage({ state: 'building' }),
    expected: 'Preparing cost data',
  },
  {
    name: 'missing known cost',
    item: { known_cost_usd: null },
    readiness: coverage(),
    expected: 'Preparing cost data',
  },
  {
    name: 'skipped facts',
    readiness: coverage({ state: 'partial', skipped_hours: 1 }),
    expected: 'Cost data unavailable',
  },
  {
    name: 'failed calculation',
    readiness: coverage({ state: 'building' }),
    calculation: {
      state: 'failed',
      retryable: true,
      reason_codes: [],
    } as CostCalculation,
    expected: 'Cost calculation failed',
  },
])(
  'exports $name with the same visible state instead of a fabricated zero',
  async (testCase) => {
    const csv = buildDepartmentRankingCSV([row(testCase.item)], {
      t: await translator(),
      locale: 'en-US',
      coverage: testCase.readiness,
      calculation: testCase.calculation,
    })

    expect(csv).toContain(`,"${testCase.expected}","12"\r\n`)
  }
)

it('translates the header and incomplete cost marker with the current translator', async () => {
  const csv = buildDepartmentRankingCSV(
    [row({ cost_usd: null, cost_status: 'partial' })],
    {
      t: await translator('zh'),
      locale: 'zh-CN',
    }
  )

  expect(csv).toContain(
    '"部门","请求数","输入 Tokens","输出 Tokens","额度","预算消耗额度","成本","活跃用量用户"\r\n'
  )
  expect(csv).toContain(',"— 不完整","12"\r\n')
})

it.each(['en', 'zhCN', 'zhTW', 'fr', 'ru', 'ja', 'vi', 'invalid'])(
  'uses the page number and USD formatting for the normalized %s locale',
  async (language) => {
    const locale = toIntlLocale(language)
    const csv = buildDepartmentRankingCSV([row()], {
      t: await translator(),
      locale,
    })

    expect(csv).toContain(
      `"${formatNumber(1234, locale)}","${formatNumber(5678, locale)}"`
    )
    expect(csv).toContain(`,"${formatUSDCost('12.345678', locale)}","12"\r\n`)
    expect(csv).toContain(
      `,"${formatBudgetConsumedQuota('500000', { locale })}",`
    )
  }
)

it.each(['en', 'zhCN', 'zhTW', 'fr', 'ru', 'ja', 'vi', 'invalid'])(
  'preserves fractional currency digits above the safe integer range for %s',
  (language) => {
    const locale = toIntlLocale(language)
    const expected = new Intl.NumberFormat(locale, {
      style: 'currency',
      currency: 'USD',
      currencyDisplay: 'narrowSymbol',
      minimumFractionDigits: 0,
      maximumFractionDigits: 2,
    }).format('1000000000000000000.01' as unknown as number)
    expect(
      formatBudgetConsumedQuota('500000000000000000005000', { locale })
    ).toBe(expected)
  }
)

it.each([
  { quota: null, expected: '—' },
  { quota: undefined, expected: '—' },
  { quota: 'invalid', expected: '—' },
  { quota: '-1', expected: '—' },
  { quota: '1.5', expected: '—' },
  { quota: '9007199254740993', expected: '$18,014,398,509.48' },
  {
    quota: '500000000000000000005000',
    expected: '$1,000,000,000,000,000,000.01',
  },
  { quota: '0', expected: '$0' },
  { quota: '500000', expected: '$1' },
])(
  'exports budget consumed quota $quota without inventing or rounding amounts',
  async ({ quota, expected }) => {
    const csv = buildDepartmentRankingCSV(
      [row({ budget_consumed_quota: quota })],
      {
        t: await translator(),
        locale: 'en-US',
      }
    )
    expect(csv).toContain(`,"$1.5","${expected}","$12.35",`)
  }
)

it('keeps known budget consumption when a financial configuration makes cost partial', async () => {
  const csv = buildDepartmentRankingCSV(
    [
      row({
        budget_consumed_quota: '500000',
        cost_usd: null,
        cost_status: 'partial',
      }),
    ],
    { t: await translator(), locale: 'en-US', coverage: coverage() }
  )
  expect(csv).toContain(',"$1.5","$1","— Incomplete",')
})

it.each([
  { type: 'USD' as const, expected: '$1,000,000,000,000,000,000.01' },
  { type: 'CNY' as const, expected: '¥7,000,000,000,000,000,000.07' },
  { type: 'CUSTOM' as const, expected: '€ 900,000,000,000,000,000.01' },
  { type: 'TOKENS' as const, expected: '500000000000000000005k' },
])(
  'formats exact large budget consumption in configured $type units',
  ({ type, expected }) => {
    useSystemConfigStore.getState().setConfig({
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: type,
        usdExchangeRate: 7,
        customCurrencySymbol: '€',
        customCurrencyExchangeRate: 0.9,
      },
    })
    expect(
      formatBudgetConsumedQuota('500000000000000000005000', { locale: 'en-US' })
    ).toBe(expected)
  }
)

it('preserves the existing minimum display amount with a very large quota conversion unit', () => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaPerUnit: 1e30 },
  })
  expect(
    formatBudgetConsumedQuota('10000000000000000', { locale: 'en-US' })
  ).toBe('$0.0001')
})

it.each([
  { coverage: coverage({ state: 'building' }) },
  {
    calculation: {
      state: 'failed',
      retryable: true,
      reason_codes: [],
    } as CostCalculation,
  },
])(
  'does not export stale budget consumption while facts or calculation are unavailable',
  async (state) => {
    const csv = buildDepartmentRankingCSV([row()], {
      t: await translator(),
      locale: 'en-US',
      ...state,
    })
    expect(csv).toContain(',"$1.5","—",')
  }
)
