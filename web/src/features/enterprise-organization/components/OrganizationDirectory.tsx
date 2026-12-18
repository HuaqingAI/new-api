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
import { useQueries } from '@tanstack/react-query'
import {
  getCoreRowModel,
  getPaginationRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { DataTablePagination, StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatPercent } from '@/lib/format'
import {
  getServerErrorMessage,
  requireServerSuccess,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import {
  enterpriseOrganizationQueryKey,
  getDepartmentBudgets,
  getDepartmentMembers,
  getDepartmentOwners,
  getQuotaRequestCapability,
  getQuotaRequests,
} from '../api'
import { QuotaAmountDisplay } from '../quota-amount-controls'
import {
  enterpriseBudgetStatusLabel,
  formatBudgetType,
} from '../quota-request-budget-display'
import type {
  DepartmentBudgetListResponse,
  DepartmentMembersResponse,
  DepartmentOwnersResponse,
  DepartmentTreeNode,
} from '../types'
import { EnterpriseUserDisplay } from './EnterpriseUserDisplay'

type DirectoryData = {
  canGovern: boolean
  members?: DepartmentMembersResponse
  owners?: DepartmentOwnersResponse
  budgets?: DepartmentBudgetListResponse
  pendingCount?: number
}

type OrganizationDirectoryProps = {
  departments: DepartmentTreeNode[]
  tenantId: number
  isAdmin: boolean
  mode: 'overview' | 'members' | 'budgets'
  onOpenDepartment: (departmentId: number, budgetId?: number) => void
  onOpenRequests?: (departmentId: number) => void
}

type DirectoryDepartment = DepartmentTreeNode & { organizationPath: string }

const departmentColumns = [{ accessorKey: 'id' }]

export function OrganizationDirectory(props: OrganizationDirectoryProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const viewerId = useAuthStore((state) => state.auth.user?.id)
  const departments = useMemo(() => {
    const flattened: DirectoryDepartment[] = []
    const pending = props.departments.map((department) => ({
      department,
      organizationPath: department.name,
    }))
    const seen = new Set<number>()
    while (pending.length > 0) {
      const current = pending.shift()
      if (!current) break
      const department = current.department
      if (seen.has(department.id)) continue
      seen.add(department.id)
      flattened.push({
        ...department,
        organizationPath: current.organizationPath,
      })
      pending.unshift(
        ...department.children.map((child) => ({
          department: child,
          organizationPath: `${current.organizationPath} / ${child.name}`,
        }))
      )
    }
    return flattened
  }, [props.departments])
  const table = useReactTable({
    data: departments,
    columns: departmentColumns,
    getCoreRowModel: getCoreRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    initialState: { pagination: { pageIndex: 0, pageSize: 10 } },
  })
  const pageDepartments = table.getRowModel().rows.map((row) => row.original)
  const queries = useQueries({
    queries: pageDepartments.map((department) => ({
      queryKey: [
        ...enterpriseOrganizationQueryKey,
        'directory',
        viewerId,
        props.isAdmin,
        props.mode,
        department.id,
        department.tenant_id,
      ],
      queryFn: async (): Promise<DirectoryData> => {
        // A visible tree can also contain ordinary member departments.
        // Resolve governance before requesting members, owners, or budgets.
        if (!props.isAdmin) {
          const capability = requireServerSuccess(
            await getQuotaRequestCapability(department.id, department.tenant_id)
          )
          if (!capability.data?.can_govern) return { canGovern: false }
        }
        const [members, pending, owners, budgets] = await Promise.all([
          props.mode !== 'budgets'
            ? getDepartmentMembers(department.id, department.tenant_id).then(
                requireServerSuccess
              )
            : undefined,
          props.mode === 'overview'
            ? getQuotaRequests({
                department_id: department.id,
                tenant_id: department.tenant_id,
                view: 'approval',
                status: 'submitted',
                page: 1,
                page_size: 1,
              }).then(requireServerSuccess)
            : undefined,
          props.mode !== 'budgets'
            ? getDepartmentOwners(department.id, department.tenant_id).then(
                requireServerSuccess
              )
            : undefined,
          props.mode !== 'members'
            ? getDepartmentBudgets(department.id, {
                tenant_id: department.tenant_id,
                include_descendants: false,
              }).then(requireServerSuccess)
            : undefined,
        ])
        return {
          canGovern: true,
          members: members?.data,
          owners: owners?.data,
          budgets: budgets?.data,
          pendingCount: pending?.data?.total,
        }
      },
    })),
  })

  if (departments.length === 0) {
    return <EmptyState title={t('No departments yet')} />
  }

  const entries = pageDepartments.map((department, index) => ({
    department,
    query: queries[index],
    data: queries[index].isError ? undefined : queries[index].data,
  }))

  return (
    <div className='min-w-0 space-y-4'>
      <div className='space-y-2'>
        <p className='text-muted-foreground text-sm'>
          {t('Pagination is by department.')}
        </p>
        <DataTablePagination table={table} compact showPageSize />
      </div>
      {props.mode === 'overview' ? (
        <StaticDataTable
          data={entries}
          getRowKey={(entry) => entry.department.id}
          columns={[
            {
              id: 'department',
              header: t('Department'),
              cell: (entry) =>
                entry.data?.canGovern ? (
                  <Button
                    variant='link'
                    className='h-auto max-w-72 justify-start p-0 text-left break-words whitespace-normal'
                    onClick={() => props.onOpenDepartment(entry.department.id)}
                  >
                    {entry.department.organizationPath}
                  </Button>
                ) : (
                  entry.department.organizationPath
                ),
            },
            {
              id: 'owners',
              header: t('Department Owners'),
              cell: (entry) =>
                entry.data?.owners?.effective_owners.length ? (
                  <div className='space-y-2'>
                    {entry.data.owners.effective_owners.map((owner) => (
                      <EnterpriseUserDisplay
                        key={owner.user_id}
                        userId={owner.user_id}
                        username={owner.username}
                        displayName={owner.display_name}
                      />
                    ))}
                  </div>
                ) : (
                  '-'
                ),
            },
            {
              id: 'members',
              header: t('Members'),
              cell: (entry) =>
                entry.data?.members
                  ? formatNumber(entry.data.members.total, locale)
                  : '-',
            },
            {
              id: 'budgets',
              header: t('Budget pools'),
              cell: (entry) =>
                entry.data?.budgets
                  ? formatNumber(entry.data.budgets.items.length, locale)
                  : '-',
            },
            {
              id: 'pending',
              header: t('Pending approvals'),
              cell: (entry) => {
                if (!entry.data?.canGovern) return '-'
                const count = entry.data.pendingCount ?? 0
                if (count === 0 || !props.onOpenRequests) {
                  return formatNumber(count, locale)
                }
                return (
                  <Button
                    variant='link'
                    onClick={() => props.onOpenRequests?.(entry.department.id)}
                  >
                    {formatNumber(count, locale)}
                  </Button>
                )
              },
            },
            {
              id: 'status',
              header: t('Status'),
              cell: (entry) => (
                <DirectoryQueryStatus
                  loading={entry.query.isPending}
                  error={entry.query.error}
                  denied={entry.data?.canGovern === false}
                  onRetry={() => void entry.query.refetch()}
                />
              ),
            },
          ]}
        />
      ) : (
        entries.map((entry) => (
          <Card key={entry.department.id}>
            <CardHeader>
              <CardTitle>
                {entry.data?.canGovern ? (
                  <Button
                    variant='link'
                    className='h-auto max-w-full justify-start p-0 text-left break-words whitespace-normal'
                    onClick={() => props.onOpenDepartment(entry.department.id)}
                  >
                    {entry.department.organizationPath}
                  </Button>
                ) : (
                  entry.department.organizationPath
                )}
              </CardTitle>
            </CardHeader>
            <CardContent>
              <DirectoryQueryStatus
                loading={entry.query.isPending}
                error={entry.query.error}
                denied={entry.data?.canGovern === false}
                onRetry={() => void entry.query.refetch()}
              />
              {entry.data?.canGovern && props.mode === 'members' ? (
                <StaticDataTable
                  tableClassName='min-w-[40rem] table-fixed'
                  data={entry.data.members?.items ?? []}
                  getRowKey={(member) => member.id}
                  emptyContent={t('No members yet')}
                  columns={[
                    {
                      id: 'member',
                      header: t('Member'),
                      className: 'w-[60%]',
                      cellClassName:
                        'whitespace-normal [overflow-wrap:anywhere]',
                      cell: (member) => (
                        <EnterpriseUserDisplay
                          userId={member.user_id}
                          username={member.username}
                          displayName={member.display_name}
                        />
                      ),
                    },
                    {
                      id: 'owner',
                      header: t('Role'),
                      className: 'w-[25%]',
                      cell: (member) =>
                        entry.data?.owners?.effective_owners.some(
                          (owner) => owner.user_id === member.user_id
                        )
                          ? t('Department Owner')
                          : t('Member'),
                    },
                    {
                      id: 'status',
                      header: t('Status'),
                      className: 'w-[15%]',
                      cell: (member) => {
                        if (member.status === 1) return t('Active')
                        if (member.status === 2) return t('Inactive')
                        if (member.status === 3) return t('Left')
                        return t('Pending')
                      },
                    },
                  ]}
                />
              ) : null}
              {entry.data?.canGovern && props.mode === 'budgets' ? (
                <StaticDataTable
                  tableClassName='min-w-[72rem] table-fixed'
                  data={entry.data.budgets?.items ?? []}
                  getRowKey={(budget) => budget.id}
                  emptyContent={t('No budget pools yet')}
                  columns={[
                    {
                      id: 'budget',
                      header: t('Budget Pool'),
                      className: 'w-[22%]',
                      cell: (budget) => (
                        <Button
                          variant='link'
                          className='h-auto max-w-72 justify-start p-0 text-left break-words whitespace-normal'
                          onClick={() =>
                            props.onOpenDepartment(
                              entry.department.id,
                              budget.id
                            )
                          }
                        >
                          {budget.name?.trim() ||
                            t('Budget #{{budgetId}}', { budgetId: budget.id })}
                        </Button>
                      ),
                    },
                    {
                      id: 'type',
                      header: t('Budget Type'),
                      className: 'w-[14%]',
                      cell: (budget) => formatBudgetType(budget.type, t),
                    },
                    {
                      id: 'total',
                      header: t('Total Quota'),
                      className: 'w-[14%]',
                      cell: (budget) => (
                        <QuotaAmountDisplay
                          quota={
                            budget.type === 'subscription'
                              ? budget.cycle_quota
                              : budget.total_quota
                          }
                        />
                      ),
                    },
                    {
                      id: 'remaining',
                      header: t('Remaining Quota'),
                      className: 'w-[14%]',
                      cell: (budget) => (
                        <QuotaAmountDisplay quota={budget.remaining} />
                      ),
                    },
                    {
                      id: 'allocated',
                      header: t('Allocated Total'),
                      className: 'w-[14%]',
                      cell: (budget) => (
                        <QuotaAmountDisplay quota={budget.allocated_total} />
                      ),
                    },
                    {
                      id: 'ratio',
                      header: t('Usage Ratio'),
                      className: 'w-[10%]',
                      cell: (budget) => formatPercent(budget.usage_ratio),
                    },
                    {
                      id: 'status',
                      header: t('Budget Status'),
                      className: 'w-[12%]',
                      cell: (budget) => (
                        <StatusBadge
                          label={enterpriseBudgetStatusLabel(budget.status, t)}
                          variant='neutral'
                          copyable={false}
                        />
                      ),
                    },
                  ]}
                />
              ) : null}
            </CardContent>
          </Card>
        ))
      )}
    </div>
  )
}

function DirectoryQueryStatus(props: {
  loading: boolean
  error: Error | null
  denied: boolean
  onRetry: () => void
}) {
  const { t } = useTranslation()
  if (props.loading) return <LoadingState inline message={t('Loading...')} />
  if (props.error) {
    return (
      <ErrorState
        className='min-h-0 py-4'
        title={t('Unable to load department information')}
        description={getServerErrorMessage(props.error)}
        onRetry={props.onRetry}
      />
    )
  }
  if (props.denied) {
    return (
      <p className='text-muted-foreground text-sm'>
        {t('No governance access to this department')}
      </p>
    )
  }
  return null
}
