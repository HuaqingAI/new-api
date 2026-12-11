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

import { Coins, History } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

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
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from '@/components/ui/empty'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatTimestamp } from '@/lib/format'

import { governanceActionLabel } from '../lib/governance-display'
import { QuotaAmountDisplay, QuotaAmountInput } from '../quota-amount-controls'
import {
  enterpriseBudgetStatusLabel,
  formatBudgetType,
} from '../quota-request-budget-display'
import type {
  GovernanceNotificationItem,
  GovernanceTimelineItem,
  QuotaRequestItem,
} from '../types'
import { EnterpriseUserDisplay } from './EnterpriseUserDisplay'
import { GovernanceNotificationSummary } from './GovernanceNotificationSummary'
import { GovernanceTargetDisplay } from './GovernanceTargetDisplay'

export function GovernanceActivityCard({
  timelineItems,
  notificationItems,
  loading,
  resendPendingId,
  onResend,
  scopeDescription,
  showTime = false,
}: {
  scopeDescription?: string
  showTime?: boolean
  timelineItems: GovernanceTimelineItem[]
  notificationItems: GovernanceNotificationItem[]
  loading: boolean
  resendPendingId?: number | null
  onResend?: (deliveryId: number) => void
}) {
  const { t } = useTranslation()
  const notificationsByTrace = useMemo(() => {
    const map = new Map<string, GovernanceNotificationItem[]>()
    for (const item of notificationItems) {
      const current = map.get(item.trace_id) ?? []
      current.push(item)
      map.set(item.trace_id, current)
    }
    return map
  }, [notificationItems])
  const timelineTraceIds = useMemo(
    () => new Set(timelineItems.map((item) => item.trace_id)),
    [timelineItems]
  )

  if (loading) {
    return <Skeleton className='h-48 w-full' />
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>
          {t('Governance Timeline and Notification Delivery')}
        </CardTitle>
        <CardDescription>
          {t(
            scopeDescription ??
              'Trace governance actions and DingTalk delivery state for the current department.'
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className='space-y-4'>
        {timelineItems.length === 0 && notificationItems.length === 0 ? (
          <Empty className='min-h-[180px] border'>
            <EmptyHeader>
              <EmptyMedia variant='icon'>
                <History className='size-4' />
              </EmptyMedia>
              <EmptyTitle>{t('No governance activity yet')}</EmptyTitle>
              <EmptyDescription>
                {t(
                  'Governance actions and notification delivery records will appear here after requests, approvals, allocations, or reclamation actions are completed.'
                )}
              </EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                {showTime ? <TableHead>{t('Time')}</TableHead> : null}
                <TableHead>{t('Trace ID')}</TableHead>
                <TableHead>{t('Action')}</TableHead>
                <TableHead>{t('Actor')}</TableHead>
                <TableHead>{t('Target')}</TableHead>
                <TableHead>{t('Quota Change')}</TableHead>
                <TableHead>{t('Processing Result')}</TableHead>
                <TableHead>{t('Notification Delivery')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {timelineItems.map((item) => {
                const deliveries = notificationsByTrace.get(item.trace_id) ?? []
                return (
                  <TableRow key={`${item.source_type}-${item.source_id}`}>
                    {showTime ? (
                      <TableCell className='whitespace-nowrap'>
                        {item.occurred_at
                          ? formatTimestamp(item.occurred_at)
                          : '-'}
                      </TableCell>
                    ) : null}
                    <TableCell>
                      <div className='flex min-w-[180px] flex-col gap-1'>
                        <span className='font-mono text-xs'>
                          {item.trace_id}
                        </span>
                        <span className='text-muted-foreground text-xs'>
                          {item.source_type} #{item.source_id}
                        </span>
                      </div>
                    </TableCell>
                    <TableCell>
                      {governanceActionLabel(item.action_type, t)}
                    </TableCell>
                    <TableCell>
                      <EnterpriseUserDisplay
                        displayName={item.actor_display_name || item.actor_name}
                        username={item.actor_username}
                        userId={item.actor_id || null}
                      />
                    </TableCell>
                    <TableCell>
                      <GovernanceTargetDisplay target={item.target} />
                    </TableCell>
                    <TableCell>
                      <QuotaAmountDisplay quota={item.quota_delta} />
                    </TableCell>
                    <TableCell>
                      <Badge variant='secondary'>
                        {item.status === 'recorded'
                          ? t('Recorded')
                          : enterpriseBudgetStatusLabel(item.status, t)}
                      </Badge>
                    </TableCell>
                    <TableCell>
                      <GovernanceNotificationSummary
                        items={deliveries}
                        resendPendingId={resendPendingId}
                        onResend={onResend}
                      />
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        )}
        {notificationItems.some(
          (item) => !timelineTraceIds.has(item.trace_id)
        ) ? (
          <GovernanceNotificationSummary
            items={notificationItems.filter(
              (item) => !timelineTraceIds.has(item.trace_id)
            )}
            resendPendingId={resendPendingId}
            onResend={onResend}
          />
        ) : null}
      </CardContent>
    </Card>
  )
}

export function QuotaRequestTable({
  items,
  loading,
  decisionDrafts,
  onDecisionDraftChange,
  onApprove,
  onReject,
  pendingRequestId,
  canGovern,
  showActions = true,
  showDetails = false,
}: {
  items: QuotaRequestItem[]
  loading: boolean
  decisionDrafts: Record<
    number,
    {
      approvedQuota: string
      approvalReason: string
      rejectedReason: string
    }
  >
  onDecisionDraftChange: (
    requestId: number,
    patch: Partial<{
      approvedQuota: string
      approvalReason: string
      rejectedReason: string
    }>
  ) => void
  onApprove: (item: QuotaRequestItem) => void
  onReject: (item: QuotaRequestItem) => void
  pendingRequestId?: number | null
  canGovern: boolean
  showActions?: boolean
  showDetails?: boolean
}) {
  const { t } = useTranslation()

  if (loading) {
    return <Skeleton className='h-32 w-full' />
  }
  if (items.length === 0) {
    return (
      <Empty className='min-h-[180px] border'>
        <EmptyHeader>
          <EmptyMedia variant='icon'>
            <Coins className='size-4' />
          </EmptyMedia>
          <EmptyTitle>{t('No quota requests yet')}</EmptyTitle>
          <EmptyDescription>
            {t(
              'Requests will appear here after employees choose a target department budget pool and submit a quota request.'
            )}
          </EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  }

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t('Requester')}</TableHead>
          <TableHead>{t('Target Department')}</TableHead>
          <TableHead>{t('Target Budget Pool')}</TableHead>
          <TableHead>{t('Requested Quota')}</TableHead>
          <TableHead>{t('Approved Quota')}</TableHead>
          <TableHead>{t('Fulfillment')}</TableHead>
          <TableHead>{t('Status')}</TableHead>
          {showDetails ? (
            <>
              <TableHead>{t('Request Reason')}</TableHead>
              <TableHead>{t('Approver')}</TableHead>
              <TableHead>{t('Submitted At')}</TableHead>
              <TableHead>{t('Processed At')}</TableHead>
              <TableHead>{t('Approval Reason')}</TableHead>
            </>
          ) : null}
          {showActions !== false ? <TableHead>{t('Actions')}</TableHead> : null}
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => {
          const draft = decisionDrafts[item.id] ?? {
            approvedQuota: String(item.requested_quota),
            approvalReason: '',
            rejectedReason: '',
          }
          const actionable = canGovern && item.status === 'submitted'
          return (
            <TableRow key={item.id}>
              <TableCell>
                <EnterpriseUserDisplay
                  displayName={item.requester_display_name}
                  username={item.requester_username}
                  userId={item.requester_user_id}
                />
              </TableCell>
              <TableCell>
                {item.department_name || `#${item.department_id}`}
              </TableCell>
              <TableCell>
                <div className='min-w-[180px] space-y-1'>
                  <div className='font-medium'>
                    {item.budget_name ||
                      t('Budget #{{budgetId}}', {
                        budgetId: item.department_budget_id,
                      })}
                  </div>
                  <div className='text-muted-foreground flex flex-wrap gap-x-2 gap-y-1 text-xs'>
                    <span>{formatBudgetType(item.budget_type ?? '', t)}</span>
                    <span>
                      {t('Budget organization: {{organization}}', {
                        organization:
                          item.budget_scope_type === 'public'
                            ? t('Public budget pool')
                            : item.budget_department_name ||
                              item.department_name ||
                              t('Department #{{id}}', {
                                id:
                                  item.budget_department_id ??
                                  item.department_id,
                              }),
                      })}
                    </span>
                  </div>
                </div>
              </TableCell>
              <TableCell>
                <QuotaAmountDisplay quota={item.requested_quota} />
              </TableCell>
              <TableCell>
                {item.approved_quota ? (
                  <QuotaAmountDisplay quota={item.approved_quota} />
                ) : (
                  '-'
                )}
              </TableCell>
              <TableCell>
                {item.allocation_id
                  ? t('Allocation #{{id}}', { id: item.allocation_id })
                  : '-'}
              </TableCell>
              <TableCell>
                <Badge variant='secondary'>
                  {enterpriseBudgetStatusLabel(item.status, t)}
                </Badge>
              </TableCell>
              {showDetails ? (
                <>
                  <TableCell className='max-w-64 break-words whitespace-normal'>
                    {item.request_reason || '-'}
                  </TableCell>
                  <TableCell>
                    <EnterpriseUserDisplay
                      username={item.approver_username}
                      userId={item.approver_user_id || null}
                    />
                  </TableCell>
                  <TableCell className='whitespace-nowrap'>
                    {item.submitted_at
                      ? formatTimestamp(item.submitted_at)
                      : '-'}
                  </TableCell>
                  <TableCell className='whitespace-nowrap'>
                    {item.processed_at
                      ? formatTimestamp(item.processed_at)
                      : '-'}
                  </TableCell>
                  <TableCell className='max-w-64 break-words whitespace-normal'>
                    {item.approval_reason || '-'}
                  </TableCell>
                </>
              ) : null}
              {showActions !== false ? (
                <TableCell>
                  <div className='flex min-w-[360px] flex-col gap-2'>
                    <div className='flex flex-wrap items-start gap-2'>
                      <QuotaAmountInput
                        className='w-[220px] flex-none'
                        value={draft.approvedQuota}
                        onChange={(value) =>
                          onDecisionDraftChange(item.id, {
                            approvedQuota: value,
                          })
                        }
                        disabled={!actionable}
                        ariaLabel={t('Approved Quota')}
                      />
                      <Button
                        type='button'
                        size='sm'
                        variant='outline'
                        disabled={!actionable || pendingRequestId === item.id}
                        onClick={() => onApprove(item)}
                      >
                        {t('Approve')}
                      </Button>
                      <Button
                        type='button'
                        size='sm'
                        variant='outline'
                        disabled={!actionable || pendingRequestId === item.id}
                        onClick={() => onReject(item)}
                      >
                        {t('Reject')}
                      </Button>
                    </div>
                    <Input
                      value={draft.approvalReason}
                      onChange={(event) =>
                        onDecisionDraftChange(item.id, {
                          approvalReason: event.target.value,
                        })
                      }
                      disabled={!actionable}
                      placeholder={t('Approval reason is required')}
                      aria-label={t('Approval reason is required')}
                    />
                    <Input
                      value={draft.rejectedReason}
                      onChange={(event) =>
                        onDecisionDraftChange(item.id, {
                          rejectedReason: event.target.value,
                        })
                      }
                      disabled={!actionable}
                      placeholder={t(
                        'Rejected requests must include a reject reason'
                      )}
                      aria-label={t(
                        'Rejected requests must include a reject reason'
                      )}
                    />
                  </div>
                </TableCell>
              ) : null}
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}
