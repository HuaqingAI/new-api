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
import { getCoreRowModel, useReactTable } from '@tanstack/react-table'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DataTablePagination } from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorMessage,
  requireServerSuccess,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import {
  decideQuotaRequest,
  enterpriseOrganizationQueryKey,
  getGovernanceNotifications,
  getGovernanceTimeline,
  getQuotaRequests,
} from '../api'
import type { QuotaRequestItem } from '../types'
import {
  GovernanceActivityCard,
  QuotaRequestTable,
} from './OrganizationRecordTables'

type OrganizationScope = { departmentId?: number; tenantId: number }

type GovernanceProps = OrganizationScope & {
  mode?: 'governance' | 'allocations'
  onResend?: (deliveryId: number) => void
  resendPendingId?: number | null
}

type DecisionDraft = {
  approvedQuota: string
  approvalReason: string
  rejectedReason: string
}

const DEFAULT_PAGE_SIZE = 20

export function OrganizationRequests(props: OrganizationScope) {
  return (
    <OrganizationRequestList
      key={`${props.tenantId}:${props.departmentId ?? 'all'}`}
      {...props}
    />
  )
}

function OrganizationRequestList(props: OrganizationScope) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const viewerId = useAuthStore((state) => state.auth.user?.id ?? 0)
  const requesterInputId = useId()
  const statusInputId = useId()
  const [view, setView] = useState<'approval' | 'history'>('approval')
  const [status, setStatus] = useState('all')
  const [requester, setRequester] = useState('')
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE)
  const [drafts, setDrafts] = useState<Record<number, DecisionDraft>>({})
  const requesterId = requester.trim() === '' ? undefined : Number(requester)
  const validRequester =
    requesterId === undefined ||
    (Number.isSafeInteger(requesterId) && requesterId > 0)
  const statusOptions = [
    { value: 'all', label: t('All statuses') },
    { value: 'submitted', label: t('Submitted') },
    { value: 'approved', label: t('Approved, awaiting fulfillment') },
    { value: 'fulfilled', label: t('Approved and fulfilled') },
    { value: 'rejected', label: t('Rejected') },
    { value: 'canceled', label: t('Canceled') },
    { value: 'expired', label: t('Expired') },
  ]
  const query = useQuery({
    queryKey: [
      ...enterpriseOrganizationQueryKey,
      'request-records',
      viewerId,
      props.tenantId,
      props.departmentId ?? 'all',
      view,
      status,
      requester,
      page,
      pageSize,
    ],
    queryFn: async () => {
      const result = requireServerSuccess(
        await getQuotaRequests({
          tenant_id: props.tenantId,
          department_id: props.departmentId,
          view,
          status: view === 'approval' ? 'submitted' : undefined,
          ...(view === 'history' && status !== 'all' ? { status } : {}),
          requester_user_id: requesterId,
          page,
          page_size: pageSize,
        })
      )
      return result.data ?? { items: [], total: 0 }
    },
    enabled: validRequester,
    meta: { errorToast: false },
  })
  const decision = useMutation({
    mutationFn: async (input: {
      item: QuotaRequestItem
      action: 'approve' | 'reject'
    }) => {
      const draft = drafts[input.item.id]
      return requireServerSuccess(
        await decideQuotaRequest(input.item.id, {
          tenant_id: input.item.tenant_id,
          action: input.action,
          ...(input.action === 'approve'
            ? {
                approved_quota: Number(
                  draft?.approvedQuota || input.item.requested_quota
                ),
                approval_reason:
                  draft?.approvalReason || t('Approved in workspace'),
              }
            : {
                rejected_reason:
                  draft?.rejectedReason || t('Rejected in workspace'),
              }),
        })
      )
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({
        queryKey: enterpriseOrganizationQueryKey,
      })
      toast.success(t('Quota request processed'))
    },
    onError: (error) => handleServerError(error),
    meta: { errorToast: false },
  })

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Quota requests and approvals')}</CardTitle>
        <CardDescription>
          {t(
            'Review requests and approval history within your existing access scope.'
          )}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <Tabs
          value={view}
          onValueChange={(value) => {
            setView(value as 'approval' | 'history')
            setPage(1)
          }}
        >
          <TabsList aria-label={t('Request view')}>
            <TabsTrigger value='approval'>
              {t('Pending my approval')}
            </TabsTrigger>
            <TabsTrigger value='history'>{t('Request history')}</TabsTrigger>
          </TabsList>
          <div className='my-3 flex flex-wrap items-end gap-3'>
            {view === 'history' ? (
              <div className='space-y-1'>
                <Label htmlFor={statusInputId}>{t('Request status')}</Label>
                <Select
                  items={statusOptions}
                  value={status}
                  onValueChange={(value) => {
                    setStatus(value ?? 'all')
                    setPage(1)
                  }}
                >
                  <SelectTrigger
                    id={statusInputId}
                    aria-label={t('Request status')}
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {statusOptions.map((option) => (
                      <SelectItem key={option.value} value={option.value}>
                        {option.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            ) : null}
            <div className='space-y-1'>
              <Label htmlFor={requesterInputId}>{t('Requester User ID')}</Label>
              <Input
                id={requesterInputId}
                className='w-48'
                inputMode='numeric'
                aria-label={t('Requester User ID')}
                aria-invalid={!validRequester}
                value={requester}
                onChange={(event) => {
                  setRequester(event.target.value)
                  setPage(1)
                }}
              />
            </div>
          </div>
          {!validRequester ? (
            <p role='alert' className='text-destructive text-sm'>
              {t('Enter a positive requester user ID.')}
            </p>
          ) : null}
          <TabsContent value={view}>
            {query.isError ? (
              <ErrorState
                description={getServerErrorMessage(query.error)}
                onRetry={() => void query.refetch()}
              />
            ) : null}
            {!query.isError && validRequester ? (
              <QuotaRequestTable
                items={query.data?.items ?? []}
                loading={query.isLoading}
                decisionDrafts={drafts}
                onDecisionDraftChange={(requestId, patch) =>
                  setDrafts((current) => {
                    const draft = current[requestId] ?? {
                      approvedQuota: '',
                      approvalReason: '',
                      rejectedReason: '',
                    }
                    return { ...current, [requestId]: { ...draft, ...patch } }
                  })
                }
                onApprove={(item) =>
                  decision.mutate({ item, action: 'approve' })
                }
                onReject={(item) => decision.mutate({ item, action: 'reject' })}
                pendingRequestId={
                  decision.isPending ? decision.variables?.item.id : null
                }
                canGovern={view === 'approval'}
                showActions={view === 'approval'}
                showDetails
              />
            ) : null}
          </TabsContent>
          {!query.isError && validRequester ? (
            <OrganizationRecordPagination
              items={query.data?.items ?? []}
              total={query.data?.total ?? 0}
              page={page}
              pageSize={pageSize}
              onPageChange={setPage}
              onPageSizeChange={(size) => {
                setPageSize(size)
                setPage(1)
              }}
            />
          ) : null}
        </Tabs>
      </CardContent>
    </Card>
  )
}

export function OrganizationGovernance(props: GovernanceProps) {
  return (
    <OrganizationGovernanceList
      key={`${props.tenantId}:${props.departmentId ?? 'all'}:${props.mode ?? 'governance'}`}
      {...props}
    />
  )
}

function OrganizationGovernanceList(props: GovernanceProps) {
  const { t } = useTranslation()
  const viewerId = useAuthStore((state) => state.auth.user?.id ?? 0)
  const allocations = props.mode === 'allocations'
  const [view, setView] = useState(
    allocations ? 'quota_allocation' : 'timeline'
  )
  const [source, setSource] = useState('all')
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE)
  const sourceOptions = [
    { value: 'all', label: t('All record types') },
    { value: 'admin_action', label: t('Administrative actions') },
    { value: 'quota_request', label: t('Quota requests') },
    { value: 'quota_allocation', label: t('Member wallet allocations') },
    { value: 'budget_delegation', label: t('Department budget delegations') },
  ]
  const notifications = view === 'notifications'
  const sourceType = allocations ? view : source
  const params = {
    tenant_id: props.tenantId,
    department_id: props.departmentId,
    source_type: sourceType === 'all' ? undefined : sourceType,
    page,
    page_size: pageSize,
  }
  const timeline = useQuery({
    queryKey: [
      ...enterpriseOrganizationQueryKey,
      'governance-records',
      viewerId,
      params,
    ],
    queryFn: async () =>
      requireServerSuccess(await getGovernanceTimeline(params)).data,
    enabled: !notifications,
    meta: { errorToast: false },
  })
  const deliveries = useQuery({
    queryKey: [
      ...enterpriseOrganizationQueryKey,
      'notification-records',
      viewerId,
      params,
    ],
    queryFn: async () =>
      requireServerSuccess(await getGovernanceNotifications(params)).data,
    enabled: notifications,
    meta: { errorToast: false },
  })
  const activeQuery = notifications ? deliveries : timeline
  const scopeDescription = allocations
    ? t(
        'Review wallet allocations and department budget delegations within your existing access scope.'
      )
    : t(
        'Review governance actions and notification delivery separately within your existing access scope.'
      )

  return (
    <div className='space-y-3'>
      <Tabs
        value={view}
        onValueChange={(value) => {
          setView(String(value))
          setPage(1)
        }}
      >
        <TabsList
          aria-label={
            allocations ? t('Allocation records') : t('Governance records')
          }
        >
          {allocations ? (
            <>
              <TabsTrigger value='quota_allocation'>
                {t('Member wallet allocations')}
              </TabsTrigger>
              <TabsTrigger value='budget_delegation'>
                {t('Department budget delegations')}
              </TabsTrigger>
            </>
          ) : (
            <>
              <TabsTrigger value='timeline'>
                {t('Governance timeline')}
              </TabsTrigger>
              <TabsTrigger value='notifications'>
                {t('Notification delivery')}
              </TabsTrigger>
            </>
          )}
        </TabsList>
        {!allocations ? (
          <Select
            items={sourceOptions}
            value={source}
            onValueChange={(value) => {
              setSource(value ?? 'all')
              setPage(1)
            }}
          >
            <SelectTrigger aria-label={t('Record type')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {sourceOptions.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : null}
        <TabsContent value={view}>
          {activeQuery.isError ? (
            <ErrorState
              description={getServerErrorMessage(activeQuery.error)}
              onRetry={() => void activeQuery.refetch()}
            />
          ) : (
            <GovernanceActivityCard
              timelineItems={notifications ? [] : (timeline.data?.items ?? [])}
              notificationItems={
                notifications ? (deliveries.data?.items ?? []) : []
              }
              loading={activeQuery.isLoading}
              scopeDescription={scopeDescription}
              showTime
              onResend={props.onResend}
              resendPendingId={props.resendPendingId}
            />
          )}
        </TabsContent>
      </Tabs>
      {!activeQuery.isError ? (
        <OrganizationRecordPagination
          items={activeQuery.data?.items ?? []}
          total={activeQuery.data?.total ?? 0}
          page={page}
          pageSize={pageSize}
          onPageChange={setPage}
          onPageSizeChange={(size) => {
            setPageSize(size)
            setPage(1)
          }}
        />
      ) : null}
    </div>
  )
}

function OrganizationRecordPagination(props: {
  items: unknown[]
  total: number
  page: number
  pageSize: number
  onPageChange: (page: number) => void
  onPageSizeChange: (pageSize: number) => void
}) {
  const table = useReactTable({
    data: props.items,
    columns: [],
    getCoreRowModel: getCoreRowModel(),
    manualPagination: true,
    rowCount: props.total,
    state: {
      pagination: { pageIndex: props.page - 1, pageSize: props.pageSize },
    },
    onPaginationChange: (updater) => {
      const next =
        typeof updater === 'function'
          ? updater({ pageIndex: props.page - 1, pageSize: props.pageSize })
          : updater
      if (next.pageSize !== props.pageSize) {
        props.onPageSizeChange(Math.min(next.pageSize, 100))
        return
      }
      props.onPageChange(next.pageIndex + 1)
    },
  })
  return <DataTablePagination table={table} compact showPageSize />
}
