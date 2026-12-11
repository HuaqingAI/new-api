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
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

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
import { FormNavigationGuard } from '@/features/system-settings/components/form-navigation-guard'

import {
  createCostResource,
  saveResourcePolicy,
  type CostResource,
} from '../api'
import { useCostMutation } from '../hooks/use-cost-mutation'
import {
  resourceCreateFormSchema,
  type ResourceCreateFormValues,
  todayInShanghai,
} from '../lib/forms'
import { ResourcePolicyFields } from './resource-policy-fields'

export function ResourceForm(props: {
  resource?: CostResource
  onCreated?: (resource: CostResource) => void
}) {
  const { t } = useTranslation()
  const form = useForm<ResourceCreateFormValues>({
    resolver: zodResolver(resourceCreateFormSchema),
    resetOptions: { keepDirtyValues: true },
    values: {
      name: props.resource?.name ?? '',
      provider_code: props.resource?.provider_code ?? '',
      identity_kind: props.resource?.identity_kind ?? 'managed',
      identity_key: props.resource?.identity_key ?? '',
      monthly_amount_usd: props.resource?.monthly_amount_usd ?? '0',
      anchor_date: props.resource?.anchor_date || todayInShanghai(),
      auto_renew_planned: props.resource?.auto_renew_planned ?? false,
    },
  })
  const mutation = useCostMutation(
    async (values: ResourceCreateFormValues) => {
      const policy = {
        monthly_amount_usd: values.monthly_amount_usd,
        recurrence_kind: 'calendar_month' as const,
        anchor_date: values.anchor_date,
        recurrence_days: 30,
        auto_renew_planned: values.auto_renew_planned,
      }
      if (props.resource) {
        return saveResourcePolicy(props.resource.id, {
          ...policy,
          expected_resource_revision: props.resource.revision,
        })
      }
      return createCostResource({
        name: values.name,
        provider_code: values.provider_code,
        identity_kind: values.identity_kind,
        identity_key: values.identity_key,
        initial_policy: policy,
      })
    },
    (resource) => {
      form.reset(form.getValues())
      props.onCreated?.(resource)
    }
  )
  return (
    <>
      <FormNavigationGuard when={form.formState.isDirty} />
      <Form {...form}>
        <form
          onSubmit={form.handleSubmit((values) => mutation.mutate(values))}
          className='space-y-4'
        >
          {!props.resource && (
            <div className='grid gap-4 sm:grid-cols-2'>
              <FormField
                control={form.control}
                name='name'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Name')}</FormLabel>
                    <FormControl>
                      <Input {...field} maxLength={255} />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                control={form.control}
                name='provider_code'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Provider')}</FormLabel>
                    <FormControl>
                      <Input {...field} maxLength={64} placeholder='openai' />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                control={form.control}
                name='identity_key'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Resource identity')}</FormLabel>
                    <FormControl>
                      <Input {...field} maxLength={128} />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </div>
          )}
          <p className='text-muted-foreground text-sm'>
            {t(
              'One paid subscription is one resource. Bind all channels using it to the same resource.'
            )}
          </p>
          <div className='grid gap-4 sm:grid-cols-2'>
            <ResourcePolicyFields />
          </div>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Renewal settings are plans. Record actual paid periods below to calculate subscription costs.'
            )}
          </p>
          <Button type='submit' disabled={mutation.isPending}>
            {props.resource ? t('Save renewal rule') : t('Create resource')}
          </Button>
        </form>
      </Form>
    </>
  )
}
