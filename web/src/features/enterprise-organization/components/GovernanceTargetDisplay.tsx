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
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'

import type { GovernanceTimelineTarget } from '../types'
import { EnterpriseUserDisplay } from './EnterpriseUserDisplay'

export function GovernanceTargetDisplay(props: {
  target: GovernanceTimelineTarget
}) {
  const { t } = useTranslation()
  const target = props.target
  const hasUser = Boolean(
    target.user_id || target.username || target.display_name
  )
  const userObject =
    !target.object_type ||
    target.object_type === 'enterprise_user_department' ||
    target.object_type === 'enterprise_department_member' ||
    target.object_type === 'enterprise_department_role'

  if (hasUser && userObject) {
    return (
      <EnterpriseUserDisplay
        displayName={target.display_name}
        username={target.username}
        userId={target.user_id || null}
      />
    )
  }

  let label = t('Object')
  switch (target.object_type) {
    case 'enterprise_user_department':
      label = t('Department membership')
      break
    case 'enterprise_department_member':
      label = t('Department member')
      break
    case 'enterprise_department_role':
      label = t('Department role')
      break
    case 'enterprise_department':
      label = t('Department')
      break
    case 'enterprise_department_budget':
      label = t('Budget Pool')
      break
    case 'enterprise_budget_delegation':
      label = t('Budget delegation')
      break
    case 'enterprise_quota_request':
      label = t('Quota request')
      break
    case 'enterprise_quota_allocation':
      label = t('Quota allocation')
      break
    case 'enterprise_dingtalk_config':
      label = t('DingTalk configuration')
      break
    case 'enterprise_dingtalk_sync_task':
      label = t('DingTalk sync task')
      break
    case 'enterprise_dingtalk_sync_conflict':
      label = t('DingTalk sync conflict')
      break
    case 'enterprise_usage_report_job':
      label = t('Usage report')
      break
    case 'enterprise_alert_rule':
      label = t('Alert rule')
      break
    case 'enterprise_alert_delivery':
      label = t('Alert notification')
      break
    case 'enterprise_governance_notification_delivery':
      label = t('Governance notification')
      break
  }

  let objectId = target.object_id
  let objectName = target.object_name?.trim() || ''
  const departmentObject =
    target.object_type === 'enterprise_department' ||
    (!target.object_type && target.department_id > 0)
  if (departmentObject) {
    label = t('Department')
    objectId ||= String(target.department_id || '')
    objectName ||= target.department_name
  }

  if (!objectId && !objectName && !hasUser && !target.department_id) {
    return <span className='text-muted-foreground'>{t('Unknown target')}</span>
  }

  let identity = objectName
  if (objectId) {
    identity = objectName ? `${objectName} · #${objectId}` : `#${objectId}`
  }
  const department = target.department_name
    ? `${target.department_name} · #${target.department_id}`
    : `#${target.department_id}`

  return (
    <div className='flex min-w-[180px] flex-col gap-1.5'>
      <div className='flex items-center gap-2'>
        <Badge variant='outline'>{label}</Badge>
        {identity ? <span className='font-medium'>{identity}</span> : null}
      </div>
      {hasUser ? (
        <EnterpriseUserDisplay
          displayName={target.display_name}
          username={target.username}
          userId={target.user_id || null}
        />
      ) : null}
      {!departmentObject && target.department_id > 0 ? (
        <span className='text-muted-foreground' data-table-text='secondary'>
          {t('Department: {{department}}', { department })}
        </span>
      ) : null}
    </div>
  )
}
