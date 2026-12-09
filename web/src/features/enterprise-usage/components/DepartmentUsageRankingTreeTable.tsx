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
import {
  ChevronDown,
  ChevronRight,
  Download,
  Loader2,
  Minus,
} from 'lucide-react'
import { useId, useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  TruncatedCell,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { TableCell, TableRow } from '@/components/ui/table'
import { DepartmentTreeBulkActions } from '@/features/enterprise-organization/components/DepartmentTreeBulkActions'
import { downloadCsv } from '@/features/usage-logs/lib/export'
import { toIntlLocale } from '@/i18n/languages'
import { formatUSDCost } from '@/lib/currency'
import dayjs from '@/lib/dayjs'
import { formatNumber, formatQuota } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorMessage,
  translateServerText,
} from '@/lib/server-error-message'

import type { useDepartmentUsageRanking } from '../hooks/use-department-usage-ranking'
import { buildDepartmentRankingCSV } from '../lib/department-ranking-csv'
import type { DepartmentUsageRankingRow } from '../types'
import { CostCoverageStatus } from './cost-coverage-status'
import { BudgetConsumedQuotaCell, UsageCostCell } from './usage-cost-cell'

export type DepartmentUsageRankingTreeTableProps = {
  ranking: ReturnType<typeof useDepartmentUsageRanking>
  onSelectDepartment: (departmentId: number | null) => void
}

