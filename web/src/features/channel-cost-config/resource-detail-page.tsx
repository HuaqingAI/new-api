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
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { StaticDataTable } from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { formatPricingAmount } from '@/features/model-pricing/currency'
import { FormNavigationGuard } from '@/features/system-settings/components/form-navigation-guard'

import {
  costQueryKeys,
  getCostBinding,
  getCostResource,
  listResourcePeriods,
  updateCostResource,
  type CostPeriod,
  type CostResource,
} from './api'
import { PeriodForm } from './components/period-form'
import { ResourceForm } from './components/resource-form'
import { useCostMutation } from './hooks/use-cost-mutation'

export function CostResourceDetailPage(props: {
  resourceId: number
  embedded?: boolean
  onBack?: () => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [page, setPage] = useState(1)
  const [editing, setEditing] = useState<CostPeriod | null>(null)
  const resourceQuery = useQuery({
    queryKey: costQueryKeys.resource(props.resourceId),
    queryFn: () => getCostResource(props.resourceId),
  })
  const periods = useQuery({
    queryKey: costQueryKeys.periods(props.resourceId, page),
    queryFn: () => listResourcePeriods(props.resourceId, page),
  })
  const data = resourceQuery.data
  const channelIds = new Set(
    data?.bindings.map((binding) => binding.channel_id)
  )
  const channelQueries = useQueries({
    queries: [...channelIds].map((channelId) => ({
      queryKey: costQueryKeys.binding(channelId),
      queryFn: () => getCostBinding(channelId),
      retry: false,
      meta: { errorToast: false },
    })),
  })
  const channelNames = new Map<number, string>()
  for (const query of channelQueries) {
    if (query.data) {
      channelNames.set(query.data.channel_id, query.data.channel_name)
    }
  }
  let periodRevision = data?.resource.revision ?? '0'
  if (
    periods.data &&
    BigInt(periods.data.resource_revision) > BigInt(periodRevision)
  ) {
    periodRevision = periods.data.resource_revision
  }
  const content = (
    <>
      {resourceQuery.isLoading && <LoadingState />}
      {resourceQuery.error && (
        <ErrorState
          title={t('Unable to load paid resource')}
          onRetry={() => void resourceQuery.refetch()}
        />
      )}
      {data && (
        <div className='space-y-4'>
          <Card>
            <CardHeader>
              <CardTitle>{t('Resource details')}</CardTitle>
              <CardDescription>
                {data.resource.provider_code} · {data.resource.identity_key}
              </CardDescription>
            </CardHeader>
            <CardContent>
              <ResourceIdentityForm resource={data.resource} />
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>{t('Renewal rule')}</CardTitle>
              <CardDescription>
                {t(
                  'Changing this resource affects all channels listed below. Fees continue even without bound channels.'
                )}
              </CardDescription>
            </CardHeader>
            <CardContent>
              <ResourceForm resource={data.resource} />
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>{t('Bound channels')}</CardTitle>
            </CardHeader>
            <CardContent>
              <StaticDataTable
                data={data.bindings}
                getRowKey={(binding) => binding.id}
                emptyContent={t(
                  'No bound channels. Subscription fees remain idle costs.'
                )}
                columns={[
                  {
                    id: 'channel',
                    header: t('Channel'),
                    cell: (binding) => {
                      const channelName = channelNames.get(binding.channel_id)
                      return (
                        <Link
                          to='/channels/$channelId/cost'
                          params={{ channelId: String(binding.channel_id) }}
                          className='text-primary hover:underline'
                        >
                          {channelName
                            ? `#${binding.channel_id} ${channelName}`
                            : `#${binding.channel_id}`}
                        </Link>
                      )
                    },
                  },
                  {
                    id: 'from',
                    header: t('Effective from'),
                    cell: (binding) => binding.effective_from_date,
                  },
                  {
                    id: 'to',
                    header: t('Effective until'),
                    cell: (binding) => binding.effective_to_date ?? '—',
                  },
                  {
                    id: 'status',
                    header: t('Status'),
                    cell: (binding) =>
                      binding.record_status === 'active'
                        ? t('Active')
                        : t('Superseded'),
                  },
                ]}
              />
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>{t('Subscription periods')}</CardTitle>
            </CardHeader>
            <CardContent className='space-y-4'>
              {periods.isLoading && <LoadingState />}
              {periods.error && (
                <ErrorState
                  title={t('Unable to load subscription periods')}
                  onRetry={() => void periods.refetch()}
                />
              )}
              {periods.data && (
                <>
                  <StaticDataTable
                    data={periods.data.items}
                    getRowKey={(period) => period.id}
                    emptyContent={t('No subscription periods yet')}
                    columns={[
                      {
                        id: 'start',
                        header: t('Period start'),
                        cell: (period) => period.period_start_date,
                      },
                      {
                        id: 'end',
                        header: t('Period end (exclusive)'),
                        cell: (period) => period.period_end_date,
                      },
                      {
                        id: 'amount',
                        header: t('Period cost (USD)'),
                        className: 'text-right',
                        cellClassName: 'text-right',
                        cell: (period) =>
                          formatPricingAmount(period.amount_usd),
                      },
                      {
                        id: 'payment',
                        header: t('Payment status'),
                        cell: (period) => {
                          if (period.payment_status === 'confirmed') {
                            return t('Confirmed')
                          }
                          return period.payment_status === 'planned'
                            ? t('Planned')
                            : t('Void')
                        },
                      },
                      {
                        id: 'record',
                        header: t('Status'),
                        cell: (period) =>
                          period.record_status === 'active'
                            ? t('Active')
                            : t('Superseded'),
                      },
                      {
                        id: 'note',
                        header: t('Note'),
                        cell: (period) => period.note,
                      },
                      {
                        id: 'actions',
                        header: t('Actions'),
                        cell: (period) =>
                          period.record_status === 'active' && (
                            <Button
                              variant='outline'
                              size='sm'
                              onClick={() => setEditing(period)}
                            >
                              {t('Revise')}
                            </Button>
                          ),
                      },
                    ]}
                  />
                  {(page > 1 ||
                    periods.data.total > periods.data.page_size) && (
                    <div className='flex justify-end gap-2'>
                      <Button
                        variant='outline'
                        disabled={page <= 1}
                        onClick={() => setPage((value) => value - 1)}
                      >
                        {t('Previous')}
                      </Button>
                      <Button
                        variant='outline'
                        disabled={
                          page * periods.data.page_size >= periods.data.total
                        }
                        onClick={() => setPage((value) => value + 1)}
                      >
                        {t('Next')}
                      </Button>
                    </div>
                  )}
                </>
              )}
              <h3 className='font-medium'>
                {editing ? t('Revise shared period') : t('Add period')}
              </h3>
              <PeriodForm
                key={editing?.id ?? 'new'}
                resourceId={data.resource.id}
                revision={periodRevision}
                period={editing ?? undefined}
                onSaved={(revision) => {
                  client.setQueryData(
                    costQueryKeys.resource(props.resourceId),
                    (previous: typeof data | undefined) => {
                      if (
                        !previous ||
                        BigInt(previous.resource.revision) >= BigInt(revision)
                      ) {
                        return previous
                      }
                      return {
                        ...previous,
                        resource: { ...previous.resource, revision },
                      }
                    }
                  )
                  setEditing(null)
                }}
                onCancel={editing ? () => setEditing(null) : undefined}
              />
            </CardContent>
          </Card>
        </div>
      )}
    </>
  )
  if (props.embedded) {
    return (
      <div className='space-y-4'>
        <div className='flex flex-wrap items-center justify-between gap-3'>
          <h3 className='font-medium'>
            {data
              ? `#${data.resource.id} ${data.resource.name}`
              : t('Paid resource')}
          </h3>
          <Button variant='outline' onClick={props.onBack}>
            {t('Paid resources')}
          </Button>
        </div>
        {content}
      </div>
    )
  }
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Paid resource')}
        {data ? ` · #${data.resource.id} ${data.resource.name}` : ''}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          variant='outline'
          render={<Link to='/channels/cost-resources' />}
        >
          {t('Paid resources')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>{content}</SectionPageLayout.Content>
    </SectionPageLayout>
  )
}

const resourceIdentitySchema = z.object({
  name: z.string().trim().min(1, 'Name is required').max(255),
})
function ResourceIdentityForm(props: { resource: CostResource }) {
  const { t } = useTranslation()
  const [confirmArchive, setConfirmArchive] = useState(false)
  const form = useForm<{ name: string }>({
    resolver: zodResolver(resourceIdentitySchema),
    values: { name: props.resource.name },
    resetOptions: { keepDirtyValues: true },
  })
  const mutation = useCostMutation(
    (status: CostResource['status']) =>
      updateCostResource(props.resource.id, {
        expected_resource_revision: props.resource.revision,
        name: form.getValues('name'),
        status,
      }),
    () => {
      form.reset(form.getValues())
      setConfirmArchive(false)
    }
  )
  return (
    <>
      <FormNavigationGuard when={form.formState.isDirty} />
      <Form {...form}>
        <form
          onSubmit={form.handleSubmit(() =>
            mutation.mutate(props.resource.status)
          )}
          className='flex flex-wrap items-end gap-3'
        >
          <FormField
            control={form.control}
            name='name'
            render={({ field }) => (
              <FormItem className='min-w-64 grow'>
                <FormLabel>{t('Name')}</FormLabel>
                <FormControl>
                  <Input {...field} maxLength={255} />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <Button type='submit' disabled={mutation.isPending}>
            {t('Save')}
          </Button>
          <Button
            type='button'
            variant='outline'
            disabled={mutation.isPending}
            onClick={() => setConfirmArchive(true)}
          >
            {props.resource.status === 'active' ? t('Archive') : t('Restore')}
          </Button>
        </form>
      </Form>
      <ConfirmDialog
        open={confirmArchive}
        onOpenChange={setConfirmArchive}
        title={
          props.resource.status === 'active'
            ? t('Archive resource')
            : t('Restore resource')
        }
        desc={t(
          'Archiving prevents new bindings. Existing subscription fees and historical costs remain.'
        )}
        isLoading={mutation.isPending}
        handleConfirm={() =>
          mutation.mutate(
            props.resource.status === 'active' ? 'archived' : 'active'
          )
        }
      />
    </>
  )
}
