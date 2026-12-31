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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { type ReactNode, useEffect, useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Field, FieldDescription, FieldLabel } from '@/components/ui/field'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { DepartmentGrantTreeOptions } from '@/features/agent-platform/components/department-grant-tree-options'
import {
  GrantSubjectMultiSelect,
  type GrantSelectOption,
} from '@/features/agent-platform/components/grant-subject-multi-select'
import { searchUsers } from '@/features/users/api'
import {
  useUserDepartmentScopeSubjects,
  userDepartmentScopeUserQueryKey,
  userGrantOption,
} from '@/hooks/use-user-department-scope-subjects'

export type UserDepartmentScopeValue = {
  mode: 'global' | 'targeted'
  userIds: string[]
  departmentIds: string[]
}

export function UserDepartmentScopeFields(props: {
  label: ReactNode
  description?: ReactNode
  departmentDescription?: ReactNode
  disabled?: boolean
  onChange: (value: UserDepartmentScopeValue) => void
  value: UserDepartmentScopeValue
}) {
  const { t } = useTranslation()
  const scopeFieldId = useId()
  const queryClient = useQueryClient()
  const [userSearch, setUserSearch] = useState('')
  const [departmentSearch, setDepartmentSearch] = useState('')
  const [knownUserOptions, setKnownUserOptions] = useState<GrantSelectOption[]>(
    []
  )
  const targeted = props.value.mode === 'targeted'
  const {
    selectedUserOptions: resolvedUserOptions,
    departmentOptions,
    departmentsQuery,
  } = useUserDepartmentScopeSubjects({
    userIds: props.value.userIds,
    departmentIds: props.value.departmentIds,
    enabled: targeted,
  })
  const targetScopeCount =
    props.value.userIds.length + props.value.departmentIds.length
  const usersQuery = useQuery({
    queryKey: ['user-department-scope', 'users', userSearch],
    queryFn: async () => {
      const result = await searchUsers({
        keyword: userSearch,
        status: '1',
        p: 1,
        page_size: 20,
      })
      if (!result.success) {
        throw new Error(result.message || t('Request failed'))
      }
      return result.data?.items ?? []
    },
    enabled: targeted,
  })
  const searchedUserOptions = useMemo(
    () => (usersQuery.data ?? []).map(userGrantOption),
    [usersQuery.data]
  )

  useEffect(() => {
    if (searchedUserOptions.length === 0) {
      return
    }
    for (const option of searchedUserOptions) {
      queryClient.setQueryData(
        userDepartmentScopeUserQueryKey(option.value),
        option
      )
    }
    setKnownUserOptions((current) => mergeOptions(current, searchedUserOptions))
  }, [queryClient, searchedUserOptions])

  const selectedUserOptions = mergeOptions(
    resolvedUserOptions,
    knownUserOptions,
    searchedUserOptions
  )
  const userOptions = useMemo(() => {
    if (!userSearch.trim()) {
      return selectedUserOptions
    }
    return searchedUserOptions
  }, [searchedUserOptions, selectedUserOptions, userSearch])

  return (
    <Field>
      <FieldLabel>{props.label}</FieldLabel>
      {props.description ? (
        <FieldDescription>{props.description}</FieldDescription>
      ) : null}
      <RadioGroup
        disabled={props.disabled}
        value={props.value.mode}
        onValueChange={(rolloutMode) =>
          props.onChange({
            ...props.value,
            mode: rolloutMode as UserDepartmentScopeValue['mode'],
          })
        }
        className='gap-3'
      >
        <div className='flex items-center gap-2'>
          <RadioGroupItem
            id={`subject-scope-global-${scopeFieldId}`}
            value='global'
          />
          <Label
            htmlFor={`subject-scope-global-${scopeFieldId}`}
            className='cursor-pointer font-normal'
          >
            {t('All users')}
          </Label>
        </div>
        <div className='flex items-center gap-2'>
          <RadioGroupItem
            id={`subject-scope-targeted-${scopeFieldId}`}
            value='targeted'
          />
          <Label
            htmlFor={`subject-scope-targeted-${scopeFieldId}`}
            className='cursor-pointer font-normal'
          >
            {t('Selected users and departments')}
          </Label>
        </div>
      </RadioGroup>

      {targeted ? (
        <div className='grid gap-4 border-l pl-4'>
          <Field>
            <FieldLabel>{t('Users')}</FieldLabel>
            <GrantSubjectMultiSelect
              disabled={props.disabled}
              emptyLabel={t('No users found')}
              loading={usersQuery.isFetching}
              onSearchChange={setUserSearch}
              onSelectedIdsChange={(userIds) =>
                props.onChange({ ...props.value, userIds })
              }
              options={userOptions}
              placeholder={t('Select users')}
              searchPlaceholder={t('Search users by name or email')}
              searchValue={userSearch}
              selectedIds={props.value.userIds}
              selectedOptions={selectedUserOptions}
            />
          </Field>
          <Field>
            <FieldLabel>{t('Departments')}</FieldLabel>
            {props.departmentDescription ? (
              <FieldDescription>{props.departmentDescription}</FieldDescription>
            ) : null}
            <GrantSubjectMultiSelect
              disabled={props.disabled}
              emptyLabel={t('No departments found')}
              loading={departmentsQuery.isFetching}
              onSearchChange={setDepartmentSearch}
              onSelectedIdsChange={(departmentIds) =>
                props.onChange({ ...props.value, departmentIds })
              }
              options={departmentOptions}
              placeholder={t('Select departments')}
              searchPlaceholder={t('Search departments')}
              searchValue={departmentSearch}
              selectedIds={props.value.departmentIds}
              renderOptions={({ selectedIds, toggleValue }) => (
                <DepartmentGrantTreeOptions
                  emptyLabel={t('No departments found')}
                  keyword={departmentSearch}
                  nodes={departmentsQuery.data ?? []}
                  selectedIds={selectedIds}
                  onToggleSelected={toggleValue}
                />
              )}
            />
          </Field>
        </div>
      ) : null}
      {targeted && targetScopeCount === 0 ? (
        <FieldDescription className='text-destructive'>
          {t('Add at least one user or department grant')}
        </FieldDescription>
      ) : null}
    </Field>
  )
}

function mergeOptions(
  ...optionGroups: GrantSelectOption[][]
): GrantSelectOption[] {
  const values = new Map<string, GrantSelectOption>()
  for (const options of optionGroups) {
    for (const option of options) {
      values.set(option.value, option)
    }
  }
  return [...values.values()]
}