export function DepartmentUsageRankingTreeTable(
  props: DepartmentUsageRankingTreeTableProps
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const ranking = props.ranking
  const [isExporting, setIsExporting] = useState(false)
  const exporting = useRef(false)
  const currentDisplay = useRef({ ranking, t, locale })
  useLayoutEffect(() => {
    currentDisplay.current = { ranking, t, locale }
  }, [ranking, t, locale])
  const handleExport = async () => {
    if (exporting.current) return
    exporting.current = true
    setIsExporting(true)
    try {
      const rows = await ranking.getExportRows()
      const display = currentDisplay.current
      if (display.ranking.getExportRows !== ranking.getExportRows) return
      const csv = buildDepartmentRankingCSV(rows, {
        t: display.t,
        locale: display.locale,
        coverage: display.ranking.costCoverage,
        calculation: display.ranking.costCalculation,
      })
      downloadCsv(
        `${display.t('Department Usage Ranking')}-${dayjs().format('YYYYMMDD-HHmmss')}.csv`,
        [csv]
      )
    } catch (error) {
      handleServerError(error, t('Request failed'))
    } finally {
      exporting.current = false
      setIsExporting(false)
    }
  }
  const columns: StaticDataTableColumn<DepartmentUsageRankingRow>[] = [
    { id: 'department', header: t('Department'), className: 'min-w-72' },
    { id: 'requests', header: t('Requests'), className: 'text-right' },
    { id: 'input', header: t('Prompt Tokens'), className: 'text-right' },
    { id: 'output', header: t('Completion Tokens'), className: 'text-right' },
    { id: 'quota', header: <>{t('Quota')} ↓</>, className: 'text-right' },
    {
      id: 'budget_consumed_quota',
      header: t('Budget consumed quota'),
      className: 'text-right',
    },
    { id: 'cost', header: t('Usage cost'), className: 'text-right' },
    { id: 'users', header: t('Active Usage Users'), className: 'text-right' },
    { id: 'actions', header: t('Actions'), className: 'text-right' },
  ]

  return (
    <Card className='min-w-0 overflow-hidden'>
      <CardHeader className='gap-3'>
        <div className='flex flex-wrap items-start justify-between gap-3'>
          <div className='min-w-0 space-y-1'>
            <CardTitle>{t('Department Usage Ranking')}</CardTitle>
            <CardDescription>
              {t(
                'Click a department to expand its children. Siblings are ranked by quota.'
              )}
            </CardDescription>
          </div>
          <div className='ml-auto flex flex-wrap items-center gap-2'>
            <DepartmentTreeBulkActions
              onExpandAll={() => void ranking.expandAll()}
              onCollapse={() => void ranking.collapseAll()}
              expandDisabled={isExporting || !ranking.canExpandAll}
              collapseDisabled={isExporting || !ranking.canCollapseAll}
              loading={ranking.bulkStatus === 'running'}
              expandLabel={t('Expand all departments')}
              collapseLabel={t('Collapse all departments')}
              buttonClassName='rounded-full'
            />
            <Button
              type='button'
              variant='outline'
              size='sm'
              className='rounded-full'
              onClick={() => void handleExport()}
              disabled={
                isExporting ||
                ranking.isLoading ||
                !!ranking.error ||
                ranking.rows.length === 0
              }
              aria-busy={isExporting || undefined}
            >
              {isExporting ? (
                <Loader2 className='size-4 animate-spin' aria-hidden='true' />
              ) : (
                <Download className='size-4' aria-hidden='true' />
              )}
              {t('Export CSV')}
            </Button>
          </div>
        </div>
        <DepartmentUsageExpansionStatus ranking={ranking} />
        <CostCoverageStatus
          coverage={ranking.costCoverage}
          calculation={ranking.costCalculation}
          onRetry={() => void ranking.refresh()}
        />
        {ranking.costContext && ranking.costContext.as_of > 0 && (
          <p className='text-muted-foreground text-xs'>
            {t('Costs through {{time}} (Shanghai time)', {
              time: dayjs
                .unix(ranking.costContext.as_of)
                .tz('Asia/Shanghai')
                .format('YYYY-MM-DD HH:mm'),
            })}
          </p>
        )}
        {ranking.costContext?.idle_cost_usd !== undefined &&
          (!ranking.costCoverage || ranking.costCoverage.state === 'ready') && (
            <p className='text-muted-foreground text-xs'>
              {t('Idle cost')}:{' '}
              {formatUSDCost(ranking.costContext.idle_cost_usd, locale)}
              {' · '}
              {t('Unassigned cost')}:{' '}
              {formatUSDCost(ranking.costContext.unassigned_cost_usd, locale)}
            </p>
          )}
        {ranking.notice ? (
          <p className='text-muted-foreground text-xs' role='status'>
            {t(ranking.notice)}
          </p>
        ) : null}
      </CardHeader>
      <CardContent className='min-w-0'>
        {ranking.isLoading && ranking.rows.length === 0 ? (
          <LoadingState message={t('Loading...')} />
        ) : null}
        {ranking.error ? (
          <ErrorState
            className='min-h-0 py-5'
            title={t('Unable to load department usage ranking')}
            description={translateServerText(
              t,
              getServerErrorMessage(ranking.error)
            )}
            onRetry={() => void ranking.refresh()}
          />
        ) : null}
        {ranking.error && ranking.rows.length > 0 ? (
          <p className='text-muted-foreground mb-3 text-sm'>
            {t('Showing previously loaded department usage.')}
          </p>
        ) : null}
        {!ranking.isLoading && !ranking.error && ranking.rows.length === 0 ? (
          <EmptyState title={t('No departments yet')} />
        ) : null}
        {ranking.rows.length > 0 ? (
          <StaticDataTable
            columns={columns}
            data={ranking.rows}
            getRowKey={(row) => row.dept_id}
            tableClassName='min-w-[1150px]'
            renderRow={(row, index) => (
              <>
                <TableRow>
                  <TableCell className='max-w-96 min-w-72'>
                    <DepartmentUsageRankingName
                      row={row}
                      onToggle={() => void ranking.toggle(row.dept_id)}
                    />
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    {formatNumber(row.request_count, locale)}
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    {formatNumber(row.prompt_tokens, locale)}
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    {formatNumber(row.completion_tokens, locale)}
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    {formatQuota(row.quota)}
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    <BudgetConsumedQuotaCell
                      item={row}
                      coverage={ranking.costCoverage}
                      calculation={ranking.costCalculation}
                    />
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    <UsageCostCell
                      item={row}
                      coverage={ranking.costCoverage}
                      calculation={ranking.costCalculation}
                    />
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    {formatNumber(row.user_count, locale)}
                  </TableCell>
                  <TableCell className='text-right'>
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      onClick={() => props.onSelectDepartment(row.dept_id)}
                    >
                      {t('Use as Current Context')}
                    </Button>
                  </TableCell>
                </TableRow>
                <DepartmentUsageBranchStatus
                  row={row}
                  hasPreviousResults={
                    ranking.rows[index + 1]?.depth > row.depth
                  }
                  onRetry={() => void ranking.retry(row.dept_id)}
                />
              </>
            )}
          />
        ) : null}
      </CardContent>
    </Card>
  )
}

