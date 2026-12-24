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
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { toIntlLocale } from '@/i18n/languages'
import { formatUSDCost } from '@/lib/currency'

import { formatBudgetConsumedQuota } from '../lib/budget-consumed-quota'
import type { CostCalculation, CostCoverage, UsageCostAmounts } from '../types'

export function BudgetConsumedQuotaCell(props: {
  item: UsageCostAmounts
  coverage?: CostCoverage | null
  calculation?: CostCalculation | null
}) {
  const { i18n } = useTranslation()
  return formatBudgetConsumedQuota(props.item.budget_consumed_quota, {
    locale: toIntlLocale(i18n.resolvedLanguage || i18n.language),
    coverage: props.coverage,
    calculation: props.calculation,
  })
}

export function UsageCostCell(props: {
  item: UsageCostAmounts
  coverage?: CostCoverage | null
  calculation?: CostCalculation | null
}) {
  const { t, i18n } = useTranslation()
  const item = props.item
  if (
    props.coverage &&
    (props.coverage.state !== 'ready' || item.known_cost_usd === null)
  ) {
    if (props.calculation?.state === 'failed') {
      return (
        <span className='text-muted-foreground text-xs'>
          {t('Cost calculation failed')}
        </span>
      )
    }
    return (
      <span className='text-muted-foreground text-xs'>
        {props.coverage.skipped_hours > 0
          ? t('Cost data unavailable')
          : t('Preparing cost data')}
      </span>
    )
  }
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const estimated = item.cost_status === 'estimated'
  const incomplete =
    item.cost_status === 'partial' || item.cost_status === 'unavailable'
  const amount = incomplete ? '—' : formatUSDCost(item.cost_usd, locale)
  if (!item.cost_status) return '—'
  const status = estimated
    ? t('Estimated cost')
    : t('Cost information is incomplete')
  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            variant='ghost'
            size='sm'
            className='h-auto justify-end gap-1 px-1 py-1 tabular-nums'
            aria-label={t('Usage cost details')}
          />
        }
      >
        <span>{amount}</span>
        {incomplete && (
          <span className='text-muted-foreground text-xs'>
            {t('Incomplete cost')}
          </span>
        )}
      </PopoverTrigger>
      <PopoverContent align='end' className='w-80 space-y-2'>
        <p className='font-medium'>{t('Usage cost')} · USD</p>
        {(estimated || incomplete) && (
          <p className='text-muted-foreground text-xs'>{status}</p>
        )}
        <dl className='grid grid-cols-[1fr_auto] gap-2'>
          <dt>{t('Metered cost')}</dt>
          <dd>{formatUSDCost(item.metered_cost_usd, locale, 6)}</dd>
          <dt>{t('Subscription cost')}</dt>
          <dd>{formatUSDCost(item.subscription_cost_usd, locale, 6)}</dd>
          <dt>{t('Known cost')}</dt>
          <dd>{formatUSDCost(item.known_cost_usd, locale, 6)}</dd>
        </dl>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Subscription fees are shared by daily resource usage. Costs follow the department that granted enterprise quota; public-pool quota follows the requesting department.'
          )}
        </p>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Department costs exclude wallet, personal-subscription and unknown-source usage. Quota still follows department membership.'
          )}
        </p>
        {(item.cost_reason_codes ?? []).map((code) => (
          <p key={code} className='text-xs'>
            {t(costReasonKey(code))}
          </p>
        ))}
      </PopoverContent>
    </Popover>
  )
}

function costReasonKey(code: string): string {
  switch (code) {
    case 'SOURCE_LOGS_INCOMPLETE':
    case 'RESOURCE_DENOMINATOR_INCOMPLETE':
      return 'Usage logs are incomplete for this period.'
    case 'SUBSCRIPTION_PERIOD_MISSING':
      return 'A subscription period is missing.'
    case 'WAITING_FOR_USAGE_AGGREGATION':
      return 'Waiting for usage aggregation.'
    case 'UNSUPPORTED_TASK_COST':
      return 'This usage includes task costs that are not supported.'
    case 'HISTORICAL_COVERAGE_UNVERIFIED':
      return 'Historical usage has not been verified.'
    case 'OPEN_DAY':
      return 'Current-day costs are estimates.'
    case 'COST_RESOURCE_MISSING':
      return 'A paid resource is missing.'
    case 'PLANNED_SUBSCRIPTION_PERIOD':
      return 'This subscription period has not been confirmed as paid.'
    case 'INVALID_COST_CONFIGURATION':
    case 'INVALID_COST_BINDING':
      return 'The cost configuration needs correction.'
    case 'RESOURCE_PERIOD_OVERLAP':
      return 'Subscription periods overlap.'
    case 'INVALID_USAGE':
      return 'Usage data contains an invalid amount.'
    case 'DEPARTMENT_USAGE_CHANGED':
      return 'Department usage changed. Historical costs need verification.'
    default:
      return 'Cost information is incomplete'
  }
}
