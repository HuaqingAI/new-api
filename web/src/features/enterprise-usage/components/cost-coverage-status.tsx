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
import { Progress } from '@/components/ui/progress'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { CostCalculation, CostCoverage } from '../types'

export function CostCoverageStatus(props: {
  coverage?: CostCoverage | null
  calculation?: CostCalculation | null
  onRetry: () => void
  purpose?: 'cost' | 'usage'
}) {
  const { t, i18n } = useTranslation()
  const coverage = props.coverage
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  if (!coverage) return null
  const failedCalculation = props.calculation?.state === 'failed'
  if (coverage.state === 'ready' && !failedCalculation) return null
  const usage = props.purpose === 'usage'
  let message = t('Preparing cost data')
  if (usage) {
    message = t(
      'Hourly usage data is not ready. Please try again after aggregation completes.'
    )
  } else if (coverage.state === 'not_scheduled') {
    message = t('Cost data has not been scheduled for this period.')
  } else if (coverage.state === 'waiting_usage') {
    message = t('Waiting for usage aggregation.')
  } else if (coverage.skipped_hours > 0) {
    message = t('Historical cost data is unavailable for {{hours}} hours.', {
      hours: formatNumber(coverage.skipped_hours, locale),
    })
  } else if (coverage.scheduler_state === 'paused') {
    message = t('Cost data preparation is paused.')
  } else if (coverage.scheduler_state === 'unavailable') {
    message = t('Waiting for cost data preparation to resume.')
  } else if (failedCalculation) {
    message = t('Cost calculation failed. Usage remains available.')
  }
  const progress =
    coverage.required_hours > 0
      ? Math.min(100, (coverage.ready_hours / coverage.required_hours) * 100)
      : 0
  return (
    <div
      className='bg-muted/30 space-y-2 rounded-lg border p-3'
      role='status'
      aria-live='polite'
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <p className='text-sm font-medium'>{message}</p>
        {(usage || props.calculation?.retryable) && (
          <Button size='sm' variant='outline' onClick={props.onRetry}>
            {t('Retry')}
          </Button>
        )}
      </div>
      <p className='text-muted-foreground text-xs'>
        {usage
          ? t('Hourly usage data ready: {{ready}} of {{total}} hours', {
              ready: formatNumber(coverage.ready_hours, locale),
              total: formatNumber(coverage.required_hours, locale),
            })
          : t('Cost data ready: {{ready}} of {{total}} hours', {
              ready: formatNumber(coverage.ready_hours, locale),
              total: formatNumber(coverage.required_hours, locale),
            })}
      </p>
      <Progress
        value={progress}
        aria-label={
          usage
            ? t('Hourly usage data preparation progress')
            : t('Cost data preparation progress')
        }
      />
      {!usage ? (
        <p className='text-muted-foreground text-xs'>
          {t('Usage and quota remain available while cost data is prepared.')}
        </p>
      ) : null}
    </div>
  )
}
