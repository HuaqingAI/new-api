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
import { zodResolver } from '@hookform/resolvers/zod'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  within,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { z } from 'zod'

import { TooltipProvider } from '@/components/ui/tooltip'
import { getDepartmentTree } from '@/features/enterprise-organization/api'
import type { DepartmentTreeNode } from '@/features/enterprise-organization/types'
import { searchUsers } from '@/features/users/api'
import type { User } from '@/features/users/types'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { positiveIntegerSchema } from '../../utils/numeric-field'
import { GroupRatioForm } from '../group-ratio-form'
import {
  groupSelectableScopesSchema,
  saveGroupSettingsWithScopes,
} from '../group-selection-scope'

vi.mock('@/features/enterprise-organization/api', () => ({
  getDepartmentTree: vi.fn(),
}))
vi.mock('@/features/users/api', () => ({ searchUsers: vi.fn() }))

const department: DepartmentTreeNode = {
  id: 11,
  tenant_id: 0,
  name: 'Engineering',
  parent_id: null,
  status: 1,
  source_type: 1,
  external_id: '',
  sync_status: 0,
  sync_error: '',
  name_history: [],
  created_at: 0,
  updated_at: 0,
  deleted_at: 0,
  children: [
    {
      id: 12,
      tenant_id: 0,
      name: 'Platform',
      parent_id: 11,
      status: 1,
      source_type: 1,
      external_id: '',
      sync_status: 0,
      sync_error: '',
      name_history: [],
      created_at: 0,
      updated_at: 0,
      deleted_at: 0,
      children: [],
    },
  ],
}

const scopeUsers: User[] = [
  {
    id: 7,
    username: 'alice',
    display_name: 'Alice',
    email: 'alice@example.com',
    quota: 0,
    used_quota: 0,
    request_count: 0,
    group: 'default',
    status: 1,
    role: 1,
  },
  {
    id: 8,
    username: 'bob',
    display_name: 'Bob',
    email: 'bob@example.com',
    quota: 0,
    used_quota: 0,
    request_count: 0,
    group: 'default',
    status: 1,
    role: 1,
  },
]

function mockScopeSubjects(
  users: User[] = scopeUsers,
  departments: DepartmentTreeNode[] = [department]
) {
  vi.mocked(searchUsers).mockImplementation(async ({ keyword }) => {
    const id = Number(keyword)
    const items =
      Number.isSafeInteger(id) && id > 0
        ? users.filter((user) => user.id === id)
        : users
    return {
      success: true,
      data: { items, total: items.length, page: 1, page_size: 20 },
    }
  })
  vi.mocked(getDepartmentTree).mockResolvedValue({
    success: true,
    data: departments,
  })
}

const defaults = {
  GroupRatio: '{"default":1,"vip":0.8}',
  TopupGroupRatio: '{"vip":1.2}',
  UserUsableGroups: '{"default":"Standard access","vip":"Premium access"}',
  UserUsableGroupScopes: '{}',
  GroupGroupRatio: '{}',
  AutoGroups: '["default","vip"]',
  MaxTokenAutoGroups: 5,
  DefaultUseAutoGroup: false,
  GroupSpecialUsableGroup: '{}',
}

const schema = z.object({
  GroupRatio: z.string(),
  TopupGroupRatio: z.string(),
  UserUsableGroups: z.string(),
  UserUsableGroupScopes: z
    .string()
    .refine(
      (value) =>
        groupSelectableScopesSchema.safeParse(JSON.parse(value)).success,
      'Invalid selectable group scopes'
    ),
  GroupGroupRatio: z.string(),
  AutoGroups: z.string(),
  MaxTokenAutoGroups: positiveIntegerSchema('Enter a positive integer'),
  DefaultUseAutoGroup: z.boolean(),
  GroupSpecialUsableGroup: z.string(),
})

