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
import { useEffect, useId, useRef } from 'react'
import type { UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { LoadingState } from '@/components/loading-state'
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { Textarea } from '@/components/ui/textarea'

import type { HoseQuotaRequestWorkflow } from '../hooks/use-hose-quota-request'
import type { QuotaRequestFormValues } from '../lib/form-schemas'
import { QuotaAmountInput } from '../quota-amount-controls'
import { HoseFlowSelector } from './HoseFlowSelector'

export function HoseQuotaRequestFields(props: {
  form: UseFormReturn<QuotaRequestFormValues>
  workflow: HoseQuotaRequestWorkflow
  submitting?: boolean
}) {
  const { t } = useTranslation()
  const modeId = useId()
  const previousScope = useRef(props.workflow.scope)
  const mode = props.form.watch('hose_mode')
  const reason = props.form.watch('request_reason')
  const locked = props.submitting || props.workflow.requiresManualCheck

  useEffect(() => {
    if (previousScope.current === props.workflow.scope) return
    previousScope.current = props.workflow.scope
    props.workflow.reset()
  }, [props.workflow])

  return (
    <div className='grid items-start gap-4 md:col-span-2 md:grid-cols-2'>
      <Dialog
        open={Boolean(props.submitting)}
        onOpenChange={(open, details) => {
          if (!open && props.submitting) details.cancel()
        }}
        title={t('Submitting quota request')}
        headerClassName='sr-only'
        showCloseButton={false}
        contentClassName='sm:max-w-sm'
      >
        <div role='status' aria-live='polite' aria-busy='true'>
          <LoadingState
            className='min-h-24'
            message={t('Submitting quota request')}
          />
        </div>
      </Dialog>
      {props.workflow.requiresManualCheck ? (
        <p role='alert' className='text-destructive text-sm md:col-span-2'>
          {t(
            'Submission result requires manual verification. Check Hose before submitting again.'
          )}
          {props.workflow.manualCheckCode
            ? ` ${props.workflow.manualCheckCode}`
            : ''}
        </p>
      ) : null}
      <FormField
        control={props.form.control}
        name='hose_mode'
        render={({ field }) => (
          <FormItem>
            <FormLabel>
              {t('Have you already applied for HTH quota in Hose?')}
            </FormLabel>
            <FormControl>
              <RadioGroup
                aria-label={t(
                  'Have you already applied for HTH quota in Hose?'
                )}
                aria-required='true'
                value={field.value}
                disabled={props.submitting || !props.workflow.hasRequestScope}
                onValueChange={(value) => {
                  field.onChange(value)
                  props.workflow.setSelectedFlow(null)
                  props.form.setValue('hose_flow_id', '')
                  props.form.setValue('requested_amount_usd', '')
                  props.form.setValue('request_reason', '')
                }}
              >
                <div className='flex items-center gap-2'>
                  <RadioGroupItem id={`${modeId}-existing`} value='existing' />
                  <Label htmlFor={`${modeId}-existing`}>
                    {t('Yes, link an existing application')}
                  </Label>
                </div>
                <div className='flex items-center gap-2'>
                  <RadioGroupItem id={`${modeId}-create`} value='create' />
                  <Label htmlFor={`${modeId}-create`}>
                    {t('No, create a Hose application')}
                  </Label>
                </div>
              </RadioGroup>
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      {mode === 'existing' ? (
        <FormField
          control={props.form.control}
          name='hose_flow_id'
          render={() => (
            <FormItem>
              <FormLabel>{t('Hose application')}</FormLabel>
              <div>
                <HoseFlowSelector
                  key={props.workflow.scope}
                  tenantId={props.workflow.tenantId}
                  scope={props.workflow.scope}
                  selected={props.workflow.selectedFlow}
                  disabled={props.submitting || !props.workflow.hasRequestScope}
                  onSelect={(item) => {
                    props.workflow.setSelectedFlow(item)
                    props.form.setValue('hose_flow_id', item.flow_id, {
                      shouldValidate: true,
                    })
                    props.form.setValue(
                      'requested_amount_usd',
                      item.requested_amount_usd,
                      { shouldValidate: true }
                    )
                    props.form.setValue('request_reason', item.request_reason, {
                      shouldValidate: true,
                    })
                  }}
                />
              </div>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Amount and reason are taken from the selected Hose application.'
                )}
              </p>
              <FormMessage />
            </FormItem>
          )}
        />
      ) : null}
      <div className='grid items-start gap-4 md:col-span-2 md:grid-cols-2'>
        <FormField
          control={props.form.control}
          name='requested_amount_usd'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Requested amount (USD)')}</FormLabel>
              <FormControl>
                <QuotaAmountInput
                  valueUnit='usd'
                  helperText={t(
                    'Please keep each quota request at or below USD 500'
                  )}
                  value={field.value}
                  onChange={field.onChange}
                  disabled={
                    locked || !props.workflow.hasRequestScope || mode !== 'create'
                  }
                  ariaLabel={t('Requested amount (USD)')}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={props.form.control}
          name='request_reason'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Request Reason')}</FormLabel>
              <FormControl>
                <Textarea
                  {...field}
                  value={field.value ?? ''}
                  aria-required='true'
                  readOnly={mode === 'existing'}
                  disabled={locked || !props.workflow.hasRequestScope || !mode}
                  maxLength={300}
                  placeholder={t('Describe how you will use the quota')}
                />
              </FormControl>
              <div className='text-muted-foreground text-right text-xs'>
                {reason.length}/300
              </div>
              <FormMessage />
            </FormItem>
          )}
        />
      </div>
    </div>
  )
}
