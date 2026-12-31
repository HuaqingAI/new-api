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
import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Progress } from '@/components/ui/progress'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  costFactsQueryKey,
  getCostFactPlans,
  getCostFactSummary,
  getCostFactWindows,
  parseCostFactHour,
  requestCostFactOperation,
  type CostFactOperation,
} from '../cost-facts-api'

const OPERATION_LABEL = {
  pause_history: 'Pause history backfill',
  resume_history: 'Resume history backfill',
  retry_skipped: 'Retry skipped hours',
  rebuild: 'Rebuild cost data',
  extend_history: 'Extend cost history',
} as const

const STATE_LABEL: Record<string, string> = {
  pending: 'Pending',
  running: 'Running',
  ready: 'Ready',
  skipped: 'Skipped',
  failed: 'Failed',
  paused: 'Paused',
  completed: 'Completed',
  completed_with_gaps: 'Completed with gaps',
  completed_with_skips: 'Completed with gaps',
}

export function CostFactsPanel() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const client = useQueryClient()
  const [open, setOpen] = useState(false)
  const [fromText, setFromText] = useState(() =>
    dayjs().tz('Asia/Shanghai').startOf('month').format('YYYY-MM-DDTHH:00')
  )
  const [toText, setToText] = useState(() =>
    dayjs().tz('Asia/Shanghai').startOf('hour').format('YYYY-MM-DDTHH:00')
  )
  const [pending, setPending] = useState<
    Parameters<typeof requestCostFactOperation>[0] | null
  >(null)
  const summary = useQuery({
    queryKey: [...costFactsQueryKey, 'summary'],
    queryFn: ({ signal }) => getCostFactSummary(signal),
    retry: false,
    refetchInterval: open ? 8000 : false,
    meta: { errorToast: false },
  })
  const dataset = summary.data?.dataset
  const from = parseCostFactHour(fromText)
  const to = parseCostFactHour(toText)
  const validRange =
    Number.isSafeInteger(from) &&
    Number.isSafeInteger(to) &&
    from > 0 &&
    to > from &&
    from % 3600 === 0 &&
    to % 3600 === 0
  const plans = useInfiniteQuery({
    queryKey: [...costFactsQueryKey, 'plans'],
    queryFn: ({ pageParam, signal }) => getCostFactPlans(pageParam, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor ?? undefined,
    enabled: open && !!dataset,
    refetchInterval: open ? 8000 : false,
    retry: false,
    meta: { errorToast: false },
  })
  const windows = useInfiniteQuery({
    queryKey: [...costFactsQueryKey, 'windows', from, to, 'skipped'],
    queryFn: ({ pageParam, signal }) =>
      getCostFactWindows(from, to, pageParam, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor ?? undefined,
    enabled: open && !!dataset && validRange,
    refetchInterval: open ? 8000 : false,
    retry: false,
    meta: { errorToast: false },
  })
  const mutation = useMutation({
    mutationFn: requestCostFactOperation,
    onSuccess: async () => {
      setPending(null)
      toast.success(t('Cost data preparation request accepted.'))
      await client.invalidateQueries({ queryKey: costFactsQueryKey })
    },
    onError: (error) => handleServerError(error),
  })
  const request = (operation: CostFactOperation) => {
    if (!dataset) return
    const needsRange =
      operation !== 'pause_history' && operation !== 'resume_history'
    if (needsRange && !validRange) return
    setPending({
      operation,
      request_key: crypto.randomUUID(),
      dataset_id: dataset.id,
      ...(needsRange ? { from, to } : {}),
    })
  }
  const formatTime = (timestamp: number) =>
    dayjs.unix(timestamp).tz('Asia/Shanghai').format('YYYY-MM-DD HH:mm')
  const ready = summary.data?.ready_hours ?? 0
  const total = summary.data?.total_hours ?? 0
  let summaryText = t('No cost data preparation plan yet.')
  if (summary.isLoading) summaryText = t('Loading...')
  if (summary.isError) summaryText = t('Failed to load cost data preparation.')
  if (dataset) {
    summaryText = t('Cost data ready: {{ready}} of {{total}} hours', {
      ready: formatNumber(ready, locale),
      total: formatNumber(total, locale),
    })
  }

  return (
    <div className='space-y-3 border-t pt-4'>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <div>
          <h4 className='text-sm font-medium'>{t('Cost data preparation')}</h4>
          <p className='text-muted-foreground mt-1 text-xs'>{summaryText}</p>
        </div>
        <Button size='sm' variant='outline' onClick={() => setOpen(true)}>
          {t('Details')}
        </Button>
      </div>
      {dataset && (
        <Progress
          value={total > 0 ? (ready / total) * 100 : 0}
          aria-label={t('Cost data preparation progress')}
        />
      )}
      <Dialog
        open={open}
        onOpenChange={setOpen}
        title={t('Cost data preparation')}
        description={t(
          'Historical cost data is prepared in the background. Usage remains available.'
        )}
        contentClassName='sm:max-w-4xl'
      >
        <div className='space-y-5'>
          {summary.isLoading && <LoadingState message={t('Loading...')} />}
          {summary.isError && (
            <ErrorState
              title={t('Failed to load cost data preparation.')}
              onRetry={() => void summary.refetch()}
            />
          )}
          {!summary.isLoading && !summary.isError && !dataset && (
            <p>{t('No cost data preparation plan yet.')}</p>
          )}
          {dataset && (
            <>
              <div className='flex flex-wrap items-center justify-between gap-3'>
                <p className='text-sm'>
                  {t('Cost data ready: {{ready}} of {{total}} hours', {
                    ready: formatNumber(ready, locale),
                    total: formatNumber(total, locale),
                  })}
                </p>
                <Button
                  variant='outline'
                  size='sm'
                  disabled={mutation.isPending}
                  onClick={() =>
                    request(
                      dataset.pause_history ? 'resume_history' : 'pause_history'
                    )
                  }
                >
                  {t(
                    OPERATION_LABEL[
                      dataset.pause_history ? 'resume_history' : 'pause_history'
                    ]
                  )}
                </Button>
              </div>
              <dl className='grid grid-cols-2 gap-2 text-sm sm:grid-cols-4'>
                <dt>{t('Skipped hours')}</dt>
                <dd className='tabular-nums'>
                  {formatNumber(summary.data?.skipped_hours ?? 0, locale)}
                </dd>
                <dt>{t('Failed')}</dt>
                <dd className='tabular-nums'>
                  {formatNumber(summary.data?.failed_hours ?? 0, locale)}
                </dd>
              </dl>
              <section className='space-y-2'>
                <h5 className='text-sm font-medium'>
                  {t('Cost preparation plans')}
                </h5>
                {plans.isError && (
                  <ErrorState
                    className='min-h-0 py-3'
                    title={t('Failed to load cost data preparation.')}
                    onRetry={() => void plans.refetch()}
                  />
                )}
                <StaticDataTable
                  data={plans.data?.pages.flatMap((page) => page.items) ?? []}
                  getRowKey={(plan) => plan.id}
                  emptyContent={
                    plans.isLoading ? (
                      <LoadingState
                        inline
                        size='sm'
                        message={t('Loading...')}
                      />
                    ) : (
                      t('No data')
                    )
                  }
                  columns={[
                    {
                      id: 'period',
                      header: t('Period'),
                      cell: (plan) =>
                        `${formatTime(plan.from)} – ${formatTime(plan.to)}`,
                    },
                    {
                      id: 'state',
                      header: t('Status'),
                      cell: (plan) => t(STATE_LABEL[plan.state] ?? plan.state),
                    },
                    {
                      id: 'ready',
                      header: t('Ready hours'),
                      cell: (plan) =>
                        `${formatNumber(plan.ready_hours, locale)} / ${formatNumber(plan.total_hours, locale)}`,
                    },
                    {
                      id: 'skipped',
                      header: t('Skipped hours'),
                      cell: (plan) => formatNumber(plan.skipped_hours, locale),
                    },
                  ]}
                />
                {plans.hasNextPage && (
                  <Button
                    size='sm'
                    variant='outline'
                    disabled={plans.isFetchingNextPage}
                    onClick={() => void plans.fetchNextPage()}
                  >
                    {t('Load more')}
                  </Button>
                )}
              </section>
              <section className='space-y-3'>
                <div className='grid gap-3 sm:grid-cols-2'>
                  <div className='space-y-1'>
                    <Label htmlFor='cost-fact-range-from'>
                      {t('Range start (Shanghai time)')}
                    </Label>
                    <Input
                      id='cost-fact-range-from'
                      type='datetime-local'
                      step={3600}
                      value={fromText}
                      onChange={(event) => setFromText(event.target.value)}
                    />
                  </div>
                  <div className='space-y-1'>
                    <Label htmlFor='cost-fact-range-to'>
                      {t('Range end (Shanghai time)')}
                    </Label>
                    <Input
                      id='cost-fact-range-to'
                      type='datetime-local'
                      step={3600}
                      value={toText}
                      onChange={(event) => setToText(event.target.value)}
                    />
                  </div>
                </div>
                {!validRange && (
                  <p className='text-destructive text-sm' role='alert'>
                    {t('Select a valid range of complete hours.')}
                  </p>
                )}
                <div className='flex flex-wrap gap-2'>
                  {(
                    ['retry_skipped', 'rebuild', 'extend_history'] as const
                  ).map((operation) => (
                    <Button
                      key={operation}
                      size='sm'
                      variant='outline'
                      disabled={!validRange || mutation.isPending}
                      onClick={() => request(operation)}
                    >
                      {t(OPERATION_LABEL[operation])}
                    </Button>
                  ))}
                </div>
                <h5 className='text-sm font-medium'>
                  {t('Skipped cost data hours')}
                </h5>
                {windows.isError && (
                  <ErrorState
                    className='min-h-0 py-3'
                    title={t('Failed to load cost data preparation.')}
                    onRetry={() => void windows.refetch()}
                  />
                )}
                <StaticDataTable
                  data={windows.data?.pages.flatMap((page) => page.items) ?? []}
                  getRowKey={(window) => window.id}
                  emptyContent={
                    windows.isLoading && validRange ? (
                      <LoadingState
                        inline
                        size='sm'
                        message={t('Loading...')}
                      />
                    ) : (
                      t('No data')
                    )
                  }
                  columns={[
                    {
                      id: 'hour',
                      header: t('Period'),
                      cell: (window) =>
                        `${formatTime(window.hour_start)} – ${formatTime(window.hour_end)}`,
                    },
                    {
                      id: 'reason',
                      header: t('Reason'),
                      cell: (window) =>
                        window.skip_reason_code || window.source_status,
                    },
                    {
                      id: 'attempts',
                      header: t('Attempts'),
                      cell: (window) =>
                        formatNumber(window.attempt_count, locale),
                    },
                  ]}
                />
                {windows.hasNextPage && (
                  <Button
                    size='sm'
                    variant='outline'
                    disabled={windows.isFetchingNextPage}
                    onClick={() => void windows.fetchNextPage()}
                  >
                    {t('Load more')}
                  </Button>
                )}
              </section>
            </>
          )}
        </div>
      </Dialog>
      <ConfirmDialog
        open={pending !== null}
        onOpenChange={(value) => {
          if (!value && !mutation.isPending) setPending(null)
        }}
        title={
          pending
            ? t(OPERATION_LABEL[pending.operation])
            : t('Cost data preparation')
        }
        desc={
          <div className='space-y-2'>
            <p>
              {pending?.from !== undefined
                ? t('Apply this action to the selected cost history range?')
                : t(
                    'Historical cost data is prepared in the background. Usage remains available.'
                  )}
            </p>
            {pending?.from !== undefined && pending.to !== undefined && (
              <p className='tabular-nums'>
                {formatTime(pending.from)} – {formatTime(pending.to)}
              </p>
            )}
          </div>
        }
        isLoading={mutation.isPending}
        handleConfirm={() => {
          if (pending) mutation.mutate(pending)
        }}
      />
    </div>
  )
}
