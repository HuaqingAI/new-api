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
import { describe, test } from 'bun:test'
import assert from 'node:assert/strict'
import { Buffer } from 'node:buffer'

import { isRedirect } from '@tanstack/react-router'
import type { ComponentProps } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { useForm } from 'react-hook-form'
import { I18nextProvider } from 'react-i18next'

import type { DepartmentTreeNode } from '@/features/enterprise-organization/types'
import { buildSearchParams } from '@/features/usage-logs/lib/filter'
import i18n from '@/i18n/config'
import { api } from '@/lib/api'
import dayjs from '@/lib/dayjs'
import { ROLE } from '@/lib/roles'
import { Route as EnterpriseUsageRoute } from '@/routes/_authenticated/enterprise-usage/index'
import { useAuthStore } from '@/stores/auth-store'

import {
  departmentDetailQueryKey,
  departmentOverviewQueryKey,
  departmentPeersQueryKey,
  departmentUsageReportQueryKey,
  departmentSummaryQueryKey,
  exportDepartmentUsageCSV,
  getDepartmentUsageReportConfig,
  saveDepartmentUsageReportConfig,
  sendDepartmentUsageReportNow,
} from './api'
import { EnterpriseUsageContent } from './index'
import { shouldRefreshSelectedDepartmentUsage } from './lib/department-usage-refresh'
import {
  enterpriseUsageSearchSchema,
  formatModelDistributionSummary,
  mergeEnterpriseUsageSearch,
  normalizeEnterpriseUsageSearch,
  resolveEnterpriseUsageSyncedSearch,
  resolveDepartmentUsageExportParams,
  resolveEnterpriseUsageRange,
  resolveRecentLogsSearch,
  resolveRecentLogsUserOptions,
  shouldSyncEnterpriseUsageSearch,
  shouldResetReportForm,
  sortDepartmentUserRanking,
} from './lib/enterprise-usage-state'
import {
  compareDepartmentUsageItems,
  normalizeDepartmentUsageDetail,
  normalizeDepartmentUsageItems,
} from './lib/usage-normalizers'
import type {
  DepartmentUsageDetailResponse,
  DepartmentUsageRankingState,
  DepartmentUsageLogUserOption,
  DepartmentUsageReportJobItem,
  DepartmentUsageSummaryScope,
  DepartmentUsageSummaryItem,
} from './types'

