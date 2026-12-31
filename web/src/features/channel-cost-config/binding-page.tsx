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
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { lazy, Suspense, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import type { z } from 'zod'

import { StaticDataTable } from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { FormNavigationGuard } from '@/features/system-settings/components/form-navigation-guard'
import { ROLE } from '@/lib/roles'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import {
  costQueryKeys,
  getCostBinding,
  getCostResource,
  listCostResources,
  saveCostBinding,
  type CostBinding,
} from './api'
import { CostDateInput } from './components/cost-date-input'
import { useCostMutation } from './hooks/use-cost-mutation'
import {
  bindingFormSchema,
  todayInShanghai,
  type BindingFormValues,
  type channelsReturnSearchSchema,
} from './lib/forms'

const CostResourcesDialog = lazy(() =>
  import('./cost-resources-dialog').then((module) => ({
    default: module.CostResourcesDialog,
  }))
)

export function ChannelCostPage(props: {
  channelId: number
  returnSearch?: z.infer<typeof channelsReturnSearchSchema>
  embedded?: boolean
}) {
  const { t } = useTranslation()
  const isRoot = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )
  const [resourcesView, setResourcesView] = useState<{
    resourceId?: number
  } | null>(null)
  const binding = useQuery({
    queryKey: costQueryKeys.binding(props.channelId),
    queryFn: () => getCostBinding(props.channelId),
  })
  const resourceIds = new Set(
    binding.data?.history.flatMap((policy) =>
      policy.subscription_resource_id ? [policy.subscription_resource_id] : []
    )
  )
  const resourceQueries = useQueries({
    queries: [...resourceIds].map((resourceId) => ({
      queryKey: costQueryKeys.resource(resourceId),
      queryFn: () => getCostResource(resourceId),
      enabled: isRoot,
      retry: false,
      meta: { errorToast: false },
    })),
  })
  const resourceNames = new Map<number, string>()
  for (const query of resourceQueries) {
    if (query.data) {
      resourceNames.set(query.data.resource.id, query.data.resource.name)
    }
  }
  const content = (
    <>
      {isRoot && resourcesView && (
        <Suspense fallback={null}>
          <CostResourcesDialog
            open
            resourceId={resourcesView.resourceId}
            onOpenChange={(open) => !open && setResourcesView(null)}
          />
        </Suspense>
      )}
      {binding.isLoading && <LoadingState />}
      {binding.error && (
        <ErrorState
          title={t('Unable to load cost configuration')}
          description={getServerErrorMessage(
            binding.error,
            t('Please try again')
          )}
          onRetry={() => void binding.refetch()}
        />
      )}
      {binding.data && (
        <Card>
          <CardHeader>
            <CardTitle>{t('Channel cost mode')}</CardTitle>
          </CardHeader>
          <CardContent className='space-y-4'>
            <p className='text-muted-foreground text-sm'>
              {t(
                'All channels use metered costs by default. Usage charges are treated as costs when prices match the provider.'
              )}
            </p>
            {isRoot && binding.data.can_manage ? (
              <ChannelBindingForm
                binding={binding.data}
                onOpenResources={(resourceId) =>
                  setResourcesView({ resourceId })
                }
              />
            ) : (
              <p>
                {binding.data.cost_mode === 'subscription'
                  ? t('Subscription')
                  : t('Metered')}{' '}
                {binding.data.subscription_resource_id
                  ? `#${binding.data.subscription_resource_id}`
                  : ''}
              </p>
            )}
            {binding.data.history.length > 0 && (
              <StaticDataTable
                columns={[
                  {
                    id: 'mode',
                    header: t('Cost mode'),
                    cell: (policy) =>
                      policy.cost_mode === 'subscription'
                        ? t('Subscription')
                        : t('Metered'),
                  },
                  {
                    id: 'resource',
                    header: t('Paid resource'),
                    cell: (policy) => {
                      const resourceId = policy.subscription_resource_id
                      if (!resourceId) return '—'
                      const resourceName = resourceNames.get(resourceId)
                      return resourceName
                        ? `${resourceName} #${resourceId}`
                        : `#${resourceId}`
                    },
                  },
                  {
                    id: 'from',
                    header: t('Effective from'),
                    cell: (policy) => policy.effective_from_date,
                  },
                  {
                    id: 'to',
                    header: t('Effective until'),
                    cell: (policy) => policy.effective_to_date ?? '—',
                  },
                  {
                    id: 'status',
                    header: t('Status'),
                    cell: (policy) =>
                      policy.record_status === 'active'
                        ? t('Active')
                        : t('Superseded'),
                  },
                ]}
                data={binding.data.history}
                getRowKey={(policy) => policy.id}
              />
            )}
          </CardContent>
        </Card>
      )}
    </>
  )
  if (props.embedded) {
    return (
      <div className='space-y-4'>
        {isRoot && (
          <Button variant='outline' onClick={() => setResourcesView({})}>
            {t('Create or manage paid resources')}
          </Button>
        )}
        {content}
      </div>
    )
  }
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Cost configuration')}
        {binding.data
          ? ` · #${binding.data.channel_id} ${binding.data.channel_name}`
          : ''}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          variant='outline'
          render={<Link to='/channels' search={props.returnSearch} />}
        >
          {t('Back to channels')}
        </Button>
        {isRoot && (
          <Button variant='outline' onClick={() => setResourcesView({})}>
            {t('Create or manage paid resources')}
          </Button>
        )}
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>{content}</SectionPageLayout.Content>
    </SectionPageLayout>
  )
}

