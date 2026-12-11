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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useLocation, useNavigate, useSearch } from '@tanstack/react-router'
import {
  AlertTriangle,
  ArrowLeft,
  BarChart3,
  BellRing,
  Coins,
  Download,
  ExternalLink,
  LineChart,
  RefreshCw,
  Rows3,
  Send,
  Users,
} from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useForm, type UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import {
  CartesianGrid,
  Line,
  LineChart as RechartsLineChart,
  XAxis,
  YAxis,
} from 'recharts'
import { toast } from 'sonner'
import z from 'zod'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { PageTransition } from '@/components/page-transition'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  ChartContainer,
  ChartTooltip,
  ChartTooltipContent,
  type ChartConfig,
} from '@/components/ui/chart'
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from '@/components/ui/empty'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import { StatCard } from '@/features/dashboard/components/ui/stat-card'
import { DepartmentTree } from '@/features/enterprise-organization/components/DepartmentTree'
import { DepartmentTreeBulkActions } from '@/features/enterprise-organization/components/DepartmentTreeBulkActions'
import { useDepartmentTree } from '@/features/enterprise-organization/hooks/use-department-tree'
import {
  findDepartmentNode,
  getCollapsedDepartmentIds,
  getDefaultExpandedDepartmentIds,
  getExpandableDepartmentIds,
  syncExpandedDepartmentIds,
  toggleExpandedDepartmentId,
} from '@/features/enterprise-organization/lib/tree-utils'
import {
  formatEnterpriseUserPrimary,
  formatEnterpriseUserSecondary,
} from '@/features/enterprise-organization/lib/user-display'
import type { DepartmentTreeNode } from '@/features/enterprise-organization/types'
import { downloadCsv } from '@/features/usage-logs/lib/export'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber, formatQuota } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  departmentUsageReportQueryKey,
  exportDepartmentUsageCSV,
  getDepartmentUsageReportConfig,
  saveDepartmentUsageReportConfig,
  sendDepartmentUsageReportNow,
} from './api'
import { CostCoverageStatus } from './components/cost-coverage-status'
import {
  DepartmentUsageRankingTreeTable,
  type DepartmentUsageRankingTreeTableProps,
} from './components/DepartmentUsageRankingTreeTable'
import {
  BudgetConsumedQuotaCell,
  UsageCostCell,
} from './components/usage-cost-cell'
import { useDepartmentUsageOverview } from './hooks/use-department-usage-overview'
import { useDepartmentUsagePeers } from './hooks/use-department-usage-peers'
import { useDepartmentUsageRanking } from './hooks/use-department-usage-ranking'
import { useDepartmentUsageSection } from './hooks/use-department-usage-section'
import { useDepartmentUsageSummary } from './hooks/use-department-usage-summary'
import { buildDepartmentRankingCSV } from './lib/department-ranking-csv'
import { shouldRefreshSelectedDepartmentUsage } from './lib/department-usage-refresh'
import {
  formatDateInputValue,
  getCustomRangeState,
  mergeEnterpriseUsageSearch,
  normalizeEnterpriseUsageSearch,
  resolveDepartmentUsageExportParams,
  resolveEnterpriseUsageRange,
  resolveEnterpriseUsageSyncedSearch,
  resolveRecentLogsSearch,
  resolveRecentLogsUserOptions,
  shouldResetReportForm,
  shouldSyncEnterpriseUsageSearch,
  sortDepartmentUserRanking,
} from './lib/enterprise-usage-state'
import type {
  CostCalculation,
  CostCoverage,
  DepartmentUsageAnalysisSections,
  DepartmentUsageSectionState,
  DepartmentUsageDetailResponse,
  DepartmentUsageOverviewMetrics,
  DepartmentUsagePeersResponse,
  DepartmentUsageLogEntryLink,
  DepartmentUsageReportJobItem,
  DepartmentUsageSummaryScope,
  DepartmentUsageSummarySort,
  DepartmentUsageSummaryItem,
  DepartmentUsageUserRankItem,
  DepartmentUsageUserRankSort,
  EnterpriseUsagePreset,
  EnterpriseUsageSearch,
  DepartmentUsageTrendPoint,
  UsageSortOrder,
  UsageModelDistributionItem,
} from './types'

const reportConfigSchema = (t: (key: string) => string) =>
  z.object({
    receivers: z
      .string()
      .trim()
      .min(1, t('At least one email receiver is required'))
      .refine((value) => {
        const receivers = value
          .split(/[\n,;]+/)
          .map((item) => item.trim())
          .filter(Boolean)
        return receivers.length > 0
      }, t('At least one email receiver is required'))
      .refine((value) => {
        const receivers = value
          .split(/[\n,;]+/)
          .map((item) => item.trim())
          .filter(Boolean)
        return receivers.every(
          (item) => z.string().email().safeParse(item).success
        )
      }, t('Each receiver must be a valid email address')),
    frequency: z.enum(['daily', 'weekly', 'monthly']),
    range_type: z.enum(['today', 'last7d', 'last30d']),
    enabled: z.boolean(),
  })

type ReportConfigFormValues = z.infer<ReturnType<typeof reportConfigSchema>>

function reportConfigToFormValues(
  item?: DepartmentUsageReportJobItem | null
): ReportConfigFormValues {
  return {
    receivers: item?.receivers?.join('\n') ?? '',
    frequency: item?.frequency ?? 'daily',
    range_type: item?.range_type ?? 'last7d',
    enabled: item?.enabled ?? false,
  }
}

