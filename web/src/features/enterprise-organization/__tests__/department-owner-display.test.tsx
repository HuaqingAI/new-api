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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import i18n from '@/i18n/config'
import { api } from '@/lib/api'

import { departmentOwnersQueryKey } from '../api'
import { DepartmentMemberContextCard, DepartmentOwnersPanel } from '../index'

let queryClient: QueryClient

beforeEach(async () => {
  await i18n.changeLanguage('en')
  queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
})

afterEach(() => {
  cleanup()
  queryClient.clear()
  vi.restoreAllMocks()
})

it.each([
  {
    display_name: '张三',
    username: 'zhangsan',
    primary: '张三',
    secondary: 'zhangsan · #2',
  },
  {
    display_name: '',
    username: 'zhangsan',
    primary: 'zhangsan',
    secondary: 'zhangsan · #2',
  },
  {
    display_name: 'zhangsan',
    username: 'zhangsan',
    primary: 'zhangsan',
    secondary: 'zhangsan · #2',
  },
  {
    display_name: '',
    username: '',
    primary: '#2',
    secondary: '#2',
  },
])(
  'shows $primary and $secondary for an inherited owner outside the current department members',
  (identity) => {
    const owner = {
      user_id: 2,
      username: identity.username,
      display_name: identity.display_name,
      department_id: 17,
      source: 'manual_grant',
      effect: 'allow',
      inherited_from_department_id: 14,
      role_fact_id: 8,
    }
    queryClient.setQueryData(departmentOwnersQueryKey(17, 0), {
      facts: [
        {
          ...owner,
          id: 8,
          tenant_id: 0,
          role: 1,
          external_source: '',
          status: 1,
          created_at: 0,
          updated_at: 0,
        },
      ],
      effective_owners: [owner],
      owner_count: 1,
      fallback: '',
    })

    render(
      <I18nextProvider i18n={i18n}>
        <QueryClientProvider client={queryClient}>
          <DepartmentOwnersPanel
            departmentId={17}
            tenantId={0}
            departmentName='DTC'
          />
        </QueryClientProvider>
      </I18nextProvider>
    )

    const expectedCount = identity.primary === identity.secondary ? 4 : 2
    expect(screen.getAllByText(identity.primary, { exact: true })).toHaveLength(
      expectedCount
    )
    expect(
      screen.getAllByText(identity.secondary, { exact: true })
    ).toHaveLength(expectedCount)
    expect(screen.queryByText(/^Username:/)).not.toBeInTheDocument()
    expect(screen.queryByText(/User ID #2/)).not.toBeInTheDocument()
    expect(screen.queryByText('User #2')).not.toBeInTheDocument()
  }
)

it('refreshes an inherited owner username after renaming the user in the parent department', async () => {
  const user = userEvent.setup()
  const owner = {
    user_id: 2,
    username: 'zhangsan',
    display_name: '张三',
    department_id: 17,
    source: 'manual_grant',
    effect: 'allow',
    inherited_from_department_id: 14,
    role_fact_id: 8,
  }
  const fact = {
    ...owner,
    id: 8,
    tenant_id: 0,
    role: 1,
    external_source: '',
    status: 1,
    created_at: 0,
    updated_at: 0,
  }
  queryClient.setQueryData(departmentOwnersQueryKey(17, 0), {
    facts: [fact],
    effective_owners: [owner],
    owner_count: 1,
    fallback: '',
  })
  vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        facts: [{ ...fact, username: 'new_user' }],
        effective_owners: [{ ...owner, username: 'new_user' }],
        owner_count: 1,
        fallback: '',
      },
    },
  })

  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={queryClient}>
        <DepartmentOwnersPanel
          departmentId={17}
          tenantId={0}
          departmentName='DTC'
        />
        <DepartmentMemberContextCard
          currentDepartment={{
            id: 14,
            tenant_id: 0,
            name: 'Parent',
            parent_id: null,
            status: 1,
            source_type: 1,
            external_id: '',
            sync_status: 1,
            sync_error: '',
            name_history: [],
            created_at: 0,
            updated_at: 0,
            deleted_at: 0,
            children: [],
          }}
          selectedMember={{
            id: 1,
            tenant_id: 0,
            user_id: 2,
            username: 'zhangsan',
            display_name: '张三',
            department_id: 14,
            external_user_id: '',
            external_source: '',
            status: 1,
            joined_at: 0,
            left_at: 0,
            created_at: 0,
            updated_at: 0,
          }}
          memberships={[]}
          loading={false}
        />
      </QueryClientProvider>
    </I18nextProvider>
  )

  expect(screen.getAllByText('zhangsan · #2')).toHaveLength(2)
  const username = screen.getByRole('textbox', { name: 'Readable Username' })
  await user.clear(username)
  await user.type(username, 'new_user')
  await user.click(screen.getByRole('button', { name: 'Update Username' }))

  expect(await screen.findAllByText('new_user · #2')).toHaveLength(2)
  expect(screen.queryByText('zhangsan · #2')).not.toBeInTheDocument()
})
