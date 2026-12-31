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
import { useQueries, useQuery } from '@tanstack/react-query'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import type { GrantSelectOption } from '@/features/agent-platform/components/grant-subject-multi-select'
import { getDepartmentTree } from '@/features/enterprise-organization/api'
import type { DepartmentTreeNode } from '@/features/enterprise-organization/types'
import { searchUsers } from '@/features/users/api'
import type { User } from '@/features/users/types'

const scopeSubjectStaleTime = 5 * 60 * 1000

export function userDepartmentScopeUserQueryKey(userId: string) {
  return ['user-department-scope', 'user', userId] as const
}

export function useUserDepartmentScopeSubjects(props: {
  userIds: string[]
  departmentIds: string[]
  enabled: boolean
}) {
  const { t } = useTranslation()
  const userQueries = useQueries({
    queries: props.userIds.map((userID) => ({
      queryKey: userDepartmentScopeUserQueryKey(userID),
      queryFn: async () => {
        const userId = Number(userID)
        if (!Number.isSafeInteger(userId) || userId <= 0) return null
        const result = await searchUsers({
          keyword: String(userId),
          p: 1,
          page_size: 20,
        })
        const user = result.data?.items.find((item) => item.id === userId)
        return result.success && user ? userGrantOption(user) : null
      },
      enabled: props.enabled,
      staleTime: scopeSubjectStaleTime,
    })),
  })
  const departmentsQuery = useQuery({
    queryKey: ['user-department-scope', 'departments'],
    queryFn: async () => {
      const result = await getDepartmentTree()
      if (!result.success) {
        throw new Error(result.message || t('Request failed'))
      }
      return result.data ?? []
    },
    enabled: props.enabled,
    staleTime: scopeSubjectStaleTime,
  })
  const selectedUserOptions: GrantSelectOption[] = props.userIds.map(
    (id, index) =>
      userQueries[index]?.data ?? {
        value: id,
        label: t('User #{{id}}', { id }),
        description: `#${id}`,
      }
  )
  const departmentOptions = useMemo(() => {
    const options = new Map<string, GrantSelectOption>(
      props.departmentIds.map((id) => [
        id,
        {
          value: id,
          label: t('Department #{{id}}', { id }),
          description: `#${id}`,
        },
      ])
    )
    for (const option of flattenDepartments(departmentsQuery.data ?? [])) {
      options.set(option.value, option)
    }
    return [...options.values()]
  }, [departmentsQuery.data, props.departmentIds, t])

  return { selectedUserOptions, departmentOptions, departmentsQuery }
}

export function userGrantOption(user: User): GrantSelectOption {
  const displayName = user.display_name.trim()
  const username = user.username.trim()
  const email = user.email?.trim()
  const label = displayName || username || `#${user.id}`
  return {
    value: String(user.id),
    label,
    description: [
      `#${user.id}`,
      username !== label ? username : '',
      email ?? '',
    ]
      .filter(Boolean)
      .join(' · '),
  }
}

function flattenDepartments(nodes: DepartmentTreeNode[]): GrantSelectOption[] {
  const options: GrantSelectOption[] = []
  const visit = (items: DepartmentTreeNode[]) => {
    for (const node of items) {
      options.push({
        value: String(node.id),
        label: node.name || `#${node.id}`,
        description: `#${node.id}`,
      })
      visit(node.children ?? [])
    }
  }
  visit(nodes)
  return options
}
