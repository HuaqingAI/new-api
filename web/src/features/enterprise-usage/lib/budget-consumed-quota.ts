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
import { formatQuotaStringWithCurrency } from '@/lib/currency'

import type { CostCalculation, CostCoverage } from '../types'

/** Budget consumption uses the same units and display precision as quota. */
export function formatBudgetConsumedQuota(
  quota: string | null | undefined,
  options: {
    locale?: Intl.LocalesArgument
    coverage?: CostCoverage | null
    calculation?: CostCalculation | null
  } = {}
): string {
  if (
    (options.coverage && options.coverage.state !== 'ready') ||
    (options.calculation && options.calculation.state !== 'succeeded') ||
    quota == null ||
    !/^\d+$/.test(quota)
  ) {
    return '—'
  }
  return formatQuotaStringWithCurrency(quota, {
    digitsLarge: 2,
    digitsSmall: 4,
    locale: options.locale,
  })
}
