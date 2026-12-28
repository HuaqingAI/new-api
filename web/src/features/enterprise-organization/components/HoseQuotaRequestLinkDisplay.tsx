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

import { CopyButton } from '@/components/copy-button'
import { Badge } from '@/components/ui/badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatUSDCost } from '@/lib/currency'
import { formatTimestamp } from '@/lib/format'

import { getHoseFlowStatusLabel } from '../lib/hose-quota-request'
import type { HoseQuotaRequestLink } from '../types'

export function HoseQuotaRequestLinkDisplay(props: {
  link: HoseQuotaRequestLink | null | undefined
}) {
  const { t, i18n } = useTranslation()
  if (!props.link) {
    return (
      <span className='text-muted-foreground text-xs'>
        {t('Historical request without a Hose link')}
      </span>
    )
  }
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  return (
    <div className='min-w-44 space-y-1 text-sm whitespace-normal'>
      <div className='flex items-center gap-1'>
        <span>{props.link.code}</span>
        <CopyButton
          value={props.link.code}
          size='sm'
          aria-label={t('Copy Hose application number')}
        />
      </div>
      <div>
        {formatUSDCost(props.link.requested_amount_usd, locale)} ·{' '}
        {t(
          props.link.mode === 'create' ? 'Created in Hose' : 'Linked from Hose'
        )}
      </div>
      <Badge variant='secondary'>
        {getHoseFlowStatusLabel(props.link.state, t)}
      </Badge>
      {props.link.verified_at ? (
        <div className='text-muted-foreground text-xs'>
          {formatTimestamp(props.link.verified_at)}
        </div>
      ) : null}
    </div>
  )
}
