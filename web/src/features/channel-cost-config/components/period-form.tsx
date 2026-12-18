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
import { zodResolver } from '@hookform/resolvers/zod'
import { useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { PricingAmountInput } from '@/features/model-pricing/pricing-amount-input'
import { FormNavigationGuard } from '@/features/system-settings/components/form-navigation-guard'

import { saveResourcePeriod, type CostPeriod } from '../api'
import { useCostMutation } from '../hooks/use-cost-mutation'
import {
  periodFormSchema,
  todayInShanghai,
  type PeriodFormValues,
} from '../lib/forms'
import { CostDateInput } from './cost-date-input'

export function PeriodForm(props: {
  resourceId: number
  revision: string
  period?: CostPeriod
  onSaved: (revision: string) => void
  onCancel?: () => void
}) {
  const { t } = useTranslation()
  const idempotency = useRef({ body: '', key: '' })
  const [pending, setPending] = useState<PeriodFormValues | null>(null)
  const form = useForm<PeriodFormValues>({
    resolver: zodResolver(periodFormSchema),
    defaultValues: {
      period_start_date: props.period?.period_start_date ?? todayInShanghai(),
      period_end_date: props.period?.period_end_date ?? '',
      amount_usd: props.period?.amount_usd ?? '0',
      payment_status: props.period?.payment_status ?? 'planned',
      note: '',
    },
  })
  const mutation = useCostMutation(
    (values: PeriodFormValues) => {
      const body = JSON.stringify(values)
      if (idempotency.current.body !== body) {
        idempotency.current = { body, key: crypto.randomUUID() }
      }
      return saveResourcePeriod(
        props.resourceId,
        {
          ...values,
          expected_resource_revision: props.revision,
          ...(props.period ? {} : { idempotency_key: idempotency.current.key }),
        },
        props.period?.id
      )
    },
    (result) => {
      setPending(null)
      const values = form.getValues()
      if (props.period) form.reset(values)
      else {
        form.reset({
          ...values,
          period_start_date: values.period_end_date,
          period_end_date: '',
          note: '',
          payment_status: 'planned',
        })
      }
      idempotency.current = { body: '', key: '' }
      props.onSaved(result.resource_revision)
    }
  )
  const submit = form.handleSubmit((values) => {
    if (!props.period) {
      mutation.mutate(values)
      return
    }
    if (!values.note) {
      form.setError('note', { message: 'A revision reason is required' })
      return
    }
    setPending(values)
  })
  return (
    <>
      <FormNavigationGuard when={form.formState.isDirty} />
      <Form {...form}>
        <form onSubmit={submit} className='space-y-4'>
          <div className='grid gap-4 sm:grid-cols-2'>
            <FormField
              control={form.control}
              name='period_start_date'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Period start')}</FormLabel>
                  <FormControl>
                    <CostDateInput
                      value={field.value}
                      onChange={field.onChange}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='period_end_date'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Period end (exclusive)')}</FormLabel>
                  <FormControl>
                    <CostDateInput
                      value={field.value}
                      onChange={field.onChange}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='amount_usd'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Period cost (USD)')}</FormLabel>
                  <FormControl>
                    <PricingAmountInput {...field} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='payment_status'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Payment status')}</FormLabel>
                  <Select
                    items={[
                      { value: 'planned', label: t('Planned') },
                      { value: 'confirmed', label: t('Confirmed') },
                      { value: 'void', label: t('Void') },
                    ]}
                    value={field.value}
                    onValueChange={(value) =>
                      value !== null && field.onChange(value)
                    }
                  >
                    <FormControl>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                    </FormControl>
                    <SelectContent>
                      <SelectItem value='planned'>{t('Planned')}</SelectItem>
                      <SelectItem value='confirmed'>
                        {t('Confirmed')}
                      </SelectItem>
                      <SelectItem value='void'>{t('Void')}</SelectItem>
                    </SelectContent>
                  </Select>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='note'
              render={({ field }) => (
                <FormItem className='sm:col-span-2'>
                  <FormLabel>
                    {props.period ? t('Revision reason') : t('Note')}
                  </FormLabel>
                  <FormControl>
                    <Input {...field} maxLength={512} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Period changes affect every channel sharing this resource. Confirmed periods represent actual paid costs.'
            )}
          </p>
          <div className='flex gap-2'>
            <Button type='submit' disabled={mutation.isPending}>
              {props.period ? t('Save revision') : t('Add period')}
            </Button>
            {props.onCancel && (
              <Button type='button' variant='outline' onClick={props.onCancel}>
                {t('Cancel')}
              </Button>
            )}
          </div>
        </form>
      </Form>
      <ConfirmDialog
        open={pending !== null}
        onOpenChange={(open) => {
          if (!open) setPending(null)
        }}
        title={t('Revise shared period')}
        desc={t(
          'This changes costs for all channels bound to this resource during the affected dates.'
        )}
        isLoading={mutation.isPending}
        confirmText={t('Save revision')}
        handleConfirm={() => {
          if (pending) mutation.mutate(pending)
        }}
      />
    </>
  )
}
