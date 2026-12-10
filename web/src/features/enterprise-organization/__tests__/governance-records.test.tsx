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
import { render, screen, within } from '@testing-library/react'
import { expect, it } from 'vitest'

import { GovernanceActivityCard } from '../index'
import type { GovernanceTimelineItem, GovernanceTimelineTarget } from '../types'

const departmentTarget: GovernanceTimelineTarget = {
  department_id: 16,
  department_name: 'AI Native',
  user_id: 0,
  username: '',
  display_name: '',
  object_type: 'enterprise_department_budget',
  object_id: '7',
  object_name: 'Team budget',
}

function GovernanceRecordFixture(props: {
  target: GovernanceTimelineTarget
  status?: string
}) {
  const item: GovernanceTimelineItem = {
    trace_id: 'admin_action:42',
    source_type: 'admin_action',
    source_id: 42,
    action_type: 'enterprise.organization.department_budget.resize',
    tenant_id: 0,
    actor_id: 253,
    actor_name: 'Operator',
    actor_username: 'operator',
    actor_display_name: 'Operator',
    target: props.target,
    quota_delta: 0,
    before_quota: 0,
    after_quota: 0,
    status: props.status ?? 'recorded',
    occurred_at: 0,
    detail_route: '',
    detail_api_path: '',
    summary: '',
  }
  return (
    <GovernanceActivityCard
      timelineItems={[item]}
      notificationItems={[]}
      loading={false}
    />
  )
}

it('shows a budget pool name and pool ID with its associated department separately', () => {
  render(<GovernanceRecordFixture target={departmentTarget} />)
  const cells = screen.getAllByRole('cell')
  const target = cells[3]

  expect(within(target).getByText('Budget Pool')).toBeInTheDocument()
  expect(within(target).getByText('Team budget · #7')).toBeInTheDocument()
  expect(
    within(target).getByText('Department: AI Native · #16')
  ).toBeInTheDocument()
  expect(
    within(target).queryByText('#16', { exact: true })
  ).not.toBeInTheDocument()
})

it('shows recorded audit results under processing and notification delivery headers', () => {
  render(<GovernanceRecordFixture target={departmentTarget} />)

  expect(
    screen.getByRole('columnheader', { name: 'Processing Result' })
  ).toBeInTheDocument()
  expect(
    screen.getByRole('columnheader', { name: 'Notification Delivery' })
  ).toBeInTheDocument()
  expect(screen.getByText('Recorded', { exact: true })).toBeInTheDocument()
  expect(screen.queryByText('Unknown status')).not.toBeInTheDocument()
})

it.each([
  { objectType: 'enterprise_quota_request', label: 'Quota request' },
  { objectType: 'enterprise_quota_allocation', label: 'Quota allocation' },
])(
  'shows the $label record ID and associated user identity together',
  ({ objectType, label }) => {
    render(
      <GovernanceRecordFixture
        target={{
          ...departmentTarget,
          object_type: objectType,
          object_id: '58',
          object_name: '',
          user_id: 2,
          username: 'employee',
          display_name: 'Employee',
        }}
      />
    )
    const target = screen.getAllByRole('cell')[3]

    expect(within(target).getByText(label, { exact: true })).toBeInTheDocument()
    expect(within(target).getByText('#58', { exact: true })).toBeInTheDocument()
    expect(
      within(target).getByText('Employee', { exact: true })
    ).toBeInTheDocument()
    expect(within(target).getByText('employee · #2')).toBeInTheDocument()
  }
)

it('preserves the two-line employee identity for department membership changes', () => {
  render(
    <GovernanceRecordFixture
      target={{
        ...departmentTarget,
        object_type: 'enterprise_department_member',
        user_id: 2,
        username: 'employee',
        display_name: 'Employee',
      }}
    />
  )
  const target = screen.getAllByRole('cell')[3]

  expect(
    within(target).getByText('Employee', { exact: true })
  ).toBeInTheDocument()
  expect(within(target).getByText('employee · #2')).toBeInTheDocument()
  expect(within(target).queryByText('Team budget')).not.toBeInTheDocument()
})

it('labels legacy departments and unknown business objects without exposing raw type codes', () => {
  const { rerender } = render(
    <GovernanceRecordFixture
      target={{
        ...departmentTarget,
        object_type: '',
        object_id: '',
        object_name: '',
      }}
    />
  )
  let target = screen.getAllByRole('cell')[3]
  expect(
    within(target).getByText('Department', { exact: true })
  ).toBeInTheDocument()
  expect(within(target).getByText('AI Native · #16')).toBeInTheDocument()

  rerender(
    <GovernanceRecordFixture
      target={{
        ...departmentTarget,
        object_type: 'future_entity',
        object_name: '',
      }}
    />
  )
  target = screen.getAllByRole('cell')[3]
  expect(
    within(target).getByText('Object', { exact: true })
  ).toBeInTheDocument()
  expect(within(target).getByText('#7', { exact: true })).toBeInTheDocument()
  expect(within(target).queryByText('future_entity')).not.toBeInTheDocument()
})