export function EnterpriseUsageOverview() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const search = useSearch({
    from: '/_authenticated/enterprise-usage/',
  }) as EnterpriseUsageSearch
  const pathname = useLocation({ select: (location) => location.pathname })
  const navigate = useNavigate()
  const { auth } = useAuthStore()
  const {
    data: departments = [],
    isLoading: treeLoading,
    error: treeError,
    refetch: refetchTree,
  } = useDepartmentTree()
  const resolvedSelection = useMemo(() => {
    const selectedDepartment = findDepartmentNode(departments, search.dept_id)
    const selectedDepartmentId = selectedDepartment?.id ?? null
    return {
      selectedDepartmentId,
      normalizedDepartmentId: selectedDepartmentId,
      requiredExpandedIds:
        selectedDepartmentId == null
          ? []
          : getDefaultExpandedDepartmentIds(departments, selectedDepartmentId),
    }
  }, [departments, search.dept_id])
  const normalizedSearch = useMemo(
    () =>
      normalizeEnterpriseUsageSearch({
        departments,
        search,
        treeResolved: !treeLoading && !treeError,
      }),
    [departments, search, treeError, treeLoading]
  )
  const shouldRefreshDepartmentUsage = shouldRefreshSelectedDepartmentUsage(
    normalizedSearch.dept_id
  )
  const [expandedDepartmentIds, setExpandedDepartmentIds] = useState<number[]>(
    []
  )
  const resolvedRange = useMemo(
    () => resolveEnterpriseUsageRange(search),
    [search]
  )
  const [customFromDate, setCustomFromDate] = useState(
    resolvedRange.customFromDate
  )
  const [customToDate, setCustomToDate] = useState(resolvedRange.customToDate)

  useEffect(() => {
    setCustomFromDate(resolvedRange.customFromDate)
    setCustomToDate(resolvedRange.customToDate)
  }, [resolvedRange.customFromDate, resolvedRange.customToDate])

  useEffect(() => {
    setExpandedDepartmentIds((current) =>
      syncExpandedDepartmentIds(
        current,
        departments,
        resolvedSelection.requiredExpandedIds
      )
    )
  }, [departments, resolvedSelection.requiredExpandedIds])

  useEffect(() => {
    if (pathname !== '/enterprise-usage') {
      return
    }
    if (!shouldSyncEnterpriseUsageSearch(search, normalizedSearch)) {
      return
    }
    navigate({
      to: '/enterprise-usage',
      search: (prev) =>
        resolveEnterpriseUsageSyncedSearch(
          mergeEnterpriseUsageSearch(prev, {}),
          normalizedSearch
        ),
      replace: true,
    })
  }, [navigate, normalizedSearch, pathname, search])

  const usageQuery = useDepartmentUsageSummary({
    from: resolvedRange.from,
    to: resolvedRange.to,
    tenantId: search.tenant_id,
    departmentId: normalizedSearch.dept_id,
    includeDescendants: normalizedSearch.dept_id !== undefined,
    summarySort: search.summary_sort,
    summaryOrder: search.summary_order,
    enabled: shouldRefreshDepartmentUsage,
  })
  const detailParams = {
    deptId: normalizedSearch.dept_id,
    from: resolvedRange.from,
    to: resolvedRange.to,
    tenantId: search.tenant_id,
    includeDescendants: normalizedSearch.dept_id !== undefined,
  }
  const detailQuery = useDepartmentUsageSection('context', detailParams)
  const trendQuery = useDepartmentUsageSection('trend', detailParams)
  const modelsQuery = useDepartmentUsageSection(
    'model-distribution',
    detailParams
  )
  const usersQuery = useDepartmentUsageSection('user-ranking', {
    ...detailParams,
    includeCost: true,
  })
  const childrenQuery = useDepartmentUsageSection('children', {
    ...detailParams,
    includeCost: true,
  })
  const overviewQuery = useDepartmentUsageOverview({
    from: resolvedRange.from,
    to: resolvedRange.to,
    tenantId: search.tenant_id,
    summarySort: search.summary_sort,
    summaryOrder: search.summary_order,
  })
  const rankingQuery = useDepartmentUsageRanking({
    from: resolvedRange.from,
    to: resolvedRange.to,
    tenantId: search.tenant_id,
    enabled: normalizedSearch.dept_id === undefined,
    includeCost: true,
  })
  const peersQuery = useDepartmentUsagePeers({
    departmentId: normalizedSearch.dept_id,
    from: resolvedRange.from,
    to: resolvedRange.to,
    tenantId: search.tenant_id,
    includeDescendants: normalizedSearch.dept_id !== undefined,
    summarySort: search.summary_sort,
    summaryOrder: search.summary_order,
    includeCost: true,
  })

  const customRangeState = getCustomRangeState(customFromDate, customToDate)
  const [isExporting, setIsExporting] = useState(false)
  const reportDepartmentId = normalizedSearch.dept_id
  const reportIncludeDescendants = reportDepartmentId !== undefined
  const reportQueryKey = useMemo(
    () =>
      [
        ...departmentUsageReportQueryKey,
        {
          tenantId: search.tenant_id,
          departmentId: reportDepartmentId,
          includeDescendants: reportIncludeDescendants,
        },
      ] as const,
    [reportDepartmentId, reportIncludeDescendants, search.tenant_id]
  )
  const reportScope = `${search.tenant_id ?? 0}:${
    reportDepartmentId ?? 'tenant'
  }:${reportIncludeDescendants}`
  const reportQuery = useQuery({
    queryKey: reportQueryKey,
    queryFn: async () => {
      const response = await getDepartmentUsageReportConfig({
        tenantId: search.tenant_id,
        departmentId: reportDepartmentId,
        includeDescendants: reportIncludeDescendants,
      })
      if (!response.success) {
        throw new Error(response.message || 'Request failed')
      }
      return response.data.item
    },
  })
  const reportForm = useForm<ReportConfigFormValues>({
    resolver: zodResolver(reportConfigSchema(t)),
    defaultValues: reportConfigToFormValues(),
  })
  const lastReportScopeRef = useRef<string>(reportScope)

  useEffect(() => {
    const scopeChanged = lastReportScopeRef.current !== reportScope
    lastReportScopeRef.current = reportScope
    if (!reportQuery.data) {
      if (
        shouldResetReportForm({
          hasReportData: false,
          isDirty: reportForm.formState.isDirty,
          scopeChanged,
        })
      ) {
        reportForm.reset(reportConfigToFormValues())
      }
      return
    }
    if (
      shouldResetReportForm({
        hasReportData: true,
        isDirty: reportForm.formState.isDirty,
        scopeChanged,
      })
    ) {
      reportForm.reset(reportConfigToFormValues(reportQuery.data))
    }
  }, [reportForm, reportForm.formState.isDirty, reportQuery.data, reportScope])

  const reportMutation = useMutation({
    mutationFn: async (values: ReportConfigFormValues) => {
      const response = await saveDepartmentUsageReportConfig({
        tenantId: search.tenant_id,
        departmentId: reportDepartmentId,
        includeDescendants: reportIncludeDescendants,
        receivers: values.receivers
          .split(/[\n,;]+/)
          .map((item) => item.trim())
          .filter(Boolean),
        frequency: values.frequency,
        rangeType: values.range_type,
        enabled: values.enabled,
      })
      if (!response.success) {
        throw new Error(response.message || 'Request failed')
      }
      return response.data.item
    },
    onSuccess: async (item) => {
      await queryClient.invalidateQueries({
        queryKey: reportQueryKey,
      })
      reportForm.reset(reportConfigToFormValues(item))
      toast.success(t('Usage report configuration saved'))
    },
    onError: (error) => {
      toast.error(error instanceof Error ? error.message : t('Request failed'))
    },
  })

  const sendReportMutation = useMutation({
    mutationFn: async () => {
      const response = await sendDepartmentUsageReportNow({
        tenantId: search.tenant_id,
        departmentId: reportDepartmentId,
        includeDescendants: reportIncludeDescendants,
      })
      if (!response.success) {
        throw new Error(response.message || 'Request failed')
      }
      return response.data.item
    },
    onSuccess: async (item) => {
      queryClient.setQueryData(reportQueryKey, item)
      await queryClient.invalidateQueries({
        queryKey: reportQueryKey,
      })
      toast.success(t('Usage report sent'))
    },
    onError: (error) => {
      toast.error(error instanceof Error ? error.message : t('Request failed'))
    },
  })

  const handlePresetChange = (preset: EnterpriseUsagePreset) => {
    if (preset === 'custom') {
      navigate({
        to: '/enterprise-usage',
        search: (prev) =>
          mergeEnterpriseUsageSearch(prev, {
            preset: 'custom',
            from: resolvedRange.from,
            to: resolvedRange.to,
            log_user: undefined,
          }),
      })
      return
    }

    const nextRange = resolveEnterpriseUsageRange({ preset })
    setCustomFromDate(formatDateInputValue(nextRange.from))
    setCustomToDate(formatDateInputValue(nextRange.to))
    navigate({
      to: '/enterprise-usage',
      search: (prev) =>
        mergeEnterpriseUsageSearch(prev, {
          preset,
          from: undefined,
          to: undefined,
          log_user: undefined,
        }),
    })
  }

  const handleApplyCustomRange = () => {
    if (!customRangeState.isValid) return
    navigate({
      to: '/enterprise-usage',
      search: (prev) =>
        mergeEnterpriseUsageSearch(prev, {
          preset: 'custom',
          from: customRangeState.from ?? undefined,
          to: customRangeState.to ?? undefined,
          log_user: undefined,
        }),
    })
  }

  const handleSelectDepartment = (deptId: number | null) => {
    if (deptId == null) return
    const nextSort: DepartmentUsageUserRankSort =
      search.sort === 'requests' || search.sort === 'tokens'
        ? search.sort
        : 'quota'
    navigate({
      to: '/enterprise-usage',
      search: (prev) =>
        mergeEnterpriseUsageSearch(prev, {
          dept_id: deptId,
          include_descendants: true,
          sort: nextSort,
          log_user: undefined,
        }),
    })
  }

  const handleExpandAllDepartments = () => {
    setExpandedDepartmentIds(getExpandableDepartmentIds(departments))
  }

  const handleCollapseDepartments = () => {
    setExpandedDepartmentIds(
      getCollapsedDepartmentIds(
        departments,
        resolvedSelection.selectedDepartmentId
      )
    )
  }

  const handleSortChange = (sort: DepartmentUsageUserRankSort) => {
    navigate({
      to: '/enterprise-usage',
      search: (prev) =>
        mergeEnterpriseUsageSearch(prev, {
          sort,
        }),
    })
  }

  const handleSummarySortChange = (
    summarySort: DepartmentUsageSummarySort,
    summaryOrder: UsageSortOrder
  ) => {
    navigate({
      to: '/enterprise-usage',
      search: (prev) =>
        mergeEnterpriseUsageSearch(prev, {
          summary_sort: summarySort,
          summary_order: summaryOrder,
        }),
    })
  }

  const handleExport = async () => {
    setIsExporting(true)
    try {
      const { blob, fileName } = await exportDepartmentUsageCSV({
        ...resolveDepartmentUsageExportParams(
          {
            ...normalizedSearch,
            include_descendants: normalizedSearch.dept_id !== undefined,
          },
          resolvedRange
        ),
        includeCost: true,
      })
      const url = URL.createObjectURL(blob)
      const anchor = document.createElement('a')
      anchor.href = url
      anchor.download = fileName
      document.body.appendChild(anchor)
      anchor.click()
      anchor.remove()
      window.setTimeout(() => URL.revokeObjectURL(url), 0)
    } catch (error) {
      const message =
        error instanceof Error ? error.message : t('Request failed')
      toast.error(t(message))
    } finally {
      setIsExporting(false)
    }
  }

  const handleOpenRecentLogs = (entry: DepartmentUsageLogEntryLink) => {
    void navigate({
      to: '/usage-logs/$section',
      params: { section: entry.section as 'common' },
      search: resolveRecentLogsSearch(entry, search.log_user),
    })
  }

  const isAdmin = (auth.user?.role ?? 0) >= ROLE.ADMIN
  const currentDepartment = useMemo(
    () =>
      findDepartmentNode(departments, resolvedSelection.selectedDepartmentId),
    [departments, resolvedSelection.selectedDepartmentId]
  )
  const handleRefresh = () => {
    void refetchTree()
    void overviewQuery.refetch()
    if (normalizedSearch.dept_id === undefined) {
      void rankingQuery.refresh()
    }
    void reportQuery.refetch()
    if (shouldRefreshDepartmentUsage) {
      void usageQuery.refetch()
      void detailQuery.refetch()
      void trendQuery.refetch()
      void modelsQuery.refetch()
      void usersQuery.refetch()
      void childrenQuery.refetch()
      void peersQuery.refetch()
    }
  }

  return (
    <PageTransition className='flex min-h-0 flex-1 flex-col'>
      <SectionPageLayout>
        <SectionPageLayout.Title>
          {t('Department Usage Overview')}
        </SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          <Button
            variant='outline'
            size='sm'
            onClick={handleRefresh}
            disabled={
              usageQuery.isFetching ||
              detailQuery.isFetching ||
              trendQuery.isFetching ||
              modelsQuery.isFetching ||
              usersQuery.isFetching ||
              childrenQuery.isFetching ||
              overviewQuery.isFetching ||
              rankingQuery.isLoading ||
              peersQuery.isFetching ||
              reportQuery.isFetching
            }
          >
            <RefreshCw className='size-4' />
            {t('Refresh')}
          </Button>
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          {!isAdmin ? (
            <Alert variant='destructive'>
              <AlertTriangle className='size-4' />
              <AlertTitle>{t('Admin access required')}</AlertTitle>
              <AlertDescription>
                {t(
                  'Only enterprise administrators can review department usage dashboards.'
                )}
              </AlertDescription>
            </Alert>
          ) : (
            <EnterpriseUsageContent
              departments={departments}
              treeLoading={treeLoading}
              treeErrorMessage={
                treeError instanceof Error ? treeError.message : null
              }
              expandedDepartmentIds={expandedDepartmentIds}
              items={usageQuery.data?.items ?? []}
              overviewMetrics={overviewQuery.data?.metrics}
              ranking={rankingQuery}
              overviewTrend={overviewQuery.data?.trend ?? []}
              overviewIsPartial={overviewQuery.data?.isPartial ?? false}
              overviewLoading={overviewQuery.isLoading}
              overviewErrorMessage={
                overviewQuery.error instanceof Error
                  ? overviewQuery.error.message
                  : null
              }
              peerItems={peersQuery.data?.items ?? []}
              peers={peersQuery.data ?? null}
              peerLoading={peersQuery.isLoading}
              peerErrorMessage={
                peersQuery.error instanceof Error
                  ? peersQuery.error.message
                  : null
              }
              summaryScope={usageQuery.data?.scope ?? null}
              isLoading={usageQuery.isLoading}
              errorMessage={
                usageQuery.error instanceof Error
                  ? usageQuery.error.message
                  : null
              }
              rangeLabel={resolvedRange.rangeLabel}
              selectedDepartmentId={normalizedSearch.dept_id}
              currentDepartmentName={currentDepartment?.name ?? null}
              detail={detailQuery.data ?? null}
              sections={{
                trend: trendQuery,
                models: modelsQuery,
                users: usersQuery,
                children: childrenQuery,
              }}
              detailLoading={detailQuery.isLoading}
              detailErrorMessage={
                detailQuery.error instanceof Error
                  ? detailQuery.error.message
                  : null
              }
              customRange={{
                from: customFromDate,
                to: customToDate,
                isValid: customRangeState.isValid,
              }}
              onCustomRangeChange={(next) => {
                setCustomFromDate(next.from)
                setCustomToDate(next.to)
              }}
              onApplyCustomRange={handleApplyCustomRange}
              onPresetChange={handlePresetChange}
              selectedPreset={
                resolvedRange.isCustom ? 'custom' : resolvedRange.preset
              }
              onRetry={() => usageQuery.refetch()}
              onRetryOverview={() => overviewQuery.refetch()}
              onRetryPeers={() => peersQuery.refetch()}
              onRetryTree={() => refetchTree()}
              onExpandAllDepartments={handleExpandAllDepartments}
              onCollapseDepartments={handleCollapseDepartments}
              onToggleDepartmentExpand={(departmentId) =>
                setExpandedDepartmentIds((current) =>
                  toggleExpandedDepartmentId(current, departmentId)
                )
              }
              onSelectDepartment={handleSelectDepartment}
              onBackToOverview={() =>
                navigate({
                  to: '/enterprise-usage',
                  search: (prev) =>
                    mergeEnterpriseUsageSearch(prev, {
                      dept_id: undefined,
                      include_descendants: undefined,
                      log_user: undefined,
                    }),
                })
              }
              onRetryDetail={() => detailQuery.refetch()}
              rankSort={search.sort ?? 'quota'}
              onSortChange={handleSortChange}
              summarySort={search.summary_sort ?? 'requests'}
              summaryOrder={search.summary_order ?? 'desc'}
              onSummarySortChange={handleSummarySortChange}
              onExport={handleExport}
              exportLoading={isExporting}
              report={reportQuery.data ?? null}
              reportLoading={reportQuery.isLoading}
              reportErrorMessage={
                reportQuery.error instanceof Error
                  ? reportQuery.error.message
                  : null
              }
              reportForm={reportForm}
              onSaveReport={() =>
                void reportForm.handleSubmit((values) =>
                  reportMutation.mutateAsync(values)
                )()
              }
              reportSaving={reportMutation.isPending}
              onSendReportNow={() => sendReportMutation.mutate()}
              reportSending={sendReportMutation.isPending}
              selectedLogUser={search.log_user}
              onOpenRecentLogs={handleOpenRecentLogs}
            />
          )}
        </SectionPageLayout.Content>
      </SectionPageLayout>
    </PageTransition>
  )
}