describe('Enterprise usage overview dashboard', () => {
  test('resolves default and preset-backed time windows into exact query params', () => {
    const now = new Date('2026-05-29T12:00:00.000Z')
    const current = dayjs(now).tz('Asia/Shanghai')

    const today = resolveEnterpriseUsageRange({}, now)
    assert.equal(today.preset, 'today')
    assert.equal(today.from, current.startOf('day').unix())
    assert.equal(today.to, current.add(1, 'day').startOf('day').unix())
    assert.equal(today.rangeLabel, '2026-05-29 ~ 2026-05-29')

    const yesterday = resolveEnterpriseUsageRange({ preset: 'yesterday' }, now)
    assert.equal(
      yesterday.from,
      current.subtract(1, 'day').startOf('day').unix()
    )
    assert.equal(yesterday.to, current.startOf('day').unix())
    assert.equal(yesterday.rangeLabel, '2026-05-28 ~ 2026-05-28')

    const last7 = resolveEnterpriseUsageRange({ preset: 'last7d' }, now)
    assert.equal(last7.from, current.subtract(6, 'day').startOf('day').unix())
    assert.equal(last7.to, current.add(1, 'day').startOf('day').unix())
    assert.equal(last7.rangeLabel, '2026-05-23 ~ 2026-05-29')

    const last30 = resolveEnterpriseUsageRange({ preset: 'last30d' }, now)
    assert.equal(last30.from, current.subtract(29, 'day').startOf('day').unix())
    assert.equal(last30.to, current.add(1, 'day').startOf('day').unix())
    assert.equal(last30.rangeLabel, '2026-04-30 ~ 2026-05-29')
  })

  test('accepts valid custom ranges and falls back invalid custom ranges to today', () => {
    const now = new Date('2026-05-29T12:00:00.000Z')

    const custom = resolveEnterpriseUsageRange(
      {
        preset: 'custom',
        from: 1748390400,
        to: 1748476800,
      },
      now
    )
    assert.equal(custom.isCustom, true)
    assert.equal(custom.isRangeValid, true)
    assert.equal(custom.from, 1748390400)
    assert.equal(custom.to, 1748476800)
    assert.equal(custom.customToDate, '2025-05-28')
    assert.equal(
      custom.rangeLabel,
      `${dayjs(custom.from * 1000)
        .tz('Asia/Shanghai')
        .format('YYYY-MM-DD')} ~ ${dayjs(custom.to * 1000)
        .tz('Asia/Shanghai')
        .subtract(1, 'second')
        .format('YYYY-MM-DD')}`
    )

    const invalid = resolveEnterpriseUsageRange(
      {
        preset: 'custom',
        from: 1748476800,
        to: 1748476800,
      },
      now
    )
    assert.equal(invalid.preset, 'today')
    assert.equal(invalid.isCustom, false)
    assert.equal(invalid.isRangeValid, true)
  })

  test('search schema preserves custom from/to values', () => {
    const parsed = enterpriseUsageSearchSchema.parse({
      preset: 'custom',
      from: '1748390400',
      to: '1748476800',
      tenant_id: '3',
    })
    assert.equal(parsed.preset, 'custom')
    assert.equal(parsed.from, 1748390400)
    assert.equal(parsed.to, 1748476800)
    assert.equal(parsed.tenant_id, 3)
  })

  test('merges route search without leaking incompatible global sort values', () => {
    assert.deepEqual(
      mergeEnterpriseUsageSearch(
        {
          sort: 'model-name',
          page: 3,
          preset: 'last7d',
        },
        { dept_id: 12 }
      ),
      {
        preset: 'last7d',
        sort: 'quota',
        dept_id: 12,
      }
    )
  })

  test('keeps an absent department selection in enterprise overview mode and clears stale child state', () => {
    const departments = [
      departmentTreeNode({
        id: 1,
        name: 'Headquarters',
        children: [
          departmentTreeNode({
            id: 2,
            parent_id: 1,
            name: 'Engineering',
          }),
        ],
      }),
      departmentTreeNode({
        id: 3,
        name: 'Operations',
      }),
    ]

    assert.deepEqual(
      normalizeEnterpriseUsageSearch({
        departments,
        search: {
          dept_id: undefined,
          log_user: 'alice',
          sort: 'tokens',
          summary_sort: 'users',
          summary_order: 'asc',
        },
      }),
      {
        dept_id: undefined,
        include_descendants: false,
        log_user: undefined,
        sort: 'tokens',
        summary_sort: 'users',
        summary_order: 'asc',
      }
    )

    assert.deepEqual(
      normalizeEnterpriseUsageSearch({
        departments,
        search: {
          dept_id: 999,
          log_user: 'alice',
          sort: 'quota',
        },
      }),
      {
        dept_id: undefined,
        include_descendants: false,
        log_user: undefined,
        sort: 'quota',
      }
    )

    assert.deepEqual(
      normalizeEnterpriseUsageSearch({
        departments,
        search: {
          dept_id: 2,
          log_user: 'alice',
          sort: 'requests',
        },
      }),
      {
        dept_id: 2,
        include_descendants: false,
        log_user: 'alice',
        sort: 'requests',
      }
    )

    assert.deepEqual(
      normalizeEnterpriseUsageSearch({
        departments: [],
        search: {
          dept_id: 2,
          log_user: 'alice',
          sort: 'requests',
        },
      }),
      {
        dept_id: undefined,
        include_descendants: false,
        log_user: undefined,
        sort: 'requests',
      }
    )

    const normalizedEmptyTreeSearch = normalizeEnterpriseUsageSearch({
      departments: [],
      search: {
        dept_id: 2,
        include_descendants: true,
        log_user: 'alice',
        sort: 'requests',
      },
    })
    assert.equal(
      shouldSyncEnterpriseUsageSearch(
        {
          dept_id: 2,
          include_descendants: true,
          log_user: 'alice',
          sort: 'requests',
        },
        normalizedEmptyTreeSearch
      ),
      true
    )
    assert.deepEqual(
      resolveEnterpriseUsageSyncedSearch(
        {
          dept_id: 2,
          include_descendants: true,
          log_user: 'alice',
          sort: 'requests',
        },
        normalizedEmptyTreeSearch
      ),
      {
        dept_id: undefined,
        include_descendants: undefined,
        log_user: undefined,
        sort: 'requests',
      }
    )

    assert.deepEqual(
      normalizeEnterpriseUsageSearch({
        departments: [],
        search: {
          dept_id: 2,
          include_descendants: true,
          log_user: 'alice',
          sort: 'requests',
        },
        treeResolved: false,
      }),
      {
        dept_id: 2,
        include_descendants: true,
        log_user: 'alice',
        sort: 'requests',
      }
    )
  })

  test('refreshes department-scoped data only after a department is selected', () => {
    assert.equal(shouldRefreshSelectedDepartmentUsage(undefined), false)
    assert.equal(shouldRefreshSelectedDepartmentUsage(12), true)
  })

  test('builds a serializable feature-scoped query key for department summary requests', () => {
    assert.deepEqual(departmentSummaryQueryKey(1748390400, 1748476799), [
      'enterprise',
      'usage',
      'department-summary',
      {
        from: 1748390400,
        to: 1748476799,
        tenantId: undefined,
        departmentId: undefined,
        includeDescendants: undefined,
        summarySort: undefined,
        summaryOrder: undefined,
      },
    ])

    assert.deepEqual(
      departmentSummaryQueryKey(
        1748390400,
        1748476800,
        2,
        11,
        true,
        'quota',
        'asc'
      ),
      [
        'enterprise',
        'usage',
        'department-summary',
        {
          from: 1748390400,
          to: 1748476800,
          tenantId: 2,
          departmentId: 11,
          includeDescendants: true,
          summarySort: 'quota',
          summaryOrder: 'asc',
        },
      ]
    )

    assert.deepEqual(departmentDetailQueryKey(5, 1748390400, 1748476800, 2), [
      'enterprise',
      'usage',
      'department-detail',
      {
        deptId: 5,
        from: 1748390400,
        to: 1748476800,
        tenantId: 2,
        includeDescendants: undefined,
      },
    ])

    assert.deepEqual(
      departmentOverviewQueryKey(1748390400, 1748476800, 2, 'quota', 'asc'),
      [
        'enterprise',
        'usage',
        'department-overview',
        {
          from: 1748390400,
          to: 1748476800,
          tenantId: 2,
          summarySort: 'quota',
          summaryOrder: 'asc',
        },
      ]
    )

    assert.deepEqual(
      departmentPeersQueryKey(5, 1748390400, 1748476800, 2, true),
      [
        'enterprise',
        'usage',
        'department-peers',
        {
          departmentId: 5,
          from: 1748390400,
          to: 1748476800,
          tenantId: 2,
          includeDescendants: true,
          summarySort: undefined,
          summaryOrder: undefined,
        },
      ]
    )

    assert.deepEqual(departmentUsageReportQueryKey, [
      'enterprise',
      'usage',
      'report-config',
    ])
  })

  test('route guard redirects non-admin users to 403 and allows admins', () => {
    const { auth } = useAuthStore.getState()
    const previousUser = auth.user

    try {
      auth.setUser({
        id: 1001,
        username: 'member',
        role: ROLE.USER,
      })

      let redirected: unknown = null
      try {
        EnterpriseUsageRoute.options.beforeLoad?.({} as never)
      } catch (error) {
        redirected = error
      }

      assert.ok(isRedirect(redirected))
      if (isRedirect(redirected)) {
        assert.equal(redirected.options.to, '/403')
      }

      auth.setUser({
        id: 1002,
        username: 'admin',
        role: ROLE.ADMIN,
      })

      assert.doesNotThrow(() =>
        EnterpriseUsageRoute.options.beforeLoad?.({} as never)
      )
    } finally {
      auth.setUser(previousUser)
    }
  })

  test('renders enterprise overview metrics and root department ranking without selecting a department', () => {
    const html = renderToStaticMarkup(
      <I18nextProvider i18n={i18n}>
        <EnterpriseUsageContent
          departments={[
            departmentTreeNode({
              id: 1,
              name: 'Engineering',
              children: [
                departmentTreeNode({
                  id: 2,
                  parent_id: 1,
                  name: 'Platform',
                }),
              ],
            }),
            departmentTreeNode({
              id: 3,
              name: 'Operations',
              children: [
                departmentTreeNode({
                  id: 4,
                  parent_id: 3,
                  name: 'Platform',
                }),
              ],
            }),
          ]}
          items={[]}
          overviewMetrics={{
            request_count: 12,
            prompt_tokens: 1200,
            completion_tokens: 600,
            quota: 320000,
            user_count: 3,
            department_count: 2,
            consuming_department_count: 1,
            unassigned_request_count: 2,
            unassigned_quota: 40000,
            data_through: 1748563200,
          }}
          ranking={departmentRankingState()}
          selectedDepartmentId={undefined}
          detail={null}
          detailLoading={false}
          detailErrorMessage={null}
          isLoading={false}
          errorMessage={null}
          rangeLabel='2026-05-28 ~ 2026-05-28'
          customRange={{
            from: '2026-05-28',
            to: '2026-05-28',
            isValid: true,
          }}
          onCustomRangeChange={() => undefined}
          onApplyCustomRange={() => undefined}
          onPresetChange={() => undefined}
          selectedPreset='today'
          onRetry={() => undefined}
          onSelectDepartment={() => undefined}
          onBackToOverview={() => undefined}
          onRetryDetail={() => undefined}
          rankSort='quota'
          onSortChange={() => undefined}
          summarySort='requests'
          summaryOrder='desc'
          onSummarySortChange={() => undefined}
          onExport={() => undefined}
          exportLoading={false}
          selectedLogUser={undefined}
          onOpenRecentLogs={() => undefined}
        />
      </I18nextProvider>
    )

    for (const expected of [
      'Department totals cannot be added together across departments.',
      'Department Usage Overview',
      'Enterprise Requests',
      'Enterprise Quota',
      'Active Usage Users',
      'Organization Departments',
      'Unassigned Requests',
      'Department Usage Ranking',
      'Enterprise Usage Trend',
      'Department Tree',
      'Department totals are non-additive',
      '2026-05-28 ~ 2026-05-28',
      'Today',
      'Yesterday',
      'Last 7 Days',
      'Last 30 Days',
      'Custom',
      'Apply',
      'Engineering',
      'Expand All',
      'Collapse All',
    ]) {
      assert.match(html, new RegExp(escapeRegExp(expected)))
    }
    assert.doesNotMatch(
      html,
      /Select a department from the tree to drive the analysis workspace on the right\./
    )
    assert.equal((html.match(/Department Usage Ranking/g) ?? []).length, 1)
    assert.doesNotMatch(
      html,
      /Root Department Ranking|Second-Level Department Ranking/
    )
    assert.match(html, /aria-expanded="false"/)
  })

  test('keeps the department tree unselected while enterprise overview data is visible', () => {
    const html = renderEnterpriseUsageContent({
      departments: [
        departmentTreeNode({
          id: 10,
          name: 'Headquarters',
        }),
      ],
      items: [],
      selectedDepartmentId: undefined,
      overviewMetrics: {
        request_count: 8,
        prompt_tokens: 400,
        completion_tokens: 160,
        quota: 80000,
        user_count: 2,
        department_count: 1,
        consuming_department_count: 1,
        unassigned_request_count: 0,
        unassigned_quota: 0,
        data_through: 1748563200,
      },
    })

    assert.match(html, /Department Usage Overview/)
    assert.match(html, /Headquarters/)
    assert.doesNotMatch(html, /aria-selected="true"/)
  })

  test('renders only the supplied true peer departments for a selected department', () => {
    const html = renderEnterpriseUsageContent({
      selectedDepartmentId: 12,
      currentDepartmentName: 'Platform',
      departments: [departmentTreeNode({ id: 12, name: 'Platform' })],
      items: [departmentUsageItem({ dept_id: 12, dept_name: 'Platform' })],
      detail: detailUsageItem({ dept_id: 12, dept_name: 'Platform' }),
      peerItems: [
        departmentUsageItem({ dept_id: 12, dept_name: 'Platform' }),
        departmentUsageItem({ dept_id: 13, dept_name: 'Reliability' }),
      ],
      peers: {
        parent_department_id: 10,
        parent_department_name: 'Engineering',
        data_through: 1748563200,
        is_partial: false,
        items: [],
      },
    })

    assert.match(html, /Peers under Engineering/)
    assert.match(html, /Reliability/)
  })

  test('renders empty and error states with retry affordance', () => {
    const emptyHtml = renderToStaticMarkup(
      <I18nextProvider i18n={i18n}>
        <EnterpriseUsageContent
          items={[]}
          ranking={{
            ...departmentRankingState(),
            rows: [],
            canExpandAll: false,
          }}
          selectedDepartmentId={undefined}
          detail={null}
          detailLoading={false}
          detailErrorMessage={null}
          isLoading={false}
          errorMessage={null}
          rangeLabel='2026-05-29 ~ 2026-05-29'
          customRange={{
            from: '2026-05-29',
            to: '2026-05-29',
            isValid: true,
          }}
          onCustomRangeChange={() => undefined}
          onApplyCustomRange={() => undefined}
          onPresetChange={() => undefined}
          selectedPreset='today'
          onRetry={() => undefined}
          onSelectDepartment={() => undefined}
          onBackToOverview={() => undefined}
          onRetryDetail={() => undefined}
          rankSort='quota'
          onSortChange={() => undefined}
          summarySort='requests'
          summaryOrder='desc'
          onSummarySortChange={() => undefined}
          onExport={() => undefined}
          exportLoading={false}
          selectedLogUser={undefined}
          onOpenRecentLogs={() => undefined}
        />
      </I18nextProvider>
    )
    assert.match(emptyHtml, /No departments yet/)
    assert.match(emptyHtml, /Department Usage Ranking/)
    assert.match(emptyHtml, /Department Usage Overview/)

    const errorHtml = renderToStaticMarkup(
      <I18nextProvider i18n={i18n}>
        <EnterpriseUsageContent
          items={[]}
          selectedDepartmentId={undefined}
          detail={null}
          detailLoading={false}
          detailErrorMessage={null}
          isLoading={false}
          errorMessage={null}
          overviewErrorMessage='common.invalid_params'
          ranking={departmentRankingState()}
          rangeLabel='2026-05-29 ~ 2026-05-29'
          customRange={{
            from: '2026-05-29',
            to: '2026-05-28',
            isValid: false,
          }}
          onCustomRangeChange={() => undefined}
          onApplyCustomRange={() => undefined}
          onPresetChange={() => undefined}
          selectedPreset='custom'
          onRetry={() => undefined}
          onSelectDepartment={() => undefined}
          onBackToOverview={() => undefined}
          onRetryDetail={() => undefined}
          rankSort='quota'
          onSortChange={() => undefined}
          summarySort='requests'
          summaryOrder='desc'
          onSummarySortChange={() => undefined}
          onExport={() => undefined}
          exportLoading={false}
          selectedLogUser={undefined}
          onOpenRecentLogs={() => undefined}
        />
      </I18nextProvider>
    )
    assert.match(errorHtml, /common\.invalid_params|Invalid parameters/)
    assert.match(errorHtml, />Retry</)
    assert.match(errorHtml, /Department Usage Ranking/)
    assert.match(
      errorHtml,
      /Start time must be earlier than end time for a custom range/
    )
  })

  test('renders loading skeletons while summary data is pending', () => {
    const html = renderToStaticMarkup(
      <I18nextProvider i18n={i18n}>
        <EnterpriseUsageContent
          items={[]}
          selectedDepartmentId={undefined}
          detail={null}
          detailLoading={false}
          detailErrorMessage={null}
          isLoading={false}
          overviewLoading
          ranking={departmentRankingState()}
          errorMessage={null}
          rangeLabel='2026-05-29 ~ 2026-05-29'
          customRange={{
            from: '2026-05-29',
            to: '2026-05-29',
            isValid: true,
          }}
          onCustomRangeChange={() => undefined}
          onApplyCustomRange={() => undefined}
          onPresetChange={() => undefined}
          selectedPreset='today'
          onRetry={() => undefined}
          onSelectDepartment={() => undefined}
          onBackToOverview={() => undefined}
          onRetryDetail={() => undefined}
          rankSort='quota'
          onSortChange={() => undefined}
          summarySort='requests'
          summaryOrder='desc'
          onSummarySortChange={() => undefined}
          onExport={() => undefined}
          exportLoading={false}
          selectedLogUser={undefined}
          onOpenRecentLogs={() => undefined}
        />
      </I18nextProvider>
    )

    assert.match(html, /animate-pulse/)
    assert.doesNotMatch(html, /No department usage data for this time range/)
    assert.doesNotMatch(html, /Unable to load department usage/)
    assert.match(html, /<table/i)
    assert.match(html, /Department Usage Ranking/)
  })

  test('formats model distribution summaries without rendering a heavy detail table', () => {
    const summary = formatModelDistributionSummary(
      [
        {
          model_name: 'gpt-4o',
          request_count: 20,
          prompt_tokens: 0,
          completion_tokens: 0,
          quota: 300000,
        },
        {
          model_name: 'claude-sonnet-4',
          request_count: 10,
          prompt_tokens: 0,
          completion_tokens: 0,
          quota: 120000,
        },
        {
          model_name: 'gemini-2.5-pro',
          request_count: 6,
          prompt_tokens: 0,
          completion_tokens: 0,
          quota: 80000,
        },
        {
          model_name: 'qwen-max',
          request_count: 2,
          prompt_tokens: 0,
          completion_tokens: 0,
          quota: 10000,
        },
      ],
      (key, options) =>
        key === 'enterprise.usage.more_models'
          ? `+${options?.count as number} more models`
          : key
    )

    assert.match(summary, /gpt-4o/)
    assert.match(summary, /claude-sonnet-4/)
    assert.match(summary, /\+1 more models/)
    assert.doesNotMatch(summary, /<table/i)
  })

  test('normalizes nullish values and sorts departments by request count then quota', () => {
    const normalized = normalizeDepartmentUsageItems([
      departmentUsageItem({
        dept_id: 2,
        dept_name: 'Ops',
        request_count: 4,
        quota: 100,
        model_distribution: undefined as never,
      }),
      departmentUsageItem({
        dept_id: null,
        dept_name: '',
        request_count: 9,
        quota: 50,
      }),
      departmentUsageItem({
        dept_id: 3,
        dept_name: 'Engineering',
        request_count: 4,
        quota: 300,
      }),
    ])

    assert.equal(normalized[0]?.dept_id, null)
    assert.equal(normalized[1]?.dept_name, 'Engineering')
    assert.equal(normalized[2]?.dept_name, 'Ops')
    assert.deepEqual(normalized[2]?.model_distribution, [])

    const byUsersAsc = normalizeDepartmentUsageItems(
      [
        departmentUsageItem({ dept_id: 9, dept_name: 'Gamma', user_count: 8 }),
        departmentUsageItem({ dept_id: 8, dept_name: 'Alpha', user_count: 2 }),
      ],
      'users',
      'asc'
    )
    assert.equal(byUsersAsc[0]?.dept_name, 'Alpha')
  })

  test('uses the same summary sort comparator semantics for page ordering and export state', () => {
    const alpha = departmentUsageItem({
      dept_id: 1,
      dept_name: 'Alpha',
      request_count: 3,
      quota: 100,
      user_count: 4,
    })
    const beta = departmentUsageItem({
      dept_id: 2,
      dept_name: 'Beta',
      request_count: 9,
      quota: 200,
      user_count: 2,
    })

    assert.equal(
      compareDepartmentUsageItems(alpha, beta, 'requests', 'desc') > 0,
      true
    )
    assert.equal(
      compareDepartmentUsageItems(alpha, beta, 'dept_name', 'asc') < 0,
      true
    )
    assert.equal(
      compareDepartmentUsageItems(alpha, beta, 'users', 'desc') < 0,
      true
    )

    const duplicateNameHigherId = departmentUsageItem({
      dept_id: 5,
      dept_name: 'Alpha',
      request_count: 10,
      quota: 100,
      user_count: 2,
    })
    const duplicateNameLowerId = departmentUsageItem({
      dept_id: 3,
      dept_name: 'Alpha',
      request_count: 10,
      quota: 100,
      user_count: 2,
    })
    assert.equal(
      compareDepartmentUsageItems(
        duplicateNameHigherId,
        duplicateNameLowerId,
        'dept_name',
        'asc'
      ) > 0,
      true
    )
  })

  test('exports csv with user ranking filters and parses filename from headers', async () => {
    const originalGet = api.get
    const calls: Array<{ url: string; params?: unknown }> = []

    api.get = (async (url: string, config?: Record<string, unknown>) => {
      calls.push({ url, params: config?.params })
      return {
        data: new Blob([Buffer.from('csv')], { type: 'text/csv' }),
        headers: {
          'content-disposition':
            'attachment; filename="department-usage.csv"; filename*=UTF-8\'\'%E9%83%A8%E9%97%A8%E7%94%A8%E9%87%8F-%E4%BF%A1%E6%81%AF%E7%B3%BB%E7%BB%9F%E4%B8%AD%E5%BF%83-20240501-20240531.csv',
        },
      }
    }) as typeof api.get

    try {
      const result = await exportDepartmentUsageCSV({
        from: 1714521600,
        to: 1717113600,
        tenantId: 7,
        sort: 'requests',
      })

      assert.equal(
        result.fileName,
        '部门用量-信息系统中心-20240501-20240531.csv'
      )
      assert.equal(calls.length, 1)
      assert.deepEqual(calls[0], {
        url: '/api/enterprise/usage/export',
        params: {
          from: 1714521600,
          to: 1717113600,
          tenant_id: 7,
          sort: 'requests',
        },
      })
      assert.ok(result.blob instanceof Blob)
    } finally {
      api.get = originalGet
    }
  })

  test('rejects export responses that return business-error json blobs', async () => {
    const originalGet = api.get

    api.get = (async () => {
      return {
        data: new Blob(
          [
            JSON.stringify({
              success: false,
              message: 'common.invalid_params',
            }),
          ],
          { type: 'application/json' }
        ),
        headers: {
          'content-type': 'application/json; charset=utf-8',
        },
      }
    }) as typeof api.get

    try {
      await assert.rejects(
        () =>
          exportDepartmentUsageCSV({
            from: 1714521600,
            to: 1717113600,
          }),
        /common\.invalid_params/
      )
    } finally {
      api.get = originalGet
    }
  })

  test('loads and saves usage report configuration with expected payloads', async () => {
    const originalGet = api.get
    const originalPut = api.put
    const originalPost = api.post
    const calls: Array<{ method: string; payload: unknown }> = []

    api.get = (async (_url: string, config?: Record<string, unknown>) => {
      calls.push({ method: 'get', payload: config?.params })
      return {
        data: {
          success: true,
          message: '',
          data: {
            item: {
              id: 1,
              tenant_id: 7,
              department_id: 9,
              scope_key: 'department:9',
              include_descendants: true,
              receivers: ['ops@example.com'],
              frequency: 'weekly',
              range_type: 'last7d',
              enabled: true,
              status: 'success',
              last_run_at: 1717113600,
              next_run_at: 1717718400,
              last_success_at: 1717113600,
              last_window_start: 1716508800,
              last_window_end: 1717113600,
              run_count: 2,
              failure_count: 0,
              error_reason: '',
              last_snapshot: null,
              created_at: 1716500000,
              updated_at: 1717113600,
            },
          },
        },
      }
    }) as typeof api.get

    api.put = (async (_url: string, body?: unknown) => {
      calls.push({ method: 'put', payload: body })
      return {
        data: {
          success: true,
          message: '',
          data: {
            item: {
              id: 1,
              tenant_id: 7,
              department_id: 9,
              scope_key: 'department:9',
              include_descendants: true,
              receivers: ['ops@example.com', 'cto@example.com'],
              frequency: 'monthly',
              range_type: 'last30d',
              enabled: true,
              status: 'pending',
              last_run_at: 1717113600,
              next_run_at: 1719792000,
              last_success_at: 1717113600,
              last_window_start: 1714521600,
              last_window_end: 1717113600,
              run_count: 3,
              failure_count: 0,
              error_reason: '',
              last_snapshot: null,
              created_at: 1716500000,
              updated_at: 1717113600,
            },
          },
        },
      }
    }) as typeof api.put

    api.post = (async (_url: string, body?: unknown) => {
      calls.push({ method: 'post', payload: body })
      return {
        data: {
          success: true,
          message: '',
          data: {
            item: {
              id: 1,
              tenant_id: 7,
              department_id: 9,
              scope_key: 'department:9',
              include_descendants: true,
              receivers: ['ops@example.com', 'cto@example.com'],
              frequency: 'monthly',
              range_type: 'last30d',
              enabled: true,
              status: 'success',
              last_run_at: 1717117200,
              next_run_at: 1719792000,
              last_success_at: 1717117200,
              last_window_start: 1714521600,
              last_window_end: 1717113600,
              run_count: 4,
              failure_count: 0,
              error_reason: '',
              last_snapshot: null,
              created_at: 1716500000,
              updated_at: 1717117200,
            },
          },
        },
      }
    }) as typeof api.post

    try {
      const loaded = await getDepartmentUsageReportConfig({
        tenantId: 7,
        departmentId: 9,
        includeDescendants: true,
      })
      assert.equal(loaded.data.item.frequency, 'weekly')

      const saved = await saveDepartmentUsageReportConfig({
        tenantId: 7,
        departmentId: 9,
        includeDescendants: true,
        receivers: ['ops@example.com', 'cto@example.com'],
        frequency: 'monthly',
        rangeType: 'last30d',
        enabled: true,
      })
      assert.equal(saved.data.item.range_type, 'last30d')

      const sent = await sendDepartmentUsageReportNow({
        tenantId: 7,
        departmentId: 9,
        includeDescendants: true,
      })
      assert.equal(sent.data.item.status, 'success')

      assert.deepEqual(calls, [
        {
          method: 'get',
          payload: {
            tenant_id: 7,
            department_id: 9,
            include_descendants: true,
          },
        },
        {
          method: 'put',
          payload: {
            tenant_id: 7,
            department_id: 9,
            include_descendants: true,
            receivers: ['ops@example.com', 'cto@example.com'],
            frequency: 'monthly',
            range_type: 'last30d',
            enabled: true,
          },
        },
        {
          method: 'post',
          payload: {
            tenant_id: 7,
            department_id: 9,
            include_descendants: true,
          },
        },
      ])
    } finally {
      api.get = originalGet
      api.put = originalPut
      api.post = originalPost
    }
  })

  test('only resets the report form when scope changes or the form is still pristine', () => {
    assert.equal(
      shouldResetReportForm({
        hasReportData: true,
        isDirty: true,
        scopeChanged: false,
      }),
      false
    )
    assert.equal(
      shouldResetReportForm({
        hasReportData: true,
        isDirty: false,
        scopeChanged: false,
      }),
      true
    )
    assert.equal(
      shouldResetReportForm({
        hasReportData: true,
        isDirty: true,
        scopeChanged: true,
      }),
      true
    )
    assert.equal(
      shouldResetReportForm({
        hasReportData: false,
        isDirty: true,
        scopeChanged: false,
      }),
      false
    )
    assert.equal(
      shouldResetReportForm({
        hasReportData: false,
        isDirty: true,
        scopeChanged: true,
      }),
      true
    )
  })

  test('derives export params from user ranking scope without summary sorting', () => {
    assert.deepEqual(
      resolveDepartmentUsageExportParams(
        {
          preset: 'custom',
          from: 1714521600,
          to: 1717113600,
          tenant_id: 7,
          dept_id: 99,
          sort: 'tokens',
          summary_sort: 'users',
          summary_order: 'asc',
          log_user: 'alice',
        },
        {
          from: 1714521600,
          to: 1717113600,
        }
      ),
      {
        from: 1714521600,
        to: 1717113600,
        tenantId: 7,
        departmentId: 99,
        includeDescendants: undefined,
        sort: 'tokens',
      }
    )
  })

  test('normalizes detail arrays and sorts rankings by selected metric', () => {
    const normalized = normalizeDepartmentUsageDetail(
      detailUsageItem({
        user_ranking: undefined as never,
        model_distribution: undefined as never,
        trend: undefined as never,
        recent_logs_entry: {
          path: '/usage-logs/common',
          section: 'common',
          filters: {
            department_id: 1,
            department_name: 'Engineering',
            start_timestamp: 1748476800,
            end_timestamp: 1748563199,
            username: '',
            username_options: undefined as never,
            user_options: undefined as never,
          },
        },
      })
    )

    assert.deepEqual(normalized.user_ranking, [])
    assert.deepEqual(normalized.model_distribution, [])
    assert.deepEqual(normalized.trend, [])
    assert.deepEqual(normalized.recent_logs_entry.filters.username_options, [])
    assert.deepEqual(normalized.recent_logs_entry.filters.user_options, [])

    const byRequests = sortDepartmentUserRanking(
      detailUsageItem().user_ranking,
      'requests'
    )
    assert.equal(byRequests[0]?.username, 'alice_ops')

    const byTokens = sortDepartmentUserRanking(
      [
        ...detailUsageItem().user_ranking,
        {
          user_id: 3,
          username: 'carol',
          display_name: '',
          request_count: 1,
          prompt_tokens: 100,
          completion_tokens: 200,
          token_count: 300,
          quota: 50000,
        },
      ],
      'tokens'
    )
    assert.equal(byTokens[0]?.username, 'alice_ops')

    const quotaOrder = sortDepartmentUserRanking(
      [
        {
          user_id: 1,
          username: 'alice',
          display_name: '',
          request_count: 4,
          prompt_tokens: 400,
          completion_tokens: 160,
          token_count: 560,
          quota: 120000,
        },
        {
          user_id: 2,
          username: 'bob',
          display_name: '',
          request_count: 6,
          prompt_tokens: 260,
          completion_tokens: 120,
          token_count: 380,
          quota: 90000,
        },
      ],
      'quota'
    )
    assert.deepEqual(
      quotaOrder.map((item) => item.username),
      ['alice', 'bob']
    )

    const requestOrder = sortDepartmentUserRanking(quotaOrder, 'requests')
    assert.deepEqual(
      requestOrder.map((item) => item.username),
      ['bob', 'alice']
    )
  })

  test('renders detail drill-down with disclaimer, sorting controls and recent logs entry', () => {
    const Wrapper = () => {
      const form = useForm<{
        receivers: string
        frequency: 'daily' | 'weekly' | 'monthly'
        range_type: 'today' | 'last7d' | 'last30d'
        enabled: boolean
      }>({
        defaultValues: {
          receivers: 'ops@example.com',
          frequency: 'daily' as const,
          range_type: 'last7d' as const,
          enabled: true,
        },
      })
      return (
        <EnterpriseUsageContent
          items={[
            departmentUsageItem({ dept_id: 1, dept_name: 'Engineering' }),
          ]}
          selectedDepartmentId={1}
          detail={detailUsageItem()}
          detailLoading={false}
          detailErrorMessage={null}
          isLoading={false}
          errorMessage={null}
          rangeLabel='2026-05-28 ~ 2026-05-29'
          customRange={{
            from: '2026-05-28',
            to: '2026-05-29',
            isValid: true,
          }}
          onCustomRangeChange={() => undefined}
          onApplyCustomRange={() => undefined}
          onPresetChange={() => undefined}
          selectedPreset='today'
          onRetry={() => undefined}
          onSelectDepartment={() => undefined}
          onBackToOverview={() => undefined}
          onRetryDetail={() => undefined}
          rankSort='quota'
          onSortChange={() => undefined}
          summarySort='requests'
          summaryOrder='desc'
          onSummarySortChange={() => undefined}
          onExport={() => undefined}
          exportLoading={false}
          report={reportUsageItem()}
          reportLoading={false}
          reportErrorMessage={null}
          reportForm={form}
          onSaveReport={() => undefined}
          reportSaving={false}
          onSendReportNow={() => undefined}
          reportSending={false}
          selectedLogUser='alice'
          onOpenRecentLogs={() => undefined}
        />
      )
    }

    const html = renderToStaticMarkup(
      <I18nextProvider i18n={i18n}>
        <Wrapper />
      </I18nextProvider>
    )

    for (const expected of [
      'Engineering',
      'Current Department Analysis',
      'Usage Trend',
      'User Usage Ranking',
      'Sort by Quota',
      'Sort by Requests',
      'Sort by Tokens',
      'Open Recent Logs',
      'Recent Logs User Filter',
      'Scheduled Usage Reports',
      'Analysis Notes',
      'Save Report Configuration',
      'Send Report Now',
      'Inspect top users, model mix, time trend, and recent logs.',
      'Alice Zhang',
      'alice_ops · #1',
      'bob',
      'claude-sonnet-4',
    ]) {
      assert.match(html, new RegExp(escapeRegExp(expected)))
    }
  })

  test('keeps an explicitly empty organization tree empty when historical usage exists', () => {
    const html = renderEnterpriseUsageContent({
      departments: [],
      items: [
        departmentUsageItem({ dept_id: 106, dept_name: 'Retired department' }),
      ],
      selectedDepartmentId: undefined,
    })

    assert.match(html, /No departments yet/)
    assert.doesNotMatch(html, /role="treeitem"/)
  })

  test('renders the provided organization tree as the primary usage navigator', () => {
    const html = renderEnterpriseUsageContent({
      departments: [
        departmentTreeNode({
          id: 10,
          name: 'Headquarters',
          children: [
            departmentTreeNode({
              id: 11,
              parent_id: 10,
              name: 'Platform',
            }),
          ],
        }),
        departmentTreeNode({
          id: 20,
          name: 'Operations',
        }),
      ],
      expandedDepartmentIds: [10],
      items: [
        departmentUsageItem({ dept_id: 10, dept_name: 'Headquarters' }),
        departmentUsageItem({ dept_id: 11, dept_name: 'Platform' }),
        departmentUsageItem({ dept_id: 20, dept_name: 'Operations' }),
      ],
      selectedDepartmentId: 11,
      currentDepartmentName: 'Platform',
      detail: detailUsageItem({
        dept_id: 11,
        dept_name: 'Platform',
      }),
    })

    for (const expected of [
      'Department Tree',
      'Headquarters',
      'Platform',
      'Parent ID 10',
      'Operations',
      'Current department context',
      'Current Department Analysis',
    ]) {
      assert.match(html, new RegExp(escapeRegExp(expected)))
    }
  })

  test('keeps descendant scope visible inside the current department analysis shell', () => {
    const html = renderEnterpriseUsageContent({
      items: [
        departmentUsageItem({
          dept_id: 10,
          dept_name: 'Headquarters',
          request_count: 10,
          user_count: 2,
          quota: 100000,
        }),
      ],
      selectedDepartmentId: 10,
      currentDepartmentName: 'Headquarters',
      includeDescendants: true,
      summaryScope: departmentUsageScope({
        department_id: 10,
        department_name: 'Headquarters subtree',
        include_descendants: true,
        department_ids: [10, 11, 12],
        request_count: 30,
        user_count: 6,
        quota: 300000,
      }),
      detail: detailUsageItem({
        dept_id: 10,
        dept_name: 'Headquarters',
      }),
    })

    for (const expected of [
      'Include descendants',
      'Current scope: Headquarters subtree and all descendant departments',
      'Headquarters subtree',
      '30',
      '6',
    ]) {
      assert.match(html, new RegExp(escapeRegExp(expected)))
    }
  })

  test('surfaces selected recent-log user context without leaving the analysis view', () => {
    const html = renderEnterpriseUsageContent({
      items: [departmentUsageItem({ dept_id: 1, dept_name: 'Engineering' })],
      selectedDepartmentId: 1,
      currentDepartmentName: 'Engineering',
      detail: detailUsageItem(),
      selectedLogUser: 'alice_ops',
    })

    for (const expected of [
      'Open Recent Logs',
      'Recent Logs User Filter',
      'Alice Zhang',
      'bob',
      'Analysis Notes',
      'Detail ranking and recent logs stay on the current department and do not auto-expand the full descendant tree.',
    ]) {
      assert.match(html, new RegExp(escapeRegExp(expected)))
    }

    assert.match(html, /bg-primary\/10[^>]*>Alice Zhang</)
  })

  test('renders report delivery failure state in the scheduled reports card', () => {
    const Wrapper = () => {
      const form = useForm<{
        receivers: string
        frequency: 'daily' | 'weekly' | 'monthly'
        range_type: 'today' | 'last7d' | 'last30d'
        enabled: boolean
      }>({
        defaultValues: {
          receivers: 'ops@example.com',
          frequency: 'weekly' as const,
          range_type: 'last30d' as const,
          enabled: true,
        },
      })
      return (
        <EnterpriseUsageContent
          items={[
            departmentUsageItem({ dept_id: 1, dept_name: 'Engineering' }),
          ]}
          selectedDepartmentId={1}
          detail={detailUsageItem()}
          detailLoading={false}
          detailErrorMessage={null}
          isLoading={false}
          errorMessage={null}
          rangeLabel='2026-05-28 ~ 2026-05-29'
          customRange={{
            from: '2026-05-28',
            to: '2026-05-29',
            isValid: true,
          }}
          onCustomRangeChange={() => undefined}
          onApplyCustomRange={() => undefined}
          onPresetChange={() => undefined}
          selectedPreset='today'
          onRetry={() => undefined}
          onSelectDepartment={() => undefined}
          onBackToOverview={() => undefined}
          onRetryDetail={() => undefined}
          rankSort='quota'
          onSortChange={() => undefined}
          summarySort='requests'
          summaryOrder='desc'
          onSummarySortChange={() => undefined}
          onExport={() => undefined}
          exportLoading={false}
          report={reportUsageItem({
            status: 'failed',
            failure_count: 2,
            error_reason: 'smtp down',
          })}
          reportLoading={false}
          reportErrorMessage={null}
          reportForm={form}
          onSaveReport={() => undefined}
          reportSaving={false}
          onSendReportNow={() => undefined}
          reportSending={false}
          selectedLogUser='alice'
          onOpenRecentLogs={() => undefined}
        />
      )
    }

    const html = renderToStaticMarkup(
      <I18nextProvider i18n={i18n}>
        <Wrapper />
      </I18nextProvider>
    )

    for (const expected of [
      'Scheduled Usage Reports',
      'Last Delivery Error',
      'smtp down',
      'failed',
      '2',
      'Save Report Configuration',
      'Send Report Now',
    ]) {
      assert.match(html, new RegExp(escapeRegExp(expected)))
    }
  })

  test('preserves department context when opening recent logs filters', () => {
    const params = buildSearchParams(
      {
        startTime: new Date(1748476800000),
        endTime: new Date(1748563200000),
        username: 'alice',
        departmentContext: {
          departmentId: 1,
          departmentName: 'Engineering',
        },
      },
      'common'
    )

    assert.equal(params.departmentId, 1)
    assert.equal(params.departmentName, 'Engineering')
    assert.equal(params.username, 'alice')
  })

  test('prefers only real usernames for recent logs and never uses display names as filters', () => {
    const entry = detailUsageItem().recent_logs_entry

    assert.deepEqual(resolveRecentLogsSearch(entry, 'bob'), {
      departmentId: 1,
      departmentName: 'Engineering',
      startTime: 1748476800000,
      endTime: 1748563200000,
      username: 'bob',
    })

    assert.deepEqual(resolveRecentLogsSearch(entry, 'carol'), {
      departmentId: 1,
      departmentName: 'Engineering',
      startTime: 1748476800000,
      endTime: 1748563200000,
      username: 'alice_ops',
    })

    assert.deepEqual(resolveRecentLogsSearch(entry, 'Alice Zhang'), {
      departmentId: 1,
      departmentName: 'Engineering',
      startTime: 1748476800000,
      endTime: 1748563200000,
      username: 'alice_ops',
    })
    assert.notEqual(
      resolveRecentLogsSearch(entry, 'Alice Zhang').username,
      'Alice Zhang'
    )

    assert.deepEqual(resolveRecentLogsSearch(entry), {
      departmentId: 1,
      departmentName: 'Engineering',
      startTime: 1748476800000,
      endTime: 1748563200000,
      username: 'alice_ops',
    })
  })

  test('does not fabricate user ids when recent log user options fall back to usernames', () => {
    const entry = {
      ...detailUsageItem().recent_logs_entry,
      filters: {
        ...detailUsageItem().recent_logs_entry.filters,
        username_options: ['alice_ops'],
        user_options: [],
      },
    }

    assert.deepEqual(resolveRecentLogsUserOptions(entry), [
      {
        username: 'alice_ops',
        display_name: '',
      },
    ])

    const html = renderEnterpriseUsageContent({
      detail: detailUsageItem({
        user_ranking: [],
        recent_logs_entry: entry,
      }),
    })
    assert.match(html, /alice_ops/)
    assert.doesNotMatch(html, /User ID #1/)
  })
})

function departmentRankingState(): DepartmentUsageRankingState {
  return {
    rows: [
      {
        dept_id: 1,
        dept_name: 'Engineering',
        parent_id: null,
        has_children: true,
        status: 1,
        request_count: 12,
        prompt_tokens: 1200,
        completion_tokens: 600,
        quota: 320000,
        user_count: 3,
        depth: 0,
        path: ['Engineering'],
        expanded: false,
        branchStatus: 'idle',
      },
    ],
    isLoading: false,
    error: null,
    notice: null,
    bulkStatus: 'idle',
    progress: { completed: 0, running: 0, failed: 0 },
    canExpandAll: true,
    canCollapseAll: false,
    toggle: () => undefined,
    expandAll: () => undefined,
    collapseAll: () => undefined,
    retry: () => undefined,
    refresh: async () => undefined,
    getExportRows: async () => [],
  }
}

function renderEnterpriseUsageContent(
  overrides: Partial<ComponentProps<typeof EnterpriseUsageContent>> = {}
) {
  const props = {
    items: [departmentUsageItem({ dept_id: 1, dept_name: 'Engineering' })],
    selectedDepartmentId: 1,
    currentDepartmentName: 'Engineering',
    detail: null,
    detailLoading: false,
    detailErrorMessage: null,
    isLoading: false,
    errorMessage: null,
    rangeLabel: '2026-05-28 ~ 2026-05-29',
    customRange: {
      from: '2026-05-28',
      to: '2026-05-29',
      isValid: true,
    },
    onCustomRangeChange: () => undefined,
    onApplyCustomRange: () => undefined,
    onPresetChange: () => undefined,
    selectedPreset: 'today',
    onRetry: () => undefined,
    onSelectDepartment: () => undefined,
    onRetryDetail: () => undefined,
    rankSort: 'quota',
    onSortChange: () => undefined,
    summarySort: 'requests',
    summaryOrder: 'desc',
    onSummarySortChange: () => undefined,
    onExport: () => undefined,
    exportLoading: false,
    selectedLogUser: undefined,
    onOpenRecentLogs: () => undefined,
    ...overrides,
  } satisfies ComponentProps<typeof EnterpriseUsageContent>

  return renderToStaticMarkup(
    <I18nextProvider i18n={i18n}>
      <EnterpriseUsageContent {...props} />
    </I18nextProvider>
  )
}

function departmentUsageItem(
  overrides: Partial<DepartmentUsageSummaryItem>
): DepartmentUsageSummaryItem {
  return {
    dept_id: 1,
    dept_name: 'Engineering',
    window_start: 1748476800,
    window_end: 1748563199,
    request_count: 10,
    prompt_tokens: 1000,
    completion_tokens: 500,
    quota: 250000,
    user_count: 2,
    model_distribution: [],
    ...overrides,
  }
}

function departmentUsageScope(
  overrides: Partial<DepartmentUsageSummaryScope>
): DepartmentUsageSummaryScope {
  return {
    department_id: 1,
    department_name: 'Engineering',
    include_descendants: false,
    department_ids: [1],
    request_count: 10,
    prompt_tokens: 1000,
    completion_tokens: 500,
    quota: 250000,
    user_count: 2,
    ...overrides,
  }
}

function detailUsageItem(
  overrides: Partial<DepartmentUsageDetailResponse> = {}
): DepartmentUsageDetailResponse {
  return {
    dept_id: 1,
    dept_name: 'Engineering',
    window_start: 1748476800,
    window_end: 1748563200,
    request_count: 6,
    prompt_tokens: 600,
    completion_tokens: 240,
    token_count: 840,
    quota: 180000,
    user_count: 2,
    user_ranking: [
      {
        user_id: 1,
        username: 'alice_ops',
        display_name: 'Alice Zhang',
        request_count: 4,
        prompt_tokens: 400,
        completion_tokens: 160,
        token_count: 560,
        quota: 120000,
      },
      {
        user_id: 2,
        username: 'bob',
        display_name: '',
        request_count: 2,
        prompt_tokens: 200,
        completion_tokens: 80,
        token_count: 280,
        quota: 60000,
      },
    ],
    model_distribution: [
      {
        model_name: 'gpt-4o',
        request_count: 4,
        prompt_tokens: 400,
        completion_tokens: 160,
        quota: 120000,
      },
      {
        model_name: 'claude-sonnet-4',
        request_count: 2,
        prompt_tokens: 200,
        completion_tokens: 80,
        quota: 60000,
      },
    ],
    trend: [
      {
        window_start: 1748476800,
        window_end: 1748480400,
        request_count: 3,
        prompt_tokens: 300,
        completion_tokens: 120,
        token_count: 420,
        quota: 90000,
        user_count: 2,
      },
      {
        window_start: 1748480400,
        window_end: 1748484000,
        request_count: 3,
        prompt_tokens: 300,
        completion_tokens: 120,
        token_count: 420,
        quota: 90000,
        user_count: 1,
      },
    ],
    child_departments: [],
    recent_logs_entry: {
      path: '/usage-logs/common',
      section: 'common',
      filters: {
        department_id: 1,
        department_name: 'Engineering',
        start_timestamp: 1748476800,
        end_timestamp: 1748563199,
        username: '',
        username_options: ['alice_ops', 'bob'],
        user_options: [
          {
            user_id: 1,
            username: 'alice_ops',
            display_name: 'Alice Zhang',
          },
          {
            user_id: 2,
            username: 'bob',
            display_name: '',
          },
        ] satisfies DepartmentUsageLogUserOption[],
      },
    },
    scope: {
      department_ids: [1],
      include_descendants: false,
      metric_basis: 'direct',
      department_count: 1,
      consuming_department_count: 1,
      data_through: 1748563200,
      is_partial: false,
    },
    ...overrides,
  }
}

function reportUsageItem(
  overrides: Partial<DepartmentUsageReportJobItem> = {}
): DepartmentUsageReportJobItem {
  return {
    id: 1,
    tenant_id: 0,
    department_id: null,
    scope_key: 'tenant',
    include_descendants: false,
    receivers: ['ops@example.com'],
    frequency: 'daily',
    range_type: 'last7d',
    enabled: true,
    status: 'success',
    last_run_at: 1748563200,
    next_run_at: 1748649600,
    last_success_at: 1748563200,
    last_window_start: 1747964800,
    last_window_end: 1748563200,
    run_count: 2,
    failure_count: 0,
    error_reason: '',
    last_snapshot: null,
    created_at: 1747964800,
    updated_at: 1748563200,
    ...overrides,
  }
}

function escapeRegExp(value: string) {
  return value.replaceAll(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

function departmentTreeNode(
  overrides: Partial<DepartmentTreeNode> &
    Pick<DepartmentTreeNode, 'id' | 'name'>
): DepartmentTreeNode {
  return {
    id: overrides.id,
    tenant_id: overrides.tenant_id ?? 1,
    name: overrides.name,
    parent_id: overrides.parent_id ?? null,
    status: overrides.status ?? 1,
    source_type: overrides.source_type ?? 1,
    external_id: overrides.external_id ?? '',
    sync_status: overrides.sync_status ?? 1,
    sync_error: overrides.sync_error ?? '',
    name_history: overrides.name_history ?? [],
    created_at: overrides.created_at ?? 0,
    updated_at: overrides.updated_at ?? 0,
    deleted_at: overrides.deleted_at ?? 0,
    children: overrides.children ?? [],
  }
}