function Fixture(props: {
  onSave?: (values: typeof defaults) => Promise<void>
  initial?: Partial<typeof defaults>
  isSaving?: boolean
}) {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  const [queryClient] = useState(
    () => new QueryClient({ defaultOptions: { queries: { retry: false } } })
  )
  const form = useForm({
    defaultValues: { ...defaults, ...props.initial },
    resolver: zodResolver(schema),
  })
  return (
    <QueryClientProvider client={queryClient}>
      <TooltipProvider>
        <SettingsPageProvider actionsContainer={actions}>
          <div ref={setActions} />
          <GroupRatioForm
            form={form}
            onSave={props.onSave ?? (async () => {})}
            isSaving={props.isSaving ?? false}
          />
        </SettingsPageProvider>
      </TooltipProvider>
    </QueryClientProvider>
  )
}

describe('group settings workspace', () => {
  beforeEach(() => mockScopeSubjects())

  it('resolves scope summaries with child department names and shares requests for overlapping users', async () => {
    render(
      <Fixture
        initial={{
          UserUsableGroupScopes: JSON.stringify({
            default: {
              mode: 'targeted',
              user_ids: ['7', '8'],
              department_ids: ['11'],
            },
            vip: {
              mode: 'targeted',
              user_ids: ['7', '99'],
              department_ids: ['12', '98'],
            },
          }),
        }}
      />
    )

    expect(
      await screen.findByText('Users: Alice, Bob · Departments: Engineering')
    ).toBeVisible()
    expect(
      await screen.findByText(
        'Users: Alice, User #99 · Departments: Platform, Department #98'
      )
    ).toBeVisible()
    for (const id of ['7', '8', '99']) {
      expect(
        vi
          .mocked(searchUsers)
          .mock.calls.filter(([params]) => params.keyword === id)
      ).toHaveLength(1)
    }
    expect(getDepartmentTree).toHaveBeenCalledTimes(1)
  })

  it('keeps long scope summaries constrained and exposes their full text on hover and keyboard focus', async () => {
    const user = userEvent.setup()
    const userName =
      'Alice with a long name for the production engineering organization'
    const departmentName =
      'Engineering and infrastructure operations across all regions'
    mockScopeSubjects(
      [{ ...scopeUsers[0], display_name: userName }],
      [{ ...department, name: departmentName }]
    )
    render(
      <Fixture
        initial={{
          UserUsableGroupScopes:
            '{"vip":{"mode":"targeted","user_ids":["7"],"department_ids":["11"]}}',
        }}
      />
    )
    const summary = `Users: ${userName} · Departments: ${departmentName}`
    const label = await screen.findByText(summary)
    const trigger = label.closest<HTMLElement>('[data-slot="tooltip-trigger"]')
    expect(trigger).toHaveClass('w-64', 'max-w-64', 'truncate')
    expect(trigger).toHaveAttribute('tabindex', '0')
    expect(label).toHaveClass('truncate')
    if (!trigger) {
      throw new Error('Scope summary must expose a focusable tooltip')
    }

    await user.hover(trigger)
    expect(
      await screen.findByText(summary, {
        selector: '[data-slot="tooltip-content"]',
      })
    ).toBeVisible()
    await user.unhover(trigger)
    await waitFor(() =>
      expect(
        screen.queryByText(summary, {
          selector: '[data-slot="tooltip-content"]',
        })
      ).not.toBeInTheDocument()
    )
    screen.getByRole('button', { name: 'Edit selectable scope' }).focus()
    await user.tab()
    expect(trigger).toHaveFocus()
    expect(
      await screen.findByText(summary, {
        selector: '[data-slot="tooltip-content"]',
      })
    ).toBeVisible()
  })

  it('omits scope summaries and subject requests for global, legacy and unavailable groups', () => {
    render(
      <Fixture
        initial={{
          GroupRatio: '{"default":1,"vip":0.8,"retired":1}',
          UserUsableGroupScopes:
            '{"default":{"mode":"global","user_ids":[],"department_ids":[]},"retired":{"mode":"targeted","user_ids":["7"],"department_ids":["11"]}}',
        }}
      />
    )

    for (const group of ['default', 'vip']) {
      expect(
        screen.getByRole('combobox', { name: `Selectable scope for ${group}` })
      ).toHaveTextContent('All users')
    }
    expect(
      screen.getByRole('combobox', { name: 'Selectable scope for retired' })
    ).toHaveTextContent('Not selectable')
    expect(screen.queryByText(/^(Users|Departments):/)).not.toBeInTheDocument()
    expect(searchUsers).not.toHaveBeenCalled()
    expect(getDepartmentTree).not.toHaveBeenCalled()
  })

  it('updates a scope summary only after applying dialog changes and retains it after cancel', async () => {
    const user = userEvent.setup()
    const summary = 'Users: Alice · Departments: Engineering'
    render(
      <Fixture
        initial={{
          UserUsableGroupScopes:
            '{"vip":{"mode":"targeted","user_ids":["7"],"department_ids":["11"]}}',
        }}
      />
    )
    expect(await screen.findByText(summary)).toBeVisible()

    for (const action of ['Cancel', 'Apply']) {
      await user.click(
        screen.getByRole('button', { name: 'Edit selectable scope' })
      )
      const dialog = await screen.findByRole('dialog', {
        name: 'Edit selectable scope',
      })
      await user.click(within(dialog).getByRole('button', { name: /Alice/ }))
      await user.click(await screen.findByText('Bob'))
      await user.keyboard('{Escape}')
      expect(screen.getByText(summary)).toBeVisible()
      await user.click(within(dialog).getByRole('button', { name: action }))
      await waitFor(() =>
        expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
      )
      const expected =
        action === 'Apply'
          ? 'Users: Alice, Bob · Departments: Engineering'
          : summary
      expect(await screen.findByText(expected)).toBeVisible()
    }
  })

  it('does not expose a restricted group when saving its selection scope fails', async () => {
    const update = vi.fn(
      async (_option: { key: string; value: string | number | boolean }) => {
        throw new Error('Scope was rejected')
      }
    )
    const values = {
      UserUsableGroups: '{"premium":"Premium access"}',
      UserUsableGroupScopes:
        '{"premium":{"mode":"targeted","user_ids":["7"],"department_ids":[]}}',
    }
    await expect(
      saveGroupSettingsWithScopes(
        values,
        { UserUsableGroups: '{}', UserUsableGroupScopes: '{}' },
        update
      )
    ).rejects.toThrow('Scope was rejected')
    expect(update.mock.calls).toEqual([
      [{ key: 'UserUsableGroupScopes', value: values.UserUsableGroupScopes }],
    ])
  })

  it.each([
    [
      'global with subjects',
      '{"vip":{"mode":"global","user_ids":["7"],"department_ids":[]}}',
    ],
    [
      'targeted without subjects',
      '{"vip":{"mode":"targeted","user_ids":[],"department_ids":[]}}',
    ],
  ])('rejects %s scopes when saving JSON settings', async (_name, scope) => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(
      <Fixture onSave={onSave} initial={{ UserUsableGroupScopes: scope }} />
    )
    await user.click(screen.getByRole('button', { name: 'Switch to JSON' }))
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    expect(
      await screen.findByText('Invalid selectable group scopes')
    ).toBeVisible()
    expect(onSave).not.toHaveBeenCalled()
  })

  it('keeps legacy hidden groups unavailable and defaults new groups to all users', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(
      <Fixture
        onSave={onSave}
        initial={{ UserUsableGroups: '{"default":"Standard access"}' }}
      />
    )
    expect(
      screen.getByRole('combobox', { name: 'Selectable scope for default' })
    ).toHaveTextContent('All users')
    expect(
      screen.getByRole('combobox', { name: 'Selectable scope for vip' })
    ).toHaveTextContent('Not selectable')
    await user.click(
      screen.getByRole('combobox', { name: 'Selectable scope for default' })
    )
    expect(
      screen.queryByRole('option', { name: 'Not selectable' })
    ).not.toBeInTheDocument()
    await user.keyboard('{Escape}')
    await user.click(screen.getByRole('button', { name: 'Add group' }))
    expect(
      screen.getByRole('combobox', { name: 'Selectable scope for group_1' })
    ).toHaveTextContent('All users')
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() => expect(onSave).toHaveBeenCalled())
    expect(JSON.parse(onSave.mock.calls[0][0].UserUsableGroups)).toEqual({
      group_1: '',
      default: 'Standard access',
    })
    expect(JSON.parse(onSave.mock.calls[0][0].UserUsableGroupScopes)).toEqual(
      {}
    )
  })

  it('saves selected users and department roots as the group scope without expanding descendants', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(<Fixture onSave={onSave} />)
    await user.click(
      screen.getByRole('combobox', { name: 'Selectable scope for vip' })
    )
    await user.click(
      await screen.findByRole('option', {
        name: 'Selected users and departments',
      })
    )
    const dialog = await screen.findByRole('dialog', {
      name: 'Edit selectable scope',
    })
    expect(within(dialog).getByRole('button', { name: 'Apply' })).toBeDisabled()
    expect(
      within(dialog).getByText(
        'Selected departments include all sub-departments.'
      )
    ).toBeVisible()
    await user.click(
      within(dialog).getByRole('button', { name: 'Select users' })
    )
    await user.click(await screen.findByText('Alice'))
    await user.keyboard('{Escape}')
    await user.click(
      within(dialog).getByRole('button', { name: 'Select departments' })
    )
    await user.click(
      await screen.findByRole('treeitem', { name: /Engineering/ })
    )
    await user.keyboard('{Escape}')
    await user.click(within(dialog).getByRole('button', { name: 'Apply' }))
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() => expect(onSave).toHaveBeenCalled())
    const saved = onSave.mock.calls[0][0]
    expect(JSON.parse(saved.UserUsableGroupScopes)).toEqual({
      vip: { mode: 'targeted', user_ids: ['7'], department_ids: ['11'] },
    })
    expect(JSON.parse(saved.UserUsableGroups)).toEqual({
      default: 'Standard access',
      vip: 'Premium access',
    })
    expect(JSON.parse(saved.GroupRatio)).toEqual({ default: 1, vip: 0.8 })
  })

  it('preserves restricted scopes across renames and JSON mode, then clears the restriction when all users are selected', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(
      <Fixture
        onSave={onSave}
        initial={{
          UserUsableGroupScopes:
            '{"vip":{"mode":"targeted","user_ids":["7"],"department_ids":["11"]}}',
        }}
      />
    )
    const name = screen.getAllByRole('textbox', { name: 'Group name' })[1]
    await user.clear(name)
    await user.type(name, 'premium')
    await user.click(screen.getByRole('button', { name: 'Switch to JSON' }))
    await user.click(screen.getByRole('button', { name: 'Switch to Visual' }))
    expect(
      screen.getByRole('combobox', { name: 'Selectable scope for premium' })
    ).toHaveTextContent('Selected users and departments')
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() => expect(onSave).toHaveBeenCalled())
    expect(JSON.parse(onSave.mock.calls[0][0].UserUsableGroupScopes)).toEqual({
      premium: { mode: 'targeted', user_ids: ['7'], department_ids: ['11'] },
    })
    await user.click(
      screen.getByRole('combobox', { name: 'Selectable scope for premium' })
    )
    await user.click(await screen.findByRole('option', { name: 'All users' }))
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(2))
    expect(JSON.parse(onSave.mock.calls[1][0].UserUsableGroupScopes)).toEqual(
      {}
    )
    expect(JSON.parse(onSave.mock.calls[1][0].UserUsableGroups)).toEqual({
      default: 'Standard access',
      premium: 'Premium access',
    })
  })

  it('filters by description and clears search without discarding edits', async () => {
    const user = userEvent.setup()
    render(<Fixture />)
    const search = screen.getByRole('textbox', {
      name: 'Search groups by name or description',
    })
    await user.type(search, 'PREMIUM')
    expect(screen.getAllByRole('textbox', { name: 'Group name' })).toHaveLength(
      1
    )
    expect(screen.getByRole('textbox', { name: 'Group name' })).toHaveValue(
      'vip'
    )
    await user.clear(screen.getByRole('spinbutton', { name: 'Ratio' }))
    await user.type(screen.getByRole('spinbutton', { name: 'Ratio' }), '0.6')
    await user.click(screen.getByRole('button', { name: 'Clear search' }))
    expect(screen.getAllByRole('textbox', { name: 'Group name' })).toHaveLength(
      2
    )
    expect(screen.getAllByRole('spinbutton', { name: 'Ratio' })[1]).toHaveValue(
      0.6
    )
    await user.type(search, 'missing')
    expect(screen.getByText('No results found')).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Add group' }))
    expect(search).toHaveValue('')
    expect(
      screen
        .getAllByRole<HTMLInputElement>('textbox', { name: 'Group name' })
        .map((input) => input.value)
    ).toEqual(['group_1', 'default', 'vip'])
    expect(screen.getAllByRole('spinbutton', { name: 'Ratio' })[2]).toHaveValue(
      0.6
    )
  })

  it('prepends consecutive new groups and saves them without changing existing settings', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(<Fixture onSave={onSave} />)

    await user.click(screen.getByRole('button', { name: 'Add group' }))
    await user.click(screen.getByRole('button', { name: 'Add group' }))
    expect(
      screen
        .getAllByRole<HTMLInputElement>('textbox', { name: 'Group name' })
        .map((input) => input.value)
    ).toEqual(['group_2', 'group_1', 'default', 'vip'])

    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() => expect(onSave).toHaveBeenCalled())
    const saved = onSave.mock.calls[0][0]
    expect(JSON.parse(saved.GroupRatio)).toEqual({
      group_2: 1,
      group_1: 1,
      default: 1,
      vip: 0.8,
    })
    expect(JSON.parse(saved.UserUsableGroups)).toEqual({
      group_2: '',
      group_1: '',
      default: 'Standard access',
      vip: 'Premium access',
    })
    expect(JSON.parse(saved.TopupGroupRatio)).toEqual({ vip: 1.2 })
    expect(saved.AutoGroups).toBe(defaults.AutoGroups)
  })

  it('keeps unfinished visibility rules while switching sections and supports keyboard tabs', async () => {
    const user = userEvent.setup()
    render(
      <Fixture
        initial={{
          GroupSpecialUsableGroup: '{"vip":{"+:default":"Standard"}}',
        }}
      />
    )
    const pricing = screen.getByRole('tab', { name: 'Pricing groups' })
    pricing.focus()
    await user.keyboard('{ArrowRight}{Enter}')
    expect(
      screen.getByRole('tab', { name: 'Special ratio rules' })
    ).toHaveAttribute('aria-selected', 'true')
    expect(
      screen.queryByRole('table', { name: 'Pricing groups' })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('tab', { name: 'Group visibility' }))
    await user.click(screen.getByRole('button', { name: 'Add rule' }))
    expect(
      screen.getAllByRole('combobox', { name: 'Group name' })
    ).toHaveLength(2)
    await user.click(pricing)
    await user.click(screen.getByRole('tab', { name: 'Group visibility' }))
    expect(
      screen.getAllByRole('combobox', { name: 'Group name' })
    ).toHaveLength(2)
    const toggle = screen.getByRole('button', { name: 'Rules for vip' })
    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await user.click(screen.getByRole('button', { name: 'Add rule' }))
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
  })

  it('reorders and removes auto groups with named controls and saves across sections', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(<Fixture onSave={onSave} />)
    await user.click(screen.getByRole('tab', { name: 'Auto group order' }))
    const list = screen.getByRole('list', { name: 'Auto group order' })
    expect(
      screen.getByRole('button', { name: 'Move default up' })
    ).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Move vip down' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Move vip up' }))
    expect(within(list).getAllByRole('listitem')[0]).toHaveTextContent('vip')
    await user.click(
      screen.getByRole('switch', { name: 'Default to auto groups' })
    )
    await user.click(screen.getByRole('button', { name: 'Remove default' }))
    expect(screen.getByRole('button', { name: 'Move vip up' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Move vip down' })).toBeDisabled()
    await user.click(screen.getByRole('tab', { name: 'Pricing groups' }))
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() => expect(onSave).toHaveBeenCalled())
    expect(onSave.mock.calls[0]?.[0]).toEqual(
      expect.objectContaining({
        AutoGroups: '[\n  "vip"\n]',
        DefaultUseAutoGroup: true,
      })
    )
  })

  it('reorders from the drag handle with arrow keys, preserves unknown groups and saves the new order', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(
      <Fixture
        onSave={onSave}
        initial={{
          AutoGroups: '["default","vip","retired"]',
          MaxTokenAutoGroups: 1,
        }}
      />
    )
    await user.click(screen.getByRole('tab', { name: 'Auto group order' }))
    const list = screen.getByRole('list', { name: 'Auto group order' })
    const handle = screen.getByRole('button', {
      name: 'Drag default to reorder',
    })
    handle.focus()
    await user.keyboard('{ArrowUp}')
    expect(within(list).getAllByRole('listitem')[0]).toHaveTextContent(
      'default'
    )
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}')
    expect(within(list).getAllByRole('listitem')[2]).toHaveTextContent(
      'default'
    )
    expect(handle).toHaveFocus()
    await user.keyboard('{ArrowUp}')
    expect(within(list).getAllByRole('listitem')[1]).toHaveTextContent(
      'default'
    )
    expect(screen.getByText('Not in pricing table')).toBeVisible()
    await user.click(screen.getByRole('tab', { name: 'Pricing groups' }))
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() => expect(onSave).toHaveBeenCalled())
    expect(JSON.parse(onSave.mock.calls[0][0].AutoGroups)).toEqual([
      'vip',
      'default',
      'retired',
    ])
  })

  it('keeps a single auto group unchanged when using its drag handle keyboard controls', async () => {
    const user = userEvent.setup()
    render(<Fixture initial={{ AutoGroups: '["default"]' }} />)
    await user.click(screen.getByRole('tab', { name: 'Auto group order' }))
    const handle = screen.getByRole('button', {
      name: 'Drag default to reorder',
    })
    handle.focus()
    await user.keyboard('{ArrowUp}{ArrowDown}')
    const list = screen.getByRole('list', { name: 'Auto group order' })
    expect(within(list).getAllByRole('listitem')).toHaveLength(1)
    expect(within(list).getByRole('listitem')).toHaveTextContent('default')
    expect(handle).toHaveFocus()
    expect(
      screen.getByRole('button', { name: 'Move default up' })
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Move default down' })
    ).toBeDisabled()
  })

  it('opens the auto section and focuses its invalid limit when saving from another section', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(<Fixture onSave={onSave} />)
    await user.click(screen.getByRole('tab', { name: 'Auto group order' }))
    fireEvent.change(
      screen.getByRole('spinbutton', {
        name: 'Maximum custom groups per token',
      }),
      { target: { value: '0' } }
    )
    await user.click(screen.getByRole('tab', { name: 'Pricing groups' }))
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() =>
      expect(
        screen.getByRole('tab', { name: 'Auto group order' })
      ).toHaveAttribute('aria-selected', 'true')
    )
    const input = screen.getByRole('spinbutton', {
      name: 'Maximum custom groups per token',
    })
    expect(input).toHaveAttribute('aria-invalid', 'true')
    await waitFor(() => expect(input).toHaveFocus())
    expect(screen.getByText('Enter a positive integer')).toBeVisible()
    expect(onSave).not.toHaveBeenCalled()
  })

  it('shows empty state guidance and disables save during a pending request', async () => {
    const user = userEvent.setup()
    render(
      <Fixture
        isSaving
        initial={{
          GroupRatio: '{}',
          TopupGroupRatio: '{}',
          UserUsableGroups: '{}',
          AutoGroups: '[]',
        }}
      />
    )
    expect(
      screen.getByText('No groups yet. Add a group to get started.')
    ).toBeVisible()
    expect(screen.getByRole('button', { name: 'Saving...' })).toBeDisabled()
    await user.click(screen.getByRole('tab', { name: 'Special ratio rules' }))
    expect(
      screen.getByText('Base group ratios apply until you add an override.')
    ).toBeVisible()
    await user.click(screen.getByRole('tab', { name: 'Auto group order' }))
    expect(screen.getByText('No auto groups configured')).toBeVisible()
  })

  it('preserves pricing edits when switching between visual and JSON editors', async () => {
    const user = userEvent.setup()
    render(<Fixture />)
    await user.clear(
      screen.getAllByRole('textbox', { name: 'Group description' })[1]
    )
    await user.type(
      screen.getAllByRole('textbox', { name: 'Group description' })[1],
      'Updated description'
    )
    await user.click(screen.getByRole('button', { name: 'Switch to JSON' }))
    await user.click(screen.getByRole('button', { name: 'Switch to Visual' }))
    expect(
      screen.getAllByRole('textbox', { name: 'Group description' })[1]
    ).toHaveValue('Updated description')
  })
})