type EnterpriseUsageContentProps = {
  departments?: DepartmentTreeNode[]
  treeLoading?: boolean
  treeErrorMessage?: string | null
  expandedDepartmentIds?: number[]
  items: DepartmentUsageSummaryItem[]
  overviewMetrics?: DepartmentUsageOverviewMetrics
  ranking?: DepartmentUsageRankingTreeTableProps['ranking']
  overviewTrend?: DepartmentUsageTrendPoint[]
  overviewIsPartial?: boolean
  overviewLoading?: boolean
  overviewErrorMessage?: string | null
  peerItems?: DepartmentUsageSummaryItem[]
  peers?: DepartmentUsagePeersResponse | null
  peerLoading?: boolean
  peerErrorMessage?: string | null
  summaryScope?: DepartmentUsageSummaryScope | null
  selectedDepartmentId?: number
  currentDepartmentName?: string | null
  includeDescendants?: boolean
  detail: DepartmentUsageDetailResponse | null
  sections?: DepartmentUsageAnalysisSections
  detailLoading: boolean
  detailErrorMessage: string | null
  isLoading: boolean
  errorMessage: string | null
  rangeLabel: string
  customRange: {
    from: string
    to: string
    isValid: boolean
  }
  onCustomRangeChange: (next: { from: string; to: string }) => void
  onApplyCustomRange: () => void
  onPresetChange: (preset: EnterpriseUsagePreset) => void
  selectedPreset: EnterpriseUsagePreset
  onRetry: () => void
  onRetryOverview?: () => void
  onRetryPeers?: () => void
  onRetryTree?: () => void
  onExpandAllDepartments?: () => void
  onCollapseDepartments?: () => void
  onToggleDepartmentExpand?: (departmentId: number) => void
  onSelectDepartment: (deptId: number | null) => void
  onBackToOverview?: () => void
  onRetryDetail: () => void
  rankSort: DepartmentUsageUserRankSort
  onSortChange: (sort: DepartmentUsageUserRankSort) => void
  summarySort: DepartmentUsageSummarySort
  summaryOrder: UsageSortOrder
  onSummarySortChange: (
    summarySort: DepartmentUsageSummarySort,
    summaryOrder: UsageSortOrder
  ) => void
  onExport: () => void
  exportLoading: boolean
  report?: DepartmentUsageReportJobItem | null
  reportLoading?: boolean
  reportErrorMessage?: string | null
  reportForm?: UseFormReturn<ReportConfigFormValues>
  onSaveReport?: () => void
  reportSaving?: boolean
  onSendReportNow?: () => void
  reportSending?: boolean
  selectedLogUser?: string
  onOpenRecentLogs: (entry: DepartmentUsageLogEntryLink) => void
}

function buildUsageDepartmentTreeNodes(items: DepartmentUsageSummaryItem[]) {
  return items
    .filter((item) => item.dept_id != null)
    .map((item) => ({
      id: item.dept_id as number,
      tenant_id: 0,
      name: item.dept_name || String(item.dept_id),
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
    }))
}

function detailToSummaryItem(
  detail: DepartmentUsageDetailResponse
): DepartmentUsageSummaryItem {
  return {
    dept_id: detail.dept_id,
    dept_name: detail.dept_name,
    window_start: detail.window_start,
    window_end: detail.window_end,
    request_count: detail.request_count,
    prompt_tokens: detail.prompt_tokens,
    completion_tokens: detail.completion_tokens,
    quota: detail.quota,
    user_count: detail.user_count,
    model_distribution: detail.model_distribution,
  }
}

