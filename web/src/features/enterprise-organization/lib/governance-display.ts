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
export function governanceSourceTypeLabel(
  sourceType: string,
  t: (key: string) => string
): string {
  switch (sourceType) {
    case 'admin_action':
      return t('Administrative actions')
    case 'quota_request':
      return t('Quota requests')
    case 'quota_allocation':
      return t('Member wallet allocations')
    case 'budget_delegation':
      return t('Department budget delegations')
    default:
      return t('Unknown')
  }
}

export function governanceActionLabel(
  actionType: string,
  t: (key: string) => string
) {
  const labels: Record<string, string> = {
    'enterprise.organization.membership.replace': 'Membership replaced',
    'enterprise.organization.membership.add': 'Membership added',
    'enterprise.organization.membership.disable': 'Membership disabled',
    'enterprise.organization.membership.restore': 'Membership restored',
    'enterprise.organization.membership.rename': 'Membership renamed',
    'enterprise.organization.department_admin.grant':
      'Department admin granted',
    'enterprise.organization.department_admin.revoke':
      'Department admin revoked',
    'enterprise.organization.department_owner.manual_grant':
      'Department owner granted',
    'enterprise.organization.department_owner.manual_grant.revoke':
      'Department owner grant revoked',
    'enterprise.organization.department_owner.manual_deny':
      'Department owner denied',
    'enterprise.organization.department_owner.manual_deny.revoke':
      'Department owner denial revoked',
    'enterprise.organization.department_owner.dingtalk_sync.update':
      'DingTalk owner sync updated',
    'enterprise.organization.department_owner.resolution.denied':
      'Department owner resolution denied',
    'enterprise.dingtalk.config.set': 'DingTalk configuration updated',
    'enterprise.dingtalk.connectivity.test': 'DingTalk connectivity tested',
    'enterprise.dingtalk.sync.start': 'DingTalk sync started',
    'enterprise.dingtalk.sync_conflict.bind_candidate':
      'DingTalk sync conflict candidate bound',
    'enterprise.usage.report.set': 'Usage report configured',
    'enterprise.organization.department_budget.create':
      'Department budget created',
    'enterprise.organization.department_budget.reject':
      'Department budget rejected',
    'enterprise.organization.department_budget.pause':
      'Department budget paused',
    'enterprise.organization.department_budget.resume':
      'Department budget resumed',
    'enterprise.organization.department_budget.resize':
      'Department budget resized',
    'enterprise.organization.department_budget.resize.reject':
      'Department budget resize rejected',
    'enterprise.organization.public_budget.create':
      'Public budget pool created',
    'enterprise.organization.public_budget.pause': 'Budget pool paused',
    'enterprise.organization.public_budget.resume': 'Budget pool resumed',
    'enterprise.organization.public_budget.resize': 'Budget pool resized',
    'enterprise.organization.budget_delegation.create':
      'Budget delegation created',
    'enterprise.organization.budget_delegation.supersede':
      'Budget delegation adjusted',
    'enterprise.organization.budget_delegation.revoke':
      'Budget delegation revoked',
    'enterprise.organization.budget_delegation.reject':
      'Budget delegation rejected',
    'enterprise.organization.quota_request.submit': 'Quota request submitted',
    'enterprise.organization.quota_request.approve': 'Quota request approved',
    'enterprise.organization.quota_request.reject': 'Quota request rejected',
    'enterprise.organization.quota_request.cancel': 'Quota request cancelled',
    'enterprise.organization.quota_request.expire': 'Quota request expired',
    'enterprise.organization.quota_allocation.create': 'Allocation created',
    'enterprise.organization.quota_allocation.reclaim': 'Allocation reclaimed',
    'enterprise.organization.quota_allocation.cancel': 'Allocation cancelled',
    'enterprise.organization.quota_allocation.revoke': 'Allocation revoked',
    'enterprise.organization.quota_allocation.balance_expiry_task':
      'Allocation expired',
    'enterprise.organization.quota_allocation.wallet_state_sync_task':
      'Allocation revoked',
    'enterprise.organization.quota_allocation.supersede': 'Allocation adjusted',
    'enterprise.organization.quota_allocation.supersede.create':
      'Allocation created',
    'enterprise.alert.rule.save': 'Alert rule saved',
    'enterprise.alert.rule.delete': 'Alert rule deleted',
    'enterprise.alert.delivery.resend': 'Alert delivery resent',
  }
  return t(labels[actionType] ?? 'Unknown governance action')
}
