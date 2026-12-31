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
export function syncObjectLabel(type: string): string {
  switch (type) {
    case 'department':
      return 'Departments'
    case 'user':
      return 'Users'
    case 'membership':
      return 'Department membership'
    case 'owner':
      return 'Department owner'
    case 'conflict':
      return 'Conflict'
    case 'task':
      return 'Task'
    default:
      return type
  }
}

export function syncStatusLabel(status: string): string {
  switch (status) {
    case 'pending':
      return 'Pending'
    case 'running':
      return 'Running'
    case 'succeeded':
      return 'Succeeded'
    case 'success':
      return 'Success'
    case 'failed':
      return 'Failed'
    case 'skipped':
      return 'Skipped'
    case 'warning':
      return 'Warning'
    default:
      return status
  }
}

export function syncActionLabel(action: string): string {
  switch (action) {
    case 'created':
      return 'Created records'
    case 'updated':
      return 'Updated records'
    case 'disabled':
      return 'Disabled records'
    case 'skipped':
      return 'Skipped'
    case 'failed':
      return 'Failed'
    case 'conflict_pending':
      return 'Pending'
    default:
      return action
  }
}

export function syncMessageLabel(message: string): string {
  switch (message) {
    case 'department_unchanged':
    case 'membership_unchanged':
    case 'owner_fact_unchanged':
    case 'user_identity_unchanged':
      return 'No changes'
    case 'department_created':
      return 'Department created'
    case 'department_updated':
      return 'Department updated'
    case 'department_disabled':
      return 'Department disabled'
    case 'department_missing_required_fields':
      return 'Missing required department information'
    case 'user_created':
      return 'User created'
    case 'user_identity_updated':
      return 'DingTalk identity updated'
    case 'user_conflict_pending':
      return 'Identity conflict requires review'
    case 'departed_user_disabled':
      return 'Departed user disabled'
    case 'membership_created':
      return 'Department membership created'
    case 'membership_updated':
      return 'Department membership updated'
    case 'membership_left_or_transferred':
      return 'Department membership ended'
    case 'owner_fact_created':
      return 'Department owner created'
    case 'owner_fact_updated':
      return 'Department owner updated'
    case 'owner_fact_inactivated':
      return 'Department owner disabled'
    default:
      return message
  }
}

export function syncFailureLabel(message: string): string {
  switch (message) {
    case 'access_token_failed':
      return 'Unable to obtain a DingTalk access token'
    case 'department_list_failed':
    case 'department_users_failed':
      return 'Unable to fetch the DingTalk address book'
    case 'department_create_failed':
    case 'department_update_failed':
    case 'department_disable_failed':
    case 'department_name_history_parse_failed':
    case 'department_name_history_update_failed':
      return 'Unable to save department information'
    case 'user_identity_create_failed':
    case 'user_identity_update_failed':
    case 'user_create_failed':
      return 'Unable to save DingTalk identity information'
    case 'membership_create_failed':
    case 'membership_update_failed':
    case 'membership_disable_failed':
      return 'Unable to save department membership'
    case 'owner_fact_upsert_failed':
    case 'owner_fact_disable_failed':
      return 'Unable to save department owner information'
    case 'user_conflict_lookup_failed':
    case 'user_conflict_record_failed':
      return 'Unable to check for identity conflicts'
    case 'departed_user_verification_failed':
      return 'Unable to verify departed users'
    case 'departed_user_disable_failed':
      return 'Unable to disable departed users'
    case 'bound_user_lookup_failed':
    case 'identity_lookup_failed':
    case 'department_lookup_failed':
    case 'membership_lookup_failed':
    case 'owner_fact_lookup_failed':
    case 'stale_department_query_failed':
    case 'stale_membership_query_failed':
    case 'stale_owner_query_failed':
    case 'departed_user_lookup_failed':
    case 'departed_user_query_failed':
      return 'Unable to load existing directory data'
    default:
      return 'Sync failed'
  }
}