export function EnterpriseUsageContent(props: EnterpriseUsageContentProps) {
  const { t } = useTranslation()
  const treeNodes = useMemo(
    () => props.departments ?? buildUsageDepartmentTreeNodes(props.items),
    [props.departments, props.items]
  )
  const selectedDepartmentId = useMemo(() => {
    if (props.selectedDepartmentId === undefined) {
      return undefined
    }
    return findDepartmentNode(treeNodes, props.selectedDepartmentId)
      ? props.selectedDepartmentId
      : undefined
  }, [props.selectedDepartmentId, treeNodes])
  const selectedSummaryItem = useMemo(
    () =>
      props.items.find((item) => item.dept_id === selectedDepartmentId) ?? null,
    [props.items, selectedDepartmentId]
  )
  const hasSelectedDepartment = selectedDepartmentId !== undefined
  const peerItems = props.peerItems ?? []
  let analysisSummaryItems = props.items
  if (props.detail) {
    analysisSummaryItems = [
      {
        ...detailToSummaryItem(props.detail),
        model_distribution:
          props.sections?.models.data?.model_distribution ??
          props.detail.model_distribution,
      },
    ]
  } else if (selectedSummaryItem) {
    analysisSummaryItems = [selectedSummaryItem]
  }
  const detailPending =
    !props.sections &&
    hasSelectedDepartment &&
    props.isLoading &&
    props.detail === null
  const detailFailed =
    !props.sections &&
    hasSelectedDepartment &&
    !detailPending &&
    props.errorMessage &&
    props.detail === null
  const currentDepartmentLabel =
    props.currentDepartmentName ||
    props.detail?.dept_name ||
    selectedSummaryItem?.dept_name ||
    t('No department selected')
  const scopeLabel =
    props.summaryScope?.department_name || currentDepartmentLabel

  return (
    <div className='space-y-4'>
      <Alert>
        <BarChart3 className='size-4' />
        <AlertTitle>{t('Department totals are non-additive')}</AlertTitle>
        <AlertDescription>
          {t('enterprise.usage.multi_dept_disclaimer')}
        </AlertDescription>
      </Alert>

      <div className='grid gap-4 xl:grid-cols-[minmax(320px,360px)_minmax(0,1fr)]'>
        <Card className='overflow-hidden'>
          <CardHeader className='gap-3'>
            <div className='flex flex-col gap-2 lg:flex-row lg:items-start lg:justify-between'>
              <div className='space-y-1'>
                <CardTitle>{t('Department Tree')}</CardTitle>
                <CardDescription>
                  {t(
                    'Select a department from the tree to drive the analysis workspace on the right.'
                  )}
                </CardDescription>
              </div>
              <DepartmentTreeBulkActions
                onExpandAll={props.onExpandAllDepartments ?? (() => undefined)}
                onCollapse={props.onCollapseDepartments ?? (() => undefined)}
              />
            </div>
          </CardHeader>
          <CardContent className='px-0 pb-0'>
            {props.treeLoading ? <EnterpriseUsageTreeSkeleton /> : null}
            {!props.treeLoading && props.treeErrorMessage ? (
              <Alert variant='destructive' className='mx-6 mb-6 gap-2'>
                <AlertTriangle className='size-4' />
                <AlertTitle>{t('Unable to load department tree')}</AlertTitle>
                <AlertDescription>{t(props.treeErrorMessage)}</AlertDescription>
                <div className='pt-2'>
                  <Button
                    variant='outline'
                    size='sm'
                    onClick={props.onRetryTree}
                  >
                    {t('Retry')}
                  </Button>
                </div>
              </Alert>
            ) : null}
            {!props.treeLoading &&
            !props.treeErrorMessage &&
            treeNodes.length === 0 ? (
              <Empty className='px-6 pb-6'>
                <EmptyHeader>
                  <EmptyMedia variant='icon'>
                    <BarChart3 className='size-5' />
                  </EmptyMedia>
                  <EmptyTitle>{t('No departments yet')}</EmptyTitle>
                  <EmptyDescription>
                    {t(
                      'Department analysis becomes available after the organization tree is synced.'
                    )}
                  </EmptyDescription>
                </EmptyHeader>
              </Empty>
            ) : null}
            {!props.treeLoading &&
            !props.treeErrorMessage &&
            treeNodes.length > 0 ? (
              <DepartmentTree
                nodes={treeNodes}
                expandedIds={props.expandedDepartmentIds}
                selectedDepartmentId={selectedDepartmentId}
                onToggleExpand={props.onToggleDepartmentExpand}
                onSelectDepartment={
                  props.onSelectDepartment as (departmentId: number) => void
                }
              />
            ) : null}
          </CardContent>
        </Card>

        <div className='space-y-4'>
          <Card>
            <CardHeader className='gap-3'>
              <div className='flex flex-col gap-2 lg:flex-row lg:items-start lg:justify-between'>
                <div className='space-y-1'>
                  <CardTitle>
                    {hasSelectedDepartment
                      ? t('Current Department Analysis')
                      : t('Department Usage Overview')}
                  </CardTitle>
                  <CardDescription>{props.rangeLabel}</CardDescription>
                </div>
                <div className='flex flex-wrap gap-2'>
                  {hasSelectedDepartment ? (
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      onClick={props.onBackToOverview}
                    >
                      <ArrowLeft className='size-4' />
                      {t('Department Usage Overview')}
                    </Button>
                  ) : null}
                  {(
                    [
                      ['today', t('Today')],
                      ['yesterday', t('Yesterday')],
                      ['last7d', t('Last 7 Days')],
                      ['last30d', t('Last 30 Days')],
                      ['custom', t('Custom')],
                    ] as const
                  ).map(([preset, label]) => (
                    <Button
                      key={preset}
                      type='button'
                      size='sm'
                      variant={
                        props.selectedPreset === preset ? 'default' : 'outline'
                      }
                      onClick={() => props.onPresetChange(preset)}
                    >
                      {label}
                    </Button>
                  ))}
                  <Button
                    type='button'
                    size='sm'
                    variant='outline'
                    onClick={props.onExport}
                    disabled={props.exportLoading}
                  >
                    <Download className='size-4' />
                    {t('Export CSV')}
                  </Button>
                </div>
              </div>

              <div className='grid gap-2 lg:grid-cols-[1fr_1fr_auto]'>
                <Input
                  type='date'
                  value={props.customRange.from}
                  onChange={(e) =>
                    props.onCustomRangeChange({
                      from: e.target.value,
                      to: props.customRange.to,
                    })
                  }
                />
                <Input
                  type='date'
                  value={props.customRange.to}
                  onChange={(e) =>
                    props.onCustomRangeChange({
                      from: props.customRange.from,
                      to: e.target.value,
                    })
                  }
                />
                <Button
                  type='button'
                  onClick={props.onApplyCustomRange}
                  disabled={!props.customRange.isValid}
                >
                  {t('Apply')}
                </Button>
              </div>
              {hasSelectedDepartment ? (
                <div className='rounded-lg border px-3 py-2'>
                  <div className='text-sm font-medium'>
                    {t('Include descendants')}
                  </div>
                  <div className='text-muted-foreground text-xs'>
                    {t(
                      'Current scope: {{department}} and all descendant departments',
                      { department: scopeLabel }
                    )}
                  </div>
                </div>
              ) : null}
              {!props.customRange.isValid ? (
                <Alert variant='destructive'>
                  <AlertDescription>
                    {t(
                      'Start time must be earlier than end time for a custom range'
                    )}
                  </AlertDescription>
                </Alert>
              ) : null}
            </CardHeader>
            <CardContent>
              {!hasSelectedDepartment ? (
                <div className='space-y-4'>
                  <EnterpriseUsageOrganizationOverviewPanel
                    metrics={props.overviewMetrics}
                    trend={props.overviewTrend ?? []}
                    isPartial={props.overviewIsPartial ?? false}
                    isLoading={props.overviewLoading ?? false}
                    errorMessage={props.overviewErrorMessage ?? null}
                    onRetry={props.onRetryOverview ?? props.onRetry}
                  />
                  {props.ranking ? (
                    <DepartmentUsageRankingTreeTable
                      ranking={props.ranking}
                      onSelectDepartment={props.onSelectDepartment}
                    />
                  ) : null}
                </div>
              ) : null}
              {detailPending ? <EnterpriseUsageSkeleton /> : null}
              {detailFailed ? (
                <Alert variant='destructive' className='gap-2'>
                  <AlertTriangle className='size-4' />
                  <AlertTitle>
                    {t('Unable to load department usage')}
                  </AlertTitle>
                  <AlertDescription>
                    {t(props.errorMessage || 'Request failed')}
                  </AlertDescription>
                  <div className='pt-2'>
                    <Button variant='outline' size='sm' onClick={props.onRetry}>
                      {t('Retry')}
                    </Button>
                  </div>
                </Alert>
              ) : null}
              {hasSelectedDepartment && !detailPending && !detailFailed ? (
                <div className='space-y-4'>
                  <div className='grid gap-4 lg:grid-cols-[minmax(0,1fr)_320px]'>
                    <Card>
                      <CardHeader>
                        <CardTitle>{t('Current department context')}</CardTitle>
                        <CardDescription>
                          {currentDepartmentLabel}
                        </CardDescription>
                      </CardHeader>
                      <CardContent>
                        <DepartmentAnalysisSectionState
                          query={
                            props.sections
                              ? {
                                  isLoading: props.detailLoading,
                                  error: props.detailErrorMessage,
                                  refetch: props.onRetryDetail,
                                }
                              : undefined
                          }
                        >
                          <div className='grid gap-3 md:grid-cols-2 xl:grid-cols-4'>
                            <ReportStat label={t('Scope')} value={scopeLabel} />
                            <ReportStat
                              label={t('Requests')}
                              value={formatNumber(
                                props.detail?.request_count ?? 0
                              )}
                            />
                            <ReportStat
                              label={t('Users')}
                              value={formatNumber(
                                props.detail?.user_count ?? 0
                              )}
                            />
                            <ReportStat
                              label={t('Quota')}
                              value={formatQuota(props.detail?.quota ?? 0)}
                            />
                          </div>
                        </DepartmentAnalysisSectionState>
                      </CardContent>
                    </Card>
                    <Card>
                      <CardHeader>
                        <CardTitle>{t('Analysis Notes')}</CardTitle>
                        <CardDescription>
                          {t(
                            'Usage analysis stays pinned to the current department while report settings keep their original scope.'
                          )}
                        </CardDescription>
                      </CardHeader>
                      <CardContent className='space-y-3 text-sm'>
                        <p>{t('enterprise.usage.multi_dept_disclaimer')}</p>
                        <p>
                          {t(
                            'Scheduled reports remain tenant-scoped unless explicitly stated otherwise in the configuration card below.'
                          )}
                        </p>
                        <p>
                          {t(
                            'Detail ranking and recent logs stay on the current department and do not auto-expand the full descendant tree.'
                          )}
                        </p>
                      </CardContent>
                    </Card>
                  </div>

                  {!props.sections || props.detail ? (
                    <EnterpriseUsageSummaryCards items={analysisSummaryItems} />
                  ) : null}

                  <DepartmentUsageDetailPanel
                    detail={props.detail}
                    sections={props.sections}
                    isLoading={props.detailLoading}
                    errorMessage={props.detailErrorMessage}
                    rankSort={props.rankSort}
                    onSortChange={props.onSortChange}
                    onRetry={props.onRetryDetail}
                    selectedLogUser={props.selectedLogUser}
                    onOpenRecentLogs={props.onOpenRecentLogs}
                  />

                  {props.sections || props.detail?.child_departments.length ? (
                    <DepartmentChildUsageTable
                      query={props.sections?.children}
                      items={
                        props.sections
                          ? (props.sections.children.data?.child_departments ??
                            [])
                          : (props.detail?.child_departments ?? [])
                      }
                      coverage={
                        props.sections
                          ? props.sections.children.data?.cost_coverage
                          : props.detail?.cost_coverage
                      }
                      calculation={
                        props.sections
                          ? props.sections.children.data?.cost_calculation
                          : props.detail?.cost_calculation
                      }
                      onSelectDepartment={props.onSelectDepartment}
                    />
                  ) : null}

                  <Card>
                    <CardHeader className='gap-3'>
                      <div className='flex flex-col gap-2 lg:flex-row lg:items-center lg:justify-between'>
                        <div>
                          <CardTitle>
                            {t('Peer Department Usage Ranking')}
                          </CardTitle>
                          <CardDescription>
                            {props.peers?.parent_department_name
                              ? t('Peers under {{department}}', {
                                  department:
                                    props.peers.parent_department_name,
                                })
                              : t('Root department comparison')}
                          </CardDescription>
                        </div>
                        <div className='flex flex-wrap gap-2'>
                          {(
                            [
                              ['requests', 'desc', t('Sort by Requests')],
                              ['quota', 'desc', t('Sort by Quota')],
                              ['users', 'desc', t('Sort by Users')],
                              ['dept_name', 'asc', t('Sort by Department')],
                            ] as const
                          ).map(([field, order, label]) => (
                            <Button
                              key={`${field}-${order}`}
                              type='button'
                              size='sm'
                              variant={
                                props.summarySort === field &&
                                props.summaryOrder === order
                                  ? 'default'
                                  : 'outline'
                              }
                              onClick={() =>
                                props.onSummarySortChange(field, order)
                              }
                            >
                              {label}
                            </Button>
                          ))}
                          <DepartmentSummaryExportButton
                            items={peerItems}
                            title={t('Peer Department Usage Ranking')}
                            coverage={props.peers?.cost_coverage}
                            calculation={props.peers?.cost_calculation}
                            disabled={
                              props.peerLoading || !!props.peerErrorMessage
                            }
                          />
                        </div>
                      </div>
                    </CardHeader>
                    <CardContent className='overflow-x-auto'>
                      <CostCoverageStatus
                        coverage={props.peers?.cost_coverage}
                        calculation={props.peers?.cost_calculation}
                        onRetry={props.onRetryPeers ?? props.onRetry}
                      />
                      {props.peerLoading ? (
                        <EnterpriseUsageTableSkeleton />
                      ) : null}
                      {!props.peerLoading && props.peerErrorMessage ? (
                        <Alert variant='destructive' className='gap-2'>
                          <AlertTriangle className='size-4' />
                          <AlertTitle>
                            {t('Unable to load peer department usage')}
                          </AlertTitle>
                          <AlertDescription>
                            {t(props.peerErrorMessage)}
                          </AlertDescription>
                          <div className='pt-2'>
                            <Button
                              variant='outline'
                              size='sm'
                              onClick={props.onRetryPeers ?? props.onRetry}
                            >
                              {t('Retry')}
                            </Button>
                          </div>
                        </Alert>
                      ) : null}
                      {!props.peerLoading &&
                      !props.peerErrorMessage &&
                      peerItems.length === 0 ? (
                        <div className='text-muted-foreground py-6 text-center text-sm'>
                          {t(
                            'No peer departments are available for this scope'
                          )}
                        </div>
                      ) : null}
                      {!props.peerLoading &&
                      !props.peerErrorMessage &&
                      peerItems.length > 0 ? (
                        <Table>
                          <TableHeader>
                            <TableRow>
                              <TableHead>{t('Department')}</TableHead>
                              <TableHead>{t('Requests')}</TableHead>
                              <TableHead>{t('Prompt Tokens')}</TableHead>
                              <TableHead>{t('Completion Tokens')}</TableHead>
                              <TableHead>{t('Quota')}</TableHead>
                              <TableHead className='text-right'>
                                {t('Budget consumed quota')}
                              </TableHead>
                              <TableHead className='text-right'>
                                {t('Usage cost')}
                              </TableHead>
                              <TableHead>{t('Users')}</TableHead>
                              <TableHead>{t('Actions')}</TableHead>
                            </TableRow>
                          </TableHeader>
                          <TableBody>
                            {peerItems.map((item) => (
                              <TableRow
                                key={item.dept_id ?? 'unassigned'}
                                className={
                                  item.dept_id === selectedDepartmentId
                                    ? 'bg-muted/40'
                                    : undefined
                                }
                              >
                                <TableCell className='font-medium'>
                                  {item.dept_name || t('Unassigned')}
                                </TableCell>
                                <TableCell>
                                  {formatNumber(item.request_count)}
                                </TableCell>
                                <TableCell>
                                  {formatNumber(item.prompt_tokens)}
                                </TableCell>
                                <TableCell>
                                  {formatNumber(item.completion_tokens)}
                                </TableCell>
                                <TableCell>{formatQuota(item.quota)}</TableCell>
                                <TableCell className='text-right tabular-nums'>
                                  <BudgetConsumedQuotaCell
                                    item={item}
                                    coverage={props.peers?.cost_coverage}
                                    calculation={props.peers?.cost_calculation}
                                  />
                                </TableCell>
                                <TableCell className='text-right'>
                                  <UsageCostCell
                                    item={item}
                                    coverage={props.peers?.cost_coverage}
                                    calculation={props.peers?.cost_calculation}
                                  />
                                </TableCell>
                                <TableCell>
                                  {formatNumber(item.user_count)}
                                </TableCell>
                                <TableCell>
                                  <Button
                                    type='button'
                                    size='sm'
                                    variant={
                                      item.dept_id === selectedDepartmentId
                                        ? 'default'
                                        : 'outline'
                                    }
                                    disabled={item.dept_id == null}
                                    onClick={() =>
                                      props.onSelectDepartment(item.dept_id)
                                    }
                                  >
                                    {t('Use as Current Context')}
                                  </Button>
                                </TableCell>
                              </TableRow>
                            ))}
                          </TableBody>
                        </Table>
                      ) : null}
                    </CardContent>
                  </Card>

                  <DepartmentUsageReportCard
                    report={props.report ?? null}
                    isLoading={props.reportLoading ?? false}
                    errorMessage={props.reportErrorMessage ?? null}
                    form={props.reportForm}
                    onSave={props.onSaveReport}
                    saving={props.reportSaving ?? false}
                    onSendNow={props.onSendReportNow}
                    sending={props.reportSending ?? false}
                  />
                </div>
              ) : null}
            </CardContent>
          </Card>
        </div>
      </div>
    </div>
  )
}

