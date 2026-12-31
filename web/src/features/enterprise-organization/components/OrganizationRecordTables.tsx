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
import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { StatusBadge, type StatusVariant } from '@/components/status-badge'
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
import { FieldDescription } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatTimestamp } from '@/lib/format'

import {
  governanceActionLabel,
  governanceSourceTypeLabel,
} from '../lib/governance-display'
import { QuotaAmountDisplay, QuotaAmountInput } from '../quota-amount-controls'
import {
  enterpriseBudgetStatusLabel,
  formatBudgetType,
} from '../quota-request-budget-display'
import type {
  GovernanceTimelineItem,
  QuotaRequestDecisionDraft,
  QuotaRequestItem,
} from '../types'
import { EnterpriseUserDisplay } from './EnterpriseUserDisplay'
import { GovernanceTargetDisplay } from './GovernanceTargetDisplay'
import { HoseQuotaRequestLinkDisplay } from './HoseQuotaRequestLinkDisplay'

export function GovernanceActivityCard({
  timelineItems,
  loading,
  scopeDescription,
  showTime = false,
}: {
  scopeDescription?: string
  showTime?: boolean
  timelineItems: GovernanceTimelineItem[]
  loading: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  if (loading) {
    return <Skeleton className='h-48 w-full' />
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Governance timeline')}</CardTitle>
        <CardDescription>
          {t(
            scopeDescription ??
              'Trace governance actions and DingTalk delivery state for the current department.'
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className='space-y-4'>
        {timelineItems.length === 0 ? (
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
                <TableHead>{t('Type')}</TableHead>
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
                const showQuotaDelta =
                  item.quota_delta !== 0 ||
                  (item.source_type !== 'admin_action' &&
                    item.requested_quota == null)
                const total = item.notification_delivery?.total ?? 0
                const sent = item.notification_delivery?.sent ?? 0
                let deliveryLabel = t('Not sent')
                let deliveryVariant: StatusVariant = 'neutral'
                if (total === 0) {
                  deliveryLabel = '—'
                } else if (sent === total) {
                  deliveryLabel = t('Sent')
                  deliveryVariant = 'success'
                } else if (sent > 0) {
                  deliveryLabel = t('Sent {{sent}}/{{total}}', {
                    sent: formatNumber(sent, locale),
                    total: formatNumber(total, locale),
                  })
                  deliveryVariant = 'warning'
                }
                return (
                  <TableRow key={item.trace_id}>
                    {showTime ? (
                      <TableCell className='whitespace-nowrap'>
                        {item.occurred_at
                          ? formatTimestamp(item.occurred_at)
                          : '-'}
                      </TableCell>
                    ) : null}
                    <TableCell>
                      {governanceSourceTypeLabel(item.source_type, t)}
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
                      {showQuotaDelta ? (
                        <QuotaAmountDisplay quota={item.quota_delta} />
                      ) : null}
                      {!showQuotaDelta && item.requested_quota == null
                        ? '-'
                        : null}
                      {item.requested_quota != null ? (
                        <div
                          className={
                            showQuotaDelta
                              ? 'text-muted-foreground mt-2 space-y-0.5 text-xs'
                              : 'space-y-0.5'
                          }
                        >
                          <div className='text-muted-foreground text-xs'>
                            {t('Requested Quota')}
                          </div>
                          <QuotaAmountDisplay
                            quota={item.requested_quota}
                            className={showQuotaDelta ? 'text-xs' : undefined}
                          />
                        </div>
                      ) : null}
                    </TableCell>
                    <TableCell>
                      <Badge variant='secondary'>
                        {item.status === 'recorded'
                          ? t('Recorded')
                          : enterpriseBudgetStatusLabel(item.status, t)}
                      </Badge>
                    </TableCell>
                    <TableCell>
                      <StatusBadge
                        label={deliveryLabel}
                        variant={deliveryVariant}
                        copyable={false}
                      />
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        )}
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
  decisionDrafts: Record<number, QuotaRequestDecisionDraft>
  onDecisionDraftChange: (
    requestId: number,
    patch: Partial<QuotaRequestDecisionDraft>
  ) => void
  onApprove: (item: QuotaRequestItem) => void
  onReject: (item: QuotaRequestItem) => void
  pendingRequestId?: number | null
  canGovern: boolean
  showActions?: boolean
  showDetails?: boolean
}) {
  const { t, i18n } = useTranslation()
  const decisionNoteId = useId()
  const defaultApprovalReasons = new Set([
    'Approved in workspace',
    '工作区内已批准',
    '已在工作區核准',
    '工作區內已核准',
  ])
  const defaultRejectionReasons = new Set([
    'Rejected in workspace',
    '工作区内已拒绝',
    '已在工作區拒絕',
    '工作區內已拒絕',
  ])
  for (const language of Object.keys(i18n.options.resources ?? {})) {
    const approved = i18n.getResource(
      language,
      'translation',
      'Approved in workspace'
    )
    const rejected = i18n.getResource(
      language,
      'translation',
      'Rejected in workspace'
    )
    if (typeof approved === 'string') defaultApprovalReasons.add(approved)
    if (typeof rejected === 'string') defaultRejectionReasons.add(rejected)
  }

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
          <TableHead>{t('Hose application')}</TableHead>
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
            decisionReason: '',
          }
          const actionable = canGovern && item.status === 'submitted'
          let approvalReason = item.approval_reason || '-'
          if (defaultApprovalReasons.has(item.approval_reason)) {
            approvalReason = t('Approved')
          } else if (defaultRejectionReasons.has(item.approval_reason)) {
            approvalReason = t('Rejected')
          }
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
              <TableCell>
                <HoseQuotaRequestLinkDisplay link={item.hose_link} />
              </TableCell>
              {showDetails ? (
                <>
                  <TableCell className='max-w-64 break-words whitespace-normal'>
                    {item.request_reason || '-'}
                  </TableCell>
                  <TableCell>
                    <EnterpriseUserDisplay
                      displayName={item.approver_display_name}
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
                    {approvalReason}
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
                        onClick={() => {
                          if (!draft.decisionReason.trim()) {
                            toast.error(
                              t(
                                'Rejected requests must include a reject reason'
                              )
                            )
                            return
                          }
                          onReject(item)
                        }}
                      >
                        {t('Reject')}
                      </Button>
                    </div>
                    <div className='space-y-1'>
                      <Label htmlFor={`${decisionNoteId}-${item.id}`}>
                        {t('Decision note')}
                      </Label>
                      <Input
                        id={`${decisionNoteId}-${item.id}`}
                        value={draft.decisionReason}
                        onChange={(event) =>
                          onDecisionDraftChange(item.id, {
                            decisionReason: event.target.value,
                          })
                        }
                        disabled={!actionable}
                        placeholder={t('Decision note')}
                        aria-label={t('Decision note')}
                        aria-describedby={`${decisionNoteId}-${item.id}-description`}
                      />
                      <FieldDescription
                        id={`${decisionNoteId}-${item.id}-description`}
                        className='text-xs'
                      >
                        {t('Optional for approval; required for rejection')}
                      </FieldDescription>
                    </div>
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
