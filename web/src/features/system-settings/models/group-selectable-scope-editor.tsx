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
import { Pencil } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { TruncatedCell } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  UserDepartmentScopeFields,
  type UserDepartmentScopeValue,
} from '@/components/user-department-scope-fields'
import { useUserDepartmentScopeSubjects } from '@/hooks/use-user-department-scope-subjects'

import type { GroupSelectableScope } from './group-selection-scope'

export function GroupSelectableScopeEditor(props: {
  groupName: string
  selectable: boolean
  scope: GroupSelectableScope
  onChange: (selectable: boolean, scope: GroupSelectableScope) => void
}) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState<UserDepartmentScopeValue | null>(null)
  const targeted = props.selectable && props.scope.mode === 'targeted'
  const openEditor = () => {
    setDraft({
      mode: 'targeted',
      userIds: props.scope.user_ids,
      departmentIds: props.scope.department_ids,
    })
  }
  let scopeLabel = t('Not selectable')
  if (props.selectable) {
    scopeLabel =
      props.scope.mode === 'targeted'
        ? t('Selected users and departments')
        : t('All users')
  }
  const emptyTarget =
    draft?.mode === 'targeted' &&
    draft.userIds.length + draft.departmentIds.length === 0

  return (
    <div className='flex min-w-0 items-center gap-1'>
      <Select
        value={props.selectable ? props.scope.mode : 'disabled'}
        onValueChange={(mode) => {
          if (mode === 'targeted') {
            openEditor()
            return
          }
          props.onChange(mode !== 'disabled', {
            mode: 'global',
            user_ids: [],
            department_ids: [],
          })
        }}
      >
        <SelectTrigger
          aria-label={t('Selectable scope for {{group}}', {
            group: props.groupName,
          })}
          className='w-44 shrink-0'
        >
          <SelectValue>{scopeLabel}</SelectValue>
        </SelectTrigger>
        <SelectContent>
          <SelectItem value='global'>{t('All users')}</SelectItem>
          <SelectItem value='targeted'>
            {t('Selected users and departments')}
          </SelectItem>
          {!props.selectable ? (
            <SelectItem value='disabled'>{t('Not selectable')}</SelectItem>
          ) : null}
        </SelectContent>
      </Select>
      {targeted ? (
        <Button
          variant='ghost'
          size='icon'
          className='shrink-0'
          onClick={openEditor}
          aria-label={t('Edit selectable scope')}
        >
          <Pencil className='size-4' />
        </Button>
      ) : null}
      {targeted &&
      props.scope.user_ids.length + props.scope.department_ids.length > 0 ? (
        <GroupScopeSubjectsSummary scope={props.scope} />
      ) : null}
      <Dialog
        open={draft != null}
        onOpenChange={(open) => !open && setDraft(null)}
        title={t('Edit selectable scope')}
        description={t(
          'Choose who can select this group when creating or editing API keys.'
        )}
        footer={
          <>
            <Button variant='outline' onClick={() => setDraft(null)}>
              {t('Cancel')}
            </Button>
            <Button
              disabled={emptyTarget}
              onClick={() => {
                if (!draft) return
                props.onChange(true, {
                  mode: draft.mode,
                  user_ids: draft.mode === 'targeted' ? draft.userIds : [],
                  department_ids:
                    draft.mode === 'targeted' ? draft.departmentIds : [],
                })
                setDraft(null)
              }}
            >
              {t('Apply')}
            </Button>
          </>
        }
      >
        {draft ? (
          <UserDepartmentScopeFields
            label={props.groupName}
            description={t(
              'Applies when creating or editing API keys. Existing API key requests are unaffected.'
            )}
            departmentDescription={t(
              'Selected departments include all sub-departments.'
            )}
            value={draft}
            onChange={setDraft}
          />
        ) : null}
      </Dialog>
    </div>
  )
}

function GroupScopeSubjectsSummary(props: { scope: GroupSelectableScope }) {
  const { t } = useTranslation()
  const subjects = useUserDepartmentScopeSubjects({
    userIds: props.scope.user_ids,
    departmentIds: props.scope.department_ids,
    enabled: true,
  })
  const summaryParts: string[] = []
  if (props.scope.user_ids.length > 0) {
    summaryParts.push(
      `${t('Users')}: ${subjects.selectedUserOptions.map((option) => option.label).join(', ')}`
    )
  }
  if (props.scope.department_ids.length > 0) {
    const departmentLabels = new Map(
      subjects.departmentOptions.map((option) => [option.value, option.label])
    )
    summaryParts.push(
      `${t('Departments')}: ${props.scope.department_ids.map((id) => departmentLabels.get(id)).join(', ')}`
    )
  }
  const summary = summaryParts.join(' · ')

  return (
    <TruncatedCell
      className='text-muted-foreground w-64 max-w-64 text-xs'
      tooltipContent={summary}
      tabIndex={0}
    >
      {summary}
    </TruncatedCell>
  )
}
