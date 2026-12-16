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
import { act, render, screen, within } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { expect, it } from 'vitest'

import en from '@/i18n/locales/en.json'
import zhTW from '@/i18n/locales/zh-TW.json'
import zhCN from '@/i18n/locales/zh.json'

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

function governanceRecord(
  overrides: Partial<GovernanceTimelineItem> = {}
): GovernanceTimelineItem {
  return {
    trace_id: 'budget_delegation:42:create',
    source_type: 'budget_delegation',
    source_id: 42,
    action_type: 'enterprise.organization.budget_delegation.create',
    tenant_id: 0,
    actor_id: 253,
    actor_name: 'Operator',
    actor_username: 'operator',
    actor_display_name: 'Operator',
    target: departmentTarget,
    quota_delta: 0,
    before_quota: 0,
    after_quota: 0,
    status: 'active',
    occurred_at: 0,
    detail_route: '',
    detail_api_path: '',
    summary: '',
    ...overrides,
  }
}

function GovernanceRecordFixture(props: {
  target: GovernanceTimelineTarget
  status?: string
  sourceType?: string
  notificationDelivery?: GovernanceTimelineItem['notification_delivery']
}) {
  const item = governanceRecord({
    target: props.target,
    status: props.status ?? 'active',
    source_type: props.sourceType ?? 'budget_delegation',
    notification_delivery: props.notificationDelivery,
  })
  return <GovernanceActivityCard timelineItems={[item]} loading={false} />
}