const overviewTrendChartConfig = {
  quota: {
    label: 'Quota',
    color: 'var(--color-chart-1)',
  },
  requests: {
    label: 'Requests',
    color: 'var(--color-chart-2)',
  },
} satisfies ChartConfig

function EnterpriseUsageOrganizationOverviewPanel(props: {
  metrics?: DepartmentUsageOverviewMetrics
  trend: DepartmentUsageTrendPoint[]
  isPartial: boolean
  isLoading: boolean
  errorMessage: string | null
  onRetry: () => void
}) {
  const { t } = useTranslation()
  const metrics =
    props.metrics ??
    ({
      request_count: 0,
      prompt_tokens: 0,
      completion_tokens: 0,
      quota: 0,
      user_count: 0,
      department_count: 0,
      consuming_department_count: 0,
      unassigned_request_count: 0,
      unassigned_quota: 0,
      data_through: 0,
    } satisfies DepartmentUsageOverviewMetrics)
  const trendRequests = props.trend.map((point) => point.request_count)
  if (props.isLoading) {
    return <EnterpriseUsageSkeleton />
  }

  if (props.errorMessage) {
    return (
      <Alert variant='destructive' className='gap-2'>
        <AlertTriangle className='size-4' />
        <AlertTitle>{t('Unable to load department usage overview')}</AlertTitle>
        <AlertDescription>{t(props.errorMessage)}</AlertDescription>
        <div className='pt-2'>
          <Button variant='outline' size='sm' onClick={props.onRetry}>
            {t('Retry')}
          </Button>
        </div>
      </Alert>
    )
  }

  return (
    <div className='space-y-4'>
      <div className='grid gap-3 md:grid-cols-2 xl:grid-cols-4'>
        <Card>
          <CardContent className='pt-6'>
            <StatCard
              title={t('Enterprise Requests')}
              value={formatNumber(metrics.request_count)}
              description={t('All consumption logs counted once')}
              icon={Rows3}
              sparkline={trendRequests}
              tone='accent-1'
              details={[
                {
                  label: t('Prompt Tokens'),
                  value: formatNumber(metrics.prompt_tokens),
                },
                {
                  label: t('Completion Tokens'),
                  value: formatNumber(metrics.completion_tokens),
                },
              ]}
            />
          </CardContent>
        </Card>
        <Card>
          <CardContent className='pt-6'>
            <StatCard
              title={t('Enterprise Quota')}
              value={formatQuota(metrics.quota)}
              description={t('All consumption logs counted once')}
              icon={Coins}
              tone='accent-2'
              details={[
                {
                  label: t('Unassigned Requests'),
                  value: formatNumber(metrics.unassigned_request_count),
                },
                {
                  label: t('Unassigned Quota'),
                  value: formatQuota(metrics.unassigned_quota),
                },
              ]}
            />
          </CardContent>
        </Card>
        <Card>
          <CardContent className='pt-6'>
            <StatCard
              title={t('Active Usage Users')}
              value={formatNumber(metrics.user_count)}
              description={t('Users with at least one consumption log')}
              icon={Users}
              tone='accent-3'
              details={[
                {
                  label: t('Consuming Departments'),
                  value: formatNumber(metrics.consuming_department_count),
                },
                {
                  label: t('Organization Departments'),
                  value: formatNumber(metrics.department_count),
                },
              ]}
            />
          </CardContent>
        </Card>
        <Card>
          <CardContent className='pt-6'>
            <StatCard
              title={t('Organization Departments')}
              value={formatNumber(metrics.department_count)}
              description={t('Includes departments with zero usage')}
              icon={BarChart3}
              tone='accent-1'
              details={[
                {
                  label: t('Consuming Departments'),
                  value: formatNumber(metrics.consuming_department_count),
                },
                {
                  label: t('Active Usage Users'),
                  value: formatNumber(metrics.user_count),
                },
              ]}
            />
          </CardContent>
        </Card>
      </div>

      <div className='text-muted-foreground flex flex-wrap gap-x-3 gap-y-1 text-xs'>
        {metrics.data_through > 0 ? (
          <span>
            {t('Data aggregated through {{time}}', {
              time: formatOptionalTimestamp(metrics.data_through),
            })}
          </span>
        ) : null}
        {props.isPartial ? (
          <span>{t('The current hour is not included yet')}</span>
        ) : null}
      </div>

      <Card>
        <CardHeader>
          <CardTitle>{t('Enterprise Usage Trend')}</CardTitle>
          <CardDescription>
            {t('Hourly enterprise requests and quota.')}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <EnterpriseUsageTrendChart trend={props.trend} />
        </CardContent>
      </Card>
    </div>
  )
}

