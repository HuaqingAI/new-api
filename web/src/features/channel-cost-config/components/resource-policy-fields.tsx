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
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Switch } from '@/components/ui/switch'
import { PricingAmountInput } from '@/features/model-pricing/pricing-amount-input'

import type { ResourcePolicyFormValues } from '../lib/forms'
import { CostDateInput } from './cost-date-input'

export function ResourcePolicyFields() {
  const form = useFormContext<ResourcePolicyFormValues>()
  const { t } = useTranslation()
  return (
    <>
      <FormField
        control={form.control}
        name='monthly_amount_usd'
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Monthly cost (USD)')}</FormLabel>
            <FormControl>
              <PricingAmountInput {...field} />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <FormField
        control={form.control}
        name='anchor_date'
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Renewal anchor date')}</FormLabel>
            <FormControl>
              <CostDateInput value={field.value} onChange={field.onChange} />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <FormField
        control={form.control}
        name='auto_renew_planned'
        render={({ field }) => (
          <FormItem className='flex items-center justify-between gap-3'>
            <FormLabel>{t('Plan automatic renewal')}</FormLabel>
            <FormControl>
              <Switch checked={field.value} onCheckedChange={field.onChange} />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
    </>
  )
}
