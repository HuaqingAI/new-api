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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  getCoreRowModel,
  useReactTable,
  type PaginationState,
} from '@tanstack/react-table'
import {
  CheckCircle2,
  ChevronDown,
  Play,
  RefreshCw,
  TriangleAlert,
} from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { DataTablePagination } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import {
  bindDingTalkSyncConflictCandidate,
  dingTalkTenantQueryKey,
  enterpriseDingTalkLatestSyncTaskQueryKey,
  enterpriseDingTalkQueryKey,
  enterpriseDingTalkSyncConflictsQueryKey,
  enterpriseDingTalkSyncLogsQueryKey,
  getLatestDingTalkSyncTask,
  listDingTalkSyncConflicts,
  listDingTalkSyncLogs,
  startDingTalkFullSync,
} from '../api'
import {
  syncFailureLabel,
  syncObjectLabel,
  syncStatusLabel,
} from '../lib/sync-display'
import type {
  DingTalkConfig,
  DingTalkSyncConflict,
  DingTalkSyncTask,
} from '../types'
import { DingTalkSyncLogTable } from './SyncLogTable'

export function EnterpriseDingTalkSyncPanel(props: {
  canEdit: boolean
  config: DingTalkConfig
  tenantId?: number
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [conflictPagination, setConflictPagination] = useState<PaginationState>(
    { pageIndex: 0, pageSize: 20 }
  )
  const taskQuery = useQuery({
    queryKey: dingTalkTenantQueryKey(
      enterpriseDingTalkLatestSyncTaskQueryKey,
      props.tenantId
    ),
    enabled: props.canEdit,
    queryFn: async () =>
      requireServerSuccess(await getLatestDingTalkSyncTask(props.tenantId))
        .data ?? null,
    refetchInterval: (query) => {
      const status = query.state.data?.status
      return status === 'pending' || status === 'running' ? 2000 : false
    },
  })
  const task = taskQuery.data
  const taskId = task?.id
  const active = task?.status === 'pending' || task?.status === 'running'
  const conflictsQuery = useQuery({
    queryKey: [
      ...dingTalkTenantQueryKey(
        enterpriseDingTalkSyncConflictsQueryKey,
        props.tenantId
      ),
      conflictPagination.pageIndex,
    ],
    enabled: props.canEdit,
    queryFn: async () =>
      requireServerSuccess(
        await listDingTalkSyncConflicts({
          tenant_id: props.tenantId,
          status: 'pending',
          page: conflictPagination.pageIndex + 1,
          page_size: conflictPagination.pageSize,
        })
      ).data,
    refetchInterval: active ? 2000 : false,
  })
  const conflictTable = useReactTable({
    data: conflictsQuery.data?.items ?? [],
    columns: [{ accessorKey: 'id' }],
    getCoreRowModel: getCoreRowModel(),
    manualPagination: true,
    rowCount: conflictsQuery.data?.total ?? 0,
    state: { pagination: conflictPagination },
    onPaginationChange: setConflictPagination,
  })
  useEffect(() => {
    if (!taskId || active) return
    void Promise.all([
      client.invalidateQueries({
        queryKey: dingTalkTenantQueryKey(
          enterpriseDingTalkQueryKey,
          props.tenantId
        ),
      }),
      client.invalidateQueries({
        queryKey: dingTalkTenantQueryKey(
          enterpriseDingTalkSyncLogsQueryKey,
          props.tenantId
        ),
      }),
      client.invalidateQueries({
        queryKey: dingTalkTenantQueryKey(
          enterpriseDingTalkSyncConflictsQueryKey,
          props.tenantId
        ),
      }),
    ])
  }, [active, client, taskId, props.tenantId])
  const syncMutation = useMutation({
    mutationFn: async () => {
      const task = requireServerSuccess(
        await startDingTalkFullSync(false, props.tenantId)
      ).data
      if (!task) throw new Error(t('Missing sync task status'))
      return task
    },
    onSuccess: async (task) => {
      client.setQueryData(
        dingTalkTenantQueryKey(
          enterpriseDingTalkLatestSyncTaskQueryKey,
          props.tenantId
        ),
        task
      )
      toast.success(t('DingTalk sync started'))
      await Promise.all([
        client.invalidateQueries({
          queryKey: dingTalkTenantQueryKey(
            enterpriseDingTalkLatestSyncTaskQueryKey,
            props.tenantId
          ),
        }),
        client.invalidateQueries({
          queryKey: dingTalkTenantQueryKey(
            enterpriseDingTalkSyncConflictsQueryKey,
            props.tenantId
          ),
        }),
      ])
    },
    onError: (error) => handleServerError(error),
  })
  const bindMutation = useMutation({
    mutationFn: async (conflict: DingTalkSyncConflict) =>
      requireServerSuccess(
        await bindDingTalkSyncConflictCandidate(
          conflict.id,
          conflict.candidate_user_id,
          props.tenantId
        )
      ),
    onSuccess: async () => {
      setConflictPagination({ ...conflictPagination, pageIndex: 0 })
      toast.success(t('DingTalk sync conflict resolved'))
      await Promise.all([
        client.invalidateQueries({
          queryKey: dingTalkTenantQueryKey(
            enterpriseDingTalkSyncConflictsQueryKey,
            props.tenantId
          ),
        }),
        client.invalidateQueries({
          queryKey: dingTalkTenantQueryKey(
            enterpriseDingTalkSyncLogsQueryKey,
            props.tenantId
          ),
        }),
      ])
    },
    onError: (error) => handleServerError(error),
  })
  const canSync =
    props.canEdit && props.config.sync_enabled && props.config.has_app_secret
  const conflictSection = (
    <>
      {props.canEdit && conflictsQuery.isPending ? (
        <LoadingState className='min-h-20' />
      ) : null}
      {conflictsQuery.isError ? (
        <ErrorState
          className='min-h-28'
          title={t('Unable to load sync conflicts')}
          onRetry={() => void conflictsQuery.refetch()}
        />
      ) : null}
      {(conflictsQuery.data?.total ?? 0) > 0 ? (
        <div className='grid gap-3'>
          <DingTalkSyncConflictList
            conflicts={conflictsQuery.data?.items ?? []}
            loading={conflictsQuery.isPending || conflictsQuery.isFetching}
            resolvingConflictId={
              bindMutation.isPending ? bindMutation.variables.id : null
            }
            onBindCandidate={(conflict) => bindMutation.mutate(conflict)}
          />
          {(conflictsQuery.data?.total ?? 0) > conflictPagination.pageSize ? (
            <DataTablePagination table={conflictTable} compact />
          ) : null}
        </div>
      ) : null}
    </>
  )

  return (
    <Card>
      <CardHeader>
        <div className='flex flex-wrap items-start justify-between gap-3'>
          <div>
            <CardTitle>{t('Address Book Sync')}</CardTitle>
            <CardDescription>
              {t(
                'Review the latest sync result and resolve issues before opening the details.'
              )}
            </CardDescription>
          </div>
          <div className='flex flex-wrap gap-2'>
            <Button
              type='button'
              variant='outline'
              size='sm'
              disabled={!props.canEdit || taskQuery.isFetching}
              onClick={() => {
                void Promise.all([
                  taskQuery.refetch(),
                  conflictsQuery.refetch(),
                  client.invalidateQueries({
                    queryKey: dingTalkTenantQueryKey(
                      enterpriseDingTalkSyncLogsQueryKey,
                      props.tenantId
                    ),
                  }),
                ])
              }}
            >
              <RefreshCw aria-hidden='true' className='size-4' />
              {t('Refresh')}
            </Button>
            <Button
              type='button'
              size='sm'
              disabled={
                !canSync ||
                syncMutation.isPending ||
                active ||
                taskQuery.isPending ||
                taskQuery.isError
              }
              onClick={() => syncMutation.mutate()}
            >
              <Play aria-hidden='true' className='size-4' />
              {active || syncMutation.isPending
                ? t('Syncing...')
                : t('Start full sync')}
            </Button>
          </div>
        </div>
      </CardHeader>
      <CardContent className='grid min-w-0 gap-4'>
        {!canSync ? (
          <p className='text-muted-foreground text-sm'>
            {t(
              'Enable address book sync and save valid DingTalk credentials before starting a sync.'
            )}
          </p>
        ) : null}
        {props.canEdit && taskQuery.isPending ? (
          <LoadingState className='min-h-28' />
        ) : null}
        {taskQuery.isError ? (
          <ErrorState
            className='min-h-28'
            title={t('Unable to load sync result')}
            onRetry={() => void taskQuery.refetch()}
          />
        ) : null}
        {props.canEdit &&
        !taskQuery.isPending &&
        !taskQuery.isError &&
        !task ? (
          <EmptyState
            className='min-h-28'
            title={t('No sync task yet')}
            description={t(
              'Run a full sync to import the DingTalk address book.'
            )}
          />
        ) : null}
        {task ? (
          <DingTalkSyncTaskResult
            key={task.id}
            task={task}
            tenantId={props.tenantId}
          >
            {conflictSection}
          </DingTalkSyncTaskResult>
        ) : (
          conflictSection
        )}
      </CardContent>
    </Card>
  )
}

function DingTalkSyncTaskResult(props: {
  task: DingTalkSyncTask
  children: ReactNode
  tenantId?: number
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [onlyFailures, setOnlyFailures] = useState(false)
  const [pagination, setPagination] = useState<PaginationState>({
    pageIndex: 0,
    pageSize: 20,
  })
  const active =
    props.task.status === 'pending' || props.task.status === 'running'
  const failureQuery = useQuery({
    queryKey: [
      ...dingTalkTenantQueryKey(
        enterpriseDingTalkSyncLogsQueryKey,
        props.tenantId
      ),
      props.task.id,
      'failures',
      props.task.failed_count,
      props.task.status,
    ],
    enabled: props.task.failed_count > 0,
    queryFn: async () =>
      requireServerSuccess(
        await listDingTalkSyncLogs({
          tenant_id: props.tenantId,
          task_id: props.task.id,
          status: 'failed',
          page: 1,
          page_size: 5,
        })
      ).data,
    refetchInterval: active ? 2000 : false,
  })
  const logsQuery = useQuery({
    queryKey: [
      ...dingTalkTenantQueryKey(
        enterpriseDingTalkSyncLogsQueryKey,
        props.tenantId
      ),
      props.task.id,
      'details',
      onlyFailures,
      pagination.pageIndex,
      pagination.pageSize,
      props.task.status,
    ],
    enabled: open,
    queryFn: async () =>
      requireServerSuccess(
        await listDingTalkSyncLogs({
          tenant_id: props.tenantId,
          task_id: props.task.id,
          status: onlyFailures ? 'failed' : undefined,
          page: pagination.pageIndex + 1,
          page_size: pagination.pageSize,
        })
      ).data,
    refetchInterval: open && active ? 2000 : false,
  })
  const table = useReactTable({
    data: logsQuery.data?.items ?? [],
    columns: [{ accessorKey: 'id' }],
    getCoreRowModel: getCoreRowModel(),
    manualPagination: true,
    rowCount: logsQuery.data?.total ?? 0,
    state: { pagination },
    onPaginationChange: setPagination,
  })

  return (
    <>
      <DingTalkSyncTaskSummary task={props.task} />
      {props.task.failed_count > 0 ? (
        <section
          aria-label={t('Sync failures')}
          className='border-destructive/40 grid min-w-0 gap-3 rounded-md border p-4'
        >
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <h3 className='text-destructive text-sm font-medium'>
              {t('Sync failures')}
            </h3>
            <Button
              type='button'
              size='sm'
              variant='outline'
              onClick={() => {
                setOnlyFailures(true)
                setPagination({ ...pagination, pageIndex: 0 })
                setOpen(true)
              }}
            >
              {t('View all failures')}
            </Button>
          </div>
          {failureQuery.isError ? (
            <ErrorState
              className='min-h-28'
              title={t('Unable to load sync details')}
              onRetry={() => void failureQuery.refetch()}
            />
          ) : (
            <DingTalkSyncLogTable
              logs={failureQuery.data?.items ?? []}
              loading={failureQuery.isPending}
              emptyMessage={t('No failed sync records')}
            />
          )}
        </section>
      ) : null}
      {props.children}
      <Collapsible
        open={open}
        onOpenChange={setOpen}
        className='min-w-0 rounded-md border'
      >
        <CollapsibleTrigger
          render={<Button type='button' variant='ghost' />}
          className='w-full justify-between rounded-b-none px-4 py-3'
        >
          {t('Sync details')}
          <ChevronDown
            aria-hidden='true'
            className={open ? 'size-4 rotate-180' : 'size-4'}
          />
        </CollapsibleTrigger>
        <CollapsibleContent className='grid min-w-0 gap-4 border-t p-4'>
          <label className='flex w-fit items-center gap-2 text-sm'>
            <Switch
              checked={onlyFailures}
              onCheckedChange={(checked) => {
                setOnlyFailures(checked)
                setPagination({ ...pagination, pageIndex: 0 })
              }}
            />
            {t('Only failures')}
          </label>
          {logsQuery.isError ? (
            <ErrorState
              className='min-h-28'
              title={t('Unable to load sync details')}
              onRetry={() => void logsQuery.refetch()}
            />
          ) : (
            <DingTalkSyncLogTable
              logs={logsQuery.data?.items ?? []}
              loading={logsQuery.isPending}
              emptyMessage={t('No sync records match this filter')}
            />
          )}
          {!logsQuery.isPending && !logsQuery.isError ? (
            <DataTablePagination table={table} compact showPageSize />
          ) : null}
        </CollapsibleContent>
      </Collapsible>
    </>
  )
}

function DingTalkSyncTaskSummary(props: { task: DingTalkSyncTask }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const task = props.task
  const summaries = task.object_summary ?? []
  const columns = [
    { key: 'created', label: t('Created records') },
    { key: 'updated', label: t('Updated records') },
    { key: 'disabled', label: t('Disabled records') },
    { key: 'unchanged', label: t('Unchanged') },
    { key: 'skipped', label: t('Skipped') },
    { key: 'failed', label: t('Failed') },
  ] as const
  const started = task.started_at
  const duration =
    task.finished_at > 0 && task.started_at > 0
      ? Math.max(0, task.finished_at - task.started_at)
      : null

  return (
    <section
      aria-label={t('Latest sync result')}
      className='grid min-w-0 gap-4 rounded-md border p-4'
    >
      <div className='flex flex-wrap items-center gap-2'>
        <h3 className='text-sm font-medium'>{t('Latest sync result')}</h3>
        <Badge variant={task.status === 'failed' ? 'destructive' : 'secondary'}>
          {t(syncStatusLabel(task.status))}
        </Badge>
        <span className='text-muted-foreground text-sm'>
          {t('Task')} #{task.id}
        </span>
        <Badge variant='outline'>
          {task.trigger_source === 'scheduled'
            ? t('Scheduled sync')
            : t('Manual sync')}
        </Badge>
        <Badge variant={task.failed_count > 0 ? 'destructive' : 'outline'}>
          {t('Failed')}: {formatNumber(task.failed_count, locale)}
        </Badge>
      </div>
      <dl className='grid gap-3 text-sm sm:grid-cols-2'>
        <div>
          <dt className='text-muted-foreground'>{t('Started at')}</dt>
          <dd>
            {started > 0
              ? new Date(started * 1000).toLocaleString(locale)
              : '-'}
          </dd>
        </div>
        <div>
          <dt className='text-muted-foreground'>{t('Duration')}</dt>
          <dd>
            {duration === null
              ? '-'
              : new Intl.NumberFormat(locale, {
                  style: 'unit',
                  unit: 'second',
                  unitDisplay: 'long',
                  maximumFractionDigits: 0,
                }).format(duration)}
          </dd>
        </div>
      </dl>
      {task.error_summary ? (
        <Alert variant='destructive'>
          <TriangleAlert aria-hidden='true' className='size-4' />
          <AlertTitle>{t('Sync failures')}</AlertTitle>
          <AlertDescription className='[overflow-wrap:anywhere] whitespace-pre-wrap'>
            {t(syncFailureLabel(task.error_summary))}
            <span className='mt-1 block text-xs'>{task.error_summary}</span>
          </AlertDescription>
        </Alert>
      ) : null}
      {summaries.length > 0 ? (
        <div className='min-w-0 overflow-x-auto'>
          <Table aria-label={t('Sync operations')}>
            <TableHeader>
              <TableRow>
                <TableHead>{t('Object')}</TableHead>
                {columns.map((column) => (
                  <TableHead key={column.key} className='text-right'>
                    {column.label}
                  </TableHead>
                ))}
              </TableRow>
            </TableHeader>
            <TableBody>
              {summaries.map((summary) => (
                <TableRow key={summary.object_type}>
                  <TableCell className='font-medium'>
                    {t(syncObjectLabel(summary.object_type))}
                  </TableCell>
                  {columns.map((column) => (
                    <TableCell
                      key={column.key}
                      className='text-right tabular-nums'
                    >
                      {formatNumber(summary[column.key], locale)}
                    </TableCell>
                  ))}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      ) : null}
      <p className='text-muted-foreground text-xs'>
        {t('Counts represent sync operations, not unique people.')}
      </p>
    </section>
  )
}

export function DingTalkSyncConflictList({
  conflicts,
  loading,
  resolvingConflictId,
  onBindCandidate,
}: {
  conflicts: DingTalkSyncConflict[]
  loading: boolean
  resolvingConflictId?: number | null
  onBindCandidate?: (conflict: DingTalkSyncConflict) => void
}) {
  const { t } = useTranslation()
  const [bindingConflict, setBindingConflict] =
    useState<DingTalkSyncConflict | null>(null)

  if (loading) {
    return <Skeleton className='h-28 w-full' />
  }

  if (conflicts.length === 0) {
    return (
      <p className='text-muted-foreground rounded-md border p-4 text-sm'>
        {t('No pending DingTalk sync conflicts.')}
      </p>
    )
  }

  return (
    <>
      <div className='rounded-md border'>
        <div className='flex items-center gap-2 border-b px-4 py-3'>
          <TriangleAlert className='size-4 text-amber-600' />
          <div className='min-w-0'>
            <h3 className='text-sm font-medium'>
              {t('Pending Sync Conflicts')}
            </h3>
            <p className='text-muted-foreground text-xs'>
              {t('Conflicting DingTalk members are not bound automatically.')}
            </p>
          </div>
        </div>
        <div className='divide-y'>
          {conflicts.map((conflict) => (
            <div
              key={conflict.id}
              className='grid gap-2 px-4 py-3 text-sm md:grid-cols-[minmax(0,1fr)_auto]'
            >
              <div className='min-w-0'>
                <div className='flex flex-wrap items-center gap-2'>
                  <span className='font-medium'>
                    {conflict.name || conflict.external_user_id}
                  </span>
                  <Badge variant='outline'>
                    {t(syncConflictTypeLabel(conflict.conflict_type))}
                  </Badge>
                </div>
                <div className='text-muted-foreground mt-1 flex flex-wrap gap-x-3 gap-y-1 text-xs'>
                  {conflict.email ? <span>{conflict.email}</span> : null}
                  {conflict.mobile ? <span>{conflict.mobile}</span> : null}
                  <span>{conflict.external_user_id}</span>
                </div>
              </div>
              <div className='text-muted-foreground text-xs md:text-right'>
                <div>
                  {conflict.candidate_user_id > 0
                    ? t('Candidate user #{{id}}', {
                        id: conflict.candidate_user_id,
                      })
                    : t('Multiple candidate users')}
                </div>
                {conflict.candidate_user_id > 0 && onBindCandidate ? (
                  <Button
                    type='button'
                    size='sm'
                    variant='outline'
                    className='mt-2'
                    disabled={resolvingConflictId === conflict.id}
                    onClick={() => setBindingConflict(conflict)}
                  >
                    <CheckCircle2 className='size-4' />
                    {resolvingConflictId === conflict.id
                      ? t('Binding...')
                      : t('Bind candidate')}
                  </Button>
                ) : null}
              </div>
            </div>
          ))}
        </div>
      </div>
      <ConfirmDialog
        title={t('Bind DingTalk identity')}
        desc={
          bindingConflict
            ? t(
                'Bind this DingTalk identity to candidate user #{{id}} and mark the conflict resolved.',
                { id: bindingConflict.candidate_user_id }
              )
            : ''
        }
        confirmText={
          bindingConflict && resolvingConflictId === bindingConflict.id
            ? t('Binding...')
            : t('Bind candidate')
        }
        open={Boolean(bindingConflict)}
        onOpenChange={(open) => {
          if (!open) setBindingConflict(null)
        }}
        isLoading={
          Boolean(bindingConflict) &&
          resolvingConflictId === bindingConflict?.id
        }
        handleConfirm={() => {
          if (!bindingConflict || !onBindCandidate) return
          onBindCandidate(bindingConflict)
          setBindingConflict(null)
        }}
      />
    </>
  )
}

function syncConflictTypeLabel(type: string) {
  switch (type) {
    case 'email':
      return 'Email conflict'
    case 'mobile':
      return 'Mobile conflict'
    case 'email_mobile':
      return 'Email and mobile conflict'
    default:
      return 'Conflict'
  }
}