function DepartmentUsageRankingName(props: {
  row: DepartmentUsageRankingRow
  onToggle: () => void
}) {
  const { t } = useTranslation()
  const descriptionId = useId()
  const row = props.row
  const path = row.path.join(' / ')
  let icon = <Minus className='size-4 shrink-0' aria-hidden='true' />
  if (row.has_children) {
    icon = row.expanded ? (
      <ChevronDown className='size-4 shrink-0' aria-hidden='true' />
    ) : (
      <ChevronRight className='size-4 shrink-0' aria-hidden='true' />
    )
  }

  return (
    <div className='min-w-0' style={{ paddingInlineStart: row.depth * 20 }}>
      <TruncatedCell tooltipContent={path}>
        {row.has_children ? (
          <Button
            type='button'
            variant='ghost'
            size='sm'
            className='h-auto max-w-full justify-start gap-2 px-1 py-1.5'
            aria-expanded={row.expanded}
            aria-describedby={descriptionId}
            aria-label={
              row.expanded
                ? t('Collapse department {{department}}', {
                    department: row.dept_name,
                  })
                : t('Expand department {{department}}', {
                    department: row.dept_name,
                  })
            }
            onClick={(event) => {
              event.currentTarget.focus()
              props.onToggle()
            }}
          >
            {icon}
            <span className='truncate'>{row.dept_name}</span>
          </Button>
        ) : (
          <span
            className='inline-flex max-w-full items-center gap-2 px-1 py-1.5'
            aria-describedby={descriptionId}
          >
            {icon}
            <span className='truncate'>{row.dept_name}</span>
          </span>
        )}
      </TruncatedCell>
      <span id={descriptionId} className='sr-only'>
        {t('Department level {{level}}: {{path}}', {
          level: row.depth + 1,
          path,
        })}
      </span>
    </div>
  )
}

function DepartmentUsageBranchStatus(props: {
  row: DepartmentUsageRankingRow
  hasPreviousResults: boolean
  onRetry: () => void
}) {
  const { t } = useTranslation()
  const row = props.row
  if (
    !row.expanded ||
    row.branchStatus === 'success' ||
    row.branchStatus === 'idle'
  ) {
    return null
  }
  const loading =
    row.branchStatus === 'loading' || row.branchStatus === 'queued'
  let message = t('Department expansion stopped')
  if (row.branchStatus === 'queued') {
    message = t('Waiting to load child departments')
  }
  if (row.branchStatus === 'loading') {
    message = t('Loading child departments...')
  }
  if (row.branchStatus === 'error') {
    message = t(row.branchError || 'Unable to load child departments')
  }

  return (
    <TableRow>
      <TableCell colSpan={9} className='py-3'>
        <div
          className='flex items-center gap-3'
          aria-busy={loading || undefined}
        >
          <span className='text-muted-foreground shrink-0 text-sm'>
            {row.dept_name}:
          </span>
          {loading ? (
            <LoadingState inline size='sm' message={message} />
          ) : (
            <>
              <span className='text-muted-foreground text-sm'>{message}</span>
              {props.hasPreviousResults ? (
                <span className='text-muted-foreground text-sm'>
                  {t('Showing previously loaded department usage.')}
                </span>
              ) : null}
              <Button variant='outline' size='sm' onClick={props.onRetry}>
                {t('Retry')}
              </Button>
            </>
          )}
        </div>
      </TableCell>
    </TableRow>
  )
}

function DepartmentUsageExpansionStatus(props: {
  ranking: DepartmentUsageRankingTreeTableProps['ranking']
}) {
  const { t } = useTranslation()
  const ranking = props.ranking
  if (ranking.bulkStatus === 'idle') return null

  let message = t('Department expansion stopped')
  if (ranking.bulkStatus === 'running') {
    message = t(
      'Expanding departments: {{completed}} loaded, {{running}} loading, {{failed}} failed',
      ranking.progress
    )
  }
  if (ranking.bulkStatus === 'complete') message = t('All departments expanded')
  if (ranking.bulkStatus === 'partial') {
    message = t(
      'Some departments could not be expanded. Retry the failed branches.'
    )
  }

  return (
    <p
      className='text-muted-foreground text-xs'
      role='status'
      aria-live='polite'
    >
      {message}
    </p>
  )
}