function ChannelBindingForm(props: {
  binding: CostBinding
  onOpenResources: (resourceId?: number) => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [page, setPage] = useState(1)
  const form = useForm<BindingFormValues>({
    resolver: zodResolver(bindingFormSchema),
    resetOptions: { keepDirtyValues: true },
    values: {
      cost_mode: props.binding.cost_mode,
      subscription_resource_id:
        props.binding.subscription_resource_id?.toString() ?? '',
      effective_from_date: todayInShanghai(),
    },
  })
  const mode = form.watch('cost_mode')
  const resourceId = Number(form.watch('subscription_resource_id'))
  const resources = useQuery({
    queryKey: costQueryKeys.resources(page),
    queryFn: () => listCostResources(page),
    enabled: mode === 'subscription',
  })
  const selected = useQuery({
    queryKey: costQueryKeys.resource(resourceId),
    queryFn: () => getCostResource(resourceId),
    enabled: mode === 'subscription' && resourceId > 0,
  })
  const options = [...(resources.data?.items ?? [])]
  if (
    selected.data &&
    !options.some((item) => item.id === selected.data.resource.id)
  ) {
    options.unshift(selected.data.resource)
  }
  const mutation = useCostMutation(
    (values: BindingFormValues) =>
      saveCostBinding(props.binding.channel_id, {
        ...values,
        expected_channel_revision: props.binding.revision,
        expected_resource_revision:
          values.cost_mode === 'subscription'
            ? selected.data?.resource.revision
            : undefined,
        subscription_resource_id:
          values.cost_mode === 'subscription'
            ? Number(values.subscription_resource_id)
            : null,
      }),
    (result) => {
      form.reset(form.getValues())
      client.setQueryData(
        costQueryKeys.binding(props.binding.channel_id),
        result
      )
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
          <FormField
            control={form.control}
            name='cost_mode'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Cost mode')}</FormLabel>
                <Select
                  items={[
                    { value: 'metered', label: t('Metered') },
                    { value: 'subscription', label: t('Subscription') },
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
                    <SelectItem value='metered'>{t('Metered')}</SelectItem>
                    <SelectItem value='subscription'>
                      {t('Subscription')}
                    </SelectItem>
                  </SelectContent>
                </Select>
                <FormMessage />
              </FormItem>
            )}
          />
          {mode === 'subscription' && (
            <>
              <FormField
                control={form.control}
                name='subscription_resource_id'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Paid resource')}</FormLabel>
                    <div className='flex items-center gap-2'>
                      <Select
                        items={options.map((item) => ({
                          value: String(item.id),
                          label: `${item.name} #${item.id}`,
                        }))}
                        value={field.value || null}
                        onValueChange={(value) => field.onChange(value ?? '')}
                      >
                        <FormControl>
                          <SelectTrigger className='min-w-0 flex-1 sm:max-w-80'>
                            <SelectValue
                              className='min-w-0 truncate'
                              placeholder={t('Select a paid resource')}
                            />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent>
                          {options
                            .filter(
                              (item) =>
                                item.status === 'active' ||
                                item.id === resourceId
                            )
                            .map((item) => (
                              <SelectItem key={item.id} value={String(item.id)}>
                                {item.name} #{item.id}
                              </SelectItem>
                            ))}
                        </SelectContent>
                      </Select>
                      {resourceId > 0 && (
                        <Button
                          type='button'
                          variant='link'
                          className='shrink-0'
                          onClick={() => props.onOpenResources(resourceId)}
                        >
                          {t('Resource details')}
                        </Button>
                      )}
                    </div>
                    <FormMessage />
                  </FormItem>
                )}
              />
              {resources.error && (
                <ErrorState
                  title={t('Unable to load paid resources')}
                  onRetry={() => void resources.refetch()}
                />
              )}
              {resources.data &&
                (page > 1 ||
                  resources.data.total > resources.data.page_size) && (
                  <div className='flex items-center gap-2'>
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      disabled={page <= 1}
                      onClick={() => setPage((current) => current - 1)}
                    >
                      {t('Previous')}
                    </Button>
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      disabled={
                        !resources.data ||
                        page * resources.data.page_size >= resources.data.total
                      }
                      onClick={() => setPage((current) => current + 1)}
                    >
                      {t('Next')}
                    </Button>
                  </div>
                )}
              <p className='text-muted-foreground text-sm'>
                {t(
                  'All channels sharing one subscription must use the same resource. Its fee is counted once.'
                )}
              </p>
              <p className='text-muted-foreground text-sm'>
                {t('Subscription costs are allocated by recorded daily quota.')}
              </p>
            </>
          )}
          <FormField
            control={form.control}
            name='effective_from_date'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Effective from')}</FormLabel>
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
          <p className='text-muted-foreground text-sm'>
            {t('Changing a binding does not cancel subscription fees.')}
          </p>
          <Button
            type='submit'
            disabled={
              mutation.isPending ||
              (mode === 'subscription' &&
                selected.data?.resource.status !== 'active')
            }
          >
            {t('Save binding')}
          </Button>
        </form>
      </Form>
    </>
  )
}