function EnterpriseUsageTrendChart(props: {
  trend: DepartmentUsageTrendPoint[]
}) {
  const { t } = useTranslation()
  const data = props.trend.map((point) => ({
    label: dayjs(point.window_start * 1000).format('MM-DD HH:mm'),
    quota: point.quota,
    requests: point.request_count,
  }))

  if (data.length === 0) {
    return (
      <div className='text-muted-foreground text-sm'>
        {t('No trend data for this time range')}
      </div>
    )
  }

  return (
    <ChartContainer config={overviewTrendChartConfig} className='h-72 w-full'>
      <RechartsLineChart accessibilityLayer data={data}>
        <CartesianGrid vertical={false} />
        <XAxis
          dataKey='label'
          tickLine={false}
          axisLine={false}
          minTickGap={24}
        />
        <YAxis yAxisId='left' tickLine={false} axisLine={false} width={48} />
        <YAxis
          yAxisId='right'
          orientation='right'
          tickLine={false}
          axisLine={false}
          width={48}
        />
        <ChartTooltip content={<ChartTooltipContent />} />
        <Line
          yAxisId='left'
          type='monotone'
          dataKey='quota'
          stroke='var(--color-quota)'
          strokeWidth={2}
          dot={false}
        />
        <Line
          yAxisId='right'
          type='monotone'
          dataKey='requests'
          stroke='var(--color-requests)'
          strokeWidth={2}
          dot={false}
        />
      </RechartsLineChart>
    </ChartContainer>
  )
}

