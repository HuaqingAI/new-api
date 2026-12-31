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
import type { TFunction } from 'i18next'

import { toCsvLine } from '@/features/usage-logs/lib/export'
import { formatUSDCost } from '@/lib/currency'
import { formatNumber, formatQuota } from '@/lib/format'

import type { CostCalculation, CostCoverage, UsageCostAmounts } from '../types'
import { formatBudgetConsumedQuota } from './budget-consumed-quota'

/** The downloader adds the UTF-8 BOM; every returned CSV line ends in CRLF. */
export function buildDepartmentRankingCSV(
  rows: (UsageCostAmounts & {
    dept_name: string
    request_count: number
    prompt_tokens: number
    completion_tokens: number
    quota: number
    user_count: number
    path?: string[]
  })[],
  options: {
    t: TFunction
    locale?: Intl.LocalesArgument
    coverage?: CostCoverage | null
    calculation?: CostCalculation | null
  }
): string {
  const lines = [
    toCsvLine([
      options.t('Department'),
      options.t('Requests'),
      options.t('Prompt Tokens'),
      options.t('Completion Tokens'),
      options.t('Quota'),
      options.t('Budget consumed quota'),
      options.t('Usage cost'),
      options.t('Active Usage Users'),
    ]),
  ]
  for (const row of rows) {
    let cost = '—'
    if (
      options.coverage &&
      (options.coverage.state !== 'ready' || row.known_cost_usd === null)
    ) {
      cost = options.t('Preparing cost data')
      if (options.coverage.skipped_hours > 0) {
        cost = options.t('Cost data unavailable')
      }
      if (options.calculation?.state === 'failed') {
        cost = options.t('Cost calculation failed')
      }
    } else if (
      row.cost_status === 'partial' ||
      row.cost_status === 'unavailable'
    ) {
      cost = `— ${options.t('Incomplete cost')}`
    } else if (row.cost_status) {
      cost = formatUSDCost(row.cost_usd, options.locale)
    }
    lines.push(
      toCsvLine([
        row.path?.length ? row.path.join(' / ') : row.dept_name,
        formatNumber(row.request_count, options.locale),
        formatNumber(row.prompt_tokens, options.locale),
        formatNumber(row.completion_tokens, options.locale),
        formatQuota(row.quota),
        formatBudgetConsumedQuota(row.budget_consumed_quota, options),
        cost,
        formatNumber(row.user_count, options.locale),
      ])
    )
  }
  return lines.join('')
}