it.each([
  { sourceType: 'quota_request', label: 'Quota requests' },
  { sourceType: 'quota_allocation', label: 'Member wallet allocations' },
  { sourceType: 'budget_delegation', label: 'Department budget delegations' },
])(
  'shows the $label record type instead of a trace ID',
  ({ sourceType, label }) => {
    render(
      <GovernanceRecordFixture
        target={departmentTarget}
        sourceType={sourceType}
      />
    )

    expect(
      screen.getByRole('columnheader', { name: 'Type' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('columnheader', { name: 'Trace ID' })
    ).not.toBeInTheDocument()
    expect(screen.getAllByRole('cell')[0]).toHaveTextContent(label)
    expect(
      screen.queryByText('budget_delegation:42:create')
    ).not.toBeInTheDocument()
  }
)

it.each([
  { expected: '—', summary: undefined },
  { expected: 'Sent', summary: { total: 2, sent: 2 } },
  { expected: 'Not sent', summary: { total: 3, sent: 0 } },
  { expected: 'Sent 1/3', summary: { total: 3, sent: 1 } },
])(
  'shows compact delivery state $expected from the timeline summary',
  ({ expected, summary }) => {
    render(
      <GovernanceRecordFixture
        target={departmentTarget}
        notificationDelivery={summary}
      />
    )
    const cell = screen.getByRole('cell', { name: expected })

    expect(cell.textContent).toBe(expected)
    expect(within(cell).queryByRole('button')).not.toBeInTheDocument()
    expect(within(cell).queryByRole('link')).not.toBeInTheDocument()
    expect(
      within(cell).queryByText('budget_delegation:42:create')
    ).not.toBeInTheDocument()
  }
)

it.each([
  { action: 'submit', status: 'submitted', delta: 0, change: undefined },
  { action: 'reject', status: 'rejected', delta: 0, change: undefined },
  {
    action: 'approve',
    status: 'fulfilled',
    delta: 250_000,
    change: '250,000 quota',
  },
])(
  'shows requested quota separately from the actual change after $action',
  ({ action, status, delta, change }) => {
    render(
      <GovernanceActivityCard
        loading={false}
        timelineItems={[
          governanceRecord({
            trace_id: `quota_request:42:${action}`,
            source_type: 'quota_request',
            action_type: `enterprise.organization.quota_request.${action}`,
            requested_quota: 500_000,
            quota_delta: delta,
            status,
          }),
        ]}
      />
    )
    const quota = screen.getAllByRole('cell')[4]

    if (change) {
      expect(within(quota).getByText(change)).toBeInTheDocument()
    }
    expect(within(quota).queryByText('0 quota')).not.toBeInTheDocument()
    expect(
      within(quota).queryByText(/^Approx\. \$0(?:\.0+)?$/)
    ).not.toBeInTheDocument()
    expect(within(quota).getByText('Requested Quota')).toBeInTheDocument()
    expect(within(quota).getByText('500,000 quota')).toBeInTheDocument()
  }
)

it.each([
  {
    name: 'a department budget delegation',
    sourceType: 'budget_delegation',
    action: 'enterprise.organization.budget_delegation.create',
    delta: 250_000,
    expected: '250,000 quota',
  },
  {
    name: 'an allocation reclamation',
    sourceType: 'quota_allocation',
    action: 'enterprise.organization.quota_allocation.reclaim',
    delta: -250_000,
    expected: '-250,000 quota',
  },
  {
    name: 'an allocation reclamation with no remaining quota',
    sourceType: 'quota_allocation',
    action: 'enterprise.organization.quota_allocation.reclaim',
    delta: 0,
    expected: '0 quota',
  },
])('shows $expected for $name', ({ sourceType, action, delta, expected }) => {
  render(
    <GovernanceActivityCard
      loading={false}
      timelineItems={[
        governanceRecord({
          source_type: sourceType,
          action_type: action,
          quota_delta: delta,
        }),
      ]}
    />
  )
  const quota = screen.getAllByRole('cell')[4]

  expect(within(quota).getByText(expected)).toBeInTheDocument()
})

it('keeps the action and notification outcome attached to each event for the same request', () => {
  const submitted = governanceRecord({
    trace_id: 'quota_request:42:submit',
    source_type: 'quota_request',
    action_type: 'enterprise.organization.quota_request.submit',
    status: 'submitted',
    notification_delivery: { total: 1, sent: 1 },
  })
  const rejected = governanceRecord({
    trace_id: 'quota_request:42:reject',
    source_type: 'quota_request',
    action_type: 'enterprise.organization.quota_request.reject',
    status: 'rejected',
    notification_delivery: { total: 1, sent: 0 },
  })
  const { rerender } = render(
    <GovernanceActivityCard
      loading={false}
      timelineItems={[submitted, rejected]}
    />
  )
  const submissionRow = screen.getByRole('row', {
    name: /Quota request submitted/,
  })
  const rejectionRow = screen.getByRole('row', {
    name: /Quota request rejected/,
  })

  expect(
    within(submissionRow).getByRole('cell', { name: 'Sent' })
  ).toBeInTheDocument()
  expect(
    within(rejectionRow).getByRole('cell', { name: 'Not sent' })
  ).toBeInTheDocument()

  rerender(
    <GovernanceActivityCard loading={false} timelineItems={[rejected]} />
  )

  expect(
    screen.queryByRole('row', { name: /Quota request submitted/ })
  ).not.toBeInTheDocument()
  expect(screen.getAllByRole('row')).toHaveLength(2)
  expect(screen.getByRole('cell', { name: 'Not sent' })).toBeInTheDocument()
})

it('translates governance results when switching between Chinese interfaces', async () => {
  const i18n = createInstance()
  await i18n.init({
    lng: 'en',
    fallbackLng: 'en',
    resources: { en, zhCN, zhTW },
    interpolation: { escapeValue: false },
  })
  const statuses = [
    'revoked',
    'closed',
    'approved',
    'rejected',
    'fulfilled',
    'pending',
    'running',
    'succeeded',
    'failed',
    'canceled',
    'expired',
  ]
  render(
    <I18nextProvider i18n={i18n}>
      <GovernanceActivityCard
        loading={false}
        timelineItems={statuses.map((status, index) =>
          governanceRecord({
            trace_id: `event:${index}`,
            source_id: index,
            status,
          })
        )}
      />
    </I18nextProvider>
  )

  for (const [language, labels] of [
    [
      'zhCN',
      [
        '已撤销',
        '已关闭',
        '已批准',
        '已拒绝',
        '已完成',
        '待确认',
        '运行中',
        '已成功',
        '失败',
        '已取消',
        '已过期',
      ],
    ],
    [
      'zhTW',
      [
        '已撤銷',
        '已關閉',
        '已核准',
        '已拒絕',
        '已完成',
        '待確認',
        '執行中',
        '已成功',
        '失敗',
        '已取消',
        '已過期',
      ],
    ],
  ] as const) {
    await act(() => i18n.changeLanguage(language))
    const rows = screen.getAllByRole('row').slice(1)

    for (const [index, label] of labels.entries()) {
      expect(within(rows[index]).getAllByRole('cell')[5]).toHaveTextContent(
        label
      )
    }
  }
})

it.each([
  { action: 'cancel', label: 'Quota request cancelled' },
  { action: 'expire', label: 'Quota request expired' },
])('labels a quota request terminal action $action', ({ action, label }) => {
  render(
    <GovernanceActivityCard
      loading={false}
      timelineItems={[
        governanceRecord({
          source_type: 'quota_request',
          action_type: `enterprise.organization.quota_request.${action}`,
        }),
      ]}
    />
  )

  expect(screen.getByRole('cell', { name: label })).toBeInTheDocument()
})

it.each([
  {
    language: 'en',
    labels: [
      'Allocation expired',
      'Allocation revoked',
      'Allocation adjusted',
      'Allocation created',
      'Unknown governance action',
    ],
    expired: 'Expired',
    sent: 'Sent',
  },
  {
    language: 'zhCN',
    labels: [
      '额度分配已过期',
      '额度分配已撤销',
      '额度分配已调整',
      '额度分配已创建',
      '未知治理动作',
    ],
    expired: '已过期',
    sent: '已发送',
  },
  {
    language: 'zhTW',
    labels: [
      '額度分配已過期',
      '額度分配已撤銷',
      '額度分配已調整',
      '額度分配已建立',
      '未知治理動作',
    ],
    expired: '已過期',
    sent: 'Sent',
  },
])(
  'labels known allocation actions and preserves unknown fallback in $language',
  async ({ language, labels, expired, sent }) => {
    const i18n = createInstance()
    await i18n.init({
      lng: language,
      fallbackLng: 'en',
      resources: { en, zhCN, zhTW },
      interpolation: { escapeValue: false },
    })
    const events = [
      { action: 'balance_expiry_task', status: 'expired' },
      { action: 'wallet_state_sync_task', status: 'revoked' },
      { action: 'supersede', status: 'superseded' },
      { action: 'supersede.create', status: 'active' },
      { action: 'future_task', status: 'expired' },
    ]
    render(
      <I18nextProvider i18n={i18n}>
        <GovernanceActivityCard
          loading={false}
          timelineItems={events.map(({ action, status }, index) =>
            governanceRecord({
              trace_id: `quota_allocation:${index}:${action}`,
              source_type: 'quota_allocation',
              source_id: index,
              action_type: `enterprise.organization.quota_allocation.${action}`,
              status,
              quota_delta: -500_000,
              notification_delivery: { total: 1, sent: 1 },
            })
          )}
        />
      </I18nextProvider>
    )
    const rows = screen.getAllByRole('row').slice(1)

    for (const [index, label] of labels.entries()) {
      expect(within(rows[index]).getAllByRole('cell')[1]).toHaveTextContent(
        label
      )
    }
    expect(within(rows[0]).getAllByRole('cell')[5]).toHaveTextContent(expired)
    expect(within(rows[0]).getByText(/^-500,000/)).toBeInTheDocument()
    expect(
      within(rows[0]).getByRole('cell', { name: sent })
    ).toBeInTheDocument()
  }
)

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

it('shows active business results under processing and notification delivery headers', () => {
  render(<GovernanceRecordFixture target={departmentTarget} />)

  expect(
    screen.getByRole('columnheader', { name: 'Processing Result' })
  ).toBeInTheDocument()
  expect(
    screen.getByRole('columnheader', { name: 'Notification Delivery' })
  ).toBeInTheDocument()
  expect(screen.getByText('Active', { exact: true })).toBeInTheDocument()
  expect(screen.queryByText('Unknown status')).not.toBeInTheDocument()
  expect(screen.queryByText('Requested Quota')).not.toBeInTheDocument()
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