function DepartmentChildUsageTable(props: {
  query?: DepartmentUsageSectionState<'children'>
  items: DepartmentUsageSummaryItem[]
  coverage?: CostCoverage | null
  calculation?: CostCalculation | null
  onSelectDepartment: (deptId: number | null) => void
}) {
  const { t } = useTranslation()

  return (
    <Card>
      <CardHeader className='gap-3'>
        <div className='flex flex-wrap items-start justify-between gap-3'>
          <div className='space-y-1'>
            <CardTitle>{t('Child Department Usage Ranking')}</CardTitle>
            <CardDescription>
              {t('Each child department includes its complete subtree usage.')}
            </CardDescription>
          </div>
          <DepartmentSummaryExportButton
            items={props.items}
            title={t('Child Department Usage Ranking')}
            coverage={props.coverage}
            calculation={props.calculation}
            disabled={props.query?.isLoading || !!props.query?.error}
          />
        </div>
      </CardHeader>
      <CardContent className='overflow-x-auto'>
        <DepartmentAnalysisSectionState query={props.query}>
          {props.items.length === 0 ? (
            <EmptyState
              title={t('No department usage data for this time range')}
            />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('Department')}</TableHead>
                  <TableHead>{t('Requests')}</TableHead>
                  <TableHead>{t('Prompt Tokens')}</TableHead>
                  <TableHead>{t('Completion Tokens')}</TableHead>
                  <TableHead>{t('Quota')}</TableHead>
                  <TableHead className='text-right'>
                    {t('Budget consumed quota')}
                  </TableHead>
                  <TableHead className='text-right'>
                    {t('Usage cost')}
                  </TableHead>
                  <TableHead>{t('Users')}</TableHead>
                  <TableHead>{t('Actions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {props.items.map((item) => (
                  <TableRow key={item.dept_id}>
                    <TableCell className='font-medium'>
                      {item.dept_name}
                    </TableCell>
                    <TableCell>{formatNumber(item.request_count)}</TableCell>
                    <TableCell>{formatNumber(item.prompt_tokens)}</TableCell>
                    <TableCell>
                      {formatNumber(item.completion_tokens)}
                    </TableCell>
                    <TableCell>{formatQuota(item.quota)}</TableCell>
                    <TableCell className='text-right tabular-nums'>
                      <BudgetConsumedQuotaCell
                        item={item}
                        coverage={props.coverage}
                        calculation={props.calculation}
                      />
                    </TableCell>
                    <TableCell className='text-right'>
                      <UsageCostCell
                        item={item}
                        coverage={props.coverage}
                        calculation={props.calculation}
                      />
                    </TableCell>
                    <TableCell>{formatNumber(item.user_count)}</TableCell>
                    <TableCell>
                      <Button
                        type='button'
                        size='sm'
                        variant='outline'
                        onClick={() => props.onSelectDepartment(item.dept_id)}
                      >
                        {t('Use as Current Context')}
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </DepartmentAnalysisSectionState>
      </CardContent>
    </Card>
  )
}

function EnterpriseUsageTableSkeleton() {
  return (
    <div className='space-y-3'>
      <Skeleton className='h-10 w-full' />
      <Skeleton className='h-10 w-full' />
      <Skeleton className='h-10 w-full' />
    </div>
  )
}

function DepartmentSummaryExportButton(props: {
  items: DepartmentUsageSummaryItem[]
  title: string
  coverage?: CostCoverage | null
  calculation?: CostCalculation | null
  disabled?: boolean
}) {
  const { t, i18n } = useTranslation()
  return (
    <Button
      type='button'
      size='sm'
      variant='outline'
      disabled={props.disabled}
      onClick={() => {
        try {
          const csv = buildDepartmentRankingCSV(props.items, {
            t,
            locale: toIntlLocale(i18n.resolvedLanguage || i18n.language),
            coverage: props.coverage,
            calculation: props.calculation,
          })
          downloadCsv(
            `${props.title}-${dayjs().format('YYYYMMDD-HHmmss')}.csv`,
            [csv]
          )
        } catch (error) {
          handleServerError(error, t('Request failed'))
        }
      }}
    >
      <Download className='size-4' />
      {t('Export CSV')}
    </Button>
  )
}

function DepartmentUsageReportCard(props: {
  report: DepartmentUsageReportJobItem | null
  isLoading: boolean
  errorMessage: string | null
  form?: UseFormReturn<ReportConfigFormValues>
  onSave?: () => void
  saving: boolean
  onSendNow?: () => void
  sending: boolean
}) {
  const { t } = useTranslation()
  const form = props.form
  const hasSavedReport = (props.report?.id ?? 0) > 0

  if (!form) {
    return null
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className='flex items-center gap-2'>
          <BellRing className='size-4' />
          {t('Scheduled Usage Reports')}
        </CardTitle>
        <CardDescription>
          {t(
            'Configure email receivers, cadence, and report range for department usage digests.'
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className='space-y-4'>
        {props.isLoading ? <Skeleton className='h-40 w-full' /> : null}
        {!props.isLoading && props.errorMessage ? (
          <Alert variant='destructive'>
            <AlertTriangle className='size-4' />
            <AlertTitle>
              {t('Unable to load usage report configuration')}
            </AlertTitle>
            <AlertDescription>{t(props.errorMessage)}</AlertDescription>
          </Alert>
        ) : null}
        {!props.isLoading && !props.errorMessage ? (
          <>
            <Form {...form}>
              <form
                className='space-y-4'
                onSubmit={(event) => {
                  event.preventDefault()
                  props.onSave?.()
                }}
              >
                <FormField
                  control={form.control}
                  name='receivers'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Report Receivers')}</FormLabel>
                      <FormControl>
                        <Textarea
                          className='min-h-24'
                          placeholder={t('Enter one email per line')}
                          {...field}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <div className='grid gap-4 md:grid-cols-2'>
                  <FormField
                    control={form.control}
                    name='frequency'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Report Frequency')}</FormLabel>
                        <FormControl>
                          <NativeSelect
                            className='w-full'
                            value={field.value}
                            onChange={(event) =>
                              field.onChange(event.target.value)
                            }
                          >
                            <NativeSelectOption value='daily'>
                              {t('Daily')}
                            </NativeSelectOption>
                            <NativeSelectOption value='weekly'>
                              {t('Weekly')}
                            </NativeSelectOption>
                            <NativeSelectOption value='monthly'>
                              {t('Monthly')}
                            </NativeSelectOption>
                          </NativeSelect>
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={form.control}
                    name='range_type'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Report Range')}</FormLabel>
                        <FormControl>
                          <NativeSelect
                            className='w-full'
                            value={field.value}
                            onChange={(event) =>
                              field.onChange(event.target.value)
                            }
                          >
                            <NativeSelectOption value='today'>
                              {t('Last Day')}
                            </NativeSelectOption>
                            <NativeSelectOption value='last7d'>
                              {t('Last 7 Days')}
                            </NativeSelectOption>
                            <NativeSelectOption value='last30d'>
                              {t('Last 30 Days')}
                            </NativeSelectOption>
                          </NativeSelect>
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </div>
                <FormField
                  control={form.control}
                  name='enabled'
                  render={({ field }) => (
                    <FormItem className='flex items-center justify-between rounded-lg border p-3'>
                      <div>
                        <FormLabel>{t('Enable Scheduled Reports')}</FormLabel>
                        <p className='text-muted-foreground text-sm'>
                          {t(
                            'Send recurring usage summaries to configured receivers.'
                          )}
                        </p>
                      </div>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />
                <div className='flex flex-wrap gap-2'>
                  <Button
                    type='submit'
                    disabled={props.saving || props.sending}
                  >
                    <RefreshCw className='size-4' />
                    {props.saving
                      ? t('Saving')
                      : t('Save Report Configuration')}
                  </Button>
                  <Button
                    type='button'
                    variant='outline'
                    disabled={
                      !hasSavedReport ||
                      props.onSendNow == null ||
                      props.saving ||
                      props.sending
                    }
                    onClick={props.onSendNow}
                  >
                    <Send className='size-4' />
                    {props.sending ? t('Sending Report') : t('Send Report Now')}
                  </Button>
                </div>
              </form>
            </Form>
            <div className='grid gap-3 md:grid-cols-2 xl:grid-cols-4'>
              <ReportStat
                label={t('Status')}
                value={props.report?.status ?? '-'}
              />
              <ReportStat
                label={t('Next Run')}
                value={formatOptionalTimestamp(props.report?.next_run_at)}
              />
              <ReportStat
                label={t('Last Success')}
                value={formatOptionalTimestamp(props.report?.last_success_at)}
              />
              <ReportStat
                label={t('Failures')}
                value={formatNumber(props.report?.failure_count ?? 0)}
              />
            </div>
            {props.report?.error_reason ? (
              <Alert variant='destructive'>
                <AlertTriangle className='size-4' />
                <AlertTitle>{t('Last Delivery Error')}</AlertTitle>
                <AlertDescription>{props.report.error_reason}</AlertDescription>
              </Alert>
            ) : null}
          </>
        ) : null}
      </CardContent>
    </Card>
  )
}

function ReportStat(props: { label: string; value: string }) {
  return (
    <div className='bg-muted/50 rounded-lg border px-3 py-3'>
      <div className='text-muted-foreground text-xs'>{props.label}</div>
      <div className='mt-1 text-sm font-medium'>{props.value}</div>
    </div>
  )
}

function formatOptionalTimestamp(value?: number) {
  if (!value) return '-'
  return dayjs(value * 1000).format('YYYY-MM-DD HH:mm')
}

const detailTrendChartConfig = {
  quota: {
    label: 'Quota',
    color: 'var(--color-chart-1)',
  },
  requests: {
    label: 'Requests',
    color: 'var(--color-chart-2)',
  },
} satisfies ChartConfig

function DepartmentUsageDetailPanel(props: {
  detail: DepartmentUsageDetailResponse | null
  sections?: DepartmentUsageAnalysisSections
  isLoading: boolean
  errorMessage: string | null
  rankSort: DepartmentUsageUserRankSort
  onSortChange: (sort: DepartmentUsageUserRankSort) => void
  onRetry: () => void
  selectedLogUser?: string
  onOpenRecentLogs: (entry: DepartmentUsageLogEntryLink) => void
}) {
  const { t } = useTranslation()
  const ranking = props.sections ? props.sections.users.data : props.detail
  const rankingReady =
    !ranking?.user_ranking_coverage ||
    ranking.user_ranking_coverage.state === 'ready'

  return (
    <Card className='border-dashed'>
      <CardHeader className='gap-3'>
        <div className='flex flex-col gap-2 lg:flex-row lg:items-center lg:justify-between'>
          <div className='space-y-1'>
            <CardTitle>{t('Current Department Analysis')}</CardTitle>
            <CardDescription>
              {props.detail?.dept_name || props.sections
                ? t(
                    'Inspect top users, model mix, time trend, and recent logs.'
                  )
                : t(
                    'Select a department from the tree to keep analysis pinned to the current context.'
                  )}
            </CardDescription>
          </div>
          {props.detail ? (
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => {
                if (props.detail) {
                  props.onOpenRecentLogs(props.detail.recent_logs_entry)
                }
              }}
            >
              <ExternalLink className='size-4' />
              {t('Open Recent Logs')}
            </Button>
          ) : null}
        </div>
      </CardHeader>
      <CardContent>
        {props.isLoading && !props.sections ? (
          <EnterpriseUsageSkeleton />
        ) : null}
        {!props.sections && !props.isLoading && props.errorMessage ? (
          <Alert variant='destructive' className='gap-2'>
            <AlertTriangle className='size-4' />
            <AlertTitle>{t('Unable to load department usage')}</AlertTitle>
            <AlertDescription>{t(props.errorMessage)}</AlertDescription>
            <div className='pt-2'>
              <Button variant='outline' size='sm' onClick={props.onRetry}>
                {t('Retry')}
              </Button>
            </div>
          </Alert>
        ) : null}
        {!props.sections &&
        !props.isLoading &&
        !props.errorMessage &&
        props.detail == null ? (
          <Empty>
            <EmptyHeader>
              <EmptyMedia variant='icon'>
                <LineChart className='size-5' />
              </EmptyMedia>
              <EmptyTitle>{t('Current Department Analysis')}</EmptyTitle>
              <EmptyDescription>
                {t(
                  'Select a department from the tree to keep analysis pinned to the current context.'
                )}
              </EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : null}
        {props.sections ||
        (!props.isLoading && !props.errorMessage && props.detail != null) ? (
          <div className='space-y-4'>
            {props.detail ? (
              <>
                <div className='grid gap-3 md:grid-cols-2 xl:grid-cols-4'>
                  <ReportStat
                    label={t('Metric Basis')}
                    value={
                      props.detail.scope?.metric_basis === 'subtree'
                        ? t('Department subtree')
                        : t('Direct department')
                    }
                  />
                  <ReportStat
                    label={t('Organization Departments')}
                    value={formatNumber(
                      props.detail.scope?.department_count ?? 1
                    )}
                  />
                  <ReportStat
                    label={t('Consuming Departments')}
                    value={formatNumber(
                      props.detail.scope?.consuming_department_count ?? 0
                    )}
                  />
                  <ReportStat
                    label={t('Data Aggregated Through')}
                    value={formatOptionalTimestamp(
                      props.detail.scope?.data_through
                    )}
                  />
                </div>
                {props.detail.scope?.is_partial ? (
                  <div className='text-muted-foreground text-xs'>
                    {t('The current hour is not included yet')}
                  </div>
                ) : null}
              </>
            ) : null}
            <div className='grid grid-cols-1 gap-4'>
              <Card>
                <CardHeader>
                  <CardTitle>{t('Usage Trend')}</CardTitle>
                  <CardDescription>
                    {t('Hourly snapshot trend for the selected department.')}
                  </CardDescription>
                </CardHeader>
                <CardContent>
                  <DepartmentAnalysisSectionState query={props.sections?.trend}>
                    <DepartmentUsageTrendChart
                      trend={
                        props.sections
                          ? (props.sections.trend.data?.trend ?? [])
                          : (props.detail?.trend ?? [])
                      }
                    />
                  </DepartmentAnalysisSectionState>
                </CardContent>
              </Card>
              <Card>
                <CardHeader>
                  <CardTitle>{t('Model Distribution')}</CardTitle>
                  <CardDescription>
                    {t(
                      'Models ranked by quota and request count inside this department.'
                    )}
                  </CardDescription>
                </CardHeader>
                <CardContent>
                  <DepartmentAnalysisSectionState
                    query={props.sections?.models}
                  >
                    <DepartmentModelDistributionTable
                      items={
                        props.sections
                          ? (props.sections.models.data?.model_distribution ??
                            [])
                          : (props.detail?.model_distribution ?? [])
                      }
                    />
                  </DepartmentAnalysisSectionState>
                </CardContent>
              </Card>
            </div>
            <Card>
              <CardHeader className='gap-3'>
                <div className='flex flex-col gap-2 lg:flex-row lg:items-center lg:justify-between'>
                  <div>
                    <CardTitle>{t('User Usage Ranking')}</CardTitle>
                    <CardDescription>
                      {t(
                        'Ranking is calculated only within the current department scope.'
                      )}
                    </CardDescription>
                  </div>
                  <div className='flex flex-wrap gap-2'>
                    {(
                      [
                        ['quota', t('Sort by Quota')],
                        ['requests', t('Sort by Requests')],
                        ['tokens', t('Sort by Tokens')],
                      ] as const
                    ).map(([sort, label]) => (
                      <Button
                        key={sort}
                        type='button'
                        size='sm'
                        variant={
                          props.rankSort === sort ? 'default' : 'outline'
                        }
                        onClick={() => props.onSortChange(sort)}
                      >
                        {label}
                      </Button>
                    ))}
                  </div>
                </div>
              </CardHeader>
              <CardContent className='space-y-3'>
                <DepartmentAnalysisSectionState query={props.sections?.users}>
                  {!rankingReady ? (
                    <CostCoverageStatus
                      purpose='usage'
                      coverage={ranking?.user_ranking_coverage}
                      onRetry={() => {
                        if (props.sections) void props.sections.users.refetch()
                        else props.onRetry()
                      }}
                    />
                  ) : (
                    <>
                      <CostCoverageStatus
                        coverage={ranking?.cost_coverage}
                        calculation={ranking?.cost_calculation}
                        onRetry={() => {
                          if (props.sections) {
                            void props.sections.users.refetch()
                          } else {
                            props.onRetry()
                          }
                        }}
                      />
                      <DepartmentUserRankingTable
                        coverage={ranking?.cost_coverage}
                        calculation={ranking?.cost_calculation}
                        items={sortDepartmentUserRanking(
                          ranking?.user_ranking ?? [],
                          props.rankSort
                        )}
                      />
                    </>
                  )}
                </DepartmentAnalysisSectionState>
                {props.detail ? (
                  <div className='text-muted-foreground flex flex-wrap gap-2 text-xs'>
                    <span>{t('Recent Logs User Filter')}:</span>
                    {resolveRecentLogsUserOptions(
                      props.detail.recent_logs_entry
                    ).map((user) => (
                      <span
                        key={user.username}
                        className={
                          user.username === props.selectedLogUser
                            ? 'bg-primary/10 text-primary rounded-full px-2 py-1'
                            : 'bg-muted rounded-full px-2 py-1'
                        }
                      >
                        {formatEnterpriseUserPrimary({
                          displayName: user.display_name,
                          username: user.username,
                          userId: user.user_id,
                        })}
                      </span>
                    ))}
                  </div>
                ) : null}
              </CardContent>
            </Card>
          </div>
        ) : null}
      </CardContent>
    </Card>
  )
}

function DepartmentAnalysisSectionState(props: {
  query?: {
    isLoading: boolean
    error: Error | string | null
    refetch: () => unknown
  }
  children: ReactNode
}) {
  const { t } = useTranslation()
  if (props.query?.isLoading) return <LoadingState />
  if (props.query?.error) {
    return (
      <ErrorState
        title={t('Unable to load department usage')}
        description={t(
          typeof props.query.error === 'string'
            ? props.query.error
            : props.query.error.message
        )}
        onRetry={() => {
          void props.query?.refetch()
        }}
      />
    )
  }
  return props.children
}

function DepartmentUsageTrendChart(props: {
  trend: DepartmentUsageTrendPoint[]
}) {
  const { t } = useTranslation()
  const data = props.trend.map((point) => ({
    label: dayjs(point.window_start * 1000).format('MM-DD HH:mm'),
    quota: point.quota,
    requests: point.request_count,
  }))

  if (data.length === 0) {
    return (
      <div className='text-muted-foreground text-sm'>
        {t('No trend data for this time range')}
      </div>
    )
  }

  return (
    <ChartContainer config={detailTrendChartConfig} className='h-72 w-full'>
      <RechartsLineChart accessibilityLayer data={data}>
        <CartesianGrid vertical={false} />
        <XAxis
          dataKey='label'
          tickLine={false}
          axisLine={false}
          minTickGap={24}
        />
        <YAxis yAxisId='left' tickLine={false} axisLine={false} width={48} />
        <YAxis
          yAxisId='right'
          orientation='right'
          tickLine={false}
          axisLine={false}
          width={48}
        />
        <ChartTooltip content={<ChartTooltipContent />} />
        <Line
          yAxisId='left'
          type='monotone'
          dataKey='quota'
          stroke='var(--color-quota)'
          strokeWidth={2}
          dot={false}
        />
        <Line
          yAxisId='right'
          type='monotone'
          dataKey='requests'
          stroke='var(--color-requests)'
          strokeWidth={2}
          dot={false}
        />
      </RechartsLineChart>
    </ChartContainer>
  )
}

function DepartmentModelDistributionTable(props: {
  items: UsageModelDistributionItem[]
}) {
  const { t } = useTranslation()

  return (
    <div className='overflow-x-auto'>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t('Model')}</TableHead>
            <TableHead>{t('Requests')}</TableHead>
            <TableHead>{t('Quota')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {props.items.length === 0 ? (
            <TableRow>
              <TableCell
                colSpan={3}
                className='text-muted-foreground text-center'
              >
                {t('No model distribution for this time range')}
              </TableCell>
            </TableRow>
          ) : (
            props.items.map((item) => (
              <TableRow key={item.model_name}>
                <TableCell className='font-medium'>{item.model_name}</TableCell>
                <TableCell>{formatNumber(item.request_count)}</TableCell>
                <TableCell>{formatQuota(item.quota)}</TableCell>
              </TableRow>
            ))
          )}
        </TableBody>
      </Table>
    </div>
  )
}

function DepartmentUserRankingTable(props: {
  items: DepartmentUsageUserRankItem[]
  coverage?: CostCoverage | null
  calculation?: CostCalculation | null
}) {
  const { t } = useTranslation()

  return (
    <div className='overflow-x-auto'>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t('User')}</TableHead>
            <TableHead>{t('Requests')}</TableHead>
            <TableHead>{t('Tokens')}</TableHead>
            <TableHead>{t('Quota')}</TableHead>
            <TableHead className='text-right'>
              {t('Budget consumed quota')}
            </TableHead>
            <TableHead className='text-right'>{t('Usage cost')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {props.items.length === 0 ? (
            <TableRow>
              <TableCell
                colSpan={6}
                className='text-muted-foreground text-center'
              >
                {t('No department members consumed within this time range')}
              </TableCell>
            </TableRow>
          ) : (
            props.items.map((item) => (
              <TableRow key={item.user_id}>
                <TableCell>
                  <div className='flex min-w-[180px] flex-col gap-1'>
                    <span className='font-medium'>
                      {formatEnterpriseUserPrimary({
                        displayName: item.display_name,
                        username: item.username,
                        userId: item.user_id,
                      })}
                    </span>
                    <span className='text-muted-foreground text-xs'>
                      {formatEnterpriseUserSecondary(
                        {
                          displayName: item.display_name,
                          username: item.username,
                          userId: item.user_id,
                        },
                        t
                      )}
                    </span>
                  </div>
                </TableCell>
                <TableCell>{formatNumber(item.request_count)}</TableCell>
                <TableCell>{formatNumber(item.token_count)}</TableCell>
                <TableCell>{formatQuota(item.quota)}</TableCell>
                <TableCell className='text-right tabular-nums'>
                  <BudgetConsumedQuotaCell
                    item={item}
                    coverage={props.coverage}
                    calculation={props.calculation}
                  />
                </TableCell>
                <TableCell className='text-right'>
                  <UsageCostCell
                    item={item}
                    coverage={props.coverage}
                    calculation={props.calculation}
                  />
                </TableCell>
              </TableRow>
            ))
          )}
        </TableBody>
      </Table>
    </div>
  )
}

function EnterpriseUsageSkeleton() {
  return (
    <div className='space-y-3'>
      <div className='grid gap-3 md:grid-cols-2 xl:grid-cols-4'>
        <Skeleton className='h-32 w-full' />
        <Skeleton className='h-32 w-full' />
        <Skeleton className='h-32 w-full' />
        <Skeleton className='h-32 w-full' />
      </div>
      <Skeleton className='h-10 w-full' />
      <Skeleton className='h-10 w-full' />
      <Skeleton className='h-10 w-full' />
      <Skeleton className='h-10 w-full' />
    </div>
  )
}

function EnterpriseUsageTreeSkeleton() {
  return (
    <div className='space-y-2 px-6 pb-6'>
      <Skeleton className='h-10 w-full' />
      <Skeleton className='h-10 w-full' />
      <Skeleton className='h-10 w-full' />
      <Skeleton className='h-10 w-4/5' />
    </div>
  )
}

function EnterpriseUsageSummaryCards(props: {
  items: DepartmentUsageSummaryItem[]
}) {
  const { t } = useTranslation()
  const summary = useMemo(() => {
    const modelCounts = new Map<string, number>()
    let requestCount = 0
    let promptTokens = 0
    let completionTokens = 0
    let quota = 0
    let userCount = 0

    for (const item of props.items) {
      requestCount += item.request_count
      promptTokens += item.prompt_tokens
      completionTokens += item.completion_tokens
      quota += item.quota
      userCount += item.user_count

      for (const model of item.model_distribution) {
        modelCounts.set(
          model.model_name,
          (modelCounts.get(model.model_name) ?? 0) + model.request_count
        )
      }
    }

    const topModel = [...modelCounts.entries()].sort((a, b) => b[1] - a[1])[0]

    return {
      requestCount,
      promptTokens,
      completionTokens,
      quota,
      userCount,
      departmentCount: props.items.length,
      modelCount: modelCounts.size,
      topModelName: topModel?.[0] ?? '-',
      topModelRequests: topModel?.[1] ?? 0,
      unassignedCount: props.items.filter((item) => item.dept_id == null)
        .length,
    }
  }, [props.items])

  return (
    <div className='grid gap-3 md:grid-cols-2 xl:grid-cols-4'>
      <Card>
        <CardContent className='pt-6'>
          <StatCard
            title={t('Requests')}
            value={formatNumber(summary.requestCount)}
            description={t('Department Usage Overview')}
            details={[
              {
                label: t('Departments'),
                value: formatNumber(summary.departmentCount),
              },
              {
                label: t('Users'),
                value: formatNumber(summary.userCount),
              },
            ]}
            icon={Rows3}
            tone='accent-1'
          />
        </CardContent>
      </Card>
      <Card>
        <CardContent className='pt-6'>
          <StatCard
            title={t('Prompt Tokens')}
            value={formatNumber(summary.promptTokens)}
            description={t('Completion Tokens')}
            details={[
              {
                label: t('Completion Tokens'),
                value: formatNumber(summary.completionTokens),
              },
              {
                label: t('Quota'),
                value: formatQuota(summary.quota),
              },
            ]}
            icon={Coins}
            tone='accent-2'
          />
        </CardContent>
      </Card>
      <Card>
        <CardContent className='pt-6'>
          <StatCard
            title={t('Models')}
            value={formatNumber(summary.modelCount)}
            description={t('Model Distribution')}
            details={[
              {
                label: t('Top Model'),
                value:
                  summary.topModelName === '-'
                    ? '-'
                    : `${summary.topModelName} (${formatNumber(
                        summary.topModelRequests
                      )})`,
              },
              {
                label: t('Unassigned'),
                value: formatNumber(summary.unassignedCount),
              },
            ]}
            icon={BarChart3}
            tone='accent-3'
          />
        </CardContent>
      </Card>
      <Card>
        <CardContent className='pt-6'>
          <StatCard
            title={t('Users')}
            value={formatNumber(summary.userCount)}
            description={t('Department totals are non-additive')}
            details={[
              {
                label: t('Requests'),
                value: formatNumber(summary.requestCount),
              },
              {
                label: t('Quota'),
                value: formatQuota(summary.quota),
              },
            ]}
            icon={Users}
            tone='accent-1'
          />
        </CardContent>
      </Card>
    </div>
  )
}
