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
import { Link } from '@tanstack/react-router'
import { ChevronRight, Send } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { governanceActionLabel } from '../lib/governance-display'
import type { GovernanceNotificationItem } from '../types'

type GovernanceNotificationSummaryProps = {
  items: GovernanceNotificationItem[]
  resendPendingId?: number | null
  onResend?: (id: number) => void
}

export function GovernanceNotificationSummary(
  props: GovernanceNotificationSummaryProps
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const canConfigure = useAuthStore(
    (state) => (state.auth.user?.role ?? ROLE.GUEST) >= ROLE.SUPER_ADMIN
  )
  const groups = new Map<
    string,
    { traceId: string; actionType: string; items: GovernanceNotificationItem[] }
  >()
  for (const item of props.items) {
    const key = JSON.stringify([item.trace_id, item.action_type])
    const group = groups.get(key) ?? {
      traceId: item.trace_id,
      actionType: item.action_type,
      items: [],
    }
    group.items.push(item)
    groups.set(key, group)
  }

  if (props.items.length === 0) {
    return <span className='text-muted-foreground text-xs'>-</span>
  }

  return (
    <div className='w-72 max-w-sm space-y-2 whitespace-normal'>
      {Array.from(groups, ([key, group]) => {
        const statusCounts = new Map<string, number>()
        for (const item of group.items) {
          statusCounts.set(
            item.status,
            (statusCounts.get(item.status) ?? 0) + 1
          )
        }
        return (
          <Collapsible key={key} className='rounded-md border'>
            <CollapsibleTrigger
              render={
                <Button
                  type='button'
                  variant='ghost'
                  className='group/notification h-auto w-full justify-start gap-2 px-2 py-2 text-left whitespace-normal'
                />
              }
            >
              <ChevronRight
                aria-hidden='true'
                className='size-3.5 shrink-0 transition-transform group-data-[panel-open]/notification:rotate-90'
              />
              <span className='flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1'>
                <span className='font-medium'>
                  {governanceActionLabel(group.actionType, t)}
                </span>
                <span className='text-muted-foreground font-mono text-xs break-all'>
                  {group.traceId}
                </span>
                <span className='text-muted-foreground text-xs'>
                  {t('Notifications: {{count}}', {
                    count: formatNumber(group.items.length, locale),
                  })}
                </span>
                {Array.from(statusCounts, ([status, count]) => {
                  const display = governanceNotificationStatus(status, t)
                  return (
                    <StatusBadge
                      key={status}
                      label={t('{{status}}: {{count}}', {
                        status: display.label,
                        count: formatNumber(count, locale),
                      })}
                      variant={display.variant}
                      copyable={false}
                    />
                  )
                })}
              </span>
            </CollapsibleTrigger>
            {statusCounts.has('unconfigured') ? (
              <div className='text-muted-foreground space-y-2 px-2 pb-2 text-xs'>
                <p>
                  {t('DingTalk notifications are not configured; not sent')}
                </p>
                {canConfigure ? (
                  <Button
                    size='sm'
                    variant='outline'
                    role='link'
                    nativeButton={false}
                    render={
                      <Link
                        to='/enterprise-dingtalk'
                        search={{ tenant_id: group.items[0].tenant_id }}
                      />
                    }
                  >
                    {t('Configure DingTalk notifications')}
                  </Button>
                ) : null}
              </div>
            ) : null}
            <CollapsibleContent className='space-y-3 px-2 pb-2'>
              {statusCounts.has('unconfigured') ? (
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'After configuring enterprise notifications, you can resend these records manually.'
                  )}
                </p>
              ) : null}
              <ul className='space-y-2'>
                {group.items.map((item) => (
                  <GovernanceNotificationDelivery
                    key={item.id}
                    item={item}
                    resendPendingId={props.resendPendingId}
                    onResend={props.onResend}
                  />
                ))}
              </ul>
            </CollapsibleContent>
          </Collapsible>
        )
      })}
    </div>
  )
}

function GovernanceNotificationDelivery(props: {
  item: GovernanceNotificationItem
  resendPendingId?: number | null
  onResend?: (id: number) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const display = governanceNotificationStatus(props.item.status, t)
  const recipientKinds = new Map([
    ['requester', t('Requester')],
    ['owner', t('Owner')],
    ['member', t('Member')],
    ['admin', t('Admin')],
  ])
  const recipient =
    props.item.recipient_user_id === 0
      ? t('Admin')
      : `${recipientKinds.get(props.item.recipient_kind) ?? t('Recipient')} #${props.item.recipient_user_id}`
  const failed =
    props.item.status === 'failed' || props.item.status === 'final_failed'

  return (
    <li className='bg-muted/30 rounded-md p-2'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <span className='text-xs'>{recipient}</span>
        <StatusBadge
          label={display.label}
          variant={display.variant}
          copyable={false}
        />
        {props.item.status === 'final_failed' ||
        props.item.status === 'unconfigured' ? (
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={
              !props.onResend || props.resendPendingId === props.item.id
            }
            onClick={() => props.onResend?.(props.item.id)}
          >
            <Send data-icon='inline-start' aria-hidden='true' />
            {t('Resend')}
          </Button>
        ) : null}
      </div>
      {props.item.status === 'unconfigured' && props.item.error_reason ? (
        <p className='text-muted-foreground mt-2 text-xs break-words'>
          {t(props.item.error_reason)}
        </p>
      ) : null}
      {failed ? (
        <Collapsible className='mt-2'>
          <CollapsibleTrigger
            render={<Button type='button' variant='ghost' size='xs' />}
          >
            {t('Diagnostic details')}
          </CollapsibleTrigger>
          <CollapsibleContent className='text-muted-foreground mt-2 space-y-1 text-xs'>
            <p>
              {t('Attempt {{count}}/{{max}}', {
                count: formatNumber(props.item.attempt_count, locale),
                max: formatNumber(props.item.max_attempts, locale),
              })}
            </p>
            {props.item.error_reason ? (
              <p className='text-destructive break-words'>
                {t(props.item.error_reason)}
              </p>
            ) : null}
          </CollapsibleContent>
        </Collapsible>
      ) : null}
    </li>
  )
}

function governanceNotificationStatus(
  status: string,
  t: (key: string) => string
): { label: string; variant: StatusVariant } {
  switch (status) {
    case 'pending':
      return { label: t('Pending'), variant: 'neutral' }
    case 'sent':
      return { label: t('Sent'), variant: 'success' }
    case 'resent':
      return { label: t('Resent'), variant: 'success' }
    case 'failed':
      return { label: t('Failed'), variant: 'warning' }
    case 'final_failed':
      return { label: t('Final failed'), variant: 'danger' }
    case 'unconfigured':
      return { label: t('Not sent'), variant: 'neutral' }
    default:
      return { label: t('Unknown delivery status'), variant: 'neutral' }
  }
}
